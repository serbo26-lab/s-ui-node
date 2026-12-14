package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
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
