package vmess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	vmess "github.com/sagernet/sing-vmess"
	"github.com/sagernet/sing/common"
	"github.com/sagernet/sing/common/auth"
)

type serviceSnapshot struct {
	service *vmess.Service[string]
	users   map[string]string
	source  []option.VMessUser
	legacy  bool
}

func (h *Inbound) UpdateUsers(users []option.VMessUser) error {
	h.usersMu.Lock()
	defer h.usersMu.Unlock()
	return h.publishUsers(users)
}

func (h *Inbound) publishUsers(users []option.VMessUser) error {
	// Copy the pinned upstream service to retain its shared, synchronized replay
	// filter. UpdateUsers replaces every authentication map on this unpublished
	// copy; handshakes keep reading an immutable service.
	service := *h.service.Load().service
	snapshot := &serviceSnapshot{
		service: &service,
		users:   make(map[string]string, len(users)),
		source:  append([]option.VMessUser(nil), users...),
	}
	names := make([]string, 0, len(users))
	for _, user := range users {
		identity, err := json.Marshal(user)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(identity)
		key := hex.EncodeToString(digest[:])
		names = append(names, key)
		snapshot.users[key] = user.Name
		snapshot.legacy = snapshot.legacy || user.AlterId > 0
	}
	if err := service.UpdateUsers(names, common.Map(users, func(it option.VMessUser) string {
		return it.UUID
	}), common.Map(users, func(it option.VMessUser) int {
		return it.AlterId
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

func (h *Inbound) refreshUserSnapshot() error {
	h.usersMu.Lock()
	defer h.usersMu.Unlock()
	current := h.service.Load()
	if !current.legacy {
		return nil
	}
	return h.publishUsers(current.source)
}

func (h *Inbound) startUserSnapshots(scope *adapter.Scope) {
	// The upstream legacy timer mutates maps read by handshakes. Refresh legacy
	// keys by publishing a new service at the same interval instead.
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan struct{})
	scope.Add(func() error {
		cancel()
		<-done
		return nil
	})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := h.refreshUserSnapshot(); err != nil {
					h.logger.Error("refresh VMess authentication: ", err)
				}
			}
		}
	}()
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
