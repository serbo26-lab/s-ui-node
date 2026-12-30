package warp

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
)

func (g InitialGenerator) expression() (string, error) {
	switch g.Kind {
	case ednsKind:
		return dnsQuestion(g.Domain, g.Query, uint16(g.UDPSize))
	case priorityKind:
		return fmt.Sprintf("<b 0x000100082112a442><r 12><b 0x00240004%08x>", g.Priority), nil
	case fingerprintKind:
		return fingerprint(), nil
	case sipKind:
		return g.sipPacket(), nil
	default:
		return "", errUnsupported
	}
}

func fixedPacket(data []byte) string {
	return "<b 0x" + hex.EncodeToString(data) + ">"
}

// RFC 8489 section 14.7. Length includes the attribute. The CRC stops
// before its header, so the transaction ID must be fixed in the template.
func fingerprint() string {
	var packet [28]byte
	put := binary.BigEndian
	put.PutUint16(packet[:], 1)
	put.PutUint16(packet[2:], 8)
	put.PutUint32(packet[4:], 0x2112a442)
	rand.Read(packet[8:20])
	put.PutUint16(packet[20:], 0x8028)
	put.PutUint16(packet[22:], 4)
	put.PutUint32(packet[24:], crc32.ChecksumIEEE(packet[:20])^0x5354554e)
	return fixedPacket(packet[:])
}

func (g InitialGenerator) sipFields(allowed *InitialGenerator) error {
	if g.Port < 1 || g.Port > 65535 {
		return errors.New("warp_sip_port")
	}
	allowed.Domain, allowed.Host, allowed.Port = g.Domain, g.Host, g.Port
	if g.AutoIDs == nil {
		return errors.New("warp_sip_ids")
	}
	allowed.AutoIDs = g.AutoIDs
	if *g.AutoIDs {
		return nil
	}
	for _, id := range []string{g.Branch, g.Tag, g.CallID} {
		if len(id) != 16 {
			return errors.New("warp_sip_ids")
		}
		if _, err := hex.DecodeString(id); err != nil {
			return errors.New("warp_sip_ids")
		}
	}
	allowed.Branch, allowed.Tag, allowed.CallID = g.Branch, g.Tag, g.CallID
	return nil
}

func sipID() string {
	var id [8]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (g InitialGenerator) sipPacket() string {
	if *g.AutoIDs {
		g.Branch, g.Tag, g.CallID = sipID(), sipID(), sipID()
	}
	request := []string{
		"OPTIONS sip:" + g.Domain + " SIP/2.0",
		fmt.Sprintf("Via: SIP/2.0/UDP %s:%d;branch=z9hG4bK%s", g.Host, g.Port, g.Branch),
		"Max-Forwards: 0",
		"To: <sip:" + g.Domain + ">",
		"From: <sip:lab@" + g.Host + ">;tag=" + g.Tag,
		"Call-ID: " + g.CallID + "@" + g.Host,
		"CSeq: 1 OPTIONS",
		"Content-Length: 0", "", "",
	}
	return fixedPacket([]byte(strings.Join(request, "\r\n")))
}
