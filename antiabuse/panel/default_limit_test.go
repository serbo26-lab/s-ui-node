package panel

import (
	"context"
	"testing"

	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
)

func TestDefaultLimitIsInheritedWithoutCopyingOverrides(t *testing.T) {
	c, _, _ := localController(t)
	value := config(t, c.store)
	value.DefaultLimit = 3
	value.Groups = []ipmodel.GroupRule{}
	if _, err := c.store.SaveConfiguration(value); err != nil {
		t.Fatal(err)
	}
	check := func(limit uint32, source string) {
		t.Helper()
		c.tick(context.Background())
		state := c.Status([]uint{1}).Clients[0]
		if state.Limit != limit || state.LimitSource != source {
			t.Fatalf("expected %s=%d, received %+v", source, limit, state)
		}
	}
	check(3, "default")
	value = config(t, c.store)
	value.Groups = []ipmodel.GroupRule{{Group: "group", Limit: 4}}
	if _, err := c.store.SaveConfiguration(value); err != nil {
		t.Fatal(err)
	}
	check(4, "group")
	for _, limit := range []uint32{0, 2, 5} {
		if err := SaveClientPolicy(c.store.db, 1, 100, &ipmodel.ClientPolicy{Limit: &limit}); err != nil {
			t.Fatal(err)
		}
		check(limit, "client")
	}
	if err := SaveClientPolicy(c.store.db, 1, 100, &ipmodel.ClientPolicy{}); err != nil {
		t.Fatal(err)
	}
	check(4, "group")
	var count int64
	if err := c.store.db.Model(&ipmodel.ClientRule{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("inheritance created client overrides")
	}
}
