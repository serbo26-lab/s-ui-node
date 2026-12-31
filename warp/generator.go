package warp

import (
	"errors"
	"reflect"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
)

// InitialGenerator is editor metadata. Older subscription readers consume
// the compiled manual I1 without needing to understand this object.
type InitialGenerator struct {
	Kind     string `json:"kind"`
	Domain   string `json:"domain,omitempty"`
	Query    string `json:"query,omitempty"`
	UDPSize  int    `json:"udp_size,omitempty"`
	Priority int64  `json:"priority,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	AutoIDs  *bool  `json:"auto_ids,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Tag      string `json:"tag,omitempty"`
	CallID   string `json:"call_id,omitempty"`
}

const (
	ednsKind        = "dns_edns0"
	priorityKind    = "stun_priority"
	fingerprintKind = "stun_fingerprint"
	sipKind         = "sip_options"
)

var (
	numericName    = regexp.MustCompile(`^[0-9.]+$`)
	errConflict    = errors.New("warp_generator_conflict")
	errAction      = errors.New("warp_generator_action")
	errUnsupported = errors.New("warp_generator_unsupported")
)

func InitialGenerators() []string {
	return []string{ednsKind, priorityKind, fingerprintKind, sipKind}
}

func (p *Profile) applyGenerator(old Options) error {
	o := &p.Options
	switch p.GeneratorAction {
	case "":
		return o.keepGenerator(old)
	case "clear":
		if old.Generator == nil || o.Generator != nil || o.I1Mode == "" || !o.Initial {
			return errAction
		}
		return nil
	case "set", "regenerate":
		if !o.Initial || o.I1Mode != manualMode || p.RegenerateI1 || o.CustomInitial {
			return errAction
		}
		return o.compileGenerator(old, p.GeneratorAction == "regenerate")
	default:
		return errAction
	}
}

func (o *Options) keepGenerator(old Options) error {
	if old.Generator == nil {
		if o.Generator != nil {
			return errAction
		}
		return nil
	}
	// A legacy editor can echo the manual value or omit it, but cannot
	// silently replace the recipe when changing an unrelated setting.
	if o.Generator != nil && !reflect.DeepEqual(old.Generator, o.Generator) {
		return errConflict
	}
	if o.CustomInitial || (o.I1Mode != "" && o.I1Mode != manualMode) || (o.I1 != "" && o.I1 != old.I1) {
		return errConflict
	}
	o.Generator, o.InitialChoice, o.I1, o.Domain = old.Generator, old.InitialChoice, old.I1, old.Domain
	return nil
}

func (o *Options) compileGenerator(old Options, renew bool) error {
	g := o.Generator
	if g == nil && renew {
		g = old.Generator
	}
	if g == nil {
		return errAction
	}
	if err := g.validate(); err != nil {
		return err
	}
	same := reflect.DeepEqual(g, old.Generator)
	if renew && (!same || !g.canRenew()) {
		return errAction
	}
	o.Generator, o.InitialChoice, o.Domain = g, InitialChoice{I1Mode: manualMode}, ""
	if same && !renew && old.I1 != "" {
		o.I1 = old.I1
		return nil
	}
	expr, err := g.expression()
	if err != nil {
		return err
	}
	if !validInitial(expr, o.randomLimit()) {
		return errors.New("warp_initial_too_large")
	}
	o.I1 = expr
	return nil
}

func (g InitialGenerator) canRenew() bool {
	return g.Kind == fingerprintKind || (g.Kind == sipKind && g.AutoIDs != nil && *g.AutoIDs)
}

func (g *InitialGenerator) validate() error {
	allowed := InitialGenerator{Kind: g.Kind}
	switch g.Kind {
	case ednsKind:
		if g.UDPSize < 512 || g.UDPSize > 65535 {
			return errors.New("warp_edns_size")
		}
		if g.Query != "A" && g.Query != "AAAA" {
			return errors.New("warp_initial_query")
		}
		allowed.Domain, allowed.Query, allowed.UDPSize = g.Domain, g.Query, g.UDPSize
	case priorityKind:
		if g.Priority < 1 || g.Priority > 2147483647 {
			return errors.New("warp_stun_priority")
		}
		allowed.Priority = g.Priority
	case fingerprintKind:
		// The fingerprint is computed over the complete generated transaction.
	case sipKind:
		if err := g.sipFields(&allowed); err != nil {
			return err
		}
	default:
		return errUnsupported
	}
	if *g != allowed {
		return errConflict
	}
	return g.normalizeNames()
}

func (g *InitialGenerator) normalizeNames() error {
	switch g.Kind {
	case ednsKind:
		return normalizeName(&g.Domain, "warp_domain")
	case sipKind:
		if err := normalizeName(&g.Domain, "warp_sip_domain"); err != nil {
			return err
		}
		return normalizeName(&g.Host, "warp_sip_host")
	}
	return nil
}

func normalizeName(value *string, code string) error {
	name, err := idna.Lookup.ToASCII(strings.TrimSpace(*value))
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if err != nil || strings.IndexFunc(*value, packetControl) >= 0 || !validDomain(name) || numericName.MatchString(name) {
		return errors.New(code)
	}
	*value = name
	return nil
}
