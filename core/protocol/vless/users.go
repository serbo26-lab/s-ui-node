package vless

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-vmess/vless"
	"github.com/sagernet/sing/common"
	"github.com/sagernet/sing/common/auth"
)

type serviceSnapshot struct {
	service *vless.Service[string]
	users   map[string]string
}

func (h *Inbound) UpdateUsers(users []option.VLESSUser) error {
	// The upstream service mutates its authentication maps without synchronization.
	// Publish an immutable service instead of modifying one used by handshakes.
	snapshot := &serviceSnapshot{users: make(map[string]string, len(users))}
	names := make([]string, 0, len(users))
	for _, user := range users {
		// Authentication carries a credential identity, not a pointer to the
		// entire old user list for the lifetime of a multiplexed connection.
		identity, _ := json.Marshal([3]string{user.Name, user.UUID, user.Flow})
		digest := sha256.Sum256(identity)
		key := hex.EncodeToString(digest[:])
		names = append(names, key)
		snapshot.users[key] = user.Name
	}
	snapshot.service = vless.NewService[string](h.logger, adapter.NewUpstreamContextHandler(h.newConnectionEx, h.newPacketConnectionEx))
	snapshot.service.UpdateUsers(names, common.Map(users, func(it option.VLESSUser) string {
		return it.UUID
	}), common.Map(users, func(it option.VLESSUser) string {
		return it.Flow
	}))
	h.service.Store(snapshot)
	return nil
}

// A handshake may finish after a user was removed or its credentials changed.
// Retained users keep working; a stale authenticated carrier cannot regain access.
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
