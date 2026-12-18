package sub

import (
	"math"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func TestSubscriptionUsageBounds(t *testing.T) {
	s := &SubService{}
	c := model.Client{Up: math.MaxInt64, Down: math.MaxInt64, Enable: true}
	if info := s.getClientInfo(&c); !strings.Contains(info, "♾") || strings.Contains(info, "B") {
		t.Fatalf("unlimited quota appeared finite %q", info)
	}
	c.Volume = math.MaxInt64
	c.Up, c.Down = math.MaxInt64-5, 1
	if info := s.getClientInfo(&c); !strings.Contains(info, "4.00B") {
		t.Fatalf("remaining bytes %q", info)
	}
}
