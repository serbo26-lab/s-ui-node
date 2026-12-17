package warp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testStore(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")))
	requireOK(t, err)
	pool, err := db.DB()
	requireOK(t, err)
	t.Cleanup(func() { pool.Close() })
	requireOK(t, db.AutoMigrate(&model.WarpProfile{}, &model.WarpAssignment{}, &model.WarpRegistration{}, &model.WarpChain{}, &model.Client{}, &model.Endpoint{}, &model.Node{}, &ipmodel.Settings{}, &ipmodel.GroupRule{}, &ipmodel.ClientRule{}))
	requireOK(t, db.Create(&ipmodel.Settings{ID: 1, DefaultLimit: 2}).Error)
	requireOK(t, db.Create(&ipmodel.GroupRule{Group: "lab", Limit: 3}).Error)
	for _, tag := range []string{"primary", "alternate"} {
		requireOK(t, SaveProfile(db, Profile{Tag: tag, Options: Defaults()}))
	}
	return db
}

func drain(t *testing.T, db *gorm.DB, fail int) int {
	t.Helper()
	calls := 0
	reg := func(context.Context) (Credentials, error) {
		calls++
		if calls == fail {
			return Credentials{}, errors.New("sensitive provider message")
		}
		key, err := wgtypes.GeneratePrivateKey()
		requireOK(t, err)
		return Credentials{"device", "token-private", "license", key.String(), "192.0.2.2", "2001:db8::2", key.PublicKey().String(), []int{1, 2, calls}, "example.test", 2408}, nil
	}
	for range 64 {
		ok, err := step(t.Context(), db, reg)
		requireOK(t, err)
		if !ok {
			return calls
		}
	}
	t.Fatal("registration queue did not drain")
	return 0
}

func assigned(t *testing.T, db *gorm.DB, ids ...uint) model.Client {
	c := model.Client{Name: fmt.Sprintf("client-%d", len(ids)), Group: "lab", CreatedAt: 123, Enable: true, WarpProfiles: &ids}
	requireOK(t, db.Create(&c).Error)
	requireOK(t, SaveAssignments(db, &c))
	return c
}

func TestPartialRegistrationRetryAndOwnership(t *testing.T) {
	db := testStore(t)
	c := assigned(t, db, 1, 2)
	if got := drain(t, db, 2); got != 6 {
		t.Fatalf("got %d registrations", got)
	}
	first, err := Subscription(db, c)
	requireOK(t, err)
	if len(first) != 5 {
		t.Fatalf("got %d after partial failure", len(first))
	}
	status, err := ReadStatus(db, c.Id)
	requireOK(t, err)
	view, _ := json.Marshal(status)
	if status.Source != "group" || strings.Contains(string(view), "token-private") || strings.Contains(string(view), "sensitive") {
		t.Fatal("status disclosed details or lost group")
	}
	requireOK(t, SaveAssignments(db, &c))
	if drain(t, db, 0) != 1 {
		t.Fatal("retry must fill only failed slot")
	}
	requireOK(t, SaveAssignments(db, &c))
	if drain(t, db, 0) != 0 {
		t.Fatal("duplicate registrations")
	}
	second, err := Subscription(db, c)
	requireOK(t, err)
	keys := map[any]bool{}
	for _, p := range second {
		keys[p.Proxy["private-key"]] = true
	}
	if len(keys) != 6 {
		t.Fatal("profiles share a key")
	}
	for _, p := range first {
		if !keys[p.Proxy["private-key"]] {
			t.Fatal("successful key replaced")
		}
	}
	checkClientCopy(t, db, keys)
	checkDeletion(t, db, c)
}

func checkClientCopy(t *testing.T, db *gorm.DB, keys map[any]bool) {
	t.Helper()
	duplicate := assigned(t, db, 1)
	if drain(t, db, 0) != 3 {
		t.Fatal("copy inherited keys")
	}
	list, err := Subscription(db, duplicate)
	requireOK(t, err)
	for _, p := range list {
		if keys[p.Proxy["private-key"]] {
			t.Fatal("key shared by clients")
		}
	}
}

func checkDeletion(t *testing.T, db *gorm.DB, c model.Client) {
	t.Helper()
	requireOK(t, DeleteProfile(db, 1))
	remaining, err := Subscription(db, c)
	requireOK(t, err)
	if len(remaining) != 3 {
		t.Fatal("deleted profile published")
	}
	_, err = Detail(db, c.Id, 1, 1)
	requireOK(t, err)
	requireOK(t, DeleteClients(db, []uint{c.Id}))
	if _, err = Detail(db, c.Id, 1, 1); err == nil {
		t.Fatal("credentials retained after client deletion")
	}
}
func TestLimitChangesAndManualRegistration(t *testing.T) {
	db := testStore(t)
	c := assigned(t, db, 1)
	requireOK(t, db.Create(&ipmodel.ClientRule{ClientID: c.Id, CreatedAt: c.CreatedAt, Limit: 0}).Error)
	if drain(t, db, 0) != 1 {
		t.Fatal("explicit zero should create one")
	}
	for range 2 {
		requireOK(t, Request(db, c.Id, 1, true))
		if drain(t, db, 0) != 1 {
			t.Fatal("manual add")
		}
	}
	all, err := Subscription(db, c)
	requireOK(t, err)
	if len(all) != 3 {
		t.Fatal("explicit zero should publish all")
	}
	for _, n := range []uint32{1, 5, 2} {
		requireOK(t, db.Model(&ipmodel.ClientRule{}).Where("client_id = ?", c.Id).Update("limit", n).Error)
		requireOK(t, SaveAssignments(db, &c))
		calls := drain(t, db, 0)
		list, err := Subscription(db, c)
		requireOK(t, err)
		if len(list) != int(n) || list[0].Proxy["private-key"] != all[0].Proxy["private-key"] || (n == 5 && calls != 2) {
			t.Fatal("unstable limit change", n)
		}
	}
	requireOK(t, Request(db, c.Id, 1, true))
	if drain(t, db, 0) != 1 {
		t.Fatal("manual surplus")
	}
	c.WarpProfiles = &[]uint{}
	requireOK(t, SaveAssignments(db, &c))
	list, err := Subscription(db, c)
	requireOK(t, err)
	if len(list) != 0 {
		t.Fatal("detached profile")
	}
	c.WarpProfiles = &[]uint{1}
	requireOK(t, SaveAssignments(db, &c))
	if drain(t, db, 0) != 0 {
		t.Fatal("reattach lost existing keys")
	}
	s, err := ReadStatus(db, c.Id)
	requireOK(t, err)
	if len(s.Entries) != 6 || !s.Entries[1].Published || s.Entries[2].Published {
		t.Fatal("wrong publication order")
	}
}

func TestAssignmentAndChainContract(t *testing.T) {
	db := testStore(t)
	c := assigned(t, db, 1)
	c.WarpProfiles = nil
	requireOK(t, SaveAssignments(db, &c))
	result := []model.Client{c}
	requireOK(t, Hydrate(db, result))
	if len(*result[0].WarpProfiles) != 1 {
		t.Fatal("omission detached profile")
	}
	for _, ids := range [][]uint{{0}, {3}, {1, 1}} {
		c.WarpProfiles = &ids
		if SaveAssignments(db, &c) == nil {
			t.Fatal("accepted invalid assignment")
		}
	}
	requireOK(t, db.Create(&model.Node{Id: 7, Name: "test"}).Error)
	const valid = `[{"profile_id":1,"node_id":7}]`
	requireOK(t, SaveChains(db, valid))
	for _, bad := range []string{"null", `[{"profile_id":2,"node_id":1}]`, `[{"profile_id":3,"node_id":7}]`, `[{"profile_id":1,"node_id":7},{"profile_id":1,"node_id":7}]`} {
		if SaveChains(db, bad) == nil {
			t.Fatal("accepted", bad)
		}
	}
	value, err := ChainSettings(db)
	requireOK(t, err)
	if value != valid {
		t.Fatal(value)
	}
	requireOK(t, DeleteProfile(db, 1))
	value, err = ChainSettings(db)
	requireOK(t, err)
	if value != "[]" {
		t.Fatal("dangling chain")
	}
}

func TestManualFailureAndRateLimit(t *testing.T) {
	db := testStore(t)
	c := assigned(t, db, 1)
	calls := 0
	reg := func(context.Context) (Credentials, error) { calls++; return Credentials{}, ErrRateLimited }
	for range 2 {
		_, err := step(t.Context(), db, reg)
		requireOK(t, err)
	}
	if calls != 1 {
		t.Fatal("continued after rate limiting")
	}
	requireOK(t, Request(db, c.Id, 1, false))
	if drain(t, db, 0) != 3 {
		t.Fatal("missing keys not filled")
	}
	requireOK(t, Request(db, c.Id, 1, true))
	if drain(t, db, 1) != 1 {
		t.Fatal("manual add")
	}
	requireOK(t, Request(db, c.Id, 1, false))
	if drain(t, db, 0) != 1 {
		t.Fatal("manual surplus not retried")
	}
	s, err := ReadStatus(db, c.Id)
	requireOK(t, err)
	if len(s.Assigned) != 1 || len(s.Entries) != 4 || s.Entries[3].Error != "" || s.Entries[3].Published {
		t.Fatal("manual status")
	}
}
