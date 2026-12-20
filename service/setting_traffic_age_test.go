package service

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestHistoryDeletionRequiresExplicitZero(t *testing.T) {
	db := settingTestDB(t)
	s := SettingService{}
	if err := db.Create(&model.Stats{}).Error; err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "-1", "1.5", "00", "1e2", "2147483648", "30", "0"} {
		payload, _ := json.Marshal(map[string]string{"trafficAge": value})
		err := s.Save(db, payload)
		if (err == nil) != (value == "30" || value == "0") {
			t.Errorf("age %q: err=%v", value, err)
		}
		var count int64
		if err := db.Model(&model.Stats{}).Count(&count).Error; err != nil || (count == 0) != (value == "0") {
			t.Fatalf("age %q: rows=%d, err=%v", value, count, err)
		}
	}
}
