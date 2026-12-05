package sub

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/oschwald/maxminddb-golang"
	"google.golang.org/protobuf/encoding/protowire"
)

// Optional administrator-installed, trusted local data only. No path, URL,
// network, DNS or process execution can be supplied by an API caller.
const geoDataLimit = 64 << 20

type ClashGeoResult struct {
	IPCodes       *[]string       `json:"ipCodes,omitempty"`
	SourceIPCodes *[]string       `json:"sourceIPCodes,omitempty"`
	Sites         map[string]bool `json:"sites"`
	IPAvailable   bool            `json:"ipAvailable"`
	SiteAvailable bool            `json:"siteAvailable"`
}

type offlineGeoData struct {
	mmdb  *maxminddb.Reader
	sites map[string][]byte
}

var localGeoOnce sync.Once
var localGeo offlineGeoData

func loadTrustedGeoFile(path string) ([]byte, error) {
	// Configured directory is trusted by the administrator, but still limit I/O.
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > geoDataLimit {
		return nil, fmt.Errorf("invalid geodata file")
	}
	data, err := io.ReadAll(io.LimitReader(f, geoDataLimit+1))
	if err != nil || len(data) > geoDataLimit {
		return nil, fmt.Errorf("geodata read failed")
	}
	return data, nil
}

// walkWire iterates bounded protobuf fields; malformed data fails closed.
func walkWire(data []byte, visit func(protowire.Number, protowire.Type, []byte, uint64) error) error {
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return protowire.ParseError(n)
		}
		data = data[n:]
		var raw []byte
		var v uint64
		switch typ {
		case protowire.BytesType:
			raw, n = protowire.ConsumeBytes(data)
		case protowire.VarintType:
			v, n = protowire.ConsumeVarint(data)
		default:
			n = protowire.ConsumeFieldValue(num, typ, data)
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		if err := visit(num, typ, raw, v); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}
func parseGeoSites(data []byte) (map[string][]byte, error) {
	sites := make(map[string][]byte)
	err := walkWire(data, func(num protowire.Number, typ protowire.Type, raw []byte, _ uint64) error {
		if num != 1 || typ != protowire.BytesType {
			return nil
		}
		name := ""
		err := walkWire(raw, func(n protowire.Number, t protowire.Type, b []byte, _ uint64) error {
			if n == 1 && t == protowire.BytesType {
				name = strings.ToLower(string(b))
			}
			return nil
		})
		if err != nil {
			return err
		}
		if name == "" || len(name) > 128 || len(sites) >= 10000 {
			return fmt.Errorf("invalid geosite category")
		}
		if _, exists := sites[name]; exists {
			return fmt.Errorf("duplicate geosite category")
		}
		sites[name] = raw
		return nil
	})
	if err != nil || len(sites) == 0 {
		return nil, fmt.Errorf("invalid geosite data")
	}
	return sites, nil
}
func (g *offlineGeoData) lookupIP(address string) *[]string {
	if g.mmdb == nil {
		return nil
	}
	parsed := net.ParseIP(address)
	if parsed == nil {
		return nil
	}
	switch g.mmdb.Metadata.DatabaseType {
	case "Meta-geoip0":
		return g.lookupMetaIP(parsed)
	case "sing-geoip":
		var code string
		if err := g.mmdb.Lookup(parsed, &code); err != nil {
			return nil
		}
		return geoCodeList(code)
	default:
		return g.lookupCountryIP(parsed)
	}
}
func geoCodeList(code string) *[]string {
	result := []string{}
	if code != "" {
		result = append(result, strings.ToLower(code))
	}
	return &result
}
func (g *offlineGeoData) lookupMetaIP(parsed net.IP) *[]string {
	var value any
	if err := g.mmdb.Lookup(parsed, &value); err != nil {
		return nil
	}
	switch record := value.(type) {
	case nil:
		return geoCodeList("")
	case string:
		return geoCodeList(record)
	case []any:
		result := []string{}
		for _, item := range record {
			code, ok := item.(string)
			if !ok {
				return nil
			}
			result = append(result, strings.ToLower(code))
		}
		return &result
	default:
		return nil
	}
}
func (g *offlineGeoData) lookupCountryIP(parsed net.IP) *[]string {
	kind := g.mmdb.Metadata.DatabaseType
	if !strings.Contains(kind, "Country") && !strings.Contains(kind, "City") {
		return nil
	}
	var record struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := g.mmdb.Lookup(parsed, &record); err != nil {
		return nil
	}
	return geoCodeList(record.Country.ISOCode)
}
func parseSiteDomain(data []byte) (uint64, string, error) {
	var kind uint64
	value := ""
	err := walkWire(data, func(field protowire.Number, typ protowire.Type, raw []byte, n uint64) error {
		if field == 1 && typ == protowire.VarintType {
			kind = n
		}
		if field == 2 && typ == protowire.BytesType {
			value = string(raw)
		}
		return nil
	})
	return kind, value, err
}
func matchSiteDomain(kind uint64, value, domain string) (bool, bool) {
	if value == "" || len(value) > 4096 {
		return false, false
	}
	switch kind {
	case 0:
		return strings.Contains(domain, strings.ToLower(value)), true
	case 1:
		re, err := regexp.Compile(value)
		if err != nil {
			return false, false
		}
		return re.MatchString(domain), true
	case 2:
		value = strings.ToLower(value)
		return domain == value || strings.HasSuffix(domain, "."+value), true
	case 3:
		return domain == strings.ToLower(value), true
	default:
		return false, false
	}
}

// Attributes and unsupported matchers remain unknown instead of false negatives.
func (g *offlineGeoData) matchSite(category, domain string) (bool, bool) {
	if strings.Contains(category, "@") {
		return false, false
	}
	raw, ok := g.sites[strings.ToLower(category)]
	if !ok || domain == "" {
		return false, false
	}
	matched, unknown := false, false
	err := walkWire(raw, func(n protowire.Number, t protowire.Type, data []byte, _ uint64) error {
		if matched || n != 2 || t != protowire.BytesType {
			return nil
		}
		kind, value, err := parseSiteDomain(data)
		if err != nil {
			return err
		}
		found, known := matchSiteDomain(kind, value, domain)
		matched = found
		unknown = unknown || !known
		return nil
	})
	if err != nil {
		return false, false
	}
	return matched, matched || !unknown
}
func loadOfflineGeo(dir string) offlineGeoData {
	var result offlineGeoData
	if dir == "" {
		return result
	}
	if raw, err := loadTrustedGeoFile(filepath.Join(dir, "geoip.metadb")); err == nil {
		result.mmdb, _ = maxminddb.FromBytes(raw)
	}
	if raw, err := loadTrustedGeoFile(filepath.Join(dir, "GeoSite.dat")); err == nil {
		result.sites, _ = parseGeoSites(raw)
	}
	return result
}
func (g *offlineGeoData) lookup(ip, sourceIP, domain string, sites []string) ClashGeoResult {
	result := ClashGeoResult{IPAvailable: g.mmdb != nil, SiteAvailable: g.sites != nil, Sites: map[string]bool{}}
	result.IPCodes = g.lookupIP(ip)
	result.SourceIPCodes = g.lookupIP(sourceIP)
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	for _, site := range sites {
		if match, known := g.matchSite(site, domain); known {
			result.Sites[strings.ToLower(site)] = match
		}
	}
	return result
}
func LookupClashGeo(ip, sourceIP, domain string, sites []string) ClashGeoResult {
	localGeoOnce.Do(func() { localGeo = loadOfflineGeo(os.Getenv("SUI_CLASH_GEODATA_DIR")) })
	return localGeo.lookup(ip, sourceIP, domain, sites)
}
