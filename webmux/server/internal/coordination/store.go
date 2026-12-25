package coordination

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

var legacyBuckets = []string{"meta", "members", "claims", "messages", "inboxes", "outboxes", "receipts", "reservations", "fences"}
var buckets = append(append([]string{}, legacyBuckets...), "remote_outbox", "remote_inbox", "remote_active")

// ErrLedgerWriterBusy indicates that no transaction was started.
var ErrLedgerWriterBusy = errors.New("coordination ledger writer is busy")

type ledgerDB struct {
	*bolt.DB
	writer chan struct{}
	// released is closed and replaced each time the writer is released, so
	// waiters observe a release without occupying the writer themselves.
	mu       sync.Mutex
	released chan struct{}
}

func newLedgerDB(db *bolt.DB) *ledgerDB {
	return &ledgerDB{DB: db, writer: make(chan struct{}, 1), released: make(chan struct{})}
}

func (db *ledgerDB) release() {
	db.mu.Lock()
	<-db.writer
	close(db.released)
	db.released = make(chan struct{})
	db.mu.Unlock()
}

func (db *ledgerDB) Update(update func(*bolt.Tx) error) error {
	db.writer <- struct{}{}
	defer db.release()
	return db.DB.Update(update)
}

func (db *ledgerDB) tryUpdate(update func(*bolt.Tx) error) error {
	select {
	case db.writer <- struct{}{}:
		defer db.release()
		return db.DB.Update(update)
	default:
		return ErrLedgerWriterBusy
	}
}

// waitForRelease returns once no transaction holds the writer. It never
// reserves the writer: a probing reservation made concurrent waiters report
// each other as busy to tryUpdate and could livelock scoped views (#722).
func (db *ledgerDB) waitForRelease(ctx context.Context) error {
	db.mu.Lock()
	busy := len(db.writer) == cap(db.writer)
	released := db.released
	db.mu.Unlock()
	if !busy {
		return ctx.Err()
	}
	select {
	case <-released:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WaitForLedgerWriter waits without reserving the writer. Callers must acquire
// their current session snapshot again before trying a new transaction.
func (s *Service) WaitForLedgerWriter(ctx context.Context) error {
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.waitForRelease(ctx)
}

// Service has one owner per WEBMUX_HOME, like the session broker. All persistent
// transitions use one serializable transaction; no network/provider work occurs
// inside it. The database lock also refuses simultaneous processes using a home.
type Service struct {
	// AdmissionGate is immutable after startup and must perform no I/O.
	AdmissionGate func(owner string, project *Binding, action string) error
	// Policy is the optional server operating-mode gate; nil is used by standalone ledger clients.
	Policy func() bool
	home   string
	mu     sync.Mutex
	db     *ledgerDB
	closed bool
	Now    func() time.Time
}

func New(home string) *Service { return &Service{home: home, Now: time.Now} }
func (s *Service) database() (*ledgerDB, error) {
	if s.Policy != nil && !s.Policy() {
		return nil, ErrDisabled
	}
	return s.openDatabase()
}
func (s *Service) openDatabase() (*ledgerDB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if s.db != nil {
		return s.db, nil
	}
	directory := filepath.Join(s.home, "data", "coordination")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(filepath.Join(directory, "state.db"), 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	s.db = newLedgerDB(db)
	return s.db, nil
}
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}
func bucket(tx *bolt.Tx, name string) *bolt.Bucket { return tx.Bucket([]byte(name)) }
func get[T any](b *bolt.Bucket, key string) (T, bool, error) {
	var result T
	value := b.Get([]byte(key))
	if value == nil {
		return result, false, nil
	}
	err := json.Unmarshal(value, &result)
	return result, true, err
}
func put(b *bolt.Bucket, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return b.Put([]byte(key), data)
}
func readAll[T any](b *bolt.Bucket) ([]T, error) {
	out := []T{}
	err := b.ForEach(func(_, v []byte) error {
		if v == nil {
			return errors.New("unexpected nested record")
		}
		var entry T
		if err := json.Unmarshal(v, &entry); err != nil {
			return err
		}
		out = append(out, entry)
		return nil
	})
	return out, err
}
func initialize(tx *bolt.Tx, node string, now time.Time) error {
	if !validHex(node, 16) {
		return ErrInvalid
	}
	if meta := tx.Bucket([]byte("meta")); meta != nil {
		if string(meta.Get([]byte("node"))) != node {
			return ErrIdentity
		}
		if (string(meta.Get([]byte("version"))) != "1" && string(meta.Get([]byte("version"))) != "2" && string(meta.Get([]byte("version"))) != "3" && string(meta.Get([]byte("version"))) != "4") || len(meta.Get([]byte("key"))) != 32 || (string(meta.Get([]byte("enabled"))) != "1" && string(meta.Get([]byte("enabled"))) != "0") {
			return errors.New("invalid coordination database metadata")
		}
		required := buckets
		if string(meta.Get([]byte("version"))) == "1" {
			required = legacyBuckets
		}
		for _, name := range required {
			if bucket(tx, name) == nil {
				return errors.New("missing coordination database bucket")
			}
		}
		clock, exists, err := get[time.Time](meta, "clock")
		if err != nil || !exists || clock.IsZero() {
			return errors.New("invalid coordination authority clock")
		}
		if string(meta.Get([]byte("version"))) == "1" {
			for _, name := range []string{"remote_outbox", "remote_inbox", "remote_active"} {
				if _, err := tx.CreateBucket([]byte(name)); err != nil {
					return err
				}
			}
			epoch := make([]byte, 16)
			if _, err := rand.Read(epoch); err != nil {
				return err
			}
			if err := meta.Put([]byte("history_epoch"), []byte(hex.EncodeToString(epoch))); err != nil {
				return err
			}
			if err := meta.Put([]byte("version"), []byte("2")); err != nil {
				return err
			}
		}
		if !validHex(string(meta.Get([]byte("history_epoch"))), 16) {
			return errors.New("invalid coordination history epoch")
		}
		if string(meta.Get([]byte("version"))) == "2" {
			if err := meta.Put([]byte("version"), []byte("3")); err != nil {
				return err
			}
		}
		if string(meta.Get([]byte("version"))) == "4" && bucket(tx, "worker_queue") == nil {
			return errors.New("missing worker queue bucket")
		}
		return nil
	}
	for _, name := range buckets {
		if _, err := tx.CreateBucket([]byte(name)); err != nil {
			return err
		}
	}
	meta := bucket(tx, "meta")
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	for name, value := range map[string][]byte{"node": []byte(node), "version": []byte("3"), "key": key, "enabled": []byte("1")} {
		if err := meta.Put([]byte(name), value); err != nil {
			return err
		}
	}
	epoch := make([]byte, 16)
	if _, err := rand.Read(epoch); err != nil {
		return err
	}
	if err := meta.Put([]byte("history_epoch"), []byte(hex.EncodeToString(epoch))); err != nil {
		return err
	}
	return put(meta, "clock", now)
}
func enabled(tx *bolt.Tx) bool { return string(bucket(tx, "meta").Get([]byte("enabled"))) == "1" }
func authorityTime(tx *bolt.Tx, now time.Time) (time.Time, error) {
	previous, exists, err := get[time.Time](bucket(tx, "meta"), "clock")
	if err != nil {
		return now, err
	}
	now = now.UTC()
	if exists && now.Before(previous) {
		return previous, ErrClock
	}
	return now, put(bucket(tx, "meta"), "clock", now)
}
func sign(key []byte, data string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("webmux-session-coordination/v1\n" + data))
	return hex.EncodeToString(mac.Sum(nil))
}
func capability(tx *bolt.Tx, ref Ref) string {
	data, _ := json.Marshal(ref)
	payload := base64.RawURLEncoding.EncodeToString(data)
	return "wmc1." + payload + "." + sign(bucket(tx, "meta").Get([]byte("key")), payload)
}
func authenticate(tx *bolt.Tx, token string) (Member, error) {
	member, err := authenticateIdentity(tx, token)
	if err == nil && !member.Active {
		return member, ErrUnauthorized
	}
	return member, err
}

// authenticateIdentity verifies provenance and revocation, not live authority.
// Only broker-bound admission may use it before checking the current live run.
func authenticateIdentity(tx *bolt.Tx, token string) (Member, error) {
	member, err := signedMember(tx, token)
	if err != nil {
		return member, err
	}
	if !member.Present || member.Revoked != nil {
		return member, ErrUnauthorized
	}
	if member.Transport == ManagedCodexTransport && !managedMemberAuthorized(tx, member) {
		return member, ErrUnauthorized
	}
	return member, nil
}

// signedMember checks historical identity only. Its result grants no access.
func signedMember(tx *bolt.Tx, token string) (Member, error) {
	var member Member
	meta, members := bucket(tx, "meta"), bucket(tx, "members")
	if len(token) > 2048 || meta == nil || members == nil || len(meta.Get([]byte("key"))) != 32 {
		return member, ErrUnauthorized
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "wmc1" || !hmac.Equal([]byte(parts[2]), []byte(sign(meta.Get([]byte("key")), parts[1]))) {
		return member, ErrUnauthorized
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return member, ErrUnauthorized
	}
	var ref Ref
	if json.Unmarshal(raw, &ref) != nil || !validRef(ref) || ref.Node != string(meta.Get([]byte("node"))) {
		return member, ErrUnauthorized
	}
	member, exists, err := get[Member](members, ref.Key())
	if err != nil {
		return member, err
	}
	if !exists || member.Ref != ref {
		return member, ErrUnauthorized
	}
	return member, nil
}

// VerifyRetiredLocalMember opens the stopped controller's ledger read-only.
// It identifies the old local owner while leaving all capabilities revoked.
func VerifyRetiredLocalMember(home, token string, expected Ref, created time.Time) error {
	path := filepath.Join(home, "data", "coordination", "state.db")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("a private local coordination ledger is required")
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if err != nil {
		return errors.New("could not read the coordination ledger; stop the controller first")
	}
	defer db.Close()
	return db.View(func(tx *bolt.Tx) error {
		member, err := signedMember(tx, token)
		if err != nil || member.Ref != expected || member.Transport != "local" || member.Present || member.Active ||
			member.Revoked == nil || !created.After(*member.Revoked) {
			return errors.New("the ledger does not verify the retired local session and its original owner")
		}
		return nil
	})
}
func leaseDuration(seconds int) (time.Duration, bool) {
	if seconds == 0 {
		seconds = DefaultLease
	}
	return time.Duration(seconds) * time.Second, seconds >= 15 && seconds <= 900
}
func sequence(n uint64) []byte {
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, n)
	return key
}

func (s *Service) Subject(node, token string) (Ref, error) {
	return s.subject(node, token, true)
}

// ResolveCapabilitySubject authenticates identity for broker-bound admission.
// It grants no read/action authority: the caller must revalidate the live broker
// incarnation through AgentView/Execute with an authoritative session snapshot.
func (s *Service) ResolveCapabilitySubject(node, token string) (Ref, error) {
	return s.subject(node, token, false)
}

func (s *Service) subject(node, token string, requireActive bool) (Ref, error) {
	db, err := s.database()
	if err != nil {
		return Ref{}, err
	}
	var ref Ref
	err = db.View(func(tx *bolt.Tx) error {
		meta := bucket(tx, "meta")
		if meta == nil || string(meta.Get([]byte("node"))) != node {
			return ErrUnauthorized
		}
		if !enabled(tx) {
			return ErrDisabled
		}
		member, err := authenticateIdentity(tx, token)
		if err == nil && requireActive && !member.Active {
			err = ErrUnauthorized
		}
		if err != nil {
			return err
		}
		ref = member.Ref
		return nil
	})
	return ref, err
}
func (s *Service) MarkProvisioned(node string, ref Ref) error {
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.Update(func(tx *bolt.Tx) error {
		if err := initialize(tx, node, s.Now()); err != nil {
			return err
		}
		member, exists, err := get[Member](bucket(tx, "members"), ref.Key())
		if err != nil {
			return err
		}
		if !exists || member.Revoked != nil {
			return ErrUnauthorized
		}
		if member.Awareness == "interface-unprovisioned" {
			member.Awareness = "interface-provisioned"
			return put(bucket(tx, "members"), ref.Key(), member)
		}
		return nil
	})
}

// Gate all authority paths, including exact historical retries, before they can
// return a current grant. Read-only message history remains separately readable.
func (s *Service) admit(owner string, project *Binding, action string) error {
	if s.AdmissionGate != nil {
		return s.AdmissionGate(owner, project, action)
	}
	return nil
}
