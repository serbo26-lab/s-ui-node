package warp

import (
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"unicode"
)

// A missing field is an edit from an older client. An explicit empty string clears it.
type InitialPackets struct {
	I2 *string `json:"i2,omitempty"`
	I3 *string `json:"i3,omitempty"`
	I4 *string `json:"i4,omitempty"`
	I5 *string `json:"i5,omitempty"`
}

func (p InitialPackets) fields() [4]*string {
	return [4]*string{p.I2, p.I3, p.I4, p.I5}
}

func (p *InitialPackets) merge(old InitialPackets) {
	p.I2 = packetValue(p.I2, old.I2)
	p.I3 = packetValue(p.I3, old.I3)
	p.I4 = packetValue(p.I4, old.I4)
	p.I5 = packetValue(p.I5, old.I5)
}

func packetValue(input, previous *string) *string {
	if input == nil {
		return previous
	}
	value := strings.TrimFunc(*input, func(r rune) bool {
		return unicode.IsSpace(r) && !packetControl(r)
	})
	if value == "" {
		return nil
	}
	return &value
}

func packetControl(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

func (o Options) version3() bool {
	return o.Timings || (o.Extensions && (o.RandomTrailers || o.DisableCookies))
}

func (o Options) validatePackets() error {
	gap := false
	for i, packet := range o.InitialPackets.fields() {
		if packet == nil || *packet == "" {
			gap = true
			continue
		}
		key := "i" + strconv.Itoa(i+2)
		if strings.IndexFunc(*packet, packetControl) >= 0 || o.Initial && !validPacket(*packet) {
			return errors.New("warp_packet_" + key)
		}
		if o.Initial && gap && !o.version3() {
			return errors.New("warp_packet_gap_" + key)
		}
	}
	return nil
}

func validPacket(value string) bool {
	const maxBytes = 1350
	body, ok := strings.CutSuffix(value, ">")
	if !ok {
		return false
	}
	if data, fixed := strings.CutPrefix(body, "<b 0x"); fixed {
		if len(data) == 0 || len(data) > 2*maxBytes {
			return false
		}
		_, err := hex.DecodeString(data)
		return err == nil
	}
	size, random := strings.CutPrefix(body, "<r ")
	n, err := strconv.ParseUint(size, 10, 16)
	return random && err == nil && n > 0 && n <= maxBytes
}

func (p InitialPackets) export(options map[string]any) {
	for index, value := range p.fields() {
		if value != nil && *value != "" {
			options["i"+strconv.Itoa(index+2)] = *value
		}
	}
}
