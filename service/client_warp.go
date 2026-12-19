package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// RegisterClient uses the standard endpoint registration without saving an
// endpoint or loading it into sing-box.
func (s *WarpService) RegisterClient(ctx context.Context, c warp.Credentials, checkpoint func(warp.Credentials) error) (warp.Credentials, error) {
	if c.PrivateKey == "" {
		key, err := wgtypes.GeneratePrivateKey()
		if err != nil {
			return c, err
		}
		c.PrivateKey = key.String()
	}
	if c.DeviceID == "" {
		key, err := wgtypes.ParseKey(c.PrivateKey)
		if err != nil {
			return c, err
		}
		// Record every attempt before sending, including a retry with a
		// previously saved key. A crash must not replay a pending POST.
		if err := checkpoint(c); err != nil {
			return c, err
		}
		registered, err := s.registerIdentity(ctx, key)
		if err != nil {
			return c, err
		}
		c = registered
		if err := checkpoint(c); err != nil {
			return c, err
		}
	}
	ep := model.Endpoint{Options: json.RawMessage(`{}`)}
	if err := s.completeRegistration(ctx, &ep, c); err != nil {
		return c, err
	}
	var options struct {
		PrivateKey string   `json:"private_key"`
		Address    []string `json:"address"`
		Peers      []struct {
			Address   string `json:"address"`
			Port      uint16 `json:"port"`
			PublicKey string `json:"public_key"`
			Reserved  []int  `json:"reserved"`
		} `json:"peers"`
	}
	if json.Unmarshal(ep.Ext, &c) != nil || json.Unmarshal(ep.Options, &options) != nil || len(options.Address) != 2 || len(options.Peers) != 1 {
		return c, errors.New("invalid WARP registration")
	}
	c.PrivateKey = options.PrivateKey
	c.IPv4 = strings.TrimSuffix(options.Address[0], "/32")
	c.IPv6 = strings.TrimSuffix(options.Address[1], "/128")
	peer := options.Peers[0]
	c.PeerKey, c.Reserved, c.Host, c.Port = peer.PublicKey, peer.Reserved, peer.Address, peer.Port
	if !c.Valid() {
		return c, errors.New("invalid WARP registration")
	}
	return c, checkpoint(c)
}
