package core

import (
	suiAnytls "github.com/alireza0/s-ui/core/protocol/anytls"
	suiHysteria "github.com/alireza0/s-ui/core/protocol/hysteria"
	suiHysteria2 "github.com/alireza0/s-ui/core/protocol/hysteria2"
	suiShadowsocks "github.com/alireza0/s-ui/core/protocol/shadowsocks"
	suiSnell "github.com/alireza0/s-ui/core/protocol/snell"
	suiTrojan "github.com/alireza0/s-ui/core/protocol/trojan"
	suiTuic "github.com/alireza0/s-ui/core/protocol/tuic"
	suiVless "github.com/alireza0/s-ui/core/protocol/vless"
	suiVmess "github.com/alireza0/s-ui/core/protocol/vmess"

	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
)

func (c *Core) UpdateInboundUsers(config []byte) (bool, error) {
	box, err := c.running()
	if err != nil {
		return false, err
	}
	var inboundConfig option.Inbound
	if err = inboundConfig.UnmarshalJSONContext(box.scope.Context(), config); err != nil {
		return false, err
	}
	inb, found := box.inbound.Get(inboundConfig.Tag)
	if !found {
		return false, nil
	}
	// The new users are recorded ahead of the swap. A removed user's
	// connection that arrives in between authenticated with a credential that
	// is still valid, and is turned away all the same.
	names, listed := inboundUserNames(inboundConfig.Options)
	previous, hadPrevious := box.sessionTracker.setInboundUsers(inboundConfig.Tag, names, listed)
	handled, err := updateInboundUsers(box, inb, &inboundConfig)
	if !handled || err != nil {
		box.sessionTracker.setInboundUsers(inboundConfig.Tag, previous, hadPrevious)
	}
	return handled, err
}

func updateInboundUsers(box *Box, inb adapter.Inbound, inboundConfig *option.Inbound) (bool, error) {
	// The inbound itself cuts the sessions that were opened with a credential
	// this update replaced, and names their users. The connections those
	// users have open through the router rest on the same credential and can
	// outlive a session the inbound had no handle on, so they are closed here.
	updated := func(replaced []string, err error) (bool, error) {
		for _, user := range replaced {
			box.sessionTracker.CloseByInboundUser(inboundConfig.Tag, user)
		}
		return true, err
	}
	switch options := inboundConfig.Options.(type) {
	case *option.VLESSInboundOptions:
		return swapUsers(inb, options.Users, (*suiVless.Inbound).SetUsers, updated)
	case *option.VMessInboundOptions:
		return swapUsers(inb, options.Users, (*suiVmess.Inbound).SetUsers, updated)
	case *option.TrojanInboundOptions:
		return swapUsers(inb, options.Users, (*suiTrojan.Inbound).SetUsers, updated)
	case *option.TUICInboundOptions:
		return swapUsers(inb, options.Users, (*suiTuic.Inbound).UpdateUsers, updated)
	case *option.HysteriaInboundOptions:
		return swapUsers(inb, options.Users, (*suiHysteria.Inbound).UpdateUsers, updated)
	case *option.Hysteria2InboundOptions:
		return swapUsers(inb, options.Users, (*suiHysteria2.Inbound).UpdateUsers, updated)
	case *option.AnyTLSInboundOptions:
		return swapUsers(inb, options.Users, (*suiAnytls.Inbound).SetUsers, updated)
	case *option.SnellInboundOptions:
		// One running without users has no user list to swap; it gets its
		// first users by being rebuilt, like the one that loses its last.
		in, ok := inb.(*suiSnell.Inbound)
		if !ok || len(options.Users) == 0 || !in.IsMultiUser() {
			return false, nil
		}
		return true, in.UpdateUsers(options.Users)
	case *option.ShadowsocksInboundOptions:
		if options.Managed || len(options.Users) == 0 {
			return false, nil
		}
		return swapUsers(inb, options.Users, (*suiShadowsocks.MultiInbound).SetUsers, updated)
	}
	return false, nil
}

// An inbound whose protocol changed needs a rebuild. Call the update only
// after matching the concrete type, then retire replaced credentials once.
func swapUsers[T adapter.Inbound, U any](inb adapter.Inbound, users []U, update func(T, []U) ([]string, error), updated func([]string, error) (bool, error)) (bool, error) {
	in, ok := inb.(T)
	if !ok {
		return false, nil
	}
	return updated(update(in, users))
}

// CloseInboundUserSessions cuts the sessions of users that are no longer
// enabled on the inbound. Protocols that authenticate once per session keep
// serving a removed user until the session itself is cut, so closing the routed
// connections is not enough for them.
func (c *Core) CloseInboundUserSessions(tag string, keep map[string]struct{}) int {
	box, err := c.running()
	if err != nil {
		return 0
	}
	inb, found := box.inbound.Get(tag)
	if !found {
		return 0
	}
	closer, ok := inb.(usersession.Closer)
	if !ok {
		return 0
	}
	if logins := box.sessionTracker.protocolLogins(tag, keep); logins != nil {
		keep = logins[tag]
	}
	return closer.CloseUserSessions(keep)
}

// KickUserSessions cuts the protocol-level sessions of one user across every
// inbound that has them, for a disconnect asked for from the panel. Unlike a
// removal, nothing is blocked afterwards: the client may connect again.
func (c *Core) KickUserSessions(user string) int {
	box, err := c.running()
	if err != nil {
		return 0
	}
	logins := box.sessionTracker.protocolLogins("", map[string]struct{}{user: {}})
	kicked := 0
	for _, inb := range box.inbound.Inbounds() {
		if closer, ok := inb.(usersession.Closer); ok {
			if logins == nil {
				kicked += closer.KickUserSessions(user)
				continue
			}
			for login := range logins[inb.Tag()] {
				kicked += closer.KickUserSessions(login)
			}
		}
	}
	return kicked
}
