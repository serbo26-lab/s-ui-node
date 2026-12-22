package anytls

import (
	"github.com/alireza0/s-ui/core/authsnapshot"
	"github.com/alireza0/s-ui/core/usersession"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common"

	anytls "github.com/anytls/sing-anytls"
)

type serviceSnapshot struct {
	service *anytls.Service
	users   authsnapshot.Users
}

func (h *Inbound) UpdateUsers(users []option.AnyTLSUser) error {
	_, err := h.SetUsers(users)
	return err
}

func (h *Inbound) publishUsers(users []option.AnyTLSUser) error {
	var previous authsnapshot.Users
	if current := h.service.Load(); current != nil {
		previous = current.users
	}
	update := authsnapshot.Begin(previous, len(users))
	credentials := make([]anytls.User, 0, len(users))
	for _, user := range users {
		key := update.Add(user.Name, user.Password)
		credentials = append(credentials, anytls.User{Name: key, Password: user.Password})
	}
	service, err := anytls.NewService(anytls.ServiceConfig{
		Users:         credentials,
		PaddingScheme: h.paddingScheme,
		Handler:       (*inboundHandler)(h),
		Logger:        h.logger,
	})
	if err != nil {
		return err
	}
	h.service.Store(&serviceSnapshot{service: service, users: update.Commit()})
	return nil
}

// SetUsers publishes the immutable authentication snapshot before cutting
// carriers whose login survived under another credential.
func (h *Inbound) SetUsers(users []option.AnyTLSUser) ([]string, error) {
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

func logins(users []option.AnyTLSUser) []usersession.Login {
	return common.Map(users, func(it option.AnyTLSUser) usersession.Login {
		return usersession.Login{User: it.Name, Credential: it.Password}
	})
}

// CloseUserSessions cuts the sessions of users no longer enabled on this
// inbound. Updating the user list only rejects new sessions: an already
// authenticated client keeps being served until its session is cut.
func (h *Inbound) CloseUserSessions(keep map[string]struct{}) int {
	return h.sessions.CloseUsers(keep)
}

// KickUserSessions cuts the sessions of one user on demand, without locking the
// user out: they may connect again immediately.
func (h *Inbound) KickUserSessions(user string) int {
	return h.sessions.KickUserSessions(user)
}

var _ usersession.Closer = (*Inbound)(nil)
