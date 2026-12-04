// Package ingressproxy carries verified physical endpoints across private,
// explicitly planned website fallback connections.
package ingressproxy

import (
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
)

var signature = [12]byte{'\r', '\n', '\r', '\n', 0, '\r', '\n', 'Q', 'U', 'I', 'T', '\n'}

var ErrHeader = errors.New("managed_proxy_invalid_header")

type Endpoints struct {
	Source      netip.AddrPort
	Destination netip.AddrPort
}

func (e Endpoints) valid() bool {
	a, b := e.Source.Addr(), e.Destination.Addr()
	return a.IsValid() && b.IsValid() && a.Zone() == "" && b.Zone() == "" &&
		!a.IsUnspecified() && !a.IsMulticast() && !b.IsUnspecified() && !b.IsMulticast() &&
		a.Is4() == b.Is4() && e.Source.Port() != 0 && e.Destination.Port() != 0
}

// Read consumes exactly one TCP header. LOCAL, UDP, extensions and trailing
// TLVs are intentionally outside this private protocol.
func Read(reader io.Reader) (Endpoints, error) {
	var header [16]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return Endpoints{}, err
	}
	if string(header[:12]) != string(signature[:]) || header[12] != 0x21 {
		return Endpoints{}, ErrHeader
	}
	size := binary.BigEndian.Uint16(header[14:])
	if header[13] != 0x11 && header[13] != 0x21 || header[13] == 0x11 && size != 12 || header[13] == 0x21 && size != 36 {
		return Endpoints{}, ErrHeader
	}
	var body [36]byte
	if _, err := io.ReadFull(reader, body[:size]); err != nil {
		return Endpoints{}, err
	}
	width := (int(size) - 4) / 2
	a, _ := netip.AddrFromSlice(body[:width])
	b, _ := netip.AddrFromSlice(body[width : 2*width])
	endpoints := Endpoints{netip.AddrPortFrom(a, binary.BigEndian.Uint16(body[2*width:])), netip.AddrPortFrom(b, binary.BigEndian.Uint16(body[2*width+2:]))}
	if !endpoints.valid() {
		return Endpoints{}, ErrHeader
	}
	return endpoints, nil
}

func Write(writer io.Writer, endpoints Endpoints) error {
	if !endpoints.valid() {
		return ErrHeader
	}
	var header [52]byte
	copy(header[:12], signature[:])
	header[12], header[13] = 0x21, 0x11
	a, b := endpoints.Source.Addr().AsSlice(), endpoints.Destination.Addr().AsSlice()
	if endpoints.Source.Addr().Is6() {
		header[13] = 0x21
	}
	size := 2*len(a) + 4
	binary.BigEndian.PutUint16(header[14:16], uint16(size))
	copy(header[16:], a)
	copy(header[16+len(a):], b)
	binary.BigEndian.PutUint16(header[16+2*len(a):], endpoints.Source.Port())
	binary.BigEndian.PutUint16(header[18+2*len(a):], endpoints.Destination.Port())
	data := header[:16+size]
	for len(data) > 0 {
		written, err := writer.Write(data)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		data = data[written:]
	}
	return nil
}
