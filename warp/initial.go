package warp

import (
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	quic "github.com/sagernet/quic-go"
)

//go:embed standard_i1.txt
var standardInitial string

var labelPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validDomain(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") || net.ParseIP(name) != nil {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if !labelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

// Let the existing QUIC implementation build the Initial, including packet
// protection. The packet connection never opens a socket or resolves the SNI.
type captureConn struct {
	net.Conn
	packet chan []byte
	cancel context.CancelFunc
}

func (c *captureConn) LocalAddr() net.Addr { return &net.UDPAddr{IP: net.IPv4zero} }
func (c *captureConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, err := c.Read(p)
	return n, nil, err
}
func (c *captureConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	select {
	case c.packet <- append([]byte(nil), p...):
		c.cancel()
	default:
	}
	return len(p), nil
}

func makeInitial(domain string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	c := &captureConn{local, make(chan []byte, 1), cancel}
	server := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 443}
	config := &tls.Config{ServerName: domain, MinVersion: tls.VersionTLS13, NextProtos: []string{"h3"}, CurvePreferences: []tls.CurveID{tls.X25519}}
	_, _ = quic.Dial(ctx, c, server, config, &quic.Config{InitialPacketSize: 1200, Versions: []quic.Version{quic.Version1}})
	select {
	case packet := <-c.packet:
		if len(packet) >= 1200 && packet[0]&0xf0 == 0xc0 {
			return "<b 0x" + hex.EncodeToString(packet) + ">", nil
		}
	default:
	}
	return "", errors.New("warp_initial")
}
