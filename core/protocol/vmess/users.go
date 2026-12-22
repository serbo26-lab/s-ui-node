package vmess

import (
	"strconv"
	"time"

	"github.com/alireza0/s-ui/core/authsnapshot"
	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	vmess "github.com/sagernet/sing-vmess"
	"github.com/sagernet/sing/common"
)

type serviceSnapshot struct {
	service *vmess.Service[string]
	users   authsnapshot.Users
	source  []option.VMessUser
	legacy  bool
}

func (h *Inbound) UpdateUsers(users []option.VMessUser) error {
	_, err := h.SetUsers(users)
	return err
}

func (h *Inbound) publishUsers(users []option.VMessUser) error {
	// Copy the pinned upstream service to retain its shared, synchronized replay
	// filter. UpdateUsers replaces every authentication map on this unpublished
	// copy; handshakes keep reading an immutable service.
	current := h.service.Load()
	service := *current.service
	update := authsnapshot.Begin(current.users, len(users))
	snapshot := &serviceSnapshot{
		service: &service,
		source:  append([]option.VMessUser(nil), users...),
	}
	names := make([]string, 0, len(users))
	for _, user := range users {
		key := update.Add(user.Name, user.UUID, strconv.Itoa(user.AlterId))
		names = append(names, key)
		snapshot.legacy = snapshot.legacy || user.AlterId > 0
	}
	if err := service.UpdateUsers(names, common.Map(users, func(it option.VMessUser) string {
		return it.UUID
	}), common.Map(users, func(it option.VMessUser) int {
		return it.AlterId
	})); err != nil {
		return err
	}
	snapshot.users = update.Commit()
	h.service.Store(snapshot)
	return nil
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
	ctx := scope.Context()
	done := make(chan struct{})
	scope.Add(func() error {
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

// SetUsers publishes the immutable authentication snapshot before cutting
// carriers whose login survived under another credential.
func (h *Inbound) SetUsers(users []option.VMessUser) ([]string, error) {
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

func logins(users []option.VMessUser) []usersession.Login {
	return common.Map(users, func(it option.VMessUser) usersession.Login {
		return usersession.Login{User: it.Name, Credential: authsnapshot.Identity(it.UUID, strconv.Itoa(it.AlterId))}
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
