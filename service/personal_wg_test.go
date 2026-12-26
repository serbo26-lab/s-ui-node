package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func wgDemoKey(k byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{k}, 32)) }

func wgDemoConfig(k byte) string {
	return `[Interface]
PrivateKey=` + wgDemoKey(k) + `
Address=192.0.2.2/32,2001:db8::2/128
DNS=192.0.2.1
MTU=1280
Reserved=0,1,2
I1=<b 0xbeef>
RandomTrailers=false
[Peer]
PublicKey=` + wgDemoKey(9) + `
PresharedKey=` + wgDemoKey(8) + `
Endpoint=[2001:db8::1]:51820
AllowedIPs=192.0.2.0/24,2001:db8::/64
PersistentKeepalive=0
`
}

func requireMaskedWGProfile(t *testing.T, list PersonalWGList) PersonalWGInfo {
	t.Helper()
	if len(list.Profiles) != 1 {
		t.Fatal("missing profile")
	}
	a := list.Profiles[0]
	if !a.HasPSK || a.MTU == nil || *a.MTU != 1280 || a.Keepalive == nil || *a.Keepalive != 0 ||
		a.Name != "alpha" || a.Endpoint != "[2001:db8::1]:51820" || !slices.Contains(a.Options, "random-trailers=false") ||
		!slices.Equal(a.Addresses, []string{"192.0.2.2/32", "2001:db8::2/128"}) || len(a.AllowedIPs) != 2 {
		t.Fatal("bad masked view")
	}
	body, err := json.Marshal(list)
	requireNodeTestSuccess(t, err)
	if bytes.Contains(body, []byte(wgDemoKey(3))) || bytes.Contains(body, []byte(wgDemoKey(8))) || bytes.Contains(body, []byte("beef")) {
		t.Fatal("credentials in editor response")
	}
	return a
}

func TestPersonalWGIsolationAndOldClientEditor(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	db := clientTestDB(t)
	requireNodeTestSuccess(t, saveIPClient(t, db, "new", ipClientPayload()))
	c := getIPClient(t)
	other := createClient(t, db, &model.Client{Name: "other"})
	list, err := ListPersonalWG(db, c.Id)
	requireNodeTestSuccess(t, err)
	add := PersonalWGChange{ID: c.Id, Owner: list.Owner, Name: " alpha ", Action: "save", Config: wgDemoConfig(3)}
	list, err = SavePersonalWG(db, add)
	requireNodeTestSuccess(t, err)
	a := requireMaskedWGProfile(t, list)
	if _, err = SavePersonalWG(db, add); err == nil || err.Error() != "wgName" {
		t.Fatal("duplicate profile accepted")
	}
	c.Remark = "legacy client update"
	requireNodeTestSuccess(t, saveIPClient(t, db, "edit", c))
	p, err := PersonalWGForClient(db, &c)
	requireNodeTestSuccess(t, err)
	if len(p) != 1 || p[0].Proxy["private-key"] != wgDemoKey(3) || !PersonalWGCurrent(db, &c, p) {
		t.Fatal("ordinary save lost personal config")
	}
	if foreign, e := PersonalWGForClient(db, other); e != nil || len(foreign) != 0 {
		t.Fatal("profile leaked to another client")
	}
	alien := PersonalWGChange{ID: other.Id, Owner: wgOwner(other), Action: "delete", ProfileID: a.ID, Revision: a.Revision}
	if _, err = SavePersonalWG(db, alien); !errors.Is(err, errWGConflict) {
		t.Fatal("cross-client edit")
	}
	add.Name = "second"
	add.Config = wgDemoConfig(4)
	list, err = SavePersonalWG(db, add)
	requireNodeTestSuccess(t, err)
	if len(list.Profiles) != 2 || PersonalWGCurrent(db, &c, p) {
		t.Fatal("stale list remained valid")
	}
	rename := PersonalWGChange{ID: c.Id, Owner: list.Owner, ProfileID: a.ID, Revision: a.Revision, Name: "new", Action: "save"}
	renamed, err := SavePersonalWG(db, rename)
	requireNodeTestSuccess(t, err)
	if renamed.Profiles[0].Revision == a.Revision {
		t.Fatal("revision unchanged")
	}
	requireNodeTestSuccess(t, saveIPClient(t, db, "del", c.Id))
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.PersonalWGProfile{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("orphaned personal profiles")
	}
}

func TestPersonalWGConcurrentEdit(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	db := clientTestDB(t)
	c := createClient(t, db, &model.Client{Name: "alice"})
	change := PersonalWGChange{ID: c.Id, Owner: wgOwner(c), Name: "alice-WG", Action: "save", Config: wgDemoConfig(3)}
	list, err := SavePersonalWG(db, change)
	requireNodeTestSuccess(t, err)
	p, err := PersonalWGForClient(db, c)
	requireNodeTestSuccess(t, err)
	change.ProfileID = list.Profiles[0].ID
	change.Revision = list.Profiles[0].Revision
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			edit := change
			edit.Config = wgDemoConfig(byte(i + 4))
			_, errs[i] = SavePersonalWG(db, edit)
		})
	}
	wg.Wait()
	if !slices.Contains(errs, nil) || !slices.Contains(errs, errWGConflict) || PersonalWGCurrent(db, c, p) {
		t.Fatal("credential CAS did not discard stale editor/GET", errs)
	}
	current, err := PersonalWGForClient(db, c)
	requireNodeTestSuccess(t, err)
	if len(current) != 1 || current[0].Proxy["private-key"] == wgDemoKey(3) {
		t.Fatal("replacement remained stale")
	}
	requireNodeTestSuccess(t, db.Model(c).Update("created_at", c.CreatedAt+1).Error)
	change.Revision = current[0].Revision
	if _, err = SavePersonalWG(db, change); !errors.Is(err, errWGConflict) {
		t.Fatal("stale owner accepted")
	}
	now := reload(t, db, c.Id)
	if rows, e := PersonalWGForClient(db, &now); e != nil || len(rows) != 0 {
		t.Fatal("older generation leaked")
	}
	requireNodeTestSuccess(t, saveIPClient(t, db, "delbulk", []uint{c.Id}))
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.PersonalWGProfile{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("bulk delete left personal profiles")
	}
}

func TestPersonalWGMissingKeyAndTamper(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SUI_DB_FOLDER", dir)
	db := clientTestDB(t)
	c := createClient(t, db, &model.Client{Name: "alice"})
	change := PersonalWGChange{ID: c.Id, Owner: wgOwner(c), Name: "alice-WG", Action: "save", Config: wgDemoConfig(3)}
	_, err := SavePersonalWG(db, change)
	requireNodeTestSuccess(t, err)
	var row model.PersonalWGProfile
	requireNodeTestSuccess(t, db.First(&row).Error)
	if len(row.Sealed) == 0 || strings.Contains(string(row.Sealed), wgDemoKey(3)) {
		t.Fatal("plaintext config in DB")
	}
	row.Sealed[0] ^= 1
	requireNodeTestSuccess(t, db.Model(&row).Update("sealed", row.Sealed).Error)
	if _, err = PersonalWGForClient(db, c); !errors.Is(err, errWGStorage) {
		t.Fatal("tamper not detected")
	}
	path := filepath.Join(dir, "node-provision.key")
	requireNodeTestSuccess(t, os.Remove(path))
	change.Name = "second"
	if _, err = SavePersonalWG(db, change); !errors.Is(err, errWGStorage) {
		t.Fatal("lost key allowed import")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing state key was regenerated")
	}
}

func TestPersonalWGFinalOwnerCheck(t *testing.T) {
	t.Setenv("SUI_DB_FOLDER", t.TempDir())
	db := clientTestDB(t)
	c := createClient(t, db, &model.Client{Name: "check", Enable: true})
	change := PersonalWGChange{ID: c.Id, Owner: wgOwner(c), Name: "alice-WG", Action: "save", Config: wgDemoConfig(3)}
	_, err := SavePersonalWG(db, change)
	requireNodeTestSuccess(t, err)
	list, err := PersonalWGForClient(db, c)
	requireNodeTestSuccess(t, err)
	if !PersonalWGCurrent(db, c, list) {
		t.Fatal("valid owner refused")
	}
	for field, value := range map[string]any{
		"enable": false, "created_at": c.CreatedAt + 1, "name": "different", "group": "updated",
		"expiry": 1, "node_generation": 1, "node_assignment_revision": 1,
	} {
		tx := db.Begin()
		requireNodeTestSuccess(t, tx.Model(&model.Client{}).Where("id = ?", c.Id).Update(field, value).Error)
		current := PersonalWGCurrent(tx, c, list)
		requireNodeTestSuccess(t, tx.Rollback().Error)
		if current {
			t.Fatalf("owner change to %s was overlooked", field)
		}
	}
	requireNodeTestSuccess(t, db.Model(c).Updates(map[string]any{"up": 1, "volume": 1}).Error)
	if PersonalWGCurrent(db, c, list) {
		t.Fatal("quota depletion was overlooked")
	}
}
