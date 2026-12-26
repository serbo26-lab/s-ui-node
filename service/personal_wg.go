package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/personalwg"
	"gorm.io/gorm"
)

var (
	errWGStorage  = errors.New("wgStorage")
	errWGConflict = errors.New("wgConflict")
	errWGRequest  = errors.New("wgRequest")
)

// Only the Shadowrocket generator receives Proxy. Admin APIs have their own
// allowlisted view, even when called with a full-privilege panel token.
type PersonalWGProxy struct {
	ID          uint           `json:"-"`
	Revision    string         `json:"-"`
	Proxy       map[string]any `json:"-"`
	fingerprint [sha256.Size]byte
}

type PersonalWGList struct {
	Owner     string           `json:"owner"`
	CreatedAt int64            `json:"createdAt"`
	Profiles  []PersonalWGInfo `json:"profiles"`
}

type PersonalWGInfo struct {
	ID         uint     `json:"id"`
	Revision   string   `json:"revision"`
	Name       string   `json:"name"`
	Endpoint   string   `json:"endpoint"`
	Addresses  []string `json:"addresses"`
	AllowedIPs []string `json:"allowedIPs"`
	DNS        []string `json:"dns"`
	MTU        *uint64  `json:"mtu,omitempty"`
	Keepalive  *uint64  `json:"keepalive,omitempty"`
	HasPSK     bool     `json:"hasPSK"`
	Options    []string `json:"options"`
}

func wgOwner(c *model.Client) string {
	data := fmt.Sprintf("%d/%d/%d/%q", c.Id, c.CreatedAt, c.NodeGeneration, c.Name)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
}

func wgQuery(db *gorm.DB, c *model.Client) *gorm.DB {
	return db.Where("client_id = ? AND client_created = ?", c.Id, c.CreatedAt)
}

func wgRows(db *gorm.DB, c *model.Client) ([]model.PersonalWGProfile, error) {
	if c == nil || c.Id == 0 {
		return nil, errWGRequest
	}
	var rows []model.PersonalWGProfile
	if err := wgQuery(db, c).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, errWGStorage
	}
	return rows, nil
}

func PersonalWGForClient(db *gorm.DB, c *model.Client) ([]PersonalWGProxy, error) {
	rows, err := wgRows(db, c)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	aead, err := database.StateCipher(false)
	if err != nil {
		return nil, errWGStorage
	}
	proxies := make([]PersonalWGProxy, 0, len(rows))
	for _, row := range rows {
		plain, e := database.OpenPersonalWG(aead, &row)
		if e != nil {
			return nil, errWGStorage
		}
		proxy, e := personalwg.Parse(row.Name, string(plain))
		clear(plain)
		if e != nil {
			return nil, errWGStorage
		}
		proxies = append(proxies, PersonalWGProxy{ID: row.ID, Revision: row.Revision, Proxy: proxy, fingerprint: sha256.Sum256(row.Sealed)})
	}
	return proxies, nil
}

// Recheck the entire owned set, including filtered records and empty sets.
// A credential can change independently of the client's edit revision.
func PersonalWGCurrent(db *gorm.DB, c *model.Client, snapshot []PersonalWGProxy) bool {
	if c == nil || c.Id == 0 {
		return false
	}
	// A disable may race with other policy checks after the first client
	// recheck. Read the owner and the complete profile set in one snapshot.
	if len(snapshot) > 0 {
		owner := db.Model(&model.Client{}).Select("1").
			Where("id = ? AND created_at = ? AND name = ? AND COALESCE(`group`, '') = ?", c.Id, c.CreatedAt, c.Name, c.Group).
			Where("node_generation = ? AND node_assignment_revision = ?", c.NodeGeneration, c.NodeAssignmentRevision).
			Where("enable = ? AND NOT "+model.ClientDepletedSQL, true, time.Now().Unix())
		db = db.Where("EXISTS (?)", owner)
	}
	rows, err := wgRows(db, c)
	if err != nil || len(rows) != len(snapshot) {
		return false
	}
	for i, row := range rows {
		p := snapshot[i]
		if p.ID != row.ID || p.Revision != row.Revision || p.Proxy["name"] != row.Name || sha256.Sum256(row.Sealed) != p.fingerprint {
			return false
		}
	}
	return true
}

func (p PersonalWGProxy) info() PersonalWGInfo {
	m := p.Proxy
	info := PersonalWGInfo{
		ID: p.ID, Revision: p.Revision, Name: m["name"].(string),
		Endpoint:   net.JoinHostPort(m["server"].(string), strconv.Itoa(m["port"].(int))),
		AllowedIPs: m["allowed-ips"].([]string),
		DNS:        []string{}, HasPSK: m["pre-shared-key"] != nil,
	}
	if ip, ok := m["ip"].(string); ok {
		info.Addresses = append(info.Addresses, ip+"/32")
	}
	if ip, ok := m["ipv6"].(string); ok {
		info.Addresses = append(info.Addresses, ip+"/128")
	}
	if dns, ok := m["dns"].([]string); ok {
		info.DNS = dns
	}
	if mtu, ok := m["mtu"].(uint64); ok {
		info.MTU = &mtu
	}
	if ka, ok := m["persistent-keepalive"].(uint64); ok {
		info.Keepalive = &ka
	}
	info.Options = wgOptions(m)
	return info
}

func wgOptions(m map[string]any) []string {
	options := []string{}
	for _, k := range []string{"udp", "remote-dns-resolve"} {
		if b, ok := m[k].(bool); ok {
			options = append(options, k+"="+strconv.FormatBool(b))
		}
	}
	if m["reserved"] != nil {
		options = append(options, "reserved")
	}
	if awg, ok := m["amnezia-wg-option"].(map[string]any); ok {
		for k, value := range awg {
			if flag, ok := value.(bool); ok {
				k += "=" + strconv.FormatBool(flag)
			} else if k == "version" {
				k = "version=3"
			}
			options = append(options, k)
		}
	}
	slices.Sort(options)
	return options
}

func wgList(tx *gorm.DB, c *model.Client) (PersonalWGList, error) {
	profiles, err := PersonalWGForClient(tx, c)
	if err != nil {
		return PersonalWGList{}, err
	}
	result := PersonalWGList{Owner: wgOwner(c), CreatedAt: c.CreatedAt, Profiles: make([]PersonalWGInfo, 0, len(profiles))}
	for _, p := range profiles {
		result.Profiles = append(result.Profiles, p.info())
	}
	return result, nil
}
