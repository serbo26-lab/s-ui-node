package database

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/alireza0/s-ui/config"
)

var stateKeyLock sync.Mutex

// StateCipher reads the panel state key managed by full backup and restore.
// Callers must use distinct associated data for each purpose.
func StateCipher(create bool) (cipher.AEAD, error) {
	stateKeyLock.Lock()
	defer stateKeyLock.Unlock()
	p := filepath.Join(config.GetDBFolderPath(), backupKeyName)
	key, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		if !create {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return nil, err
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, e
		}
		_, err = f.Write(key)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid node provisioning state key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
