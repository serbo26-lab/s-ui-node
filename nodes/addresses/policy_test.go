package addresses

import "testing"

func TestSequentialRotationCyclesAndSkipsExcluded(t *testing.T) {
	members := []Member{{"192.0.2.1", true}, {"192.0.2.2", false}, {"192.0.2.3", true}}
	current := "192.0.2.1"
	for _, want := range []string{"192.0.2.3", "192.0.2.1", "192.0.2.3", "192.0.2.1"} {
		next, ok := Select(members, current, Sequential, nil)
		if !ok || next != want {
			t.Fatalf("next %q %v, want %q", next, ok, want)
		}
		current = next
	}
}

func TestNoAlternativeDoesNotRewriteDNS(t *testing.T) {
	for _, members := range [][]Member{nil, {{"192.0.2.1", true}}, {{"192.0.2.2", false}}} {
		for _, method := range []string{Sequential, Random} {
			if ip, ok := Select(members, "192.0.2.1", method, nil); ok || ip != "" {
				t.Fatalf("unexpected switch: %q", ip)
			}
		}
	}
	members := []Member{{"192.0.2.1", false}, {"192.0.2.2", true}}
	if ip, ok := Select(members, "192.0.2.1", Sequential, nil); !ok || ip != "192.0.2.2" {
		t.Fatal("sole eligible replacement must remain selectable")
	}
}

func TestRandomOnlyChoosesEligibleAlternatives(t *testing.T) {
	members := []Member{{"192.0.2.1", true}, {"192.0.2.2", false}, {"192.0.2.3", true}, {"192.0.2.4", true}}
	ip, ok := Select(members, "192.0.2.1", Random, func(count int) int {
		if count != 2 {
			t.Fatalf("eligible alternatives: %d", count)
		}
		return count - 1
	})
	if !ok || ip != "192.0.2.4" {
		t.Fatal("excluded or current address entered random candidates")
	}
}

func TestNormalizeRejectsAmbiguousOrNonIPv4Members(t *testing.T) {
	for _, value := range []string{"", "0.0.0.0", "127.0.0.1", "224.0.0.1", "::1", "::ffff:192.0.2.1", "192.0.2.1/32", "192.0.2.1:443"} {
		if _, err := Normalize([]Member{{value, true}}); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	if _, err := Normalize([]Member{{"192.0.2.1", true}, {" 192.0.2.1 ", false}}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := Normalize(nil); err == nil {
		t.Fatal("empty configured pool accepted")
	}
	actual, err := Normalize([]Member{{" 192.0.2.3 ", false}, {"192.0.2.1", true}})
	if err != nil || len(actual) != 2 || actual[0].IP != "192.0.2.3" || actual[0].Rotate {
		t.Fatal("normalization changed order or participation")
	}
}

func TestScheduleBounds(t *testing.T) {
	for _, value := range []int64{0, 59, MaxIntervalSeconds + 1} {
		if ValidateSchedule(Sequential, value) == nil {
			t.Fatalf("interval accepted: %d", value)
		}
	}
	if ValidateSchedule("round-robin", 3600) == nil {
		t.Fatal("unknown method accepted")
	}
	for _, method := range []string{Sequential, Random} {
		if err := ValidateSchedule(method, 3600); err != nil {
			t.Fatal(err)
		}
	}
}
