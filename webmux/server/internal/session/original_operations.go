package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/storage"
)

// OriginalCreate identifies one explicit native creation admission. Namespace
// is the server's stable actor/grant namespace, never an arbitrary RPC target.
// Context is safe typed receipt metadata; it must not contain credentials.
type OriginalCreate struct {
	Namespace string
	RequestID string
	Digest    string
	Context   string
}

func originalCreateScope(owner, namespace string) (string, error) {
	if owner == "" || namespace == "" || len(owner) > 256 || len(namespace) > 512 ||
		!utf8.ValidString(owner) || !utf8.ValidString(namespace) || strings.ContainsRune(owner, 0) || strings.ContainsRune(namespace, 0) {
		return "", storage.ErrOriginalConflict
	}
	digest := sha256.Sum256([]byte("webmux.original-create.v1\x00" + owner + "\x00" + namespace))
	return hex.EncodeToString(digest[:]), nil
}

func originalCreationIdentity(original storage.OriginalAdmission) string {
	digest := sha256.Sum256([]byte("webmux.native-creation.v1\x00" + original.Scope + "\x00" + original.RequestID + "\x00" + original.Digest + "\x00" + original.Context))
	return hex.EncodeToString(digest[:])
}

// CreateOriginal reserves durable original identity before native launch.
// An uncertain original is never run again. These sessions are retained but
// do not automatically reconnect on server restart; another explicit native
// reconnect action is required to authorize another connection attempt.
func (b *Broker) CreateOriginal(ctx context.Context, owner string, original OriginalCreate, request CreateRequest) (storage.OriginalAdmission, error) {
	if ctx == nil || request.AuthorizeFirstLaunch == nil {
		return storage.OriginalAdmission{}, storage.ErrOriginalConflict
	}
	scope, err := originalCreateScope(owner, original.Namespace)
	if err != nil {
		return storage.OriginalAdmission{}, err
	}
	if err = ctx.Err(); err != nil {
		return storage.OriginalAdmission{}, err
	}
	if err = request.AuthorizeFirstLaunch(); err != nil {
		return storage.OriginalAdmission{}, err
	}
	id, err := uuid()
	if err != nil {
		return storage.OriginalAdmission{}, err
	}
	input := storage.OriginalAdmission{Scope: scope, RequestID: original.RequestID, Digest: original.Digest, NativeID: id, Context: original.Context}
	// Never wait for the file lock while holding b.mu: native launch releases
	// b.mu, and another creation waiting on this journal must not deadlock it.
	return b.store.AdmitOriginal(ctx, input, func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return errors.Join(storage.ErrOriginalRejected, err)
		}
		_, err := b.createLocked(owner, request, id, originalCreationIdentity(input))
		var refused creationNotAdmitted
		if errors.As(err, &refused) {
			return errors.Join(storage.ErrOriginalRejected, err)
		}
		return err
	})
}
func (b *Broker) OriginalCreation(ctx context.Context, owner, namespace, requestID string) (storage.OriginalAdmission, error) {
	scope, err := originalCreateScope(owner, namespace)
	if err != nil {
		return storage.OriginalAdmission{}, err
	}
	return b.store.ReconcileOriginal(ctx, scope, requestID, func(original storage.OriginalAdmission) bool {
		var saved document
		if b.store.ReadSessions(&saved) != nil {
			return false
		}
		for _, session := range saved.Sessions {
			if session.ID == original.NativeID && session.Owner == owner && session.OriginalAdmission == originalCreationIdentity(original) {
				return true
			}
		}
		return false
	})
}
