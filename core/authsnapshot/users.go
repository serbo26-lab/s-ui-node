// Package authsnapshot identifies credentials independently from mutable user lists.
package authsnapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"sync/atomic"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/auth"
	N "github.com/sagernet/sing/common/network"
)

// Each continuous grant has a distinct protocol identity. Re-enabling the
// very same credentials must not authorise an earlier, unfinished handshake.
type grant struct {
	name        string
	fingerprint string
	revoked     atomic.Bool
}

type Users map[string]*grant

type Update struct {
	previous      Users
	next          Users
	byFingerprint map[string]string
}

var generation atomic.Uint64

func Identity(fields ...string) string {
	identity, _ := json.Marshal(fields)
	digest := sha256.Sum256(identity)
	return hex.EncodeToString(digest[:])
}

// Begin is called by the inbound's serialised user update. An unsuccessful
// service build can discard the update without affecting the active grants.
func Begin(previous Users, size int) *Update {
	keys := make(map[string]string, len(previous))
	for key, g := range previous {
		keys[g.fingerprint] = key
	}
	return &Update{previous: previous, next: make(Users, size), byFingerprint: keys}
}

func (u *Update) Add(name string, credentials ...string) string {
	fingerprint := Identity(append([]string{name}, credentials...)...)
	if key, ok := u.byFingerprint[fingerprint]; ok {
		u.next[key] = u.previous[key]
		return key
	}
	key := Identity(fingerprint, strconv.FormatUint(generation.Add(1), 10))
	u.next[key] = &grant{name: name, fingerprint: fingerprint}
	return key
}

// Commit invalidates pending routes before the caller publishes the new
// service and closes the removed users' registered sessions.
func (u *Update) Commit() Users {
	for key, g := range u.previous {
		if u.next[key] == nil {
			g.revoked.Store(true)
		}
	}
	return u.next
}

func (u Users) lookup(ctx context.Context) *grant {
	key, authenticated := auth.UserFromContext[string](ctx)
	g := u[key]
	if !authenticated || g == nil || g.revoked.Load() {
		return nil
	}
	return g
}

func (u Users) Lookup(ctx context.Context) (string, bool) {
	g := u.lookup(ctx)
	if g == nil {
		return "", false
	}
	return g.name, true
}

type grantKey struct{}

// Revoked is checked while registering a routed session. The context retains
// only one grant, never the whole snapshot.
func Revoked(ctx context.Context) bool {
	g, _ := ctx.Value(grantKey{}).(*grant)
	return g != nil && g.revoked.Load()
}

// Bind rejects a handshake completed with removed or changed credentials and
// restores the canonical user name before routing, tracking and IP admission.
func (u Users) Bind(ctx context.Context, conn io.Closer, metadata *adapter.InboundContext, onClose N.CloseHandlerFunc) (context.Context, string, bool) {
	g := u.lookup(ctx)
	if g == nil {
		N.CloseOnHandshakeFailure(conn, onClose, os.ErrInvalid)
		return ctx, "", false
	}
	metadata.User = g.name
	ctx = context.WithValue(ctx, grantKey{}, g)
	return auth.ContextWithUser(ctx, g.name), g.name, true
}
