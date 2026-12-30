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
		if strings.IndexFunc(*packet, packetControl) >= 0 || o.Initial && !validPacket(*packet, o.randomLimit()) {
			return errors.New("warp_packet_" + key)
		}
		if o.Initial && gap && !o.version3() {
			return errors.New("warp_packet_gap_" + key)
		}
	}
	return nil
}

const (
	maxPacketBytes    = 1350
	legacyRandomLimit = 1000
)

func (o Options) randomLimit() int {
	if o.version3() {
		return maxPacketBytes
	}
	return legacyRandomLimit
}

func validPacket(value string, limit int) bool {
	if len(value) < 3 || value[0] != '<' || value[len(value)-1] != '>' {
		return false
	}
	tag, arg, _ := strings.Cut(value[1:len(value)-1], " ")
	return (tag == "b" || tag == "r") && tagSize(tag, arg, limit) > 0
}

func tagSize(tag, arg string, limit int) int {
	switch tag {
	case "b":
		data, ok := strings.CutPrefix(arg, "0x")
		if !ok || len(data) > 2*maxPacketBytes {
			return 0
		}
		if _, err := hex.DecodeString(data); err != nil {
			return 0
		}
		return len(data) / 2
	case "r", "rc", "rd":
		n, err := strconv.ParseUint(arg, 10, 16)
		if err == nil && int(n) <= limit {
			return int(n)
		}
	}
	return 0
}

func validInitial(value string, limit int) bool {
	total := 0
	timestamp := false
	for len(value) > 0 {
		if value[0] != '<' {
			return false
		}
		body, rest, ok := strings.Cut(value[1:], ">")
		if !ok {
			return false
		}
		size := 0
		if body == "t" && !timestamp {
			size, timestamp = 4, true
			if limit == legacyRandomLimit {
				size = 8
			}
		} else {
			tag, arg, _ := strings.Cut(body, " ")
			size = tagSize(tag, arg, limit)
		}
		total += size
		if size == 0 || total > maxPacketBytes {
			return false
		}
		value = rest
	}
	return total > 0
}

func (p InitialPackets) export(options map[string]any) {
	for index, value := range p.fields() {
		if value != nil && *value != "" {
			options["i"+strconv.Itoa(index+2)] = *value
		}
	}
}
