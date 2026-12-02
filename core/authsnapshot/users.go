// Package authsnapshot identifies credentials independently from mutable user lists.
package authsnapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/auth"
	N "github.com/sagernet/sing/common/network"
)

// Users maps immutable credential identities to the names used by accounting.
type Users map[string]string

func Identity(fields ...string) string {
	identity, _ := json.Marshal(fields)
	digest := sha256.Sum256(identity)
	return hex.EncodeToString(digest[:])
}

func (u Users) Lookup(ctx context.Context) (string, bool) {
	key, authenticated := auth.UserFromContext[string](ctx)
	name, allowed := u[key]
	return name, authenticated && allowed
}

// Bind rejects a handshake completed with removed or changed credentials and
// restores the canonical user name before routing, tracking and IP admission.
func (u Users) Bind(ctx context.Context, conn io.Closer, metadata *adapter.InboundContext, onClose N.CloseHandlerFunc) (context.Context, string, bool) {
	user, allowed := u.Lookup(ctx)
	if !allowed {
		N.CloseOnHandshakeFailure(conn, onClose, os.ErrInvalid)
		return ctx, "", false
	}
	metadata.User = user
	return auth.ContextWithUser(ctx, user), user, true
}
