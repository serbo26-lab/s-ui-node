package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func TestBotAccessDeliveryDoesNotAcknowledgeAStoppedOrBusyCore(t *testing.T) {
	enableTestService(t)
	db := database.GetDB()
	inbound := model.Inbound{Id: 77, Enable: true, Type: "vless", Tag: "synthetic-inbound", Options: json.RawMessage(`{}`)}
	if err := db.Create(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	if err := ApplyBotAccess(context.Background(), db, []uint{77}); err == nil {
		t.Fatal("stopped core was acknowledged as delivered")
	}
	lifecycleMu.Lock()
	err := ApplyBotAccess(context.Background(), db, []uint{77})
	lifecycleMu.Unlock()
	if err == nil {
		t.Fatal("busy lifecycle was acknowledged or blocked the database writer")
	}
	if corePtr.IsRunning() {
		t.Fatal("delivery implicitly started the VPN core")
	}
	if err := db.Model(&model.Inbound{}).Where("id=77").Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := ApplyBotAccess(context.Background(), db, []uint{77}); err != nil {
		t.Fatal("inactive local inbounds unnecessarily required a running core")
	}
}

func TestBotAccessDeliveryAppliesAnInboundToTheRunningNativeCore(t *testing.T) {
	enableTestService(t)
	db := database.GetDB()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	options := json.RawMessage(fmt.Sprintf(`{"listen":"127.0.0.1","listen_port":%d}`, port))
	if err := db.Create(&model.Inbound{Id: 77, Enable: true, Type: "mixed", Tag: "synthetic-inbound", Options: options}).Error; err != nil {
		t.Fatal(err)
	}
	if err := corePtr.Start([]byte(`{"log":{"level":"error"},"inbounds":[]}`)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = corePtr.Stop() })
	instance := corePtr.GetInstance()
	if err := db.Transaction(func(tx *gorm.DB) error { return ApplyBotAccess(context.Background(), tx, []uint{77}) }); err != nil {
		t.Fatal(err)
	}
	if _, found := instance.Inbound().Get("synthetic-inbound"); !found || corePtr.GetInstance() != instance {
		t.Fatal("delivery did not apply to the existing native core")
	}
	connection, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal("native delivered inbound is not listening")
	}
	_ = connection.Close()
}

func TestBotAccessControlSurvivesActualNativePeriodicAndGlobalResets(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(map[bool]string{false: "unreviewed-disabled", true: "actively-blocked"}[known], func(t *testing.T) {
			db, id, now := managedResetClient(t, known)
			if _, err := (&ClientService{}).ResetClients(db, now); err != nil {
				t.Fatal(err)
			}
			if reload(t, db, id).Enable {
				t.Fatal("actual periodic reset bypassed managed access review")
			}
			if _, err := (&ClientService{}).ResetAllClientsTraffic(); err != nil {
				t.Fatal(err)
			}
			if reload(t, db, id).Enable {
				t.Fatal("actual global reset bypassed managed access review")
			}
		})
	}
}

func managedResetClient(t *testing.T, known bool) (*gorm.DB, uint, int64) {
	t.Helper()
	db := clientTestDB(t)
	now := time.Now().Unix()
	client := createClient(t, db, &model.Client{Name: "synthetic-reset", Group: "exact-paid", AutoReset: true, ResetDays: 30, NextReset: now - 1, Up: 10, Down: 20})
	reads := botintegration.New(db)
	credential, err := reads.Issue(context.Background(), "", []string{"exact-paid"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := reads.Bind(context.Background(), botintegration.BindRequest{IntegrationID: credential.IntegrationID, CustomerRef: "customer-example", ClientID: client.Id, Kind: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	policy := model.BotAccessControl{SubscriptionID: binding.ID, Known: known, Blocked: known, UpdatedAt: now}
	if known {
		policy.Reason = "antiabuse"
	}
	if err := db.Create(&policy).Error; err != nil {
		t.Fatal(err)
	}
	return db, client.Id, now
}

func TestBoundClientBulkEditKeepsIdentityWithoutAnInsertFallback(t *testing.T) {
	db, id, _ := managedResetClient(t, true)
	client := reload(t, db, id)
	client.Remark = "synthetic updated metadata"
	body, err := json.Marshal([]model.Client{client})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, err := (&ClientService{}).Save(tx, "editbulk", body, "panel.example.test")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if current := reload(t, db, id); current.Remark != client.Remark || current.Enable {
		t.Fatal("bulk edit lost explicit metadata or bypassed its managed hold")
	}
	var bound model.BotSubscriptionBinding
	if err := db.Where("client_id=?", id).Take(&bound).Error; err != nil || bound.RetiredAt != nil {
		t.Fatal("bulk edit retired or replaced its existing subscription identity")
	}
	if err := db.Exec("INSERT OR REPLACE INTO clients(id,name) VALUES(?,?)", id, "synthetic-replacement").Error; err == nil {
		t.Fatal("supporting native updates weakened the replacement guard")
	}
}

func TestExistingClientBatchCannotCreateMissingRowsOrPartiallyUpdate(t *testing.T) {
	db := clientTestDB(t)
	client := createClient(t, db, &model.Client{Name: "synthetic-existing", Enable: true, Up: 10})
	client.Enable, client.Up = false, 0
	err := updateExistingClients(db, []*model.Client{client, {Id: 999, Name: "synthetic-missing"}})
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("existing update silently inserted a missing native identity")
	}
	if current := reload(t, db, client.Id); !current.Enable || current.Up != 10 {
		t.Fatal("missing later row left a partially applied batch")
	}
	if err := updateExistingClients(db, []*model.Client{client}); err != nil {
		t.Fatal(err)
	}
	if current := reload(t, db, client.Id); current.Enable || current.Up != 0 {
		t.Fatal("explicit existing updates omitted false or zero values")
	}
}
