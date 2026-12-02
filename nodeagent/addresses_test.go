package nodeagent

import (
	"errors"
	"testing"
	"time"
)

func TestAddressDiscoveryCachesAndReportsChanges(t *testing.T) {
	calls := 0
	cache := addressCache{load: func() ([]InterfaceAddress, error) {
		calls++
		ip := "192.0.2.1"
		if calls > 1 {
			ip = "192.0.2.2"
		}
		return []InterfaceAddress{{IP: ip, Interface: "fixture", Up: true}}, nil
	}}
	now := time.Unix(1000, 0)
	first, at, err := cache.get(now, false)
	if err != nil || calls != 1 || at != now.Unix() {
		t.Fatal("initial discovery failed")
	}
	first[0].IP = "192.0.2.99"
	second, _, err := cache.get(now.Add(5*time.Second), false)
	if err != nil || calls != 1 || second[0].IP != "192.0.2.1" {
		t.Fatal("cache shares response storage or reloads on every observation")
	}
	third, _, err := cache.get(now.Add(time.Minute), false)
	if err != nil || calls != 2 || third[0].IP != "192.0.2.2" {
		t.Fatal("network change was not reported")
	}
	_, _, _ = cache.get(now.Add(time.Minute+time.Second), true)
	if calls != 3 {
		t.Fatal("explicit refresh did not reload")
	}
}

func TestFailedDiscoveryDoesNotPublishAnEmptyInventory(t *testing.T) {
	cache := addressCache{load: func() ([]InterfaceAddress, error) {
		return nil, errors.New("fixture discovery failed")
	}}
	if _, _, err := cache.get(time.Now(), false); err == nil || !cache.updated.IsZero() {
		t.Fatal("failed discovery was cached as an authoritative empty network")
	}
}
