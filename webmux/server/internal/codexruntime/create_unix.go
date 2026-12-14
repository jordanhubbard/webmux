//go:build unix

package codexruntime

import (
	"context"
	"errors"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"os"
	"path/filepath"
)

var ErrCreateAcknowledged = errors.New("codex_create_acknowledged_publication_unavailable")

// CreateIndependent creates one ordinary native thread in a receiver-allocated
// directory. Native model, sandbox and approval defaults are never overridden.
// The caller durably reserves the original before entering this method.
func (c *AuthorizedCatalog) CreateIndependent(ctx context.Context, owner, cwd string, assertCurrent func() error) (Thread, error) {
	return c.createIndependent(ctx, owner, cwd, nil, assertCurrent)
}

// ManagedCoordination identifies the private stdio helper and its per-worker
// access file. The controller publishes credentials only after native admission.
type ManagedCoordination struct {
	Helper, AccessFile, Server, CredentialFile, Invocation string
}

func (c *AuthorizedCatalog) createIndependent(ctx context.Context, owner, cwd string, coordination *ManagedCoordination, assertCurrent func() error) (Thread, error) {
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
	params := map[string]any{"cwd": cwd}
	if coordination != nil {
		if c.client.managedCheck == nil || !filepath.IsAbs(coordination.Helper) || !safeTemplateHelper(coordination.Helper) ||
			!filepath.IsAbs(coordination.AccessFile) || filepath.Clean(coordination.AccessFile) != coordination.AccessFile ||
			!protectedPath(filepath.Dir(coordination.AccessFile)) || !filepath.IsAbs(coordination.CredentialFile) ||
			!workerbinding.ValidServerName(coordination.Server) || !workerbinding.ValidNonce(coordination.Invocation) {
			return Thread{}, ErrNotDispatched
		}
		params["config"] = map[string]any{
			"mcp_servers." + coordination.Server: map[string]any{
				"command": coordination.Helper, "args": []string{"coordinate", "mcp"},
				"env": map[string]string{
					"WEBMUX_COORDINATION_FILE":           coordination.AccessFile,
					workerbinding.ManagedCoordinationEnv: "1",
					workerbinding.InvocationEnv:          coordination.Invocation,
					workerbinding.FileEnv:                coordination.CredentialFile,
				},
			},
		}
	}
	err = c.client.call(ctx, 9, "thread/start", params, &result, guard)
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
