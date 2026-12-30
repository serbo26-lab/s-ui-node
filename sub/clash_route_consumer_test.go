package sub

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

// Use two local destinations. If the sub-rule is dropped the main MATCH
// passes both requests, and if the provider is lost neither reaches us.
func TestMihomoSubscriptionRouting(t *testing.T) {
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Skip("set MIHOMO_BIN to exercise the generated rules")
	}
	initSettings(t, model.Setting{Key: "subClashNoDefGrp", Value: "true"})
	var deniedHits atomic.Int32
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer allowed.Close()
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		deniedHits.Add(1)
		_, _ = w.Write([]byte("ok"))
	}))
	defer denied.Close()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()
	addr := listener.Addr().String()
	template := fmt.Sprintf(`mode: rule
port: %d
allow-lan: false
geo-auto-update: false
rule-providers:
  Local:
    type: inline
    behavior: classical
    payload:
      - DST-PORT,%d
sub-rules:
  LAN:
    - RULE-SET,Local,DIRECT
    - MATCH,REJECT
rules:
  - %s
  - MATCH,DIRECT
`, listener.Addr().(*net.TCPAddr).Port, allowed.Listener.Addr().(*net.TCPAddr).Port, localTraffic)
	doc, err := (&ClashService{}).ConvertToClashMeta(&[]map[string]any{}, template)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "subscription.yaml")
	if err = os.WriteFile(file, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	cmd := exec.CommandContext(ctx, bin, "-d", dir, "-f", file)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "USERPROFILE=" + dir, "TMPDIR=" + dir, "TEMP=" + dir, "TMP=" + dir, "LOCALAPPDATA=" + dir}
	if err = listener.Close(); err != nil {
		cancel()
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	proxy := &url.URL{Scheme: "http", Host: addr}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true, DisableCompression: true}
	client := http.Client{Transport: transport, Timeout: 3 * time.Second}
	waitForMihomo(t, ctx, &client, allowed.URL)
	response, err := client.Get(denied.URL)
	if err == nil {
		response.Body.Close()
		if response.StatusCode < 400 {
			t.Fatalf("REJECT returned %d", response.StatusCode)
		}
	}
	// A failed request alone does not prove routing. The process must still
	// forward a new connection to the allowed destination.
	if err := localRoute(&client, allowed.URL); err != nil {
		t.Fatal(err)
	}
	if deniedHits.Load() != 0 {
		t.Fatal("the denied request reached the local destination")
	}
}

// The proxy listener can open before Mihomo has loaded its inline sets.
// Wait for a complete request through the selected route, not just a socket.
func waitForMihomo(t *testing.T, ctx context.Context, client *http.Client, target string) {
	t.Helper()
	var last error
	for ctx.Err() == nil {
		if last = localRoute(client, target); last == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("Mihomo did not serve the allowed route: %v", last)
}

func localRoute(client *http.Client, target string) error {
	res, err := client.Get(target)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("DIRECT returned %d", res.StatusCode)
	}
	return nil
}
