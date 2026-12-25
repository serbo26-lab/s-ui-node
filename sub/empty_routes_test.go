package sub

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"syscall"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singJSON "github.com/sagernet/sing/common/json"
	M "github.com/sagernet/sing/common/metadata"
	"gopkg.in/yaml.v3"
)

// An active subscription can temporarily have no confirmed connections during
// archive recovery. Clients must still be able to apply its update.
func TestEmptyJSONRemainsLoadableAndBlocksTraffic(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, prefix := antiProbingSubEngine(t)
	for _, final := range []string{"proxy", "auto"} {
		t.Run(final, func(t *testing.T) {
			if final == "auto" {
				custom := model.Setting{Key: "subJsonExt", Value: `{"inbounds":[],"final":"auto","rules":[{"network":"tcp","outbound":"direct"},{"network":"udp","outbound":"proxy"}]}`}
				if err := database.GetDB().Create(&custom).Error; err != nil {
					t.Fatal(err)
				}
			}
			wr := httptest.NewRecorder()
			engine.ServeHTTP(wr, httptest.NewRequest(http.MethodGet, prefix+"regression-real?format=json", nil))
			if wr.Code != http.StatusOK {
				t.Fatal("unexpected response", wr.Code)
			}
			checkEmptyClientConfig(t, wr.Body.Bytes(), final)
		})
	}
}

func checkEmptyClientConfig(t *testing.T, data []byte, final string) {
	t.Helper()
	ctx := include.Context(t.Context())
	opts, err := singJSON.UnmarshalExtendedContext[option.Options](ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Route == nil || opts.Route.Final != final {
		t.Fatal("template final changed")
	}
	// Construct the real outbound manager without starting any listeners.
	core, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if len(opts.Outbounds) != 3 {
		t.Fatal("unexpected outbound count", len(opts.Outbounds))
	}
	checkBlockedRoutes(t, core)
}

func checkBlockedRoutes(t *testing.T, core *box.Box) {
	t.Helper()
	ctx := t.Context()
	target := M.ParseSocksaddr("127.0.0.1:9")
	for _, name := range []string{"proxy", "auto", "direct"} {
		ob, ok := core.Outbound().Outbound(name)
		if !ok || ob.Type() != "block" {
			t.Fatalf("expected blocking outbound for %q", name)
		}
		if _, err := ob.DialContext(ctx, "tcp", target); !errors.Is(err, syscall.EPERM) {
			t.Errorf("%q TCP: %v", name, err)
		}
		if _, err := ob.ListenPacket(ctx, target); !errors.Is(err, syscall.EPERM) {
			t.Errorf("%q UDP: %v", name, err)
		}
	}
}

func TestEmptyClashDefaultsPreserveRuleTargets(t *testing.T) {
	antiProbingDB(t)
	antiProbingSeedClients(t)
	engine, prefix := antiProbingSubEngine(t)
	wr := httptest.NewRecorder()
	engine.ServeHTTP(wr, httptest.NewRequest(http.MethodGet, prefix+"regression-real?format=clash", nil))
	if wr.Code != http.StatusOK {
		t.Fatal("unexpected response", wr.Code)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(wr.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, g := range proxyGroupList(doc[groupsKey]) {
		got[g["name"].(string)] = proxyNames(g["proxies"])
	}
	if !slices.Equal(got["Proxy"], []string{"Auto"}) || !slices.Equal(got["Auto"], []string{"REJECT"}) {
		t.Errorf("default groups: %v", got)
	}
}

func TestEmptyClashExpansionPreservesOtherSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		g    map[string]any
		want []string
	}{
		{"empty", map[string]any{"proxies": []string{"aLl"}}, []string{"REJECT"}},
		{"explicit", map[string]any{"proxies": []string{"all", "Pinned"}}, []string{"Pinned"}},
		{"provider", map[string]any{"proxies": []string{"ALL"}, "use": []string{"Daily"}}, nil},
		{"native", map[string]any{"include-all": true, "proxies": []string{"ALL"}}, []string{"Pinned"}},
		{"providers", map[string]any{"include-all-providers": true}, nil},
		{"filter", map[string]any{"filter": "north"}, []string{"REJECT"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.g["name"], tc.g["type"] = "MyProxy", "select"
			// A template can pin its own proxy even with no assigned routes.
			out := map[string]any{groupsKey: []map[string]any{tc.g}, "proxies": []any{map[string]any{"name": "Pinned"}}}
			out["proxy-providers"] = map[string]any{"Daily": map[string]any{"type": "inline"}}
			if err := buildProxyGroups(out, nil, true, true, nil); err != nil {
				t.Fatal(err)
			}
			if got := proxyNames(tc.g["proxies"]); !slices.Equal(got, tc.want) {
				t.Errorf("got %v want %v", got, tc.want)
			}
		})
	}
}
