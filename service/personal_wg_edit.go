package service

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/personalwg"
	"gorm.io/gorm"
)

const wgRevisionFilter = "revision = ?"

type PersonalWGChange struct {
	ID, ProfileID                        uint
	Owner, Revision, Action, Name, Actor string
	Config                               string `json:"-"`
}

func ListPersonalWG(db *gorm.DB, id uint) (PersonalWGList, error) {
	return wgTransaction(db, id, nil)
}

func SavePersonalWG(db *gorm.DB, change PersonalWGChange) (PersonalWGList, error) {
	return wgTransaction(db, change.ID, &change)
}

// Unknown driver/transaction failures are never reflected to the caller.
// The panel's SQLite transactions take the write lock before reading.
func wgTransaction(db *gorm.DB, id uint, change *PersonalWGChange) (PersonalWGList, error) {
	if id == 0 {
		return PersonalWGList{}, errWGRequest
	}
	var result PersonalWGList
	var problem error
	err := db.Transaction(func(tx *gorm.DB) error {
		var c model.Client
		err := tx.Select("id", "name", "created_at", "node_generation").First(&c, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			problem = errWGConflict
		}
		if err != nil {
			return err
		}
		if change != nil {
			if problem = change.apply(tx, &c); problem != nil {
				return problem
			}
		}
		result, problem = wgList(tx, &c)
		return problem
	})
	if err != nil {
		if problem == nil {
			problem = errWGStorage
		}
		return PersonalWGList{}, problem
	}
	if change != nil {
		MarkUpdated()
	}
	return result, nil
}

func (v PersonalWGChange) apply(tx *gorm.DB, c *model.Client) error {
	if v.Owner != wgOwner(c) {
		return errWGConflict
	}
	row := model.PersonalWGProfile{ClientID: c.Id, ClientCreated: c.CreatedAt}
	if v.ProfileID != 0 {
		err := wgQuery(tx, c).Where(wgRevisionFilter, v.Revision).First(&row, v.ProfileID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errWGConflict
		}
		if err != nil {
			return errWGStorage
		}
	} else if v.Revision != "" {
		return errWGRequest
	}
	switch v.Action {
	case "delete":
		if row.ID == 0 || v.Config != "" || v.Name != "" {
			return errWGRequest
		}
		res := wgQuery(tx, c).Where(wgRevisionFilter, v.Revision).Delete(&row)
		if res.Error != nil {
			return errWGStorage
		}
		if res.RowsAffected != 1 {
			return errWGConflict
		}
	case "save":
		if err := v.save(tx, c, &row); err != nil {
			return err
		}
	default:
		return errWGRequest
	}
	// No name, input config, secret, link or proxy is copied to the audit log.
	obj, _ := json.Marshal(map[string]uint{"id": c.Id, "profileId": row.ID})
	action := v.Action
	if action == "delete" {
		action = "del"
	}
	event := model.Changes{DateTime: time.Now().Unix(), Actor: v.Actor, Key: "personalWG", Action: action, Obj: obj}
	if err := recordChanges(tx, event); err != nil {
		return errWGStorage
	}
	return nil
}

func (v PersonalWGChange) save(tx *gorm.DB, c *model.Client, row *model.PersonalWGProfile) error {
	if v.Config == "" {
		if row.ID == 0 {
			return errWGRequest
		}
		// Omission means keep all credentials. Replacement uses a complete file.
		aead, err := database.StateCipher(false)
		if err != nil {
			return errWGStorage
		}
		plain, e := database.OpenPersonalWG(aead, row)
		if e != nil {
			return errWGStorage
		}
		v.Config = string(plain)
		clear(plain)
	}
	v.Name = strings.TrimSpace(v.Name)
	if _, err := personalwg.Parse(v.Name, v.Config); err != nil {
		return err
	}
	var count int64
	if err := wgQuery(tx, c).Model(&model.PersonalWGProfile{}).Where("name = ? AND id <> ?", v.Name, row.ID).Count(&count).Error; err != nil {
		return errWGStorage
	}
	if count > 0 {
		return errors.New("wgName")
	}
	aead, err := database.PersonalWGCipher(tx)
	if err != nil {
		return errWGStorage
	}
	row.Name = v.Name
	if row.ID == 0 {
		// Reserve the identity first and bind it into the authenticated payload.
		row.Sealed = []byte{}
		if err = tx.Create(row).Error; err != nil {
			return errWGStorage
		}
	}
	row.Revision = rand.Text()
	if err = database.SealPersonalWG(aead, row, v.Config); err != nil {
		return errWGStorage
	}
	res := wgQuery(tx, c).Model(row).Where(wgRevisionFilter, v.Revision).Select("name", "revision", "sealed").Updates(row)
	if res.Error != nil {
		return errWGStorage
	}
	if res.RowsAffected != 1 {
		return errWGConflict
	}
	return nil
}
