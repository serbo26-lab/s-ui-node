package database

import (
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// Authenticate both the profile identity and owner. Copying ciphertext to a
// different row or restoring it over a newer revision must not grant access.
func personalWGAAD(row *model.PersonalWGProfile) []byte {
	return fmt.Appendf(nil, "s-ui-personal-wg-v1/%d/%d/%d/%q/%q", row.ClientID, row.ClientCreated, row.ID, row.Revision, row.Name)
}

// PersonalWGCipher is called before inserting any row. A missing state key
// is not a request to rotate existing credentials.
func PersonalWGCipher(tx *gorm.DB) (cipher.AEAD, error) {
	aead, err := StateCipher(false)
	if !errors.Is(err, os.ErrNotExist) {
		return aead, err
	}
	if err = validateEncryptedRows(tx, nil); err != nil {
		return nil, err
	}
	return StateCipher(true)
}

func SealPersonalWG(aead cipher.AEAD, row *model.PersonalWGProfile, config string) error {
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	row.Sealed = aead.Seal(nonce, nonce, []byte(config), personalWGAAD(row))
	return nil
}

func OpenPersonalWG(aead cipher.AEAD, row *model.PersonalWGProfile) ([]byte, error) {
	if aead == nil || len(row.Sealed) < aead.NonceSize()+aead.Overhead() {
		return nil, errors.New("invalid personal WireGuard state")
	}
	n := aead.NonceSize()
	return aead.Open(nil, row.Sealed[:n], row.Sealed[n:], personalWGAAD(row))
}

func validatePersonalWGBackup(candidate *gorm.DB, aead cipher.AEAD) error {
	if !candidate.Migrator().HasTable(&model.PersonalWGProfile{}) {
		return nil
	}
	var rows []model.PersonalWGProfile
	return candidate.FindInBatches(&rows, 100, func(_ *gorm.DB, _ int) error {
		for i := range rows {
			plain, err := OpenPersonalWG(aead, &rows[i])
			if err != nil {
				return errors.New("invalid personal WireGuard backup key or data")
			}
			clear(plain)
		}
		return nil
	}).Error
}
