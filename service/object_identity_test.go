package service

import (
	"encoding/json"
	"testing"
)

func TestNativeCreateAndStaleEdit(t *testing.T) {
	s := lifecycleService(t)
	requireNodeTestSuccess(t, s.SettingService.SetMaintenance(true))
	for _, row := range []struct{ name, kind string }{
		{"outbounds", "direct"}, {"inbounds", "direct"}, {"services", "ssm-api"}, {"endpoints", "wireguard"}, {"tls", "tls"},
	} {
		t.Run(row.name, func(t *testing.T) {
			save := func(action string, id uint, tag string) error {
				body, err := json.Marshal(map[string]any{"id": id, "type": row.kind, "tag": row.name + "-" + tag, "name": tag})
				if err != nil {
					t.Fatal(err)
				}
				_, err = s.Save(row.name, action, body, "", "admin", "localhost", "")
				return err
			}
			if err := save("new", 0, "old"); err != nil {
				t.Fatalf("seed failed %v", err)
			}
			before := ChangeStamp()
			if err := save("new", 1, "collision"); err == nil {
				t.Errorf("occupied id silently overwritten")
			}
			if err := save("edit", 123, "missing"); err == nil {
				t.Errorf("stale edit recreated removed row")
			}
			if row.name != "tls" && save("new", 0, "old") == nil {
				t.Error("accepted a duplicate tag")
			}
			if ChangeStamp() != before {
				t.Error("rejected save invalidated a snapshot")
			}
			if err := save("edit", 1, "edited"); err != nil {
				t.Errorf("valid edit failed: %v", err)
			}
			if ChangeStamp() == before {
				t.Error("successful save failed to invalidate snapshot")
			}
		})
	}
}
