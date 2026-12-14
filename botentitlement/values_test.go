package botentitlement

import (
	"math"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestCanonicalJSONRetainsIntegersUTF8AndSortedObjectKeys(t *testing.T) {
	value := map[string]any{"z": int64(9007199254740993), "a": "<>& Résumé"}
	encoded, digest, err := Canonical(value)
	if err != nil || encoded != `{"a":"<>& Résumé","z":9007199254740993}` || len(digest) != 64 {
		t.Fatal("canonical bytes lost exact integer precision, UTF-8 or key order")
	}
}

func TestStrictDecoderRejectsAmbiguousAndTrailingJSON(t *testing.T) {
	for _, raw := range []string{`{"x":1,"x":2}`, `{"nested":{"x":1,"x":2}}`, `{} {}`, `{"unknown":true}`, strings.Repeat(" ", 65537)} {
		if _, err := Decode(strings.NewReader(raw)); err == nil {
			t.Fatal("ambiguous, unknown, oversized or trailing command was accepted")
		}
	}
}

func TestRenewalArithmeticRejectsOverflowAndPreservesOrdinaryCounters(t *testing.T) {
	now := int64(1700000000)
	quota := int64(20)
	terms := RenewalTerms{Days: 30, QuotaBytes: &quota, TrafficAction: "add_quota"}
	client := model.Client{Enable: false, Expiry: now + 86400, Volume: 100, Up: 30, Down: 40, TotalUp: 50, TotalDown: 60}
	updated, _, code := planRenewal(client, model.BotAccessControl{Known: true}, terms, now)
	if code != "" || !updated.Enable || updated.Expiry != now+31*86400 || updated.Volume != 120 || updated.Up != 30 || updated.TotalDown != 60 {
		t.Fatal("ordinary renewal lost duration, quota, counters or reviewed activation")
	}
	client.Volume = math.MaxInt64
	if _, _, code := planRenewal(client, model.BotAccessControl{}, terms, now); code != "quota_overflow" {
		t.Fatal("quota overflow was not rejected")
	}
	terms.Days = math.MaxInt64
	if _, _, code := planRenewal(client, model.BotAccessControl{}, terms, now); code != "duration_overflow" {
		t.Fatal("duration overflow was not rejected")
	}
}

func TestTrafficModesAreExplicitAndConsistent(t *testing.T) {
	quota, days := int64(100), int64(30)
	for _, terms := range []RenewalTerms{
		{Days: 30, TrafficAction: "unlimited"},
		{Days: 30, QuotaBytes: &quota, TrafficAction: "add_quota"},
		{Days: 30, QuotaBytes: &quota, AutoReset: true, ResetDays: &days, TrafficAction: "restart_cycle"},
	} {
		if !validRenew(&terms) {
			t.Fatal("supported explicit traffic mode was rejected")
		}
		terms.TrafficAction = "preserve"
		if validRenew(&terms) {
			t.Fatal("implicit traffic behavior was accepted")
		}
	}
}
