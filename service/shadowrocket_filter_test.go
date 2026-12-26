package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

const srFilterOn = `{"version":1,"enabled":true,"allow":[]}`

func srPermit(t *testing.T, source, role string) ShadowrocketPermit {
	t.Helper()
	entry := ShadowrocketPermit{
		Source: source, Protocol: "vless", Transport: "ws", TLS: "none", Role: role,
		Endpoint: "panel.example:443", Signature: strings.Repeat("a", 64),
	}
	switch role {
	case "standalone", "hop":
		entry.Protocol = "wireguard"
		entry.Transport = "udp"
	case "exit":
		entry.Profile = 3
	}
	return entry
}

func filterJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestShadowrocketFilterExactShape(t *testing.T) {
	hex := strings.Repeat("1", 64)
	list := []ShadowrocketPermit{
		srPermit(t, "node.7.5", "exit"), srPermit(t, "local.7", "direct"),
		srPermit(t, "sub."+hex, "direct"), srPermit(t, "external."+hex, "direct"),
		srPermit(t, "warp.3", "hop"), srPermit(t, "warp.3", "standalone"),
	}
	list[1].Endpoint = "[2001:db8::1]:65535"
	list[2].Endpoint = "127.0.0.1:1"
	policy := ShadowrocketFilter{Version: 1, Enabled: true, Allow: list}
	got, err := ParseShadowrocketFilter(filterJSON(t, policy))
	if err != nil || !reflect.DeepEqual(got, policy) {
		t.Fatal("valid filter did not round-trip", err)
	}
	bad := func(raw string) {
		t.Helper()
		if _, err := ParseShadowrocketFilter(raw); !errors.Is(err, ErrShadowrocketFilter) {
			t.Errorf("accepted malformed policy (size %d)", len(raw))
		}
	}
	for _, raw := range []string{
		"", "null", "[]", "{}", srFilterOn + "{}", strings.Repeat(" ", 512<<10) + srFilterOn,
		`{"version":1,"enabled":null,"allow":[]}`,
		`{"version":1,"enabled":true,"allow":null}`,
		`{"allow":[],"enabled":false}`,
		`{"version":1,"allow":[]}`,
		`{"version":1,"enabled":true,"allow":[null]}`,
		`{"version":2,"enabled":false,"allow":[]}`,
		`{"version":1,"enabled":true,"enabled":false,"allow":[]}`,
		`{"Version":1,"enabled":true,"allow":[]}`,
		`{"version":1,"enabled":true,"allow":[],"extra":false}`,
	} {
		bad(raw)
	}
	entry := filterJSON(t, list[0])
	wrap := func(s string) string { return strings.Replace(srFilterOn, "[]", "["+s+"]", 1) }
	bad(wrap(entry + "," + entry))
	bad(wrap(strings.Replace(entry, `"profile":3`, `"profile":3,"\u0070rofile":3`, 1)))
	bad(wrap(strings.Replace(entry, `"source"`, `"Source"`, 1)))
	bad(wrap(strings.Replace(entry, `"source"`, `"other":"value","source"`, 1)))
	for _, pair := range [][2]string{
		{"node.7.5", "node.7.0"}, {"node.7.5", "node.7"}, {"node.7.5", "node.7.05"}, {"node.7.5", "node.9007199254740992.1"},
		{"node.7.5", "warp.2"}, {"node.7.5", "external." + hex}, {"node.7.5", "sub.1"},
		{"vless", "hysteria2"}, {"ws", "tcp"}, {"none", "tls"}, {"none", "insecure"}, {"exit", "direct"}, {"exit", "hop"},
		{`"profile":3`, `"profile":null`}, {`"profile":3`, `"profile":0`}, {`,"profile":3`, ""}, {strings.Repeat("a", 64), strings.Repeat("B", 64)},
		{"panel.example:443", "https://secret.example/provider"}, {"panel.example:443", "u@example:443"}, {"panel.example:443", "[::1]:0"},
		{"panel.example:443", "[::1]:65536"}, {"panel.example:443", "[::]:443"}, {"panel.example:443", "2001:db8::1:443"},
		{"panel.example:443", "[fd12::1%net]:443"},
	} {
		bad(wrap(strings.Replace(entry, pair[0], pair[1], 1)))
	}
	ordinary := filterJSON(t, list[1])
	bad(wrap(strings.Replace(ordinary, `"role"`, `"profile":0,"role"`, 1)))
	bad(wrap(strings.Replace(ordinary, "direct", "standalone", 1)))
	bad(wrap(strings.Replace(ordinary, "local.7", "external.1", 1)))
	bad(wrap(strings.Replace(ordinary, "local.7", "warp.3", 1)))
	bad(wrap(strings.Replace(ordinary, "ws", "unknown", 1)))
	bad(wrap(strings.Replace(ordinary, "none", "unknown", 1)))
	bad(wrap(strings.Replace(ordinary, "vless", "unknown", 1)))
}

func TestShadowrocketFilterSettingsLifecycle(t *testing.T) {
	svc := lifecycleService(t)
	s := &svc.SettingService
	requireNodeTestSuccess(t, s.SetMaintenance(true))
	derived := srCheckFilterDefaults(t, s)
	db := database.GetDB()
	key := ShadowrocketFilterSetting
	guard := func(old string) string { return filterJSON(t, SettingsBase(map[string]string{key: old})) }
	patch := func(v string) string { return filterJSON(t, map[string]string{key: v}) }
	initial := guard(srEditorFilter(t, s))
	update := func(v, base string) error {
		_, err := svc.SaveEditorSettings(json.RawMessage(patch(v)), base, "test", "localhost")
		return err
	}
	unguarded := func(v string) error {
		_, err := svc.Save("settings", "set", json.RawMessage(patch(v)), "", "test", "localhost", "")
		return err
	}
	enabled := filterJSON(t, ShadowrocketFilter{Version: 1, Enabled: true, Allow: []ShadowrocketPermit{srPermit(t, "node.7.5", "exit")}})
	if err := unguarded(enabled); !errors.Is(err, ErrSettingsChanged) {
		t.Fatal("missing guard", err)
	}
	requireNodeTestSuccess(t, update(enabled, initial))
	if srEditorFilter(t, s) != enabled || !srFilterSettingStored(t, activeShadowrocketFilter) {
		t.Fatal("active policy not persisted")
	}
	second := guard(enabled)
	for _, err := range []error{
		update(defaultShadowrocketFilter, initial),
		unguarded(defaultShadowrocketFilter),
		update(defaultShadowrocketFilter, strings.Replace(second, "{", `{"subShadowrocketFilter":"",`, 1)),
	} {
		if !errors.Is(err, ErrSettingsChanged) {
			t.Error("allowed stale edit", err)
		}
	}
	requireNodeTestSuccess(t, unguarded(enabled))
	if err := s.Save(db, json.RawMessage(`{"subShadowrocketFilter":"null","subShadowrocket\u0046ilter":"{}"}`)); !errors.Is(err, ErrShadowrocketFilter) {
		t.Fatal("accepted duplicate envelope", err)
	}
	_, err := svc.Save("settings", "set", json.RawMessage(`{"subUpdates":"20"}`), "", "test", "localhost", "")
	requireNodeTestSuccess(t, err)
	if srEditorFilter(t, s) != enabled {
		t.Fatal("legacy update changed policy")
	}
	srCheckFilterHistory(t, s, derived)
	requireNodeTestSuccess(t, update(defaultShadowrocketFilter, second))
	if srFilterSettingStored(t, activeShadowrocketFilter) || srEditorFilter(t, s) != defaultShadowrocketFilter {
		t.Fatal("explicit release failed")
	}
	requireNodeTestSuccess(t, update(srFilterOn, guard(srEditorFilter(t, s))))
	requireNodeTestSuccess(t, s.ResetSettings())
	if srEditorFilter(t, s) != srFilterOn || !srFilterSettingStored(t, activeShadowrocketFilter) {
		t.Fatal("reset released filter")
	}
	srCheckLostFilter(t, s, patch(defaultShadowrocketFilter))
}

func srCheckLostFilter(t *testing.T, s *SettingService, reset string) {
	t.Helper()
	db := database.GetDB()
	key := ShadowrocketFilterSetting
	// A deleted active row cannot masquerade as an upgrade. Disabling
	// publication independently must remain possible.
	requireNodeTestSuccess(t, db.Where("key = ?", key).Delete(&model.Setting{}).Error)
	if _, err := ReadShadowrocketFilter(db); !errors.Is(err, ErrShadowrocketFilter) || srEditorFilter(t, s) != "" || srFilterSettingStored(t, key) {
		t.Fatal("lost policy failed open", err)
	}
	requireNodeTestSuccess(t, s.Save(db, json.RawMessage(`{"subShadowrocket":"false"}`)))
	if err := s.Save(db, json.RawMessage(reset)); !errors.Is(err, ErrShadowrocketFilter) {
		t.Fatal("overwrote missing policy", err)
	}
}

func srFilterSettingStored(t *testing.T, name string) bool {
	t.Helper()
	db := database.GetDB()
	var count int64
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key = ?", name).Count(&count).Error)
	return count != 0
}

func srEditorFilter(t *testing.T, s *SettingService) string {
	t.Helper()
	settings, err := s.GetAllSetting()
	requireNodeTestSuccess(t, err)
	if _, ok := (*settings)[activeShadowrocketFilter]; ok {
		t.Fatal("exposed marker")
	}
	return (*settings)[ShadowrocketFilterSetting]
}

func srCheckFilterDefaults(t *testing.T, s *SettingService) []byte {
	t.Helper()
	db := database.GetDB()
	key := ShadowrocketFilterSetting
	secretWasStored := srFilterSettingStored(t, "secret")
	derived, err := s.ShadowrocketFilterKey()
	requireNodeTestSuccess(t, err)
	if len(derived) != 32 || secretWasStored != srFilterSettingStored(t, "secret") {
		t.Fatal("reading key mutated database")
	}
	policy, err := ReadShadowrocketFilter(db)
	if err != nil || policy.Enabled || policy.Version != 1 || policy.Allow == nil || srEditorFilter(t, s) != defaultShadowrocketFilter || srFilterSettingStored(t, key) || srFilterSettingStored(t, activeShadowrocketFilter) {
		t.Fatal("incorrect upgrade default", err)
	}
	return derived
}

func srCheckFilterHistory(t *testing.T, s *SettingService, derived []byte) {
	t.Helper()
	db := database.GetDB()
	var changes []model.Changes
	requireNodeTestSuccess(t, db.Where("key = ?", "settings").Find(&changes).Error)
	if len(changes) == 0 {
		t.Fatal("no change records")
	}
	for _, row := range changes {
		if bytes.Contains(row.Obj, []byte("panel.example")) || bytes.Contains(row.Obj, []byte(ShadowrocketFilterSetting)) {
			t.Fatal("filter data in change log")
		}
	}
	keyAfter, err := s.ShadowrocketFilterKey()
	requireNodeTestSuccess(t, err)
	if !bytes.Equal(derived, keyAfter) {
		t.Fatal("saving rotated key")
	}
}

func TestShadowrocketFilterValidatesEffectiveTemplate(t *testing.T) {
	db := settingTestDB(t)
	s := &SettingService{}
	save := func(patch map[string]string) error {
		return s.Save(db, json.RawMessage(filterJSON(t, patch)))
	}
	const key = "subShadowrocketConf"
	const unsupported = "[Proxy Group]\r\n\r\nDemo = fallback,DIRECT,PROXY\r\n[Rule]\r\nFINAL,Demo"
	valid := strings.Replace(unsupported, "fallback", "select", 1)
	requireNodeTestSuccess(t, save(map[string]string{key: unsupported}))
	if err := save(map[string]string{ShadowrocketFilterSetting: srFilterOn}); !errors.Is(err, ErrShadowrocketFilter) || !strings.HasSuffix(err.Error(), "line 3") {
		t.Fatalf("incompatible saved template: %v", err)
	}
	requireNodeTestSuccess(t, save(map[string]string{key: valid, ShadowrocketFilterSetting: srFilterOn}))
	for _, kind := range []string{"fallback", "url-test", "random", "load-balance"} {
		if err := save(map[string]string{key: strings.Replace(unsupported, "fallback", kind, 1)}); !errors.Is(err, ErrShadowrocketFilter) {
			t.Fatalf("active policy accepted %s: %v", kind, err)
		}
	}
	got, err := s.getString(key)
	if err != nil || got != valid {
		t.Fatal("rejected patch changed the template")
	}
	requireNodeTestSuccess(t, save(map[string]string{key: unsupported, ShadowrocketFilterSetting: defaultShadowrocketFilter}))
}

func TestShadowrocketFilterAmbiguousStorage(t *testing.T) {
	db := settingTestDB(t)
	s := &SettingService{}
	add := func(key, raw string) {
		t.Helper()
		requireNodeTestSuccess(t, db.Create(&model.Setting{Key: key, Value: raw}).Error)
	}
	valid := func() {
		t.Helper()
		if _, err := ReadShadowrocketFilter(db); err != nil {
			t.Fatal(err)
		}
	}
	rejected := func() {
		t.Helper()
		if _, err := ReadShadowrocketFilter(db); !errors.Is(err, ErrShadowrocketFilter) {
			t.Fatal("invalid read", err)
		}
		data := filterJSON(t, map[string]string{ShadowrocketFilterSetting: defaultShadowrocketFilter})
		if err := s.Save(db, json.RawMessage(data)); !errors.Is(err, ErrShadowrocketFilter) {
			t.Fatal("overwrote invalid policy", err)
		}
	}
	add(ShadowrocketFilterSetting, srFilterOn)
	valid()
	add(activeShadowrocketFilter, "1")
	valid()
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key = ?", ShadowrocketFilterSetting).Update("value", defaultShadowrocketFilter).Error)
	rejected()
	requireNodeTestSuccess(t, db.Model(&model.Setting{}).Where("key = ?", ShadowrocketFilterSetting).Update("value", srFilterOn).Error)
	add(ShadowrocketFilterSetting, srFilterOn)
	rejected()
}

func TestShadowrocketFilterRouteVersions(t *testing.T) {
	svc := lifecycleService(t)
	s := &svc.SettingService
	requireNodeTestSuccess(t, s.SetMaintenance(true))
	const key = ShadowrocketFilterSetting
	versions := func(keys ...string) string {
		t.Helper()
		all, err := s.GetAllSetting()
		requireNodeTestSuccess(t, err)
		stamps := SettingsBase(*all)
		selected := map[string]string{}
		for _, k := range keys {
			selected[k] = stamps[k]
		}
		return filterJSON(t, selected)
	}
	save := func(changes map[string]string, base string) error {
		t.Helper()
		_, err := svc.SaveEditorSettings(json.RawMessage(filterJSON(t, changes)), base, "test", "localhost")
		return err
	}
	// Simulate existing required bindings for now unavailable targets. They
	// can be retained or released, but their changes invalidate the old draft.
	for _, dependency := range filterDependencies {
		guard := versions(key)
		value := `[{"profile_id":1,"node_id":7}]`
		if dependency == "subShadowrocketConf" {
			value = "[Rule]\nFINAL,PROXY\n"
		}
		requireNodeTestSuccess(t, s.setString(dependency, value))
		if err := save(map[string]string{key: srFilterOn}, guard); !errors.Is(err, ErrSettingsChanged) {
			t.Fatalf("missed change to %s", dependency)
		}
		requireNodeTestSuccess(t, save(map[string]string{key: srFilterOn, dependency: defaultValueMap[dependency]}, versions(key, dependency)))
		requireNodeTestSuccess(t, save(map[string]string{key: defaultShadowrocketFilter}, versions(key)))
	}
}

func TestShadowrocketFilterConcurrentFirstActivation(t *testing.T) {
	svc := lifecycleService(t)
	requireNodeTestSuccess(t, svc.SettingService.SetMaintenance(true))
	const key = ShadowrocketFilterSetting
	base := filterJSON(t, SettingsBase(map[string]string{key: defaultShadowrocketFilter}))
	start := make(chan struct{})
	done := make(chan error, 2)
	one := ShadowrocketFilter{Version: 1, Enabled: true, Allow: []ShadowrocketPermit{srPermit(t, "node.7.5", "direct")}}
	for _, value := range []string{srFilterOn, filterJSON(t, one)} {
		patch := json.RawMessage(filterJSON(t, map[string]string{key: value}))
		go func() {
			<-start
			_, err := svc.SaveEditorSettings(patch, base, "test", "localhost")
			done <- err
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrSettingsChanged) || b != nil {
		t.Fatalf("expected one winner and one conflict, got %v, %v", a, b)
	}
	got, err := ReadShadowrocketFilter(database.GetDB())
	if err != nil || !got.Enabled {
		t.Fatal("concurrent saves lost policy", err)
	}
}

func TestPersonalWGPermitIsDirectOnly(t *testing.T) {
	entry := srPermit(t, "personal."+strings.Repeat("3", 64), "direct")
	entry.Protocol, entry.Transport = "wireguard", "udp"
	raw := filterJSON(t, ShadowrocketFilter{Version: 1, Enabled: true, Allow: []ShadowrocketPermit{entry}})
	if _, err := ParseShadowrocketFilter(raw); err != nil {
		t.Fatal(err)
	}
	for _, mutation := range [][2]string{
		{"personal.", "personal.0"}, {"wireguard", "vless"}, {"udp", "tcp"},
		{"none", "tls"}, {"direct", "hop"}, {"direct", "standalone"}, {"direct", "exit"},
		{`"role"`, `"profile":1,"role"`},
	} {
		if _, err := ParseShadowrocketFilter(strings.Replace(raw, mutation[0], mutation[1], 1)); !errors.Is(err, ErrShadowrocketFilter) {
			t.Errorf("accepted invalid personal permit: %s", mutation[1])
		}
	}
}
