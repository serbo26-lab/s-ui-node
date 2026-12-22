package core

import (
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/auth"
)

// inboundUserNames returns the names of the users an inbound's options let in.
// It returns false for an inbound whose sessions may carry a name its options
// do not list: shadowsocks, whose users an SSM API service may add or replace
// whether or not the inbound is managed, and whose relay names its sessions
// after the destination.
func inboundUserNames(options any) (map[string]struct{}, bool) {
	switch options := options.(type) {
	case *option.VLESSInboundOptions:
		return inboundNames(options.Users, func(user option.VLESSUser) string { return user.Name }), true
	case *option.VMessInboundOptions:
		return inboundNames(options.Users, func(user option.VMessUser) string { return user.Name }), true
	case *option.TrojanInboundOptions:
		return inboundNames(options.Users, func(user option.TrojanUser) string { return user.Name }), true
	case *option.TUICInboundOptions:
		return inboundNames(options.Users, func(user option.TUICUser) string { return user.Name }), true
	case *option.HysteriaInboundOptions:
		return inboundNames(options.Users, func(user option.HysteriaUser) string { return user.Name }), true
	case *option.Hysteria2InboundOptions:
		return inboundNames(options.Users, func(user option.Hysteria2User) string { return user.Name }), true
	case *option.AnyTLSInboundOptions:
		return inboundNames(options.Users, func(user option.AnyTLSUser) string { return user.Name }), true
	case *option.ShadowTLSInboundOptions:
		return inboundNames(options.Users, func(user option.ShadowTLSUser) string { return user.Name }), true
	case *option.SnellInboundOptions:
		return inboundNames(options.Users, func(user option.SnellUser) string { return user.Name }), true
	case *option.NaiveInboundOptions:
		return inboundNames(options.Users, authName), true
	case *option.HTTPMixedInboundOptions:
		return inboundNames(options.Users, authName), true
	case *option.SocksInboundOptions:
		return inboundNames(options.Users, authName), true
	default:
		return nil, false
	}
}

func authName(user auth.User) string { return user.Username }

func inboundNames[T any](users []T, name func(T) string) map[string]struct{} {
	names := make(map[string]struct{}, len(users))
	for _, user := range users {
		if login := name(user); login != "" {
			names[login] = struct{}{}
		}
	}
	return names
}

// setInboundUsers records the users an inbound lets in, or with listed false
// that its sessions are not checked. It returns what was recorded before, for
// a caller that has to put it back.
func (t *SessionTracker) setInboundUsers(tag string, users map[string]struct{}, listed bool) (map[string]struct{}, bool) {
	t.access.Lock()
	defer t.access.Unlock()
	previous, hadPrevious := t.inboundUsers[tag]
	if listed {
		t.inboundUsers[tag] = users
	} else {
		delete(t.inboundUsers, tag)
	}
	return previous, hadPrevious
}

// letInLocked reports whether a session may be entered: its user, if it has
// one, must be among those its inbound lets in now. A connection authenticated
// before its user was removed reaches the tracker later in many ways: held by
// sniffing, waiting in the UDP-over-TCP router, as a login still being sent,
// or as a new stream of a QUIC, AnyTLS or multiplexed session that the sweep
// over the sessions could not see. The sweep happens once; this asks each.
func (t *SessionTracker) letInLocked(session *Session) bool {
	if session.User == "" {
		return true
	}
	users, listed := t.inboundUsers[session.Inbound]
	if !listed {
		return true
	}
	_, letIn := users[session.User]
	return letIn
}
