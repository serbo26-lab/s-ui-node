package service

import (
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"testing"
)

func TestShadowrocketChainAmbiguousSave(t *testing.T) {
	s := lifecycleService(t)
	db := database.GetDB()
	const key = warp.ShadowrocketChainSetting
	for _, value := range []string{srBoundLocal, "[]"} {
		requireNodeTestSuccess(t, db.Create(&model.Setting{Key: key, Value: value}).Error)
	}
	// A form can see only one of these rows. Reject before overwriting either.
	err := s.SettingService.Save(db, []byte(`{"subShadowrocketChains":"[]"}`))
	if err == nil || err.Error() != "shadowrocket_chain_invalid" {
		t.Error("ambiguous chain save accepted")
	}
	var rows []string
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key = ?", key).Order("id").Pluck("value", &rows).Error)
	if len(rows) != 2 || rows[0] != srBoundLocal || rows[1] != "[]" {
		t.Fatal("overwrote a required policy")
	}
}
