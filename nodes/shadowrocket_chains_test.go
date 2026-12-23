package nodes

import (
	"encoding/json"
	"testing"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

func TestShadowrocketNodeRemoval(t *testing.T) {
	db, node, _ := fixture(t)
	node.Enable = false
	node.DesiredRevision, node.AppliedRevision = 1, 1
	node.AppliedSnapshot, _ = json.Marshal(Snapshot{Node: Publication{Enable: false}})
	requireNodeTestSuccess(t, db.Save(&node).Error)
	policy := model.Setting{Key: warp.ShadowrocketChainSetting, Value: `[{"profile_id":1,"node_id":1}]`}
	requireNodeTestSuccess(t, db.Create(&policy).Error)
	requireNodeTestSuccess(t, db.Model(&node).Update("name", "renamed").Error)
	if err := Save("nodes", "del", json.RawMessage(`1`), "test"); err == nil || err.Error() != "shadowrocket_chain_in_use" {
		t.Fatal("referenced node was not guarded", err)
	}
	requireNodeTestSuccess(t, db.First(&node, node.Id).Error)
	requireNodeTestSuccess(t, db.Model(&policy).Update("value", "[]").Error)
	requireNodeTestSuccess(t, Save("nodes", "del", json.RawMessage(`1`), "test"))
}
