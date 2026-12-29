package service

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const HappRoutingSetting = "subHappRouting"

var errHappRouting = errors.New("invalid Happ routing profile")

// Happ uses PascalCase keys and string flags. Only the inner profile is public.
type HappProfile struct {
	Name, GlobalProxy, RouteOrder                                   string
	RemoteDNSType                                                   string  `json:"RemoteDNSType,omitempty"`
	RemoteDNSDomain                                                 *string `json:"RemoteDNSDomain,omitempty"`
	RemoteDNSIP                                                     string  `json:"RemoteDNSIP,omitempty"`
	DomesticDNSType                                                 string  `json:"DomesticDNSType,omitempty"`
	DomesticDNSDomain                                               *string `json:"DomesticDNSDomain,omitempty"`
	DomesticDNSIP                                                   string  `json:"DomesticDNSIP,omitempty"`
	Geoipurl                                                        string  `json:"Geoipurl,omitempty"`
	Geositeurl                                                      string  `json:"Geositeurl,omitempty"`
	LastUpdated                                                     string  `json:"LastUpdated,omitempty"`
	DnsHosts                                                        map[string]string
	DirectSites, DirectIp, ProxySites, ProxyIp, BlockSites, BlockIp []string
	DomainStrategy, FakeDNS, UseChunkFiles                          string
}

type happRouting struct {
	Enabled bool        `json:"enabled"`
	Profile HappProfile `json:"profile"`
}

func parseHappRouting(raw string) (happRouting, error) {
	var r happRouting
	if raw == "" {
		return r, nil
	}
	if len(raw) > 65536 || !utf8.ValidString(raw) {
		return r, errHappRouting
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || !r.Profile.valid() {
		return happRouting{}, errHappRouting
	}
	return r, nil
}

func (s *SettingService) PublishedHappProfile() *HappProfile {
	raw, err := s.getString(HappRoutingSetting)
	if err != nil {
		return nil
	}
	r, err := parseHappRouting(raw)
	if err != nil || !r.Enabled {
		return nil
	}
	return &r.Profile
}

func (p *HappProfile) valid() bool {
	if strings.TrimSpace(p.Name) == "" || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 {
		return false
	}
	for _, flag := range []string{p.GlobalProxy, p.FakeDNS, p.UseChunkFiles} {
		if flag != "true" && flag != "false" {
			return false
		}
	}
	order := strings.Split(p.RouteOrder, "-")
	slices.Sort(order)
	if strings.Join(order, "-") != "block-direct-proxy" || !slices.Contains([]string{"IPIfNonMatch", "IPOnDemand", "AsIs"}, p.DomainStrategy) {
		return false
	}
	return p.validDNS() && p.validGeo() && p.validRules()
}

func happURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(value, " \t\r\n\\")
}

func happIP(value string) bool {
	ip, err := netip.ParseAddr(value)
	return err == nil && ip.Zone() == ""
}

func happResolver(kind string, address *string, ip string) bool {
	var domain string
	if address != nil {
		domain = *address
	}
	if kind == "" {
		return ip == "" && domain == ""
	}
	return happIP(ip) && ((kind == "DoU" && domain == "") || (kind == "DoH" && happURL(domain)))
}

func (p *HappProfile) validDNS() bool {
	if p.DnsHosts == nil {
		return false
	}
	for host, address := range p.DnsHosts {
		if host == "" || strings.ContainsAny(host, " /:\t\r\n") || !happIP(address) {
			return false
		}
	}
	return happResolver(p.RemoteDNSType, p.RemoteDNSDomain, p.RemoteDNSIP) &&
		happResolver(p.DomesticDNSType, p.DomesticDNSDomain, p.DomesticDNSIP)
}

func (p *HappProfile) validGeo() bool {
	if p.LastUpdated != "" {
		if _, err := strconv.ParseUint(p.LastUpdated, 10, 63); err != nil {
			return false
		}
	}
	return (p.Geoipurl == "" || happURL(p.Geoipurl)) && (p.Geositeurl == "" || happURL(p.Geositeurl))
}

func happEntry(value string, sites bool) bool {
	if value == "" || strings.ContainsAny(value, " \r\n\t") {
		return false
	}
	prefix, tag, qualified := strings.Cut(value, ":")
	if sites {
		if !qualified {
			return strings.Contains(value, ".") && !strings.Contains(value, "/") && !happIP(value)
		}
		return (prefix == "geosite" || prefix == "domain" || prefix == "full") && tag != "" && !strings.ContainsAny(tag, "/:") || happURL(value)
	}
	if prefix == "geoip" {
		return tag != "" && !strings.ContainsAny(tag, "/:")
	}
	_, err := netip.ParsePrefix(value)
	return err == nil || happIP(value)
}

func (p *HappProfile) validRules() bool {
	for _, list := range [][]string{p.DirectSites, p.ProxySites, p.BlockSites} {
		if list == nil || slices.ContainsFunc(list, func(v string) bool { return !happEntry(v, true) }) {
			return false
		}
	}
	for _, list := range [][]string{p.DirectIp, p.ProxyIp, p.BlockIp} {
		if list == nil || slices.ContainsFunc(list, func(v string) bool { return !happEntry(v, false) }) {
			return false
		}
	}
	return true
}
