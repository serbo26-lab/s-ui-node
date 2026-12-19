package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"gorm.io/gorm"
)

type outboundImport struct {
	members  []string
	revision string
	liveTag  string
}

func (b *outboundImport) rollback() {
	if b.liveTag != "" {
		if err := corePtr.RemoveOutbound(b.liveTag); err != nil {
			logger.Warning("failed to remove uncommitted outbound from the running core")
		}
	}
}

// ImportOutbound records an ordinary creation. A later automatic URLTest must
// present the confirmations from this batch in the order of its member tags.
func (s *ConfigService) ImportOutbound(data json.RawMessage, members, actor string) (string, error) {
	var batch outboundImport
	if members != "" && json.Unmarshal([]byte(members), &batch.members) != nil {
		return "", errImportMembers
	}
	_, err := s.save(configSave{object: "outbounds", action: "new", data: data, actor: actor, outboundImport: &batch}, nil)
	if err != nil {
		return "", err
	}
	return batch.revision, nil
}

// Use the ID assigned by this write, not a lookup by tag after commit. A
// replacement with identical options and an in-place edit both expire it.
func outboundRevision(row *model.Outbound) string {
	raw := fmt.Sprintf("%d:%q:%q:%s", row.Id, row.Type, row.Tag, row.Options)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

var errImportMembers = errors.New("URLTest members missing or changed since import")

func (b *outboundImport) check(tx *gorm.DB, row *model.Outbound) error {
	if row.Id != 0 || strings.TrimSpace(row.Tag) == "" || row.Type == "" {
		return errors.New("invalid outbound import")
	}
	var tags []string
	if row.Type == "urltest" {
		var group struct {
			Outbounds []string `json:"outbounds"`
		}
		if json.Unmarshal(row.Options, &group) != nil || len(group.Outbounds) == 0 {
			return errImportMembers
		}
		tags = group.Outbounds
	}
	if len(tags) != len(b.members) {
		return errImportMembers
	}
	// Endpoints and outbounds share the selector namespace, even in maintenance.
	var conflicts int64
	if err := tx.Model(&model.Endpoint{}).Where("tag IN ?", append(tags, row.Tag)).Count(&conflicts).Error; err != nil {
		return err
	}
	if conflicts != 0 {
		return errors.New("outbound import conflicts with an endpoint")
	}
	if len(tags) == 0 {
		return nil
	}
	return b.checkMembers(tx, tags)
}

func (b *outboundImport) checkMembers(tx *gorm.DB, tags []string) error {
	var rows []model.Outbound
	if err := tx.Where("tag IN ?", tags).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) != len(tags) {
		return errImportMembers
	}
	current := make(map[string]string, len(rows))
	for i := range rows {
		current[rows[i].Tag] = outboundRevision(&rows[i])
	}
	for i, tag := range tags {
		if current[tag] == "" || current[tag] != b.members[i] {
			return errImportMembers
		}
	}
	return nil
}
