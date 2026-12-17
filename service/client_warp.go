package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
)

// RegisterClient uses the standard endpoint registration without saving an
// endpoint or loading it into sing-box.
func (s *WarpService) RegisterClient(ctx context.Context) (warp.Credentials, error) {
	ep := model.Endpoint{Options: json.RawMessage(`{}`)}
	if err := s.register(ctx, &ep); err != nil {
		return warp.Credentials{}, err
	}
	var c warp.Credentials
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
		return warp.Credentials{}, errors.New("invalid WARP registration")
	}
	c.PrivateKey = options.PrivateKey
	c.IPv4 = strings.TrimSuffix(options.Address[0], "/32")
	c.IPv6 = strings.TrimSuffix(options.Address[1], "/128")
	peer := options.Peers[0]
	c.PeerKey, c.Reserved, c.Host, c.Port = peer.PublicKey, peer.Reserved, peer.Address, peer.Port
	return c, nil
}
