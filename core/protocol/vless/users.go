package vless

import (
	"github.com/alireza0/s-ui/core/authsnapshot"
	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-vmess/vless"
	"github.com/sagernet/sing/common"
)

type serviceSnapshot struct {
	service *vless.Service[string]
	users   authsnapshot.Users
}

func (h *Inbound) UpdateUsers(users []option.VLESSUser) error {
	_, err := h.SetUsers(users)
	return err
}

func (h *Inbound) publishUsers(users []option.VLESSUser) error {
	// The upstream service mutates its authentication maps without synchronization.
	// Publish an immutable service instead of modifying one used by handshakes.
	var previous authsnapshot.Users
	if current := h.service.Load(); current != nil {
		previous = current.users
	}
	update := authsnapshot.Begin(previous, len(users))
	snapshot := &serviceSnapshot{}
	names := make([]string, 0, len(users))
	for _, user := range users {
		// Authentication carries a credential identity, not a pointer to the
		// entire old user list for the lifetime of a multiplexed connection.
		key := update.Add(user.Name, user.UUID, user.Flow)
		names = append(names, key)
	}
	snapshot.service = vless.NewService[string](h.logger, adapter.NewUpstreamContextHandler(h.newConnectionEx, h.newPacketConnectionEx))
	snapshot.service.UpdateUsers(names, common.Map(users, func(it option.VLESSUser) string {
		return it.UUID
	}), common.Map(users, func(it option.VLESSUser) string {
		return it.Flow
	}))
	snapshot.users = update.Commit()
	h.service.Store(snapshot)
	return nil
}

// SetUsers publishes the immutable authentication snapshot before cutting
// carriers whose login survived under another credential.
func (h *Inbound) SetUsers(users []option.VLESSUser) ([]string, error) {
	h.usersMu.Lock()
	defer h.usersMu.Unlock()
	if err := h.publishUsers(users); err != nil {
		return nil, err
	}
	if h.sessions == nil {
		h.sessions = usersession.NewRegistry()
	}
	return h.sessions.SetSnapshotLogins(logins(users)), nil
}

func logins(users []option.VLESSUser) []usersession.Login {
	return common.Map(users, func(it option.VLESSUser) usersession.Login {
		return usersession.Login{User: it.Name, Credential: authsnapshot.Identity(it.UUID, it.Flow)}
	})
}

// CloseUserSessions cuts the multiplex sessions of users no longer enabled on
// this inbound. Updating the user list only rejects new sessions: the streams
// of an already authenticated multiplex session are never re-checked.
func (h *Inbound) CloseUserSessions(keep map[string]struct{}) int {
	return h.sessions.CloseUsers(keep)
}

// KickUserSessions cuts the sessions of one user on demand, without locking the
// user out: they may connect again immediately.
func (h *Inbound) KickUserSessions(user string) int {
	return h.sessions.KickUserSessions(user)
}

var _ usersession.Closer = (*Inbound)(nil)
