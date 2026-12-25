package sub

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
)

func srLocalList(inType, row, config string, nodeID uint) shadowrocketList {
	in := model.Inbound{Id: 7, Type: inType, Enable: true, SourceNodeID: nodeID,
		OutJson: json.RawMessage(row), Addrs: json.RawMessage(`[]`)}
	var l shadowrocketList
	l.inbound(&in, &model.Client{Config: json.RawMessage(config)}, "")
	return l
}

func TestShadowrocketMetadataBoundaries(t *testing.T) {
	for _, levels := range []int{16, 17} {
		n := levels - 1 // The outbound object is level one.
		meta := `"metadata":` + strings.Repeat("[", n) + "1" + strings.Repeat("]", n)
		srCheckLocalMetadata(t, levels, meta)
		srCheckExternalMetadata(t, levels, meta)
	}
}

func srCheckLocalMetadata(t *testing.T, levels int, meta string) {
	t.Helper()
	row := srDependencyRecord(false, "depth", meta)
	for _, node := range []uint{0, 3} {
		local := srLocalList("vless", row, "{}", node)
		if local.conversionFailed || len(local.Proxies) != 1 || local.Proxies[0]["metadata"] != nil {
			t.Errorf("local/node %d levels %d: %v", node, levels, local.issues)
		}
		hop := srDependencyRecord(false, "depth", meta+`,"ChAiN":"required"`)
		blocked := srLocalList("vless", hop, `{"vless":{"ChAiN":""}}`, node)
		if len(blocked.Proxies) != 0 || !blocked.conversionFailed || len(blocked.issues) != 1 || !strings.HasSuffix(blocked.issues[0], ":unsupported.chain") {
			t.Errorf("dependency at %d levels: %v", levels, blocked.issues)
		}
	}
}

func srCheckExternalMetadata(t *testing.T, levels int, meta string) {
	t.Helper()
	for _, link := range []bool{false, true} {
		var feed shadowrocketList
		feed.remoteContent(srDependencyFeed(link, srDependencyRecord(link, "depth", meta)), "provider")
		if levels == 16 && (len(feed.Proxies) != 1 || feed.conversionFailed) {
			t.Errorf("external link=%v: dropped valid metadata", link)
		}
		if levels == 17 && (len(feed.Proxies) != 0 || !slices.Equal(feed.issues, []string{"provider:invalid"})) {
			t.Errorf("external link=%v: depth limit lost", link)
		}
	}
}

func TestShadowrocketExactSOCKSVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		valid   bool
	}{
		{"5", true}, {"5.0", true}, {"5e0", true}, {"50E-1", true}, {"0.050e+2", true}, {`"5"`, true},
		{"4", false}, {`"4a"`, false}, {`"5.0"`, false}, {"5.0000000000000001", false},
		{"4.9999999999999999", false}, {"50000000000000001e-16", false}, {"-5", false},
		{"5e999999999999999999999", false}, {"5e-9999", false}, {"0.5", false},
	} {
		member := `"VeRsIoN":` + tc.version
		row := srSOCKSJSON + "," + member + "}"
		var feed shadowrocketList
		feed.remoteJSON(srDependencyFeed(false, row), "feed")
		client := `{"socks":{` + member + `}}`
		for source, result := range map[string]shadowrocketList{
			"feed":    feed,
			"local.7": srLocalList("socks", row, "{}", 0),
			"node.1":  srLocalList("socks", srSOCKSJSON+"}", client, 1),
		} {
			if tc.valid {
				if result.conversionFailed || len(result.Proxies) != 1 || result.Proxies[0]["type"] != "socks5" {
					t.Errorf("%s lost %s: %v", source, tc.version, result.issues)
				}
			} else if !result.conversionFailed || len(result.Proxies) != 0 || !slices.Equal(result.issues, []string{source + ":unsupported.version"}) {
				t.Errorf("%s misread %s: %v", source, tc.version, result.issues)
			}
		}
	}
	// The HTTP half of a mixed inbound is independent of the SOCKS version.
	mixed := srLocalList("mixed", `{"type":"mixed","server":"mixed.invalid","server_port":80,"version":5.0000000000000001}`, "{}", 0)
	if len(mixed.Proxies) != 1 || mixed.Proxies[0]["type"] != "http" || !slices.Equal(mixed.issues, []string{"local.7:unsupported.version"}) {
		t.Errorf("unexpected mixed result: %v", mixed.issues)
	}
}

func TestShadowrocketVMessSelectors(t *testing.T) {
	for _, tc := range []struct{ members, issue string }{
		{`"scy":"none"`, "unsupported.scy"},
		{`"CiPhEr":"none"`, "unsupported.cipher"},
		{`"scy":null`, "unsupported.scy"},
		{`"security":"auto","cipher":"none"`, "unsupported.cipher"},
		{`"security":"none","scy":"none"`, "unsupported.scy"},
		{`"security":"aes-128-ctr"`, "unsupported.security"},
		{`"security":"zero"`, "unsupported.security"},
		{`"cipher":"none","CIPHER":"auto"`, "invalid"},
	} {
		row := srVMessJSON + "," + tc.members + "}"
		var list shadowrocketList
		list.remoteJSON(srDependencyFeed(false, row), "feed")
		if len(list.Proxies) != 0 || !list.conversionFailed || !slices.Equal(list.issues, []string{"feed:" + tc.issue}) {
			t.Errorf("%s: %v", tc.members, list.issues)
		}
	}
	srCheckDependency(t, true, `"cipher":"none"`, "unsupported.cipher")
}

func TestShadowrocketPastedIP(t *testing.T) {
	antiProbingDB(t)
	srSave(t, map[string]string{"subShadowrocket": "true", "subPort": "2096", "subPath": "/demo/", "subShadowrocketIP": "\u0085192.0.2.1\u0085"})
	s := &service.SettingService{}
	raw, err := json.Marshal(map[string]string{"subShadowrocketIP": "\ufeff192.0.2.2"})
	srTestOK(t, err)
	if err := s.Save(database.GetDB(), raw); !errors.Is(err, service.ErrShadowrocketAddress) {
		t.Fatalf("BOM accepted: %v", err)
	}
	got, err := s.ShadowrocketSettings()
	srTestOK(t, err)
	if got.Base != "http://192.0.2.1:2096/demo/" {
		t.Errorf("unexpected persisted base %q", got.Base)
	}
}
