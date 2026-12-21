package warp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"gorm.io/gorm"
)

// AWG profiles are client-side only. Measure the gateway RTT without
// registering a device, borrowing a client's key or opening a tunnel.
func GatewayDelay(ctx context.Context, db *gorm.DB, id uint) (int64, error) {
	var p model.WarpProfile
	if id == 0 || db.WithContext(ctx).First(&p, id).Error != nil {
		return 0, errors.New("warp_profile")
	}
	var opts Options
	if json.Unmarshal(p.Options, &opts) != nil || !slices.Contains(presets.Servers, opts.Server) {
		return 0, errors.New("warp_endpoint")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", opts.Server)
	if err != nil || len(ips) == 0 {
		return 0, errors.New("warp_delay")
	}
	return echo(ctx, ips[0])
}

func echo(ctx context.Context, ip net.IP) (int64, error) {
	conn, err := icmp.ListenPacket("udp4", "0.0.0.0")
	var peer net.Addr = &net.UDPAddr{IP: ip}
	if err != nil {
		conn, err = icmp.ListenPacket("ip4:icmp", "0.0.0.0")
		if err != nil {
			return 0, err
		}
		peer = &net.IPAddr{IP: ip}
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return 0, err
	}
	nonce := make([]byte, 16)
	rand.Read(nonce)
	msg := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: int(nonce[0])<<8 | int(nonce[1]), Seq: 1, Data: nonce}}
	packet, err := msg.Marshal(nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	if _, err = conn.WriteTo(packet, peer); err != nil {
		return 0, err
	}
	buf := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			return 0, err
		}
		reply, err := icmp.ParseMessage(1, buf[:n])
		if err != nil || reply.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		if body, ok := reply.Body.(*icmp.Echo); ok && bytes.Equal(body.Data, nonce) {
			return max(1, time.Since(start).Milliseconds()), nil
		}
	}
}
