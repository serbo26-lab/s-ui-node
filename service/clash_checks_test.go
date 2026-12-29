package service

import "testing"

func TestClashCheckSchedule(t *testing.T) {
	got, err := parseClashChecks(defaultClashChecks)
	if err != nil || got != (ClashChecks{false, 60, 5000}) {
		t.Fatal("unexpected defaults")
	}
	for _, raw := range []string{
		`{}`, `null`, defaultClashChecks + " {}",
		`{"enabled":true,"interval":60,"timeout":60000}`,
		`{"enabled":true,"interval":0,"timeout":100}`,
		`{"enabled":true,"interval":86401,"timeout":100}`,
		`{"enabled":true,"interval":30,"timeout":-1}`,
		`{"enabled":true,"interval":30.5,"timeout":1}`,
		`{"enabled":true,"interval":30,"timeout":1,"url":"unexpected"}`,
	} {
		if _, err := parseClashChecks(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
