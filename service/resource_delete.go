package service

import (
	"encoding/json"
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

var ErrResourceConflict = errors.New("resource identity changed")

type resourceDelete struct {
	ID  uint    `json:"id"`
	Tag *string `json:"tag"`
}

// DeleteEditorResource binds a browser confirmation to the selected row.
// Retain the usual deletion checks, side effects and change-log format.
func (s *ConfigService) DeleteEditorResource(object string, data json.RawMessage, actor, hostname string) ([]string, error) {
	var target resourceDelete
	if json.Unmarshal(data, &target) != nil || target.ID == 0 || target.Tag == nil {
		return nil, errors.New("expected resource ID and tag")
	}
	tag, err := json.Marshal(*target.Tag)
	if err != nil {
		return nil, err
	}
	return s.save(configSave{
		object: object, action: "del", data: tag, actor: actor, hostname: hostname,
		resourceDelete: &target,
	}, nil)
}

// SQLite takes the write lock at Begin. Check both fields in that transaction
// before changing the running core or detaching users from an inbound.
func (d *resourceDelete) check(tx *gorm.DB, object string) error {
	if d == nil {
		return nil
	}
	var table any
	switch object {
	case "inbounds":
		table = &model.Inbound{}
	case "outbounds":
		table = &model.Outbound{}
	case "endpoints":
		table = &model.Endpoint{}
	case "services":
		table = &model.Service{}
	default:
		return errors.New("unsupported resource for checked deletion")
	}
	var count int64
	if err := tx.Model(table).Where("id = ? AND tag = ?", d.ID, *d.Tag).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrResourceConflict
	}
	return nil
}
