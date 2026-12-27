package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func builtRuleCount(t *testing.T, section string) int {
	t.Helper()
	var rules []map[string]any
	if raw, ok := builtConfig(t)[section]["rules"]; ok {
		requireNodeTestSuccess(t, json.Unmarshal(raw, &rules))
	}
	for _, rule := range rules {
		if _, named := rule["enable"]; named {
			t.Errorf("%s: the switch of the panel reached the config: %v", section, rule)
		}
	}
	return len(rules)
}

// A rule that is off stays in the list, at its place, and out of the config.
func TestDisabledRuleIsLeftOut(t *testing.T) {
	db := routingTestDB(t)
	for _, table := range []struct {
		ruleTable
		section, action string
	}{{routeRuleTable, "route", "sniff"}, {dnsRuleTable, "dns", "reject"}} {
		save := func(act, data string) error { return table.Save(db, act, json.RawMessage(data)) }
		rule := fmt.Sprintf(`{"action":%q}`, table.action)
		requireNodeTestSuccess(t, save("addbulk", `[{"name":"a","rule":`+rule+`},{"name":"b","enable":false,"rule":`+rule+`}]`))
		if got := builtRuleCount(t, table.section); got != 1 {
			t.Errorf("%s: %d rules built, want the one that is on", table.label, got)
		}
		rows, err := table.list(db)
		requireNodeTestSuccess(t, err)
		if len(rows) != 2 || !rows[0].Enable || rows[1].Enable {
			t.Fatalf("%s: got %+v", table.label, rows)
		}

		requireNodeTestSuccess(t, save("edit", fmt.Sprintf(`{"id":%d,"stamp":%q,"name":"a","enable":false,"rule":%s}`, rows[0].Id, rows[0].Stamp, rule)))
		if got := builtRuleCount(t, table.section); got != 0 {
			t.Errorf("%s: %d rules built with all of them off", table.label, got)
		}
		if err := save("edit", fmt.Sprintf(`{"id":%d,"stamp":%q,"name":"a","rule":%s}`, rows[0].Id, rows[0].Stamp, rule)); err == nil {
			t.Errorf("%s: a page that shows the rule on edited it", table.label)
		}
		// The form of the rule does not know of the switch.
		requireNodeTestSuccess(t, save("edit", fmt.Sprintf(`{"id":%d,"name":"c","rule":%s}`, rows[0].Id, rule)))
		after, err := table.list(db)
		requireNodeTestSuccess(t, err)
		if len(after) != 2 || after[0].Enable || after[0].Name != "c" || after[0].Id != rows[0].Id {
			t.Errorf("%s: got %+v", table.label, after)
		}
	}
}

// Turning a rule off is a way out for one sing-box does not take any more. It
// cannot be turned on like that.
func TestInvalidRuleCanBeTurnedOff(t *testing.T) {
	db := routingTestDB(t)
	if err := db.Create(&model.RouteRule{Rule: json.RawMessage(`{"gone_option":true}`)}).Error; err != nil {
		t.Fatal(err)
	}
	set := func(enable bool) error {
		return routeRuleTable.Save(db, "edit", json.RawMessage(fmt.Sprintf(`{"id":1,"enable":%v,"rule":{"gone_option":true}}`, enable)))
	}
	if err := set(false); err != nil {
		t.Errorf("turning it off: %v", err)
	}
	if err := set(true); err == nil {
		t.Error("a rule sing-box cannot read was turned on")
	}
}

// What a rule names stays while the rule is off, or it could not be turned on
// again. But the core holds nothing for it, so an edit needs no restart.
func TestDisabledRuleKeepsWhatItNames(t *testing.T) {
	db := routingTestDB(t)
	if err := db.Create(&model.Outbound{Type: "direct", Tag: "px", Options: json.RawMessage(`{}`)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.DnsServer{Type: "local", Tag: "l", Options: json.RawMessage(`{}`)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := routeRuleTable.Save(db, "new", json.RawMessage(`{"name":"r","enable":false,"rule":{"preferred_by":["px"],"outbound":"px"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := dnsRuleTable.Save(db, "new", json.RawMessage(`{"name":"d","enable":false,"rule":{"action":"route","server":"l"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := (&OutboundService{}).Save(db, "del", json.RawMessage(`"px"`)); err == nil || !strings.Contains(err.Error(), "route rule #1 (r)") {
		t.Errorf("outbound: %v", err)
	}
	if err := (&DnsServerService{}).Save(db, "del", json.RawMessage(`"l"`)); err == nil || !strings.Contains(err.Error(), "DNS rule #1 (d)") {
		t.Errorf("DNS server: %v", err)
	}
	use, err := routeReferences(db, "px")
	if err != nil {
		t.Fatal(err)
	}
	if use.held || use.routing {
		t.Errorf("the core is taken to hold px for a rule that is off: %+v", use)
	}
}

// The running core follows the switch without a restart, and an error names a
// rule the way the page does.
func TestSwitchingARuleReachesTheRunningCore(t *testing.T) {
	s := lifecycleService(t)
	if err := s.SettingService.SetConfig(`{"log":{"level":"error"}}`); err != nil {
		t.Fatal(err)
	}
	for i, rule := range []model.RouteRule{
		{Name: "first", Rule: json.RawMessage(`{"action":"sniff"}`)},
		{Name: "second", Rule: json.RawMessage(`{"network":["udp"],"action":"reject"}`)},
	} {
		rule.Position = i
		if err := database.GetDB().Create(&rule).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.StartCore(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.StopCore() })
	box := corePtr.GetInstance()
	set := func(enable bool) {
		t.Helper()
		if err := routingSave(s, "rules", "edit", fmt.Sprintf(`{"id":1,"name":"first","enable":%v,"rule":{"action":"sniff"}}`, enable)); err != nil {
			t.Fatal(err)
		}
	}
	set(false)
	if got := len(corePtr.GetInstance().Router().Rules()); got != 1 {
		t.Errorf("the core has %d rules with one of two off", got)
	}
	err := routingSave(s, "rules", "new", `{"name":"third","rule":{"rule_set":["missing"],"action":"reject"}}`)
	if err == nil || !strings.Contains(err.Error(), "route rule #3 (third): rule-set not found") {
		t.Errorf("got %v", err)
	}
	set(true)
	if got := len(corePtr.GetInstance().Router().Rules()); got != 2 {
		t.Errorf("the core has %d rules with both on", got)
	}
	if corePtr.GetInstance() != box {
		t.Error("the core was restarted")
	}
}

func TestNameRules(t *testing.T) {
	lists := &routingLists{routeRuleNames: []string{"route rule #2 (a)", "route rule #4"}, dnsRuleNames: []string{"DNS rule #3"}}
	for in, want := range map[string]string{
		"initialize router: parse rule[1]: x": "initialize router: parse route rule #4: x",
		"route rule[0]: gone":                 "route rule #2 (a): gone",
		"parse dns rule[0]: sub rule[1]: x":   "parse DNS rule #3: sub rule[1]: x",
		"DNS rule[0]: x":                      "DNS rule #3: x",
		"rule[9]: x":                          "rule[9]: x",
		"rule-set[0]: x":                      "rule-set[0]: x",
	} {
		if got := lists.nameRules(errors.New(in)).Error(); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}
