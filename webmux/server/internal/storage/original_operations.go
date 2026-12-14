package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	ErrOriginalUnavailable = errors.New("original operation storage unavailable")
	ErrOriginalConflict    = errors.New("original operation identity changed")
	ErrOriginalCapacity    = errors.New("original operation capacity reached")
	ErrOriginalNotFound    = errors.New("original operation not observed")
	ErrOriginalRejected    = errors.New("native operation was not admitted")
)

const originalLimit = 256
const originalBytes = 4 * 1024 * 1024

// OriginalAdmission is host-private provenance, not execution/completion proof.
// Context must contain safe typed metadata only, never keys or other secrets.
type OriginalAdmission struct {
	Scope       string `yaml:"scope"`
	RequestID   string `yaml:"request_id"`
	Digest      string `yaml:"digest"`
	NativeID    string `yaml:"native_id"`
	Context     string `yaml:"context"`
	Disposition string `yaml:"disposition"`
	CreatedAtMS int64  `yaml:"created_at_ms"`
}
type originalDocument struct {
	Version int                          `yaml:"version"`
	StoreID string                       `yaml:"store_id"`
	Records map[string]OriginalAdmission `yaml:"records"`
}
type originalRequired struct {
	Version int    `yaml:"version"`
	StoreID string `yaml:"store_id"`
}

func originalID(v string) bool {
	if len(v) < 1 || len(v) > 192 || !((v[0] >= 'a' && v[0] <= 'z') || (v[0] >= 'A' && v[0] <= 'Z') || (v[0] >= '0' && v[0] <= '9')) {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:@-", c)) {
			return false
		}
	}
	return true
}
func originalDigest(v string) bool {
	if len(v) != 64 {
		return false
	}
	for _, c := range v {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func originalKey(scope, id string) string {
	digest := sha256.Sum256([]byte(scope + "\x00" + id))
	return hex.EncodeToString(digest[:])
}
func validOriginal(v OriginalAdmission) bool {
	return originalDigest(v.Scope) && originalID(v.RequestID) && originalDigest(v.Digest) && originalID(v.NativeID) &&
		len(v.Context) > 0 && len(v.Context) <= 8192 && utf8.ValidString(v.Context) &&
		(v.Disposition == "uncertain" || v.Disposition == "admitted" || v.Disposition == "rejected") && v.CreatedAtMS > 0 && v.CreatedAtMS <= 9007199254740991
}
func (s *Store) originalPaths() (string, string, string, error) {
	home, err := filepath.EvalSymlinks(s.Home)
	if err != nil {
		return "", "", "", ErrOriginalUnavailable
	}
	data := filepath.Join(home, "data")
	info, err := os.Lstat(data)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !originalPrivate(info) {
		return "", "", "", ErrOriginalUnavailable
	}
	return filepath.Join(data, "original-operations.lock"), filepath.Join(home, "original-operations.required.yaml"), filepath.Join(data, "original-operations.yaml"), nil
}
func originalPrivateFile(path string, maximum int64) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !originalPrivate(info) || info.Size() > maximum {
		return nil, ErrOriginalUnavailable
	}
	return info, nil
}
func originalRead(path string, maximum int64, out any) error {
	before, err := originalPrivateFile(path, maximum)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || !originalPrivate(opened) || opened.Size() != before.Size() || !opened.ModTime().Equal(before.ModTime()) {
		return ErrOriginalUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(f, maximum+1))
	if err != nil || int64(len(raw)) > maximum {
		return ErrOriginalUnavailable
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) || !originalPrivate(after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return ErrOriginalUnavailable
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
		return ErrOriginalUnavailable
	}
	return nil
}
func originalWrite(path string, value any) error {
	if _, err := os.Lstat(path); err == nil {
		if _, err = originalPrivateFile(path, originalBytes); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := yaml.Marshal(value)
	if err != nil || len(raw) > originalBytes {
		return ErrOriginalUnavailable
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".original-operation-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replaceOriginal(f.Name(), path)
}
func (s *Store) originalLocked(ctx context.Context) (string, string, func(), error) {
	lock, marker, data, err := s.originalPaths()
	if err != nil {
		return "", "", nil, err
	}
	return lockOriginalPaths(ctx, lock, marker, data)
}

// lockOriginalPaths is shared only by fixed internal journal families. Paths
// must never be derived from request-supplied names or identifiers.
func lockOriginalPaths(ctx context.Context, lock, marker, data string) (string, string, func(), error) {
	var err error
	if _, err = os.Lstat(lock); err == nil {
		if _, err = originalPrivateFile(lock, 0); err != nil {
			return "", "", nil, ErrOriginalUnavailable
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", nil, ErrOriginalUnavailable
	}
	file, err := os.OpenFile(lock, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return "", "", nil, ErrOriginalUnavailable
	}
	release := func() { unlockStateFile(file); _ = file.Close() }
	opened, err := file.Stat()
	pathInfo, pathErr := originalPrivateFile(lock, 0)
	if err != nil || pathErr != nil || !os.SameFile(opened, pathInfo) || !originalPrivate(opened) {
		release()
		return "", "", nil, ErrOriginalUnavailable
	}
	for {
		locked, err := tryLockStateFile(file)
		if err != nil {
			release()
			return "", "", nil, ErrOriginalUnavailable
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			release()
			return "", "", nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	info, err := os.Lstat(lock)
	if err != nil || !os.SameFile(opened, info) || !originalPrivate(info) {
		release()
		return "", "", nil, ErrOriginalUnavailable
	}
	return marker, data, release, nil
}
func loadOriginal(marker, data string, initialize bool) (originalDocument, error) {
	var required originalRequired
	markerErr := originalRead(marker, 4096, &required)
	var value originalDocument
	dataErr := originalRead(data, originalBytes, &value)
	if errors.Is(markerErr, os.ErrNotExist) && errors.Is(dataErr, os.ErrNotExist) {
		if !initialize {
			return value, ErrOriginalNotFound
		}
		var identity [32]byte
		if _, err := rand.Read(identity[:]); err != nil {
			return value, ErrOriginalUnavailable
		}
		required = originalRequired{Version: 1, StoreID: hex.EncodeToString(identity[:])}
		// A marker first makes interrupted initialization fail closed. Never turn
		// a missing/partial authoritative journal back into an empty operation set.
		if originalWrite(marker, required) != nil {
			return value, ErrOriginalUnavailable
		}
		value = originalDocument{Version: 1, StoreID: required.StoreID, Records: map[string]OriginalAdmission{}}
		if originalWrite(data, value) != nil {
			return value, ErrOriginalUnavailable
		}
	} else if markerErr != nil || dataErr != nil {
		return value, ErrOriginalUnavailable
	}
	if required.Version != 1 || value.Version != 1 || !originalDigest(required.StoreID) || required.StoreID != value.StoreID || value.Records == nil || len(value.Records) > originalLimit {
		return value, ErrOriginalUnavailable
	}
	for key, record := range value.Records {
		if !validOriginal(record) || key != originalKey(record.Scope, record.RequestID) {
			return value, ErrOriginalUnavailable
		}
	}
	return value, nil
}

// Positive native IDs are retained in bounded process custody before a fallible
// settlement write. They overlay only a still-valid matching durable original;
// missing/corrupt journals never become permission to dispatch or disclose.
type originalResultCustody struct {
	reservedNativeID string
	record           OriginalAdmission
}

func (s *Store) rememberOriginalResult(storeID, reservedNativeID string, record OriginalAdmission) {
	s.originalResultMu.Lock()
	defer s.originalResultMu.Unlock()
	if s.originalResults == nil {
		s.originalResults = make(map[string]originalResultCustody)
	}
	key := storeID + ":" + originalKey(record.Scope, record.RequestID)
	if _, ok := s.originalResults[key]; !ok && len(s.originalResults) >= originalLimit {
		return
	}
	s.originalResults[key] = originalResultCustody{reservedNativeID: reservedNativeID, record: record}
}
func (s *Store) originalResult(storeID string, record OriginalAdmission) (OriginalAdmission, error) {
	s.originalResultMu.Lock()
	defer s.originalResultMu.Unlock()
	custody, ok := s.originalResults[storeID+":"+originalKey(record.Scope, record.RequestID)]
	if !ok {
		return record, nil
	}
	known := custody.record
	if known.Scope != record.Scope || known.RequestID != record.RequestID || known.Digest != record.Digest || known.Context != record.Context || known.CreatedAtMS != record.CreatedAtMS ||
		record.Disposition == "rejected" || record.NativeID != known.NativeID && (record.Disposition != "uncertain" || record.NativeID != custody.reservedNativeID) {
		return OriginalAdmission{}, ErrOriginalUnavailable
	}
	if record.Disposition == "uncertain" {
		return known, nil
	}
	return record, nil
}

// AdmitOriginal reserves an uncertain original durably BEFORE effect. Existing
// originals (including uncertain ones) never invoke effect again, across native
// process restarts, Store instances, concurrent requests or session deletion.
// The callback must not recursively enter this journal. Do not use this as a
// general untrusted callback or claim that admission proves remote execution.
func (s *Store) AdmitOriginal(ctx context.Context, input OriginalAdmission, effect func() error) (OriginalAdmission, error) {
	if effect == nil {
		return OriginalAdmission{}, ErrOriginalConflict
	}
	return s.AdmitOriginalResult(ctx, input, func() (string, error) { return input.NativeID, effect() })
}

// AdmitOriginalResult preserves the same durable once-only reservation while
// recording an ID allocated by the native service. A lost/invalid result remains
// uncertain; neither readback nor a duplicate original invokes effect again.
func (s *Store) AdmitOriginalResult(ctx context.Context, input OriginalAdmission, effect func() (string, error)) (OriginalAdmission, error) {
	if ctx == nil || effect == nil || input.Disposition != "" || input.CreatedAtMS != 0 {
		return OriginalAdmission{}, ErrOriginalConflict
	}
	input.Disposition = "uncertain"
	input.CreatedAtMS = time.Now().UnixMilli()
	if !validOriginal(input) {
		return OriginalAdmission{}, ErrOriginalConflict
	}
	marker, data, release, err := s.originalLocked(ctx)
	if err != nil {
		return OriginalAdmission{}, err
	}
	defer release()
	value, err := loadOriginal(marker, data, false)
	if errors.Is(err, ErrOriginalNotFound) {
		err = ErrOriginalUnavailable
	}
	if err != nil {
		return OriginalAdmission{}, err
	}
	key := originalKey(input.Scope, input.RequestID)
	if prior, ok := value.Records[key]; ok {
		if prior.Digest != input.Digest || prior.Context != input.Context {
			return OriginalAdmission{}, ErrOriginalConflict
		}
		return s.originalResult(value.StoreID, prior)
	}
	if len(value.Records) >= originalLimit {
		return OriginalAdmission{}, ErrOriginalCapacity
	}
	if err = ctx.Err(); err != nil {
		return OriginalAdmission{}, err
	}
	value.Records[key] = input
	if originalWrite(data, value) != nil {
		return OriginalAdmission{}, ErrOriginalUnavailable
	}
	// Cancellation after reservation also consumes the original. No effect is
	// started, but readback remains uncertain rather than permitting a replay.
	if err = ctx.Err(); err != nil {
		return input, err
	}
	reservedNativeID := input.NativeID
	nativeID, effectErr := effect()
	if err = effectErr; err != nil {
		if !errors.Is(err, ErrOriginalRejected) {
			return input, nil
		}
		input.Disposition = "rejected"
	} else {
		if !originalID(nativeID) {
			return input, nil
		}
		input.NativeID = nativeID
		input.Disposition = "admitted"
		s.rememberOriginalResult(value.StoreID, reservedNativeID, input)
	}
	value.Records[key] = input
	// Finish original admission even if the request ended while effect ran.
	if originalWrite(data, value) != nil {
		input.Disposition = "uncertain"
		if effectErr == nil {
			s.rememberOriginalResult(value.StoreID, reservedNativeID, input)
		}
		return input, ErrOriginalUnavailable
	}
	return input, nil
}
func (s *Store) ReadOriginal(ctx context.Context, scope, requestID string) (OriginalAdmission, error) {
	if ctx == nil || !originalDigest(scope) || !originalID(requestID) {
		return OriginalAdmission{}, ErrOriginalConflict
	}
	marker, data, release, err := s.originalLocked(ctx)
	if err != nil {
		return OriginalAdmission{}, err
	}
	defer release()
	value, err := loadOriginal(marker, data, false)
	if err != nil {
		return OriginalAdmission{}, err
	}
	if err = ctx.Err(); err != nil {
		return OriginalAdmission{}, err
	}
	record, ok := value.Records[originalKey(scope, requestID)]
	if !ok {
		return OriginalAdmission{}, ErrOriginalNotFound
	}
	return s.originalResult(value.StoreID, record)
}

// ReconcileOriginal may persist positive native admission evidence only. Absence
// never becomes a rejected/not-started conclusion and never authorizes replay.
// observe is an internal read-only native identity check, not an RPC callback.
func (s *Store) ReconcileOriginal(ctx context.Context, scope, requestID string, observe func(OriginalAdmission) bool) (OriginalAdmission, error) {
	if ctx == nil || observe == nil || !originalDigest(scope) || !originalID(requestID) {
		return OriginalAdmission{}, ErrOriginalConflict
	}
	marker, data, release, err := s.originalLocked(ctx)
	if err != nil {
		return OriginalAdmission{}, err
	}
	defer release()
	value, err := loadOriginal(marker, data, false)
	if err != nil {
		return OriginalAdmission{}, err
	}
	if err = ctx.Err(); err != nil {
		return OriginalAdmission{}, err
	}
	key := originalKey(scope, requestID)
	record, ok := value.Records[key]
	if !ok {
		return OriginalAdmission{}, ErrOriginalNotFound
	}
	if record.Disposition != "uncertain" || !observe(record) {
		return record, nil
	}
	if err = ctx.Err(); err != nil {
		return record, err
	}
	confirmed := record
	confirmed.Disposition = "admitted"
	value.Records[key] = confirmed
	if originalWrite(data, value) != nil {
		return record, ErrOriginalUnavailable
	}
	return confirmed, nil
}

// InitializeOriginalOperations belongs to explicit administrator enrollment, never
// an ordinary runtime request or automatic recovery path. Partial prior state refuses
// initialization. Admission itself always requires the existing authoritative set.
func (s *Store) InitializeOriginalOperations(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", ErrOriginalConflict
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	marker, data, release, err := s.originalLocked(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	value, err := loadOriginal(marker, data, true)
	if err != nil {
		return "", err
	}
	return value.StoreID, nil
}

// OriginalOperationsIdentity observes enrolled state without initializing it.
func (s *Store) OriginalOperationsIdentity(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", ErrOriginalConflict
	}
	marker, data, release, err := s.originalLocked(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	value, err := loadOriginal(marker, data, false)
	if errors.Is(err, ErrOriginalNotFound) {
		err = ErrOriginalUnavailable
	}
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	return value.StoreID, nil
}
