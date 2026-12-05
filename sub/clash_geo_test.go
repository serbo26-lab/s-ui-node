package sub

import (
	"google.golang.org/protobuf/encoding/protowire"
	"os"
	"testing"
)

func wireBytes(n protowire.Number, b []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), b)
}
func wireDomain(kind uint64, value string) []byte {
	b := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), kind)
	return append(b, wireBytes(2, []byte(value))...)
}
func TestLocalGeoSite(t *testing.T) {
	raw := wireBytes(1, []byte("fixture"))
	raw = append(raw, wireBytes(2, wireDomain(2, "example.invalid"))...)
	raw = append(raw, wireBytes(2, wireDomain(3, "exact.test"))...)
	raw = append(raw, wireBytes(2, wireDomain(0, "keyword"))...)
	raw = append(raw, wireBytes(2, wireDomain(1, "^re[0-9]+\\.test$"))...)
	sites, err := parseGeoSites(wireBytes(1, raw))
	if err != nil {
		t.Fatal(err)
	}
	g := offlineGeoData{sites: sites}
	for _, tc := range []struct {
		domain string
		match  bool
	}{
		{"a.example.invalid", true}, {"example.invalid", true}, {"badexample.invalid", false},
		{"exact.test", true}, {"a.exact.test", false}, {"a.keyword.test", true}, {"re42.test", true}, {"re.test", false},
	} {
		got, known := g.matchSite("fixture", tc.domain)
		if !known || got != tc.match {
			t.Errorf("%s: %v %v", tc.domain, got, known)
		}
	}
	if _, known := g.matchSite("fixture@ads", "example.invalid"); known {
		t.Fatal("attribute support guessed")
	}
	if _, known := g.matchSite("missing", "example.invalid"); known {
		t.Fatal("missing category guessed")
	}
	if _, err := parseGeoSites([]byte{0xff}); err == nil {
		t.Fatal("invalid protobuf accepted")
	}
}
func TestLocalGeoActualFiles(t *testing.T) {
	dir := os.Getenv("SUI_CLASH_GEODATA_DIR")
	if dir == "" {
		t.Skip("no administrator-installed data")
	}
	g := loadOfflineGeo(dir)
	if g.mmdb == nil || g.sites == nil {
		t.Fatal("geodata files unavailable")
	}
	result := g.lookup("8.8.8.8", "192.168.1.1", "yandex.ru", []string{"category-ru", "not-a-real-category"})
	if result.IPCodes == nil || result.SourceIPCodes == nil {
		t.Fatal("IP lookup failed")
	}
	if v, ok := result.Sites["category-ru"]; !ok || !v {
		t.Fatalf("expected category-ru: %+v", result)
	}
	if _, ok := result.Sites["not-a-real-category"]; ok {
		t.Fatal("missing category reported as known")
	}
	t.Logf("8.8.8.8=%v private=%v category-ru=%v", *result.IPCodes, *result.SourceIPCodes, result.Sites)
}
