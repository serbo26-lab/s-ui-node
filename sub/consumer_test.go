package sub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singJSON "github.com/sagernet/sing/common/json"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

func TestSubscriptionConsumers(t *testing.T) {
	antiProbingDB(t)
	const endpoint = "gateway.test"
	c := model.Client{Name: "fixture", Enable: true, Config: json.RawMessage("{}"), Inbounds: json.RawMessage("[]"), Links: externalSubTestLinks(t, []Link{{Type: "external", Uri: "http://" + endpoint + ":8080#fixture"}})}
	if err := database.GetDB().Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	plain, _, err := (&SubService{}).GetSubs(c.Name)
	if err != nil {
		t.Fatal(err)
	}
	raw := *plain
	if decoded, e := base64.StdEncoding.DecodeString(raw); e == nil {
		raw = string(decoded)
	}
	link, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || link.Scheme != "http" || link.Hostname() != endpoint || link.Port() != "8080" {
		t.Fatal("unexpected subscription link")
	}
	config, _, err := (&JsonService{}).GetJson(c.Name, "json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := singJSON.UnmarshalExtendedContext[option.Options](include.Context(t.Context()), []byte(*config)); err != nil {
		t.Fatal(err)
	}
	clash, _, err := (&ClashService{}).GetClash(c.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range []string{*config, *clash} {
		if !strings.Contains(doc, endpoint) {
			t.Fatal("missing client endpoint")
		}
	}
	t.Run("Mihomo", func(t *testing.T) { checkConsumer(t, "MIHOMO_BIN", *clash, "-t", "-f") })
	t.Run("SingBox", func(t *testing.T) { checkConsumer(t, "SING_BOX_BIN", *config, "check", "-c") })
}

func checkConsumer(t *testing.T, env, doc string, args ...string) {
	t.Helper()
	bin := os.Getenv(env)
	if bin == "" {
		t.Skip("set " + env + " to run the external parser")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "subscription")
	if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(args, path)...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "USERPROFILE=" + dir, "TMPDIR=" + dir, "TEMP=" + dir, "TMP=" + dir, "LOCALAPPDATA=" + dir}
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s rejected the generated subscription: %v", env, err)
	}
}

func TestMihomoSharedDialer(t *testing.T) {
	openClashTestSettings(t)
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	proxy := map[string]any{"name": "Tunnel", "type": "wireguard", "server": "gateway.test", "port": 2408, "udp": true, "ip": "192.0.2.2", "private-key": key.String(), "public-key": peer.PublicKey().String(), "persistent-keepalive": 25, "refresh-server-ip-interval": 30}
	service := ClashService{owners: clashOwners{{inbound: 1}, {node: 1}}, tunnels: []warp.Tunnel{{Name: "Tunnel", Proxy: proxy, Inbounds: []uint{1}, Nodes: []uint{1}}}}
	links := externalSubTestLinks(t, []Link{{Type: "external", Uri: "http://first.test:8080#Local"}, {Type: "external", Uri: "http://second.test:8080#Remote"}})
	out, _ := (&LinkService{}).GetExternalOutboundsForClash(&links)
	doc, err := service.ConvertToClashMeta(&out, "rules: [\"MATCH,Proxy\"]")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(doc, "dialer-proxy:") != 2 {
		t.Fatal("expected a local and a remote chain")
	}
	checkConsumer(t, "MIHOMO_BIN", doc, "-t", "-f")
}
