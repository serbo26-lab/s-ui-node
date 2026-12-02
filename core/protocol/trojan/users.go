package trojan

import (
	"github.com/alireza0/s-ui/core/authsnapshot"
	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/transport/trojan"
	"github.com/sagernet/sing/common"
)

type serviceSnapshot struct {
	service *trojan.Service[string]
	users   authsnapshot.Users
}

func (h *Inbound) UpdateUsers(users []option.TrojanUser) error {
	// Retain the fallback handler, but replace authentication maps only on an
	// unpublished service. Active handshakes never read maps being replaced.
	service := *h.service.Load().service
	snapshot := &serviceSnapshot{service: &service, users: make(authsnapshot.Users, len(users))}
	names := make([]string, 0, len(users))
	seen := make(map[string]bool, len(users))
	for _, user := range users {
		if seen[user.Name] {
			return trojan.ErrUserExists
		}
		seen[user.Name] = true
		key := authsnapshot.Identity(user.Name, user.Password)
		names = append(names, key)
		snapshot.users[key] = user.Name
	}
	if err := service.UpdateUsers(names, common.Map(users, func(it option.TrojanUser) string {
		return it.Password
	})); err != nil {
		return err
	}
	h.service.Store(snapshot)
	return nil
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
