package sub

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// Keep the raw member list so duplicate keys reach the external decoder.
func srDependencyRecord(vmess bool, name, members string) string {
	if members != "" {
		members = "," + members
	}
	const id = "00000000-0000-4000-8000-000000000022"
	if vmess {
		raw := fmt.Sprintf(`{"ps":"%s","add":"%s.invalid","port":"443","id":"%s","aid":"16","net":"ws"%s}`, name, name, id, members)
		return "vmess://" + base64.StdEncoding.EncodeToString([]byte(raw))
	}
	return fmt.Sprintf(`{"tag":"%s","server":"%s.invalid","server_port":443,"type":"vless","uuid":"%s"%s}`, name, name, id, members)
}

func srDependencyFeed(vmess bool, rows ...string) string {
	if vmess {
		return strings.Join(rows, "\n")
	}
	return `{"outbounds":[` + strings.Join(rows, ",") + "]}"
}

func srCheckDependency(t *testing.T, vmess bool, members, want string) {
	t.Helper()
	var list shadowrocketList
	list.remoteContent(srDependencyFeed(vmess, srDependencyRecord(vmess, "exit", members)), "external")
	if want == "" {
		if list.conversionFailed || len(list.issues) != 0 || len(list.Proxies) != 1 || list.Proxies[0]["server"] != "exit.invalid" {
			t.Errorf("VMess=%t %s: lost direct entry (%v)", vmess, members, list.issues)
		}
		return
	}
	if !list.conversionFailed || len(list.Proxies) != 0 || !slices.Equal(list.issues, []string{"external:" + want}) {
		t.Errorf("VMess=%t %s: want only %q, got %v and %d entries", vmess, members, want, list.issues, len(list.Proxies))
	}
}

func srCheckDependencyField(check func(string, string), vmess bool, key, name string) {
	field := fmt.Sprintf("%q:", name)
	want := "unsupported." + key
	for _, v := range []string{`"hop"`, `"  "`, `"\t"`, `0`, `false`, `true`, `[]`, `{}`} {
		check(field+v, want)
	}
	if key == "detour" || key == "dialer-proxy" {
		check(field+"null", "")
		if vmess {
			check(field+`""`, want)
			return
		}
	} else {
		check(field+"null", want)
	}
	check(field+`""`, "")
}

func TestShadowrocketExternalDependencies(t *testing.T) {
	for _, vmess := range []bool{false, true} {
		check := func(members, want string) {
			t.Helper()
			srCheckDependency(t, vmess, members, want)
		}
		check("", "")
		check(`"metadata":{"chain":"note"},"chainLabel":"note"`, "")
		for _, key := range []string{"chain", "underlying-proxy", "proxy-pass", "dialer-proxy", "detour"} {
			for _, name := range []string{key, strings.ToUpper(strings.ReplaceAll(key, "-", "_"))} {
				srCheckDependencyField(check, vmess, key, name)
			}
		}
		check(`"ChAiN":"hop"`, "unsupported.chain")
		check(`"chain":"","UnderLying_Proxy":"hop"`, "unsupported.underlying-proxy")
		check(`"chain":"hop","chain":""`, "invalid")
		check(`"chain":"","ch\u0061in":"hop"`, "invalid")
		check(`"Underlying_Proxy":"hop","underlying-proxy":""`, "invalid")
	}
}

func TestShadowrocketDependencyRefresh(t *testing.T) {
	client, engine := srAssignedClient(t)
	var data atomic.Value
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, data.Load().(string))
	}))
	defer remote.Close()
	data.Store("")
	srAssignLinks(t, client, Link{Type: "sub", Uri: remote.URL})
	info := ShadowrocketPreview(client.Id)
	rules := srRead(t, engine, info.Rules)
	if calls.Load() != 0 || srRequest(engine, "HEAD", info.Servers).Code != 200 || calls.Load() != 0 {
		t.Fatal("unexpected preview or HEAD fetch")
	}
	var expectedCalls int32
	for _, vmess := range []bool{false, true} {
		record := func(name, fields string) string { return srDependencyRecord(vmess, name, fields) }
		check := func(rows []string, hosts ...string) {
			t.Helper()
			data.Store(srDependencyFeed(vmess, rows...))
			status := http.StatusOK
			if len(hosts) == 0 {
				status = http.StatusBadRequest
			}
			srExpectList(t, engine, info.Servers, status, hosts...)
			expectedCalls += 2 // srExpectList repeats the GET.
			if calls.Load() != expectedCalls {
				t.Fatal("expected a fresh lookup for each GET")
			}
		}
		hop := record("hop", "")
		last := record("last", "")
		for _, key := range []string{"chain", "Underlying_Proxy"} {
			bad := record("exit", fmt.Sprintf(`%q:"hop"`, key))
			check([]string{record("exit", "")}, "exit.invalid")
			check([]string{bad})
			check([]string{record("exit", fmt.Sprintf(`%q:""`, key))}, "exit.invalid")
			check([]string{bad})
			check([]string{hop, bad, last}, "hop.invalid", "last.invalid")
			check([]string{last, bad, hop}, "last.invalid", "hop.invalid")
			check([]string{bad, last}, "last.invalid")
		}
	}
	srAssignLinks(t, client, Link{Type: "external", Uri: srTestVLESS + "ws&chain="})
	srExpectList(t, engine, info.Servers, 400)
	srAssignLinks(t, client, Link{Type: "external", Uri: srDependencyRecord(true, "exit", `"proxy_pass":"hop"`)})
	srExpectList(t, engine, info.Servers, 400)
	srAssignLinks(t, client)
	srExpectList(t, engine, info.Servers, 200)
	if calls.Load() != expectedCalls || srRead(t, engine, info.Rules) != rules {
		t.Fatal("source refresh count or independent rules changed")
	}
}

func TestShadowrocketDependencyDiagnostics(t *testing.T) {
	for _, tc := range []struct{ input, code string }{
		{srTestVLESS + "ws&chain=", "unsupported.query"},
		{srTestVLESS + "ws&underlying_proxy=hop", "unsupported.query"},
		{srTestVLESS + "ws&detour=hop", "unsupported.detour"},
		{srTestVLESS + "ws&dialer-proxy=", "unsupported.dialer-proxy"},
		{srDependencyRecord(true, "exit", `"allowInsecure":false,"chain":"hop"`), "unsupported.allowInsecure"},
		{srDependencyRecord(true, "exit", `"dialer-proxy":"","chain":"hop"`), "unsupported.dialer-proxy"},
		{srDependencyRecord(true, "exit", `"providerNote":"hop"`) + "?proxy-pass=hop", "unsupported.query"},
	} {
		var list shadowrocketList
		list.externalURI(tc.input, "external")
		if !list.conversionFailed || len(list.Proxies) != 0 || !slices.Equal(list.issues, []string{"external:" + tc.code}) {
			t.Errorf("want %s, got %v", tc.code, list.issues)
		}
	}
}
