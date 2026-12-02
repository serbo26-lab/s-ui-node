package nodes

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// Pausing never guesses whether a timed-out provider write took effect. The
// resource worker reads it back and either adopts it or cancels an unapplied target.
func pauseNodeAddresses(id uint, expected uint64, actor string) error {
	lock := resourceLock(id)
	lock.Lock()
	defer lock.Unlock()
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if _, err := addressPoolNode(tx, id); err != nil {
			return err
		}
		var pool model.NodeAddressPool
		if err := tx.First(&pool, whereNodeID, id).Error; err != nil {
			return err
		}
		if pool.Version != expected {
			return errors.New("node_address_version_conflict")
		}
		if pool.PendingId != 0 {
			if err := tx.Model(&model.NodeAddressChange{}).Where("id = ?", pool.PendingId).Update("state", "cancelling").Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&pool).Updates(map[string]interface{}{"automatic": false, "next_switch_at": 0, "version": pool.Version + 1}).Error; err != nil {
			return err
		}
		body, _ := json.Marshal(map[string]uint{"node_id": id})
		if err := tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-addresses", Action: "pause", Obj: body}).Error; err != nil {
			return err
		}
		return database.QueueNodeTasks(tx, []uint{id}, "resources")
	})
}
