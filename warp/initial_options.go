package warp

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/miekg/dns"
	"golang.org/x/net/idna"
)

// Existing profiles use custom_initial and domain for the two QUIC modes.
// Only the resulting I1 expression is part of the Mihomo configuration.
type InitialChoice struct {
	// Keep the previous custom QUIC for clients without Mihomo template support.
	SavedQUIC       string `json:"saved_quic,omitempty"`
	SavedQUICDomain string `json:"saved_quic_domain,omitempty"`
	I1Mode          string `json:"i1_mode,omitempty"`
	I1Query         string `json:"i1_query,omitempty"`
	I1Software      string `json:"i1_software,omitempty"`
	I1Size          int    `json:"i1_size,omitempty"`
}

const (
	dnsMode    = "dns"
	stunMode   = "stun"
	manualMode = "manual"
	randomMode = "random"
	hybridMode = "hybrid"
)

func (o Options) customQUIC() (string, string) {
	if o.CustomInitial {
		return o.Domain, o.I1
	}
	return o.SavedQUICDomain, o.SavedQUIC
}

func (o *Options) prepareManual(old Options) error {
	if strings.IndexFunc(o.I1, packetControl) < 0 && validInitial(strings.TrimSpace(o.I1), o.randomLimit()) {
		o.I1 = strings.TrimSpace(o.I1)
		return nil
	}
	if o.Initial {
		return errors.New("warp_initial_manual")
	}
	// The unfinished draft is hidden. Keep only the previous I1 settings.
	o.InitialChoice, o.CustomInitial, o.Domain, o.I1 = old.InitialChoice, old.CustomInitial, old.Domain, old.I1
	return nil
}

func (o *Options) selectInitial(old Options) error {
	switch o.I1Mode {
	case "":
		if old.I1Mode != "" && !o.CustomInitial {
			// Older editors do not send the mode. Keep the saved choice on unrelated edits.
			o.InitialChoice, o.Domain, o.I1 = old.InitialChoice, old.Domain, old.I1
		} else {
			o.InitialChoice = InitialChoice{}
		}
	case "standard", "quic":
		o.CustomInitial = o.I1Mode == "quic"
		o.InitialChoice = InitialChoice{}
	case dnsMode, stunMode, manualMode, randomMode, hybridMode:
		o.CustomInitial = false
		o.SavedQUICDomain, o.SavedQUIC = old.customQUIC()
	default:
		return errors.New("warp_initial_mode")
	}
	if o.I1Mode == manualMode {
		return o.prepareManual(old)
	}
	if o.Initial && (o.CustomInitial || o.I1Mode == dnsMode) {
		name, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimSpace(o.Domain), "."))
		if err != nil || !validDomain(name) {
			return errors.New("warp_domain")
		}
		o.Domain = strings.ToLower(name)
	}
	return nil
}

func (o *Options) useQUICInitial() {
	o.Generator = nil
	if o.I1Mode != "" {
		o.I1 = o.SavedQUIC
		if o.I1 == "" {
			o.I1 = strings.TrimSpace(standardInitial)
		}
		o.InitialChoice = InitialChoice{}
	}
}

func (o *Options) keepDisabledInitial(previous Options) {
	if o.I1Mode == manualMode {
		return
	}
	o.I1 = ""
	if o.CustomInitial {
		if domain, packet := previous.customQUIC(); o.Domain == domain {
			o.I1 = packet
		}
	} else if !previous.CustomInitial && previous.I1Mode == o.I1Mode && previous.Domain == o.Domain {
		o.I1 = previous.I1
	}
}

func (o *Options) prepareInitial(previous Options, regenerate bool) error {
	if !o.Initial {
		o.keepDisabledInitial(previous)
		return nil
	}
	if o.I1Mode != "" {
		packet, err := o.initialExpression()
		if err != nil {
			return err
		}
		o.I1 = packet
		return nil
	}
	if !o.CustomInitial {
		o.I1 = strings.TrimSpace(standardInitial)
		return nil
	}
	// Only an active custom QUIC accepts the one-shot regeneration flag.
	domain, packet := previous.customQUIC()
	if !regenerate && domain == o.Domain && packet != "" && packet != strings.TrimSpace(standardInitial) {
		o.I1 = packet
		return nil
	}
	value, err := makeInitial(o.Domain)
	o.I1 = value
	return err
}

func (o Options) initialExpression() (string, error) {
	switch o.I1Mode {
	case dnsMode:
		return dnsInitial(o.Domain, o.I1Query)
	case stunMode:
		return stunInitial(o.I1Software)
	case hybridMode:
		// 18-byte prefix and 1182 random bytes. Both blocks fit legacy AWG.
		// This is a header pattern, not a protected QUIC Initial.
		return "<b 0xc00000000108><r 8><b 0x0000449e><r 591><r 591>", nil
	case randomMode:
		if o.I1Size < 1 || o.I1Size > o.randomLimit() {
			return "", errors.New("warp_initial_size")
		}
		return "<r " + strconv.Itoa(o.I1Size) + ">", nil
	case manualMode:
		return o.I1, nil
	}
	return "", errors.New("warp_initial_mode")
}

func dnsInitial(name, kind string) (string, error) {
	return dnsQuestion(name, kind, 0)
}

func dnsQuestion(name, kind string, udpSize uint16) (string, error) {
	var qtype uint16
	switch kind {
	case "A":
		qtype = dns.TypeA
	case "AAAA":
		qtype = dns.TypeAAAA
	default:
		return "", errors.New("warp_initial_query")
	}
	var msg dns.Msg
	msg.SetQuestion(dns.Fqdn(name), qtype)
	if udpSize != 0 {
		msg.SetEdns0(udpSize, false)
	}
	wire, err := msg.Pack()
	if err != nil {
		return "", errors.New("warp_domain")
	}
	// The client supplies a fresh transaction ID in place of the first two bytes.
	return "<r 2><b 0x" + hex.EncodeToString(wire[2:]) + ">", nil
}

// RFC 8489 Binding Request, with an optional SOFTWARE attribute. STUN message
// length includes attribute padding while the attribute length excludes it.
func stunInitial(software string) (string, error) {
	if strings.IndexFunc(software, packetControl) >= 0 || utf8.RuneCountInString(software) > 127 {
		return "", errors.New("warp_initial_software")
	}
	if software == "" {
		return "<b 0x000100002112a442><r 12>", nil
	}
	attr := make([]byte, 4+((len(software)+3)&^3))
	binary.BigEndian.PutUint16(attr, 0x8022)
	binary.BigEndian.PutUint16(attr[2:], uint16(len(software)))
	copy(attr[4:], software)
	return fmt.Sprintf("<b 0x0001%04x2112a442><r 12><b 0x%x>", len(attr), attr), nil
}
