package sub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func TestShadowrocketSourceLimits(t *testing.T) {
	// Both encodings share the panel's per-provider limit. Independent
	// assignments following that provider must still be processed.
	for _, asJSON := range []bool{false, true} {
		rows := make([]string, 2001)
		for i := range rows {
			if asJSON {
				rows[i] = fmt.Sprintf(`{"type":"http","tag":"row-%d","server":"item.invalid","server_port":80}`, i)
			} else {
				rows[i] = fmt.Sprintf("https://item.invalid:443#row-%d", i)
			}
		}
		var list shadowrocketList
		list.externalURI("https://before.invalid:443#before", "first")
		list.remoteContent(srDependencyFeed(!asJSON, rows...), "provider")
		list.externalURI("https://after.invalid:443#after", "last")
		if len(list.Proxies) != 2002 || list.Proxies[2000]["name"] != "row-1999" || list.Proxies[2001]["name"] != "after" {
			t.Errorf("JSON=%t: wrong provider limit or order (%d entries)", asJSON, len(list.Proxies))
		}
	}
}

func TestShadowrocketExternalShape(t *testing.T) {
	const base = `{"type":"http","server":"service.invalid","server_port":443,`
	for _, fields := range []string{
		`"tls":{"enabled":true,"alpn":["h2",{}]}`,
		`"tls":{"enabled":true,"alpn":false}`,
		`"options":` + strings.Repeat("[", maxOutboundDepth) + `"item"` + strings.Repeat("]", maxOutboundDepth),
	} {
		var list shadowrocketList
		list.remoteContent(srDependencyFeed(false, base+fields+"}"), "provider")
		if !list.conversionFailed || len(list.Proxies) != 0 {
			t.Error("accepted a malformed or over-deep record")
		}
	}
	var list shadowrocketList
	list.remoteContent(srDependencyFeed(false, base+`"tls":{"enabled":true,"alpn":["h2","http/1.1"]}}`), "provider")
	if len(list.Proxies) != 1 || fmt.Sprint(list.Proxies[0]["alpn"]) != "[h2 http/1.1]" {
		t.Fatal("valid ALPN order changed")
	}
	list.remoteContent(srDependencyFeed(false, base+`"tls":{"enabled":true,"alpn":"h2"}}`), "provider")
	if len(list.Proxies) != 2 || fmt.Sprint(list.Proxies[1]["alpn"]) != "[h2]" {
		t.Fatal("single ALPN lost")
	}
}

func TestShadowrocketInboundWithdrawalDuringRefresh(t *testing.T) {
	client, engine := srAssignedClient(t)
	db := database.GetDB()
	in := model.Inbound{Id: 1, Type: "vless", Enable: true, Tag: "demo", Addrs: json.RawMessage("[]"), OutJson: json.RawMessage(`{"type":"vless","tag":"local","server":"local.invalid","server_port":443}`)}
	srTestOK(t, db.Create(&in).Error)
	srTestOK(t, db.Model(&client).Update("inbounds", json.RawMessage("[1]")).Error)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := db.Model(&in).Update("enable", false).Error; err != nil {
			t.Error(err)
		}
		fmt.Fprintln(w, "https://survivor.invalid:443")
	}))
	defer remote.Close()
	srAssignLinks(t, client, Link{Type: "sub", Uri: remote.URL})
	address := ShadowrocketPreview(client.Id).Servers
	srExpectList(t, engine, address, 200, "survivor.invalid")
}

func TestShadowrocketBrokenAssignmentIsNotWithdrawal(t *testing.T) {
	client, engine := srAssignedClient(t)
	url := ShadowrocketPreview(client.Id).Servers
	srAssignLinks(t, client, Link{})
	srExpectList(t, engine, url, 400)
	srAssignLinks(t, client, Link{}, Link{Type: "external", Uri: "https://valid.invalid:443"})
	srExpectList(t, engine, url, 200, "valid.invalid")
	srAssignLinks(t, client, Link{Type: "local", Uri: "https://stale.invalid:443"})
	srExpectList(t, engine, url, 200)
}
