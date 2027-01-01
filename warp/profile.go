// Package warp manages client-only WARP profiles and their Clash projection.
package warp

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type Options struct {
	Server         string            `json:"server"`
	Port           uint16            `json:"port"`
	IPv6           bool              `json:"ipv6"`
	UDP            bool              `json:"udp"`
	MTU            int               `json:"mtu"`
	RemoteDNS      bool              `json:"remote_dns"`
	DNSMode        string            `json:"dns_mode"`
	CustomDNS      []string          `json:"custom_dns"`
	Persistent     bool              `json:"persistent"`
	RefreshIPAfter uint16            `json:"refresh_server_ip_interval"`
	ClashRecovery  *bool             `json:"clash_recovery,omitempty"`
	Keepalive      uint16            `json:"keepalive"`
	Noise          bool              `json:"noise"`
	JC             int               `json:"jc"`
	JMin           int               `json:"jmin"`
	JMax           int               `json:"jmax"`
	Initial        bool              `json:"initial"`
	CustomInitial  bool              `json:"custom_initial"`
	Domain         string            `json:"domain"`
	I1             string            `json:"i1,omitempty"`
	Timings        bool              `json:"timings"`
	Ranges         map[string]string `json:"ranges"`
	Extensions     bool              `json:"extensions"`
	RandomTrailers bool              `json:"random_trailers"`
	DisableCookies bool              `json:"disable_cookies"`
	InitialPackets
	InitialChoice
	Generator *InitialGenerator `json:"i1_generator,omitempty"`
}

// Keep Consumer endpoints, the recovery probe and resolver presets in one catalog shared
// by the API, validation and subscription export.
//
//go:embed presets.json
var catalog []byte

var presets struct {
	Servers          []string
	DNS              map[string][]string
	RecoveryCheckURL string `json:"recovery_check_url"`
}

var defaultResolvers []string

func init() {
	if json.Unmarshal(catalog, &presets) != nil || len(presets.Servers) == 0 || len(presets.DNS["google"]) == 0 || presets.RecoveryCheckURL == "" {
		panic("invalid embedded WARP presets")
	}
	// Start new profiles with editable IPv4 resolvers. The named Google
	// preset still includes IPv6 resolvers on dual-stack profiles.
	var err error
	defaultResolvers, err = (Options{DNSMode: "google", RemoteDNS: true, IPv6: false}).dns()
	if err != nil {
		panic("invalid embedded WARP resolvers")
	}
}

func Servers() []string { return slices.Clone(presets.Servers) }

// RecoveryCheckURL is a fixed HTTPS probe for Mihomo. A literal address keeps
// a client-side DNS failure from making both copies appear unreachable.
func RecoveryCheckURL() string { return presets.RecoveryCheckURL }

func Defaults() Options {
	return Options{Server: presets.Servers[0], Port: 2408, IPv6: true, UDP: true, MTU: 1280, RemoteDNS: true, DNSMode: "custom", CustomDNS: slices.Clone(defaultResolvers), Persistent: true, Keepalive: 25, RefreshIPAfter: 30,
		ClashRecovery: new(false),
		Noise:         true, JC: 12, JMin: 24, JMax: 1250, Initial: true, Timings: true, Extensions: true, DisableCookies: true,
		InitialPackets: InitialPackets{
			I2: new("<b 0x0102030405060708>"),
			I3: new("<b 0x3e3f404142434445>"),
			I4: new("<b 0x7b7c7d7e7f808182>"),
			I5: new("<b 0xb8b9babbbcbdbebf>"),
		},
		Ranges: map[string]string{"content-padding-addition": "27-97", "rekey-after-time": "116-131", "rekey-timeout": "6-9", "reject-after-time": "171-196", "keepalive-timeout": "9-16", "max-handshake-attempts": "18-26"}}
}

func (o Options) dns() ([]string, error) {
	values, ok := presets.DNS[o.DNSMode]
	if o.DNSMode == "custom" {
		values = o.CustomDNS
	} else if !ok {
		return nil, errors.New("warp_dns")
	}
	result := []string{}
	for _, value := range values {
		addr, err := netip.ParseAddr(strings.TrimSpace(value))
		if err != nil || addr.Zone() != "" {
			return nil, errors.New("warp_dns")
		}
		if o.IPv6 || addr.Is4() {
			result = append(result, addr.String())
		}
	}
	if o.RemoteDNS && len(result) == 0 {
		return nil, errors.New("warp_dns")
	}
	return result, nil
}

func validRange(value string) bool {
	a, b, ok := strings.Cut(value, "-")
	low, e1 := strconv.ParseUint(a, 10, 31)
	high, e2 := strconv.ParseUint(b, 10, 31)
	return ok && e1 == nil && e2 == nil && low <= high
}

func (o Options) validate() error {
	// Consumer WARP only. Do not mix in One or MASQUE fallback endpoints.
	if !slices.Contains(presets.Servers, o.Server) || !slices.Contains([]uint16{2408, 500, 1701, 4500}, o.Port) {
		return errors.New("warp_endpoint")
	}
	if o.MTU < 576 || o.MTU > 9000 || (o.IPv6 && o.MTU < 1280) {
		return errors.New("warp_mtu")
	}
	if o.Persistent && o.Keepalive == 0 {
		return errors.New("warp_keepalive")
	}
	if _, err := o.dns(); err != nil {
		return err
	}
	if o.Noise && (o.JC < 0 || o.JC > 2147483647 || o.JMin < 0 || o.JMax < o.JMin || o.JMax > 65507) {
		return errors.New("warp_noise")
	}
	if o.Initial && o.CustomInitial && !validDomain(o.Domain) {
		return errors.New("warp_domain")
	}
	if err := o.validatePackets(); err != nil {
		return err
	}
	if o.Timings {
		return o.validateRanges()
	}
	return nil
}

func (o Options) validateRanges() error {
	keys := Defaults().Ranges
	if len(o.Ranges) != len(keys) {
		return errors.New("warp_range")
	}
	for k, value := range o.Ranges {
		if _, known := keys[k]; !known || (value != "" && !validRange(value)) {
			return errors.New("warp_range")
		}
	}
	return nil
}

func (o *Options) prepareForSave(previous Options, regenerate bool) error {
	if o.ClashRecovery == nil {
		o.ClashRecovery = previous.ClashRecovery
	}
	o.InitialPackets.merge(previous.InitialPackets)
	o.Server = strings.ToLower(strings.TrimSpace(o.Server))
	o.Domain = strings.ToLower(o.Domain)
	if err := o.selectInitial(previous); err != nil {
		return err
	}
	for i, d := range o.CustomDNS {
		o.CustomDNS[i] = strings.TrimSpace(d)
	}
	if err := o.validate(); err != nil {
		return err
	}
	return o.prepareInitial(previous, regenerate)
}

func (o Options) awg() map[string]any {
	v := map[string]any{}
	if o.Noise {
		v["jc"], v["jmin"], v["jmax"] = o.JC, o.JMin, o.JMax
	}
	if o.Initial {
		v["i1"] = o.I1
		o.InitialPackets.export(v)
	}
	if o.version3() {
		v["version"] = 3
	}
	if o.Timings {
		for k, r := range o.Ranges {
			if r != "" {
				v[k] = r
			}
		}
	}
	if o.Extensions {
		if o.RandomTrailers {
			v["random-trailers"] = true
		}
		if o.DisableCookies {
			v["disable-cookies"] = true
		}
	}
	return v
}

type Profile struct {
	ID              uint    `json:"id"`
	Tag             string  `json:"tag"`
	Options         Options `json:"options"`
	RegenerateI1    bool    `json:"regenerate_i1,omitempty"`
	GeneratorAction string  `json:"i1_generator_action,omitempty"`
}

func SaveProfile(tx *gorm.DB, p Profile) error {
	tag := strings.TrimSpace(p.Tag)
	if tag == "" || strings.ContainsAny(tag, "\r\n\x00") {
		return errors.New("warp_tag")
	}
	var count int64
	for _, m := range []any{&model.Endpoint{}, &model.WarpProfile{}} {
		q := tx.Model(m).Where("tag = ?", tag)
		if _, ok := m.(*model.WarpProfile); ok {
			q = q.Where("id <> ?", p.ID)
		}
		if err := q.Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errors.New("warp_tag")
		}
	}
	var old Options
	if p.ID != 0 {
		var row model.WarpProfile
		if err := tx.First(&row, p.ID).Error; err != nil {
			return err
		}
		if err := json.Unmarshal(row.Options, &old); err != nil {
			return err
		}
	}
	if err := p.applyGenerator(old); err != nil {
		return err
	}
	if err := p.Options.prepareForSave(old, p.RegenerateI1); err != nil {
		return err
	}
	raw, err := json.Marshal(p.Options)
	if err != nil {
		return err
	}
	return tx.Save(&model.WarpProfile{ID: p.ID, Tag: tag, Options: raw}).Error
}

func DeleteProfile(tx *gorm.DB, id uint) error {
	if id == 0 {
		return errors.New("warp_profile")
	}
	if err := GuardShadowrocketRemoval(tx, ShadowrocketTarget{ProfileID: id}); err != nil {
		return err
	}
	for _, m := range []any{&model.WarpAssignment{}, &model.WarpChain{}, &model.WarpInboundChain{}} {
		if err := tx.Where("profile_id = ?", id).Delete(m).Error; err != nil {
			return err
		}
	}
	return tx.Delete(&model.WarpProfile{}, id).Error
}
