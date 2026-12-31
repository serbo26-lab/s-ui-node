package warp

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gorm.io/gorm"
)

type Credentials struct {
	DeviceID   string `json:"device_id"`
	Token      string `json:"access_token"`
	License    string `json:"license_key"`
	PrivateKey string `json:"private_key"`
	IPv4       string `json:"ip"`
	IPv6       string `json:"ipv6"`
	PeerKey    string `json:"peer_key"`
	Reserved   []int  `json:"reserved"`
	Host       string `json:"host"`
	Port       uint16 `json:"port"`
}

func (c Credentials) Valid() bool {
	if c.DeviceID == "" || c.Token == "" || c.License == "" || c.Host == "" || c.Port == 0 || len(c.Reserved) != 3 {
		return false
	}
	for _, b := range c.Reserved {
		if b < 0 || b > 255 {
			return false
		}
	}
	for _, value := range []string{c.PrivateKey, c.PeerKey} {
		key, err := wgtypes.ParseKey(value)
		if err != nil || key == (wgtypes.Key{}) {
			return false
		}
	}
	ip4, _ := netip.ParseAddr(c.IPv4)
	ip6, _ := netip.ParseAddr(c.IPv6)
	return ip4.Is4() && ip6.Is6() && !ip6.Is4In6() && ip6.Zone() == ""
}

func (o Options) proxy(name string, c Credentials) (map[string]any, error) {
	dns, err := o.dns()
	if err != nil {
		return nil, err
	}
	allowed := []string{"0.0.0.0/0"}
	p := map[string]any{"name": name, "type": "wireguard", "server": o.Server, "port": o.Port, "ip": c.IPv4,
		"private-key": c.PrivateKey, "public-key": c.PeerKey, "reserved": c.Reserved, "udp": o.UDP, "mtu": o.MTU,
		"remote-dns-resolve": o.RemoteDNS, "dns": dns}
	if o.IPv6 {
		allowed = append(allowed, "::/0")
		p["ipv6"] = c.IPv6
	}
	p["allowed-ips"] = allowed
	if o.Persistent {
		p["persistent-keepalive"] = o.Keepalive
	}
	if _, err := netip.ParseAddr(o.Server); err != nil && o.RefreshIPAfter > 0 {
		p["refresh-server-ip-interval"] = o.RefreshIPAfter
	}
	if awg := o.awg(); len(awg) > 0 {
		p["amnezia-wg-option"] = awg
	}
	return p, nil
}

// The existing JSON record remains readable as Credentials. Only the
// non-secret revision is copied to status, never the stored data.
type registrationData struct {
	Credentials
	Revision string `json:"retry_revision,omitempty"`
}

type Entry struct {
	model.WarpRegistration
	Published bool   `json:"published"`
	Uncertain bool   `json:"uncertain,omitempty"`
	Revision  string `json:"revision,omitempty"`
}

type Status struct {
	Policy
	Assigned   []uint  `json:"assigned"`
	Busy       []uint  `json:"busy"`
	Removed    []uint  `json:"removed,omitempty"`
	Entries    []Entry `json:"entries"`
	RetryAfter int64   `json:"retry_after,omitempty"`
}

func decode(row model.WarpRegistration) (Credentials, bool) {
	var c Credentials
	ok := row.Action == "" && row.Error == "" && json.Unmarshal(row.Data, &c) == nil && c.Valid()
	return c, ok
}

func status(db *gorm.DB, client model.Client, assigned []model.WarpAssignment) (Status, error) {
	policy, err := EffectivePolicy(db, client)
	if err != nil {
		return Status{}, err
	}
	s := Status{Policy: policy, Assigned: []uint{}, Busy: []uint{}, Entries: []Entry{}}
	active := map[uint]bool{}
	for _, a := range assigned {
		active[a.ProfileID] = true
		s.Assigned = append(s.Assigned, a.ProfileID)
		if a.Cursor > 0 || a.Manual {
			s.Busy = append(s.Busy, a.ProfileID)
		}
	}
	var rows []model.WarpRegistration
	err = db.Where("client_id = ? AND owner_created = ?", client.Id, client.CreatedAt).Order("profile_id, number").Find(&rows).Error
	if err != nil {
		return Status{}, err
	}
	counts := map[uint]uint32{}
	for _, row := range rows {
		if row.Error == removedSlot && row.Action == "" {
			s.Removed = append(s.Removed, row.ProfileID)
			continue
		}
		entry := registrationSummary(row)
		enabled := active[row.ProfileID] && entry.Action == "" && entry.Error == "" && (s.Limit == 0 || counts[row.ProfileID] < s.Limit)
		if enabled {
			counts[row.ProfileID]++
		}
		entry.Published = enabled
		s.Entries = append(s.Entries, entry)
	}
	return s, nil
}

// Classify a checkpoint before hiding the internal rejection marker.
func registrationSummary(row model.WarpRegistration) Entry {
	e := Entry{WarpRegistration: row}
	if row.Action != "" {
		e.Error = ""
		return e
	}
	switch row.Error {
	case registrationRejected:
		e.Error = "registration"
	case "":
		if c, ok := decode(row); ok {
			e.Revision = identityRevision(c.DeviceID)
		} else {
			e.Error = "invalid"
		}
	}
	if e.Error != "" {
		var data registrationData
		if json.Unmarshal(row.Data, &data) == nil {
			e.Revision = data.Revision
			e.Uncertain = data.unconfirmed(row.Error)
		}
	}
	return e
}

func ReadStatus(db *gorm.DB, id uint) (Status, error) {
	var client model.Client
	if err := db.First(&client, id).Error; err != nil {
		return Status{}, err
	}
	var a []model.WarpAssignment
	if err := db.Where("client_id = ?", id).Find(&a).Error; err != nil {
		return Status{}, err
	}
	s, err := status(db, client, a)
	if err != nil {
		return Status{}, err
	}
	// Only the administrator needs the queue deadline. Subscription reads
	// stay independent of the provider's availability and queue state.
	var limited *RateLimitError
	if err := providerBackoff(db); errors.As(err, &limited) {
		s.RetryAfter = limited.Until.UnixMilli()
	} else if err != nil {
		return Status{}, err
	}
	return s, nil
}

func Detail(db *gorm.DB, clientID, profileID, number uint) (*Credentials, error) {
	var row model.WarpRegistration
	err := db.Where(byPair, clientID, profileID).Where("number = ? AND owner_created = (SELECT created_at FROM clients WHERE id = ?)", number, clientID).First(&row).Error
	if err != nil {
		return nil, err
	}
	c, ok := decode(row)
	if !ok {
		return nil, errors.New("warp_registration")
	}
	return &c, nil
}

type Tunnel struct {
	ClashRecovery bool `json:"-" yaml:"-"`
	Slot          uint `json:"-" yaml:"-"`
	ProfileID     uint `json:"-"`
	Name          string
	ChainLabel    string `json:"-" yaml:"-"`
	Proxy         map[string]any
	Nodes         []uint
	Inbounds      []uint
}

// Subscription only reads committed data. It never schedules a registration.
func Subscription(db *gorm.DB, client model.Client) ([]Tunnel, error) {
	return subscription(db, client, false)
}

// SubscriptionForClash includes the optional Mihomo packet expressions.
func SubscriptionForClash(db *gorm.DB, client model.Client) ([]Tunnel, error) {
	return subscription(db, client, true)
}

func subscription(db *gorm.DB, client model.Client, forClash bool) ([]Tunnel, error) {
	if !client.HasAccessAt(time.Now().Unix()) {
		return nil, nil
	}
	var assigned []model.WarpAssignment
	if err := db.Where("client_id = ?", client.Id).Order("profile_id").Find(&assigned).Error; err != nil || len(assigned) == 0 {
		return nil, err
	}
	s, err := status(db, client, assigned)
	if err != nil {
		return nil, err
	}
	var tunnels []Tunnel
	for _, a := range assigned {
		batch, err := profileTunnels(db, a.ProfileID, s, forClash)
		if err != nil {
			return nil, err
		}
		tunnels = append(tunnels, batch...)
	}
	return tunnels, nil
}

func profileTunnels(db *gorm.DB, id uint, status Status, forClash bool) ([]Tunnel, error) {
	var profile model.WarpProfile
	if err := db.Where("id = ?", id).Find(&profile).Error; err != nil {
		return nil, err
	}
	var o Options
	if profile.ID == 0 || json.Unmarshal(profile.Options, &o) != nil {
		return nil, nil
	}
	if !forClash {
		o.InitialPackets = InitialPackets{}
		o.useQUICInitial()
	}
	if o.validate() != nil {
		return nil, nil
	}
	var nodes []uint
	if err := db.Model(&model.WarpChain{}).Where("profile_id = ?", id).Pluck("node_id", &nodes).Error; err != nil {
		return nil, err
	}
	var inbounds []uint
	if err := db.Model(&model.WarpInboundChain{}).Where("profile_id = ?", id).Pluck("inbound_id", &inbounds).Error; err != nil {
		return nil, err
	}
	var tunnels []Tunnel
	for _, r := range status.Entries {
		if !r.Published || r.ProfileID != profile.ID {
			continue
		}
		c, ok := decode(r.WarpRegistration)
		if !ok {
			continue
		}
		name := profile.Tag + " #" + strconv.FormatUint(uint64(r.Number), 10)
		proxy, err := o.proxy(name, c)
		if err != nil {
			return nil, err
		}
		tunnel := Tunnel{ProfileID: profile.ID, Slot: r.Number, Name: name, Proxy: proxy, Nodes: nodes, Inbounds: inbounds}
		tunnel.ClashRecovery = forClash && o.ClashRecovery != nil && *o.ClashRecovery
		// The dialer keeps its slot even if a single-slot chain only needs the profile tag.
		if status.Limit == 1 {
			tunnel.ChainLabel = profile.Tag
		}
		tunnels = append(tunnels, tunnel)
	}
	return tunnels, nil
}
