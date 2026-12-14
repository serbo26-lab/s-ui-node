package botentitlement

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/botintegration/storage"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fixture struct {
	db         *gorm.DB
	service    *Service
	reads      *botintegration.Service
	credential botintegration.IssuedCredential
	binding    botintegration.BindingReceipt
	now        int64
}

func nativeFixture(t *testing.T) *fixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "native.sqlite")
	db, err := gorm.Open(sqlite.Open(path+"?_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	err = db.AutoMigrate(&model.BotPanelIdentity{}, &model.BotIntegration{}, &model.BotCredential{}, &model.BotCredentialCommand{},
		&model.BotGroupProfile{}, &model.BotIntegrationGroup{}, &model.BotSubscriptionBinding{}, &model.BotClientRevision{},
		&model.BotAccessControl{}, &model.BotEntitlementOperation{}, &model.BotEntitlementAttempt{}, &model.BotEntitlementEffect{}, &model.BotAccessWork{},
		&model.Client{}, &model.Node{}, &model.NodeGroup{}, &model.ClientNode{}, &model.NodeTask{}, &model.NodeAccessState{},
		&model.Setting{}, &model.Inbound{}, &model.Tls{}, &ipmodel.Settings{}, &ipmodel.GroupRule{})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Initialize(db); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	client := model.Client{Id: 1, Name: "synthetic-subscription-secret", Enable: true, Group: "exact-paid", Expiry: now + 86400,
		Volume: 1000, Up: 10, Down: 20, TotalUp: 30, TotalDown: 40, Config: json.RawMessage(`{"vless":{"uuid":"00112233-4455-4677-8899-aabbccddeeff"}}`),
		Inbounds: json.RawMessage(`[]`), Links: json.RawMessage(`{"links":["synthetic-private-link"],"subscriptions":["https://external.example.test/feed"]}`),
		Desc: "synthetic private description", Remark: "operator metadata", CreatedAt: 1}
	if err := db.Create(&client).Error; err != nil {
		t.Fatal(err)
	}
	reads := botintegration.New(db)
	credential, err := reads.Issue(context.Background(), "", []string{"exact-paid"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := reads.Bind(context.Background(), botintegration.BindRequest{IntegrationID: credential.IntegrationID, CustomerRef: "customer-one", ClientID: 1, Kind: "paid"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{botintegration.RenewCommand, botintegration.ControlCommand} {
		if err := reads.SetCommandGrant(context.Background(), credential.IntegrationID, credential.CredentialID, kind, true); err != nil {
			t.Fatal(err)
		}
	}
	value := &fixture{db: db, service: New(db), reads: reads, credential: credential, binding: binding, now: now}
	value.service.now = func() time.Time { return time.Unix(value.now, 0) }
	return value
}

func (f *fixture) revision(t *testing.T) int64 {
	t.Helper()
	var value model.BotClientRevision
	if err := f.db.Where("subscription_id=?", f.binding.ID).Take(&value).Error; err != nil {
		t.Fatal(err)
	}
	return value.Revision
}

func (f *fixture) request(t *testing.T, operation string) Request {
	t.Helper()
	profile, err := f.reads.Profile(context.Background(), f.credential.Token, f.binding.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	order := "order-" + operation
	quota := int64(200)
	return Request{Command: Command{Version: "1", PanelID: f.credential.PanelID, OperationID: operation, OrderRef: &order,
		CustomerRef: "customer-one", SubscriptionID: f.binding.ID, ProfileID: f.binding.ProfileID, Kind: botintegration.RenewCommand,
		Renew: &RenewalTerms{Days: 30, QuotaBytes: &quota, TrafficAction: "add_quota"}},
		Execution: AttemptContext{ID: "attempt-" + operation, ExpectedRevision: f.revision(t), ProfileRevision: &profile.Revision}}
}

func (f *fixture) client(t *testing.T) model.Client {
	t.Helper()
	var value model.Client
	if err := f.db.First(&value, 1).Error; err != nil {
		t.Fatal(err)
	}
	return value
}

func (f *fixture) execute(t *testing.T, request Request) Result {
	t.Helper()
	result, err := f.service.Execute(context.Background(), f.credential.Token, request)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func (f *fixture) control(t *testing.T, id string, terms ControlTerms) Result {
	t.Helper()
	request := f.request(t, id)
	request.Command.Kind, request.Command.Renew, request.Command.OrderRef = botintegration.ControlCommand, nil, nil
	request.Command.Control = &terms
	request.Execution.ProfileRevision = nil
	return f.execute(t, request)
}
