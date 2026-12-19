package service

import (
	"encoding/json"
	"os"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/util/common"

	"gorm.io/gorm"
)

type OutboundService struct{}

func (o *OutboundService) GetAll() (*[]map[string]interface{}, error) {
	db := database.GetDB()
	outbounds := []*model.Outbound{}
	err := db.Model(model.Outbound{}).Scan(&outbounds).Error
	if err != nil {
		return nil, err
	}
	var data []map[string]interface{}
	for _, outbound := range outbounds {
		outData := map[string]interface{}{
			"id":   outbound.Id,
			"type": outbound.Type,
			"tag":  outbound.Tag,
		}
		if outbound.Options != nil {
			var restFields map[string]json.RawMessage
			if err := json.Unmarshal(outbound.Options, &restFields); err != nil {
				return nil, err
			}
			for k, v := range restFields {
				outData[k] = v
			}
		}
		data = append(data, outData)
	}
	return &data, nil
}

func (o *OutboundService) GetAllConfig(db *gorm.DB) ([]json.RawMessage, error) {
	var outboundsJson []json.RawMessage
	var outbounds []*model.Outbound
	err := db.Model(model.Outbound{}).Scan(&outbounds).Error
	if err != nil {
		return nil, err
	}
	for _, outbound := range outbounds {
		outboundJson, err := outbound.MarshalJSON()
		if err != nil {
			return nil, err
		}
		outboundsJson = append(outboundsJson, outboundJson)
	}
	return outboundsJson, nil
}

func (s *OutboundService) Save(tx *gorm.DB, act string, data json.RawMessage) error {
	return s.saveOutbound(tx, act, data, nil)
}

func (s *OutboundService) saveOutbound(tx *gorm.DB, act string, data json.RawMessage, batch *outboundImport) error {
	if act == "del" {
		return s.deleteOutbound(tx, data)
	}
	if act != "new" && act != "edit" {
		return common.NewErrorf("unknown action: %s", act)
	}
	var outbound model.Outbound
	if err := outbound.UnmarshalJSON(data); err != nil {
		return err
	}
	oldTag, err := checkOutboundWrite(tx, act, &outbound, batch)
	if err != nil {
		return err
	}
	if err := replaceRuntimeOutbound(act, oldTag, &outbound, batch); err != nil {
		return err
	}
	if err := tx.Save(&outbound).Error; err != nil {
		return err
	}
	if batch != nil {
		batch.revision = outboundRevision(&outbound)
	}
	return nil
}

func checkOutboundWrite(tx *gorm.DB, act string, outbound *model.Outbound, batch *outboundImport) (string, error) {
	if err := checkObjectIdentity(tx, &model.Outbound{}, act, outbound.Id, &outbound.Tag); err != nil {
		return "", err
	}
	if batch != nil {
		if err := batch.check(tx, outbound); err != nil {
			return "", err
		}
	}
	if act != "edit" {
		return "", nil
	}
	var oldTag string
	if err := tx.Model(model.Outbound{}).Select("tag").Where("id = ?", outbound.Id).Find(&oldTag).Error; err != nil {
		return "", err
	}
	if oldTag != outbound.Tag {
		if err := checkRouteReferences(tx, "outbound", oldTag); err != nil {
			return "", err
		}
	}
	return oldTag, nil
}

func replaceRuntimeOutbound(act, oldTag string, outbound *model.Outbound, batch *outboundImport) error {
	if !corePtr.IsRunning() {
		return nil
	}
	configData, err := outbound.MarshalJSON()
	if err != nil {
		return err
	}
	if act == "edit" {
		if err := corePtr.RemoveOutbound(oldTag); err != nil && err != os.ErrInvalid {
			return err
		}
	}
	if err := corePtr.AddOutbound(configData); err != nil {
		return err
	}
	if batch != nil {
		batch.liveTag = outbound.Tag
	}
	return nil
}

func (s *OutboundService) deleteOutbound(tx *gorm.DB, data json.RawMessage) error {
	var tag string
	if err := json.Unmarshal(data, &tag); err != nil {
		return err
	}
	if err := checkRouteReferences(tx, "outbound", tag); err != nil {
		return err
	}
	if corePtr.IsRunning() {
		if err := corePtr.RemoveOutbound(tag); err != nil && err != os.ErrInvalid {
			return err
		}
	}
	return tx.Where("tag = ?", tag).Delete(model.Outbound{}).Error
}
