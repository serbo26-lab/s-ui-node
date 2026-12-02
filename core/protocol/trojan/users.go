package trojan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/transport/trojan"
	"github.com/sagernet/sing/common"
	"github.com/sagernet/sing/common/auth"
)

type serviceSnapshot struct {
	service *trojan.Service[string]
	users   map[string]string
}

func (h *Inbound) UpdateUsers(users []option.TrojanUser) error {
	// Retain the fallback handler, but replace authentication maps only on an
	// unpublished service. Active handshakes never read maps being replaced.
	service := *h.service.Load().service
	snapshot := &serviceSnapshot{service: &service, users: make(map[string]string, len(users))}
	names := make([]string, 0, len(users))
	seen := make(map[string]bool, len(users))
	for _, user := range users {
		if seen[user.Name] {
			return trojan.ErrUserExists
		}
		seen[user.Name] = true
		identity, _ := json.Marshal([2]string{user.Name, user.Password})
		digest := sha256.Sum256(identity)
		key := hex.EncodeToString(digest[:])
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

func (h *Inbound) snapshotUser(ctx context.Context) (string, bool) {
	key, authenticated := auth.UserFromContext[string](ctx)
	current := h.service.Load()
	if current == nil {
		return "", false
	}
	name, allowed := current.users[key]
	return name, authenticated && allowed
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
