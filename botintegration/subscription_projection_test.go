package botintegration

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

func sampleNumber(value int64) *int64 { return &value }

func projectionFixture() subscriptionRow {
	return subscriptionRow{ID: "bs_example", CustomerRef: "customer-one", ProfileID: "bg_example", Kind: "paid",
		ProfileName: "Exact Group", Revision: sampleNumber(1), Enable: true, Expiry: 200,
		ClientName: "synthetic-url-secret", Up: sampleNumber(9), Down: sampleNumber(4), Volume: sampleNumber(1)}
}

func TestSubscriptionStateUsesNativeWholeAccessSettingsNotTrafficInference(t *testing.T) {
	for _, kind := range []string{"paid", "trial"} {
		for _, test := range []struct {
			enabled, delay bool
			expiry         int64
			state          string
		}{{true, false, 200, "active"}, {true, false, 0, "active"}, {false, false, 200, "disabled"},
			{true, false, 100, "expired"}, {true, true, 200, "pending"}, {false, true, 1, "disabled"}} {
			row := projectionFixture()
			row.Kind, row.Enable, row.DelayStart, row.Expiry = kind, test.enabled, test.delay, test.expiry
			value, err := summarize(row, 100)
			if err != nil || value.AccessState != test.state || value.Kind != kind || value.Enabled != test.enabled {
				t.Fatal("access state ignored native enable/expiry/delay or inferred global expiry from quota")
			}
		}
	}
}

func TestSubscriptionProjectionRequiresARealRevisionAndRepresentableNativeData(t *testing.T) {
	for _, mutate := range []func(*subscriptionRow){
		func(r *subscriptionRow) { r.Revision = nil }, func(r *subscriptionRow) { r.Revision = sampleNumber(0) },
		func(r *subscriptionRow) { r.Kind = "unknown" }, func(r *subscriptionRow) { r.Label = "bad\nlabel" },
		func(r *subscriptionRow) { r.Expiry = -1 }, func(r *subscriptionRow) { r.Expiry = math.MaxInt64 },
		func(r *subscriptionRow) { r.AutoReset = true; r.ResetDays = 0 },
		func(r *subscriptionRow) { r.AutoReset = true; r.ResetDays = 30; r.NextReset = -1 },
	} {
		row := projectionFixture()
		mutate(&row)
		if _, err := detail(row, 100, ""); !errors.Is(err, ErrProjection) {
			t.Fatal("invalid owner data was represented as a valid subscription")
		}
	}
}

func TestNativeUsageHasNoInventedMeasurementTimeAndRetainsUnknownValues(t *testing.T) {
	row := projectionFixture()
	value, err := detail(row, 100, "https://sub.example.test/prefix/")
	if err != nil || value.Usage.Availability != "stale" || value.Usage.MeasuredAt != nil ||
		*value.Usage.UpBytes != 9 || *value.Usage.DownBytes != 4 || *value.Usage.QuotaBytes != 1 {
		t.Fatal("native current samples were lost or given a fabricated freshness timestamp")
	}
	for _, mutate := range []func(*subscriptionRow){
		func(r *subscriptionRow) { r.Up = nil }, func(r *subscriptionRow) { r.Down = nil },
		func(r *subscriptionRow) { r.Volume = nil }, func(r *subscriptionRow) { r.Up = sampleNumber(-1) },
		func(r *subscriptionRow) { r.Down = sampleNumber(-1) }, func(r *subscriptionRow) { r.Volume = sampleNumber(-1) },
	} {
		row := projectionFixture()
		mutate(&row)
		usage := observedUsage(row)
		if usage.Availability != "unavailable" || usage.UpBytes != nil || usage.DownBytes != nil || usage.QuotaBytes != nil || usage.MeasuredAt != nil {
			t.Fatal("unknown native samples were converted to zero or unlimited")
		}
	}
	row.Volume = sampleNumber(0)
	if observedUsage(row).QuotaBytes != nil {
		t.Fatal("native unlimited quota was fabricated as a finite zero quota")
	}
}

func TestSubscriptionDetailResetLabelAndDiagnosticPrivacy(t *testing.T) {
	row := projectionFixture()
	row.Label, row.AutoReset, row.ResetDays, row.NextReset = "Public subscription", true, 30, 180
	value, err := detail(row, 100, "https://sub.example.test/prefix/")
	if err != nil || value.DisplayName != row.Label || *value.Reset.IntervalDays != 30 || value.Reset.NextAt.Unix() != 180 ||
		value.ExpiresAt.Location().String() != "UTC" || value.Links.Ordinary == nil {
		t.Fatal("valid reset, display label, timezone or configured URL was lost")
	}
	for _, text := range []string{fmt.Sprint(value), fmt.Sprintf("%+v", value), fmt.Sprintf("%#v", value)} {
		if strings.Contains(text, row.ClientName) || strings.Contains(text, "sub.example.test") {
			t.Fatal("diagnostic subscription representation exposed an owner link")
		}
	}
	row.AutoReset, row.Expiry = false, 0
	value, err = detail(row, 100, "")
	if err != nil || value.ExpiresAt != nil || value.Reset.IntervalDays != nil || value.Reset.NextAt != nil || value.Links.Ordinary != nil {
		t.Fatal("inactive reset, native unset expiry or unconfigured URL was misrepresented")
	}
	row.AutoReset, row.NextReset = true, 0
	value, err = detail(row, 100, "")
	if err != nil || value.Reset.NextAt != nil {
		t.Fatal("native not-yet-scheduled reset invented a next date")
	}
}
