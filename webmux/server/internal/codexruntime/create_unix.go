//go:build unix

package codexruntime

import (
	"context"
	"errors"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"os"
	"path/filepath"
)

var ErrCreateAcknowledged = errors.New("codex_create_acknowledged_publication_unavailable")

// CreateIndependent creates one ordinary native thread in a receiver-allocated
// directory. Native model, sandbox and approval defaults are never overridden.
// The caller durably reserves the original before entering this method.
func (c *AuthorizedCatalog) CreateIndependent(ctx context.Context, owner, cwd string, assertCurrent func() error) (Thread, error) {
	if !c.client.ownerTransport || !safeText(cwd, 4096) || !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || assertCurrent == nil {
		return Thread{}, ErrNotDispatched
	}
	before, e := os.Lstat(cwd)
	if e != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 || before.Mode().Perm() != 0700 || !protectedPath(cwd) {
		return Thread{}, ErrNotDispatched
	}
	revision, err := c.Check(owner, assertCurrent)
	if err != nil {
		return Thread{}, ErrNotDispatched
	}
	snapshot, e := c.snapshot()
	if e != nil {
		return Thread{}, ErrNotDispatched
	}
	hidden, e := c.excluded(Thread{ID: "independent-work-candidate", Cwd: cwd}, snapshot)
	if e != nil || hidden {
		return Thread{}, ErrNotDispatched
	}
	sent := false
	guard := func() error {
		current, e := os.Lstat(cwd)
		if e != nil || !os.SameFile(before, current) || current.Mode() != before.Mode() || !protectedPath(cwd) {
			return ErrNotAuthorized
		}
		fresh, e := c.Check(owner, assertCurrent)
		if e != nil || fresh != revision {
			return ErrNotAuthorized
		}
		sent = true
		return nil
	}
	var result struct {
		Thread Thread `json:"thread"`
	}
	err = c.client.call(ctx, 9, "thread/start", map[string]any{"cwd": cwd}, &result, guard)
	t := result.Thread
	validACK := validThread(t) && t.Cwd == cwd && !t.Ephemeral && !protocol.IsPrivateThreadSource(t.ThreadSource)
	if validACK {
		hidden, e = c.excluded(t, snapshot)
		if e != nil || hidden {
			return t, ErrCreateAcknowledged
		}
		if err != nil || assertCurrent() != nil {
			return t, ErrCreateAcknowledged
		}
		return t, nil
	}
	if err != nil {
		var native *NativeRPCError
		if !sent || errors.As(err, &native) {
			return Thread{}, ErrNotDispatched
		}
	}
	return Thread{}, ErrUnavailable
}
