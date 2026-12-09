package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrPresentationExpired = errors.New("presentation request expired")

// PresentationOperation records a UI effect, never provider execution. Context
// is a bounded typed selection projection; no token, credential or terminal input.
// Claimed is deliberately uncertain until the exact recipient acknowledges its
// visible view. A claimed intent can never be claimed again, even after restart.
type PresentationOperation struct {
	ReceiverHash      string `yaml:"receiver_hash"`
	Account           string `yaml:"account"`
	SessionID         string `yaml:"session_id"`
	Generation        uint64 `yaml:"generation"`
	Owner             string `yaml:"owner"`
	Scope             string `yaml:"scope"`
	GrantID           string `yaml:"grant_id"`
	RequestID         string `yaml:"request_id"`
	Digest            string `yaml:"digest"`
	ViewID            string `yaml:"view_id"`
	WindowID          string `yaml:"window_id"`
	WindowIncarnation string `yaml:"window_incarnation"`
	Context           string `yaml:"context"`
	Phase             string `yaml:"phase"`
	CreatedAtMS       int64  `yaml:"created_at_ms"`
	ExpiresAtMS       int64  `yaml:"expires_at_ms"`
}

type PresentationLimits struct{ Total, PerMinute int }
type presentationDocument struct {
	Version int                              `yaml:"version"`
	StoreID string                           `yaml:"store_id"`
	Records map[string]PresentationOperation `yaml:"records"`
}

func PresentationOperationKey(scope, requestID string) string { return originalKey(scope, requestID) }

func validPresentation(op PresentationOperation) bool {
	phase := op.Phase == "review" || op.Phase == "queued" || op.Phase == "claimed" || op.Phase == "rendered" || op.Phase == "rejected" || op.Phase == "expired"
	return phase && originalDigest(op.ReceiverHash) && len(op.Account) > 0 && len(op.Account) <= 256 && utf8.ValidString(op.Account) && !strings.ContainsFunc(op.Account, unicode.IsControl) && originalID(op.SessionID) && op.Generation > 0 && originalDigest(op.Owner) && originalDigest(op.Scope) && originalID(op.GrantID) &&
		originalID(op.RequestID) && originalDigest(op.Digest) && originalID(op.ViewID) &&
		originalID(op.WindowID) && originalID(op.WindowIncarnation) &&
		len(op.Context) > 0 && len(op.Context) <= 12*1024 && utf8.ValidString(op.Context) &&
		op.CreatedAtMS > 0 && op.CreatedAtMS <= 9007199254740991 && op.ExpiresAtMS > op.CreatedAtMS && op.ExpiresAtMS <= 9007199254740991
}

func (s *Store) presentationLocked(ctx context.Context) (string, string, func(), error) {
	if ctx == nil {
		return "", "", nil, ErrOriginalConflict
	}
	lock, _, _, err := s.originalPaths()
	if err != nil {
		return "", "", nil, err
	}
	data := filepath.Dir(lock)
	return lockOriginalPaths(ctx, filepath.Join(data, "presentation-operations.lock"),
		filepath.Join(filepath.Dir(data), "presentation-operations.required.yaml"), filepath.Join(data, "presentation-operations.yaml"))
}

func loadPresentations(marker, data string, initialize bool) (presentationDocument, error) {
	var required originalRequired
	markerErr := originalRead(marker, 4096, &required)
	var doc presentationDocument
	dataErr := originalRead(data, originalBytes, &doc)
	if errors.Is(markerErr, os.ErrNotExist) && errors.Is(dataErr, os.ErrNotExist) {
		if !initialize {
			return doc, ErrOriginalNotFound
		}
		var identity [32]byte
		if _, err := rand.Read(identity[:]); err != nil {
			return doc, ErrOriginalUnavailable
		}
		required = originalRequired{Version: 1, StoreID: hex.EncodeToString(identity[:])}
		// A surviving marker makes partial initialization/deletion fail closed.
		if originalWrite(marker, required) != nil {
			return doc, ErrOriginalUnavailable
		}
		doc = presentationDocument{Version: 1, StoreID: required.StoreID, Records: map[string]PresentationOperation{}}
		if originalWrite(data, doc) != nil {
			return doc, ErrOriginalUnavailable
		}
	} else if markerErr != nil || dataErr != nil {
		return doc, ErrOriginalUnavailable
	}
	if required.Version != 1 || doc.Version != 1 || !originalDigest(doc.StoreID) || doc.StoreID != required.StoreID || doc.Records == nil || len(doc.Records) > originalLimit {
		return doc, ErrOriginalUnavailable
	}
	for key, op := range doc.Records {
		if !validPresentation(op) || key != PresentationOperationKey(op.Scope, op.RequestID) {
			return doc, ErrOriginalUnavailable
		}
	}
	return doc, nil
}

// AdmitPresentation atomically queues one immutable original. Rejected budget
// decisions are also durable: a retry cannot turn the same original into a new
// effect later. No external effect occurs while admitting the queue entry.
func (s *Store) AdmitPresentation(ctx context.Context, op PresentationOperation, limits PresentationLimits) (PresentationOperation, error) {
	if op.CreatedAtMS != 0 || (op.Phase != "review" && op.Phase != "queued") || limits.Total < 1 || limits.Total > 100 || limits.PerMinute < 1 || limits.PerMinute > 60 {
		return PresentationOperation{}, ErrOriginalConflict
	}
	op.CreatedAtMS = time.Now().UnixMilli()
	if !validPresentation(op) {
		return PresentationOperation{}, ErrOriginalConflict
	}
	marker, data, release, err := s.presentationLocked(ctx)
	if err != nil {
		return PresentationOperation{}, err
	}
	defer release()
	doc, err := loadPresentations(marker, data, true)
	if err != nil {
		return PresentationOperation{}, err
	}
	key := PresentationOperationKey(op.Scope, op.RequestID)
	if prior, ok := doc.Records[key]; ok {
		if prior.Digest != op.Digest || prior.Context != op.Context || prior.Owner != op.Owner || prior.Account != op.Account || prior.SessionID != op.SessionID || prior.Generation != op.Generation || prior.GrantID != op.GrantID ||
			prior.ReceiverHash != op.ReceiverHash || prior.WindowID != op.WindowID || prior.WindowIncarnation != op.WindowIncarnation || prior.ExpiresAtMS != op.ExpiresAtMS {
			return PresentationOperation{}, ErrOriginalConflict
		}
		return prior, nil
	}
	if len(doc.Records) >= originalLimit {
		return PresentationOperation{}, ErrOriginalCapacity
	}
	total, recent, ownerRecords, scopeRecords := 0, 0, 0, 0
	for _, v := range doc.Records {
		if v.Owner == op.Owner {
			ownerRecords++
		}
		if v.Scope == op.Scope {
			scopeRecords++
			if v.Phase != "rejected" {
				total++
				if v.CreatedAtMS > op.CreatedAtMS-60000 {
					recent++
				}
			}
		}
	}
	// One scoped credential/account cannot consume the whole server journal by
	// submitting new IDs after its effect budget has already been exhausted.
	if ownerRecords >= 128 || scopeRecords >= limits.Total+8 {
		return PresentationOperation{}, ErrOriginalCapacity
	}
	if total >= limits.Total || recent >= limits.PerMinute {
		op.Phase = "rejected"
	}
	if err = ctx.Err(); err != nil {
		return PresentationOperation{}, err
	}
	doc.Records[key] = op
	if originalWrite(data, doc) != nil {
		return PresentationOperation{}, ErrOriginalUnavailable
	}
	return op, nil
}

func (s *Store) Presentation(ctx context.Context, key string) (PresentationOperation, error) {
	return s.presentationAt(ctx, key, time.Now().UnixMilli())
}

// Expiry is an authoritative no-effect decision, serialized with the claim.
// Formatting a previously captured snapshot cannot prove non-consumption.
func (s *Store) presentationAt(ctx context.Context, key string, nowMS int64) (PresentationOperation, error) {
	if !originalDigest(key) {
		return PresentationOperation{}, ErrOriginalConflict
	}
	marker, data, release, err := s.presentationLocked(ctx)
	if err != nil {
		return PresentationOperation{}, err
	}
	defer release()
	doc, err := loadPresentations(marker, data, false)
	if err != nil {
		return PresentationOperation{}, err
	}
	if err = ctx.Err(); err != nil {
		return PresentationOperation{}, err
	}
	op, ok := doc.Records[key]
	if !ok {
		return PresentationOperation{}, ErrOriginalNotFound
	}

	if (op.Phase == "review" || op.Phase == "queued") && op.ExpiresAtMS <= nowMS {
		op.Phase = "expired"
		doc.Records[key] = op
		if originalWrite(data, doc) != nil {
			return PresentationOperation{}, ErrOriginalUnavailable
		}
	}
	return op, nil
}

func (s *Store) PresentationsForWindow(ctx context.Context, owner, window, incarnation string) ([]PresentationOperation, error) {
	if !originalDigest(owner) || !originalID(window) || !originalID(incarnation) {
		return nil, ErrOriginalConflict
	}
	marker, data, release, err := s.presentationLocked(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	doc, err := loadPresentations(marker, data, false)
	if errors.Is(err, ErrOriginalNotFound) {
		return []PresentationOperation{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	rows := []PresentationOperation{}
	for _, op := range doc.Records {
		if op.Owner == owner && op.WindowID == window && op.WindowIncarnation == incarnation {
			rows = append(rows, op)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAtMS == rows[j].CreatedAtMS {
			return rows[i].RequestID < rows[j].RequestID
		}
		return rows[i].CreatedAtMS < rows[j].CreatedAtMS
	})
	return rows, nil
}

// TransitionPresentation fences decisions to one owner/document and performs a
// durable compare-and-swap. The true return value is a single-use effect ticket
// only for queued->claimed. Retrying that transition returns false, never a new
// ticket. A crash after consumption retains uncertainty rather than replaying.
func (s *Store) TransitionPresentation(ctx context.Context, key, owner, window, incarnation, from, to string) (PresentationOperation, bool, error) {
	allowed := from == "review" && (to == "queued" || to == "rejected") || from == "queued" && to == "claimed" || from == "claimed" && to == "rendered"
	if !allowed || !originalDigest(key) || !originalDigest(owner) || !originalID(window) || !originalID(incarnation) {
		return PresentationOperation{}, false, ErrOriginalConflict
	}
	marker, data, release, err := s.presentationLocked(ctx)
	if err != nil {
		return PresentationOperation{}, false, err
	}
	defer release()
	doc, err := loadPresentations(marker, data, false)
	if err != nil {
		return PresentationOperation{}, false, err
	}
	op, ok := doc.Records[key]
	if !ok || op.Owner != owner || op.WindowID != window || op.WindowIncarnation != incarnation {
		return PresentationOperation{}, false, ErrOriginalNotFound
	}
	if op.Phase == to {
		return op, false, nil
	}
	if op.Phase != from {
		return op, false, ErrOriginalConflict
	}
	if (to == "queued" || to == "claimed") && op.ExpiresAtMS <= time.Now().UnixMilli() {
		return op, false, ErrPresentationExpired
	}
	if err = ctx.Err(); err != nil {
		return op, false, err
	}
	op.Phase = to
	doc.Records[key] = op
	if originalWrite(data, doc) != nil {
		return PresentationOperation{}, false, ErrOriginalUnavailable
	}
	return op, true, nil
}
