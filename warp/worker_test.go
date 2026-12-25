package warp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	requireOK(t, db.AutoMigrate(&model.Setting{}, &model.NodeInbound{}, &model.WarpProfile{}, &model.WarpProviderState{}, &model.WarpAssignment{}, &model.WarpRegistration{}, &model.WarpPendingRevocation{}, &model.WarpChain{}, &model.WarpInboundChain{}, &model.Inbound{}, &model.Client{}, &model.Endpoint{}, &model.Node{}, &ipmodel.Settings{}, &ipmodel.GroupRule{}, &ipmodel.ClientRule{}))
	requireOK(t, SetIPLimitMode(db, true))
	requireOK(t, db.Create(&ipmodel.Settings{ID: 1, DefaultLimit: 2}).Error)
	requireOK(t, db.Create(&ipmodel.GroupRule{Group: "lab", Limit: 3}).Error)
	for _, tag := range []string{"primary", "alternate"} {
		requireOK(t, SaveProfile(db, Profile{Tag: tag, Options: Defaults()}))
	}
	return db
}

func step(ctx context.Context, db *gorm.DB, register Register) (bool, error) {
	return processQueue(ctx, db, register, func(context.Context, string, string) error {
		return errors.New("unexpected revocation")
	})
}

func drain(t *testing.T, db *gorm.DB, fail int) int {
	t.Helper()
	calls := 0
	reg := func(_ context.Context, c Credentials, _ func(Credentials) error) (Credentials, error) {
		calls++
		if calls == fail {
			return c, errors.New("sensitive provider message")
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

func TestInboundChainSettings(t *testing.T) {
	db := testStore(t)
	requireOK(t, db.Create(&model.Inbound{Id: 7, Tag: "local", Type: "vless"}).Error)
	const local = `[{"profile_id":1,"inbound_id":7}]`
	requireOK(t, SaveChains(db, local))
	for _, invalid := range []string{
		`[{"profile_id":1,"inbound_id":7,"node_id":7}]`,
		`[{"profile_id":1,"inbound_id":8}]`,
		`[{"profile_id":1,"inbound_id":7},{"profile_id":1,"inbound_id":7}]`,
	} {
		if SaveChains(db, invalid) == nil {
			t.Fatal("accepted invalid target")
		}
	}
	got, err := ChainSettings(db)
	requireOK(t, err)
	if got != local {
		t.Fatal("changed saved chains", got)
	}
	requireOK(t, DeleteProfile(db, 1))
	got, err = ChainSettings(db)
	requireOK(t, err)
	if got != "[]" {
		t.Fatal("orphaned inbound chain")
	}
}

func TestSubscriptionPreservesSavedWireGuardIntervals(t *testing.T) {
	db := testStore(t)
	requireOK(t, SetIPLimitMode(db, false))
	c := assigned(t, db, 1)
	drain(t, db, 0)

	// Profiles saved before server IP refresh had no interval field.
	raw, err := json.Marshal(Defaults())
	requireOK(t, err)
	var saved map[string]json.RawMessage
	requireOK(t, json.Unmarshal(raw, &saved))
	delete(saved, "refresh_server_ip_interval")
	saved["persistent"] = json.RawMessage("false")
	raw, err = json.Marshal(saved)
	requireOK(t, err)
	requireOK(t, db.Model(&model.WarpProfile{}).Where("id = ?", 1).Update("options", raw).Error)
	tunnels, err := Subscription(db, c)
	requireOK(t, err)
	if len(tunnels) != 1 {
		t.Fatal("expected the existing tunnel")
	}
	p := tunnels[0].Proxy
	if p["persistent-keepalive"] != nil || p["refresh-server-ip-interval"] != nil {
		t.Fatal("new profile defaults changed the saved subscription")
	}
}

func TestSingleRegistrationPolicy(t *testing.T) {
	db := testStore(t)
	requireOK(t, db.Delete(&model.WarpProviderState{}, 1).Error)
	c := assigned(t, db, 1, 2)
	if drain(t, db, 0) != 2 {
		t.Fatal("expected one registration per profile")
	}
	for _, byIP := range []bool{true, false, true} {
		requireOK(t, SetIPLimitMode(db, byIP))
		drain(t, db, 0)
		tunnels, err := Subscription(db, c)
		requireOK(t, err)
		want := 2
		if byIP {
			want = 6
		}
		if len(tunnels) != want {
			t.Fatal("wrong publication count", len(tunnels))
		}
		status, err := ReadStatus(db, c.Id)
		requireOK(t, err)
		if len(status.Entries) != 6 {
			t.Fatal("registrations were lost or duplicated")
		}
	}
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
	other := assigned(t, db, 2)
	calls := 0
	until := time.Now().Add(2 * time.Minute)
	reg := func(_ context.Context, c Credentials, _ func(Credentials) error) (Credentials, error) {
		calls++
		return c, &RateLimitError{Until: until}
	}
	for range 2 {
		_, err := step(t.Context(), db, reg)
		if !errors.Is(err, ErrRateLimited) {
			t.Fatal("missing provider backoff", err)
		}
	}
	if calls != 1 {
		t.Fatal("continued with another client after rate limiting")
	}
	var saved model.WarpProviderState
	requireOK(t, db.First(&saved, 1).Error)
	if saved.RetryAfter != until.UnixMilli() {
		t.Fatal("provider deadline not persisted")
	}
	for _, owner := range []uint{c.Id, other.Id} {
		requirePause(t, db, owner, saved.RetryAfter)
	}
	requireOK(t, db.Model(&saved).Update("retry_after", time.Now().Add(-time.Second).UnixMilli()).Error)
	requirePause(t, db, c.Id, 0)
	if drain(t, db, 0) != 6 {
		t.Fatal("missing keys not filled")
	}
	list, err := Subscription(db, other)
	requireOK(t, err)
	if len(list) != 3 {
		t.Fatal("second client not resumed")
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

func requirePause(t *testing.T, db *gorm.DB, id uint, expected int64) {
	t.Helper()
	s, err := ReadStatus(db, id)
	requireOK(t, err)
	raw, err := json.Marshal(s)
	requireOK(t, err)
	var wire struct {
		After *int64 `json:"retry_after"`
	}
	requireOK(t, json.Unmarshal(raw, &wire))
	if expected == 0 {
		if wire.After != nil {
			t.Fatal("expired deadline left on the status response")
		}
		return
	}
	if wire.After == nil || *wire.After != expected {
		t.Fatal("active provider deadline missing or changed")
	}
}

func TestInterruptedManualRegistrationResumesCheckpoint(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			checkInterruptedManualRegistration(t, complete)
		})
	}
}

func checkInterruptedManualRegistration(t *testing.T, complete bool) {
	t.Helper()
	db := testStore(t)
	c := assigned(t, db, 1)
	drain(t, db, 0)
	requireOK(t, Request(db, c.Id, 1, true))
	ctx, cancel := context.WithCancel(t.Context())
	key, err := wgtypes.GeneratePrivateKey()
	requireOK(t, err)
	checkpoint := Credentials{DeviceID: "device-checkpoint", Token: "test-token", License: "test-license", PrivateKey: key.String()}
	if complete {
		checkpoint.IPv4, checkpoint.IPv6 = "192.0.2.3", "2001:db8::3"
		checkpoint.PeerKey, checkpoint.Reserved, checkpoint.Host, checkpoint.Port = key.PublicKey().String(), []int{1, 2, 3}, "example.test", 2408
	}
	_, err = step(ctx, db, func(_ context.Context, _ Credentials, save func(Credentials) error) (Credentials, error) {
		requireOK(t, save(checkpoint))
		cancel()
		return checkpoint, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var slot model.WarpAssignment
	requireOK(t, db.Where(byPair, c.Id, 1).First(&slot).Error)
	if slot.Slot != 4 || !slot.Manual {
		t.Fatal("manual slot was lost")
	}
	calls := 0
	_, err = step(t.Context(), db, func(_ context.Context, previous Credentials, save func(Credentials) error) (Credentials, error) {
		calls++
		if previous.DeviceID != checkpoint.DeviceID || previous.PrivateKey != checkpoint.PrivateKey {
			t.Fatal("registration identity replaced")
		}
		previous.IPv4, previous.IPv6 = "192.0.2.3", "2001:db8::3"
		previous.PeerKey, previous.Reserved, previous.Host, previous.Port = key.PublicKey().String(), []int{1, 2, 3}, "example.test", 2408
		return previous, save(previous)
	})
	requireOK(t, err)
	if (calls == 0) != complete {
		t.Fatal("completed checkpoint repeated provider work")
	}
	status, err := ReadStatus(db, c.Id)
	requireOK(t, err)
	if len(status.Entries) != 4 || len(status.Busy) != 0 || status.Entries[3].Error != "" {
		t.Fatal("checkpoint did not finish in its original slot")
	}
}

func TestUnconfirmedRegistrationRequiresExplicitRetry(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	requireOK(t, db.Create(&ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 1}).Error)
	key, err := wgtypes.GeneratePrivateKey()
	requireOK(t, err)
	pending := Credentials{PrivateKey: key.String()}
	_, err = step(t.Context(), db, func(_ context.Context, _ Credentials, save func(Credentials) error) (Credentials, error) {
		requireOK(t, save(pending))
		return pending, errors.New("response lost")
	})
	requireOK(t, err)
	requireNoRegistration(t, db, client)
	client.WarpProfiles = &[]uint{}
	requireOK(t, SaveAssignments(db, &client))
	client.WarpProfiles = &[]uint{1}
	requireOK(t, SaveAssignments(db, &client))
	requireNoRegistration(t, db, client)

	before, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	old := browserPlan(t, before)
	requireOK(t, RetryIfCurrent(db, client.Id, 1, old))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = step(ctx, db, func(_ context.Context, c Credentials, save func(Credentials) error) (Credentials, error) {
		if c.PrivateKey != pending.PrivateKey {
			t.Fatal("retry replaced the pending key")
		}
		requireOK(t, save(c))
		cancel()
		return c, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("expected interrupted retry")
	}
	interrupted, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	if interrupted.Entries[0].Revision == "" || interrupted.Entries[0].Revision == old[0].Revision {
		t.Fatal("interruption left a reusable confirmation on disk")
	}
	requireNoRegistration(t, db, client)
	if err := RetryIfCurrent(db, client.Id, 1, old); !errors.Is(err, ErrRetryChanged) {
		t.Fatal("old confirmation survived queue recovery")
	}
	current, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	requireOK(t, RetryIfCurrent(db, client.Id, 1, browserPlan(t, current)))
	if drain(t, db, 0) != 1 {
		t.Fatal("explicit retry did not register exactly once")
	}
}

func requireNoRegistration(t *testing.T, db *gorm.DB, client model.Client) {
	t.Helper()
	if drain(t, db, 0) != 0 {
		t.Fatal("unconfirmed POST repeated")
	}
	s, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	if len(s.Busy) != 0 || len(s.Entries) != 1 || s.Entries[0].Published || s.Entries[0].Error != "registration" {
		t.Fatal("unconfirmed identity left busy, exposed or lost")
	}
	checkUncertainStatus(t, s, true)
}

func checkUncertainStatus(t *testing.T, s Status, expected bool) {
	t.Helper()
	raw, err := json.Marshal(s.Entries[0])
	requireOK(t, err)
	var entry map[string]any
	requireOK(t, json.Unmarshal(raw, &entry))
	if _, ok := entry["uncertain"]; ok != expected || (ok && entry["uncertain"] != true) {
		t.Fatal("a provider rejection must be distinct from an unknown outcome")
	}
	delete(entry, "uncertain")
	for key := range entry {
		switch key {
		case "profile_id", "number", "published", "error", "revision":
		default:
			t.Fatal("unexpected data in a registration summary")
		}
	}
}

func TestRejectedRegistrationCanResume(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	key, err := wgtypes.GeneratePrivateKey()
	requireOK(t, err)
	_, err = step(t.Context(), db, func(_ context.Context, _ Credentials, _ func(Credentials) error) (Credentials, error) {
		return Credentials{PrivateKey: key.String()}, ErrRegistrationRejected
	})
	requireOK(t, err)
	s, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	if len(s.Entries) != 1 || s.Entries[0].Error != "registration" {
		t.Fatal("rejection changed the status contract")
	}
	checkUncertainStatus(t, s, false)
	if drain(t, db, 0) != 2 {
		t.Fatal("missing other slots")
	}
	requireOK(t, SaveAssignments(db, &client))
	if drain(t, db, 0) != 1 {
		t.Fatal("rejected slot did not resume")
	}
}

func TestLimitRaisedDuringManualRegistration(t *testing.T) {
	db := testStore(t)
	client := assigned(t, db, 1)
	if drain(t, db, 0) != 3 {
		t.Fatal("group limit not applied")
	}
	requireOK(t, Request(db, client.Id, 1, true))
	requireOK(t, db.Create(&ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 6}).Error)
	requireOK(t, SaveAssignments(db, &client))
	if drain(t, db, 0) != 3 {
		t.Fatal("manual add missed increased limit")
	}
	tunnels, err := Subscription(db, client)
	requireOK(t, err)
	if len(tunnels) != 6 {
		t.Fatal("wrong number of published tunnels")
	}
}

func TestReducedLimitDuringProviderPause(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			checkPausedLimit(t, accepted)
		})
	}
}

func checkPausedLimit(t *testing.T, accepted bool) {
	t.Helper()
	db := testStore(t)
	client := assigned(t, db, 1)
	rule := ipmodel.ClientRule{ClientID: client.Id, CreatedAt: client.CreatedAt, Limit: 1}
	requireOK(t, db.Create(&rule).Error)
	if drain(t, db, 0) != 1 {
		t.Fatal("missing initial registration")
	}
	requireOK(t, db.Model(&rule).Update("limit", 3).Error)
	requireOK(t, SaveAssignments(db, &client))
	_, err := step(t.Context(), db, func(_ context.Context, c Credentials, _ func(Credentials) error) (Credentials, error) {
		if accepted {
			c.DeviceID = "known"
		}
		return c, ErrRateLimited
	})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatal("expected provider pause")
	}
	requireOK(t, db.Model(&rule).Update("limit", 1).Error)
	requireOK(t, SaveAssignments(db, &client))
	requireOK(t, db.Model(&model.WarpProviderState{}).Where("id = 1").Update("retry_after", 0).Error)
	if calls := drain(t, db, 0); (accepted && calls != 1) || (!accepted && calls != 0) {
		t.Fatal("unexpected work after reducing limit", calls)
	}
	s, err := ReadStatus(db, client.Id)
	requireOK(t, err)
	if len(s.Busy) != 0 || len(s.Entries) != 2 || s.Entries[1].Published {
		t.Fatal("surplus slot published or queue still busy")
	}
	requireOK(t, db.Model(&rule).Update("limit", 2).Error)
	requireOK(t, SaveAssignments(db, &client))
	if calls := drain(t, db, 0); (accepted && calls != 0) || (!accepted && calls != 1) {
		t.Fatal("did not resume after raising limit", calls)
	}
}
