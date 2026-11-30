//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

var ErrNotAuthorized = errors.New("codex_runtime_owner_not_authorized")

// ReservationSource names a required local producer, never an HTTP-supplied path.
type ReservationSource struct {
	Path          string
	ApplicationID string
	Contract      string // Empty preserves the exact v1 enrollment contract.
}
type Enrollment struct {
	WebMuxOwner  string
	NativeUID    uint32
	Reservations []ReservationSource
}

// AuthorizedCatalog does not acquire ownership or grant access by finding a
// socket. The operator explicitly maps an authenticated WebMux owner to the
// service OS account, and each request supplies a fresh grant assertion.
type AuthorizedCatalog struct {
	client        *Client
	enrollment    Enrollment
	inventoryGate chan struct{}
}

func NewAuthorizedCatalog(client *Client, enrollment Enrollment) (*AuthorizedCatalog, error) {
	if client == nil || client.conn == nil || !safeText(enrollment.WebMuxOwner, 256) ||
		enrollment.NativeUID != uint32(os.Geteuid()) || len(enrollment.Reservations) < 1 || len(enrollment.Reservations) > 8 {
		return nil, ErrUnavailable
	}
	seen := map[string]bool{}
	paths := map[string]bool{}
	enrollment.Reservations = append([]ReservationSource{}, enrollment.Reservations...)
	for _, source := range enrollment.Reservations {
		if !safeText(source.ApplicationID, 32) || !filepath.IsAbs(source.Path) || filepath.Clean(source.Path) != source.Path ||
			seen[source.ApplicationID] || paths[source.Path] ||
			(source.Contract != "" && !protocol.IsReservationsContract(source.Contract)) {
			return nil, ErrUnavailable
		}
		seen[source.ApplicationID] = true
		paths[source.Path] = true
	}
	return &AuthorizedCatalog{client: client, enrollment: enrollment, inventoryGate: make(chan struct{}, 1)}, nil
}

type reservationSnapshot struct {
	values      []protocol.Reservations
	fingerprint string
}

func loadReservation(source ReservationSource, uid uint32) (protocol.Reservations, []byte, error) {
	fail := func() (protocol.Reservations, []byte, error) { return protocol.Reservations{}, nil, ErrUnavailable }
	if !protectedPath(filepath.Dir(source.Path)) {
		return fail()
	}
	before, err := os.Lstat(source.Path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 || before.Size() > protocol.MaxReservationsBytes {
		return fail()
	}
	stat, ok := before.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uid {
		return fail()
	}
	fd, err := syscall.Open(source.Path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fail()
	}
	file := os.NewFile(uintptr(fd), source.Path)
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return fail()
	}
	raw, err := io.ReadAll(io.LimitReader(file, protocol.MaxReservationsBytes+1))
	if err != nil || len(raw) > protocol.MaxReservationsBytes {
		return fail()
	}
	after, err := os.Lstat(source.Path)
	if err != nil || !os.SameFile(opened, after) || after.Mode().Perm() != opened.Mode().Perm() {
		return fail()
	}
	value, err := protocol.DecodeReservations(raw)
	expected := source.Contract
	if expected == "" {
		expected = protocol.ReservationsContract
	}
	if err != nil || value.ApplicationID != source.ApplicationID || value.Catalog != "codex" || value.Contract != expected {
		return fail()
	}
	return value, raw, nil
}
func (c *AuthorizedCatalog) snapshot() (reservationSnapshot, error) {
	value := reservationSnapshot{}
	hash := sha256.New()
	for _, source := range c.enrollment.Reservations {
		r, raw, err := loadReservation(source, c.enrollment.NativeUID)
		if err != nil {
			return reservationSnapshot{}, err
		}
		encoded, _ := json.Marshal([]any{source.ApplicationID, source.Path, string(raw)})
		hash.Write(encoded)
		for _, root := range r.PrivateRoots {
			resolved, err := filepath.EvalSymlinks(root)
			if err != nil {
				return reservationSnapshot{}, ErrUnavailable
			}
			info, err := os.Stat(resolved)
			if err != nil || !info.IsDir() {
				return reservationSnapshot{}, ErrUnavailable
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return reservationSnapshot{}, ErrUnavailable
			}
			anchor, _ := json.Marshal([]any{"private_root", root, resolved, stat.Dev, stat.Ino})
			hash.Write(anchor)
		}
		value.values = append(value.values, r)
	}
	value.fingerprint = hex.EncodeToString(hash.Sum(nil))
	return value, nil
}
func (c *AuthorizedCatalog) authorize(owner string, assertCurrent func() error) error {
	if owner != c.enrollment.WebMuxOwner || c.enrollment.NativeUID != uint32(os.Geteuid()) || assertCurrent == nil {
		return ErrNotAuthorized
	}
	if assertCurrent() != nil {
		return ErrNotAuthorized
	}
	return nil
}
func (c *AuthorizedCatalog) finish(owner string, assertCurrent func() error, before reservationSnapshot) error {
	if err := c.authorize(owner, assertCurrent); err != nil {
		return err
	}
	if err := c.client.current(); err != nil {
		return err
	}
	after, err := c.snapshot()
	if err != nil || after.fingerprint != before.fingerprint {
		return ErrUnavailable
	}
	// Recheck after producer reads as well: revocation during file IO withholds data.
	return c.authorize(owner, assertCurrent)
}
func (c *AuthorizedCatalog) excluded(thread Thread, snapshot reservationSnapshot) (bool, error) {
	if thread.Ephemeral {
		return true, nil
	}
	for _, r := range snapshot.values {
		hidden, err := r.Excludes(thread.ID, thread.ThreadSource, thread.Cwd, filepath.EvalSymlinks)
		if err != nil {
			return false, ErrUnavailable
		}
		if hidden {
			return true, nil
		}
	}
	return false, nil
}

type CatalogPage struct {
	Data                []Thread
	NextCursor          *string
	ObservedAtMS        int64
	ReservationRevision string
}

func (c *AuthorizedCatalog) List(ctx context.Context, owner, cursor string, assertCurrent func() error) (CatalogPage, error) {
	if err := c.authorize(owner, assertCurrent); err != nil {
		return CatalogPage{}, err
	}
	before, err := c.snapshot()
	if err != nil {
		return CatalogPage{}, err
	}
	// A producer read is not permission to start a subsequent native RPC.
	if err = c.authorize(owner, assertCurrent); err != nil {
		return CatalogPage{}, err
	}
	page, err := c.client.List(ctx, cursor, assertCurrent)
	if err != nil {
		return CatalogPage{}, err
	}
	result := CatalogPage{Data: []Thread{}, NextCursor: page.NextCursor, ReservationRevision: before.fingerprint}
	for _, thread := range page.Data {
		hidden, e := c.excluded(thread, before)
		if e != nil {
			return CatalogPage{}, e
		}
		if !hidden {
			result.Data = append(result.Data, thread)
		}
	}
	if err = c.finish(owner, assertCurrent, before); err != nil {
		return CatalogPage{}, err
	}
	result.ObservedAtMS = time.Now().UnixMilli()
	return result, nil
}
func (c *AuthorizedCatalog) ReadThread(ctx context.Context, owner, id string, assertCurrent func() error) (Thread, string, error) {
	if err := c.authorize(owner, assertCurrent); err != nil {
		return Thread{}, "", err
	}
	before, err := c.snapshot()
	if err != nil {
		return Thread{}, "", err
	}
	if err = c.authorize(owner, assertCurrent); err != nil {
		return Thread{}, "", err
	}
	thread, err := c.client.ReadThread(ctx, id, assertCurrent)
	if err != nil {
		return Thread{}, "", err
	}
	hidden, err := c.excluded(thread, before)
	if err != nil {
		return Thread{}, "", err
	}
	// Hidden and foreign targets have the same non-disclosing owner error.
	if hidden {
		return Thread{}, "", ErrNotAuthorized
	}
	if err = c.finish(owner, assertCurrent, before); err != nil {
		return Thread{}, "", err
	}
	return thread, before.fingerprint, nil
}

func (c *AuthorizedCatalog) Current() error { return c.client.current() }
func (c *AuthorizedCatalog) Check(owner string, assertCurrent func() error) (string, error) {
	if err := c.authorize(owner, assertCurrent); err != nil {
		return "", err
	}
	before, err := c.snapshot()
	if err != nil {
		return "", err
	}
	if err = c.finish(owner, assertCurrent, before); err != nil {
		return "", err
	}
	return before.fingerprint, nil
}
