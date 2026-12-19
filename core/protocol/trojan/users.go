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
	h.usersMu.Lock()
	defer h.usersMu.Unlock()
	// Retain the fallback handler, but replace authentication maps only on an
	// unpublished service. Active handshakes never read maps being replaced.
	current := h.service.Load()
	service := *current.service
	update := authsnapshot.Begin(current.users, len(users))
	snapshot := &serviceSnapshot{service: &service}
	names := make([]string, 0, len(users))
	seen := make(map[string]bool, len(users))
	for _, user := range users {
		if seen[user.Name] {
			return trojan.ErrUserExists
		}
		seen[user.Name] = true
		key := update.Add(user.Name, user.Password)
		names = append(names, key)
	}
	if err := service.UpdateUsers(names, common.Map(users, func(it option.TrojanUser) string {
		return it.Password
	})); err != nil {
		return err
	}
	snapshot.users = update.Commit()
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
