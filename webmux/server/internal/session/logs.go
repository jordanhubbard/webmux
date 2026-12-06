package session

import (
	"errors"
	"fmt"
	"github.com/jordanhubbard/webmux/server/internal/config"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// LogInfo describes a retained file, not the configured recording preference.
type LogInfo struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modified_at"`
	Readable   bool   `json:"readable"`
	Recording  bool   `json:"recording"`
	Referenced bool   `json:"referenced"`
}
type LogInventory struct {
	SessionID string    `json:"session_id"`
	Exists    bool      `json:"exists"`
	Recording bool      `json:"recording"`
	Logs      []LogInfo `json:"logs"`
	Next      string    `json:"next,omitempty"`
}

func logNameFor(id, name string) bool {
	return safeSessionID(id) == id && filepath.Base(name) == name &&
		strings.HasPrefix(name, "session-"+id+"-") && strings.HasSuffix(name, ".log") && !strings.ContainsAny(name, "/\\\x00")
}

// OpenLog never accepts an arbitrary path or a recovery reference as authority.
// Ownership is checked before disk access; opening is confined to the log root.
func (b *Broker) OpenLog(owner, id, name string) (*os.File, error) {
	b.mu.Lock()
	_, err := b.ownedLocked(owner, id)
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !logNameFor(id, name) {
		return nil, fs.ErrNotExist
	}
	root, err := os.OpenRoot(filepath.Join(b.store.Home, "logs", "sessions"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fs.ErrPermission
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		f.Close()
		return nil, fs.ErrPermission
	}
	return f, nil
}

// Logs includes unreferenced generations. Pagination is lexical and not a frozen
// snapshot: new files may appear between pages. Existence includes empty files.
func (b *Broker) Logs(owner, id, after string, limit int) (LogInventory, error) {
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return LogInventory{}, err
	}
	active := ""
	if e.run != nil && e.run.log.active() {
		active = e.run.log.name
	}
	references := map[string]bool{}
	if e.value.Recovery != nil {
		for _, name := range e.value.Recovery.Transcripts {
			references[name] = true
		}
	}
	b.mu.Unlock()
	result := LogInventory{SessionID: id, Recording: active != "", Logs: []LogInfo{}}
	if limit < 1 || limit > 100 {
		return result, fmt.Errorf("log limit must be 1..100")
	}
	if after != "" && !logNameFor(id, after) {
		return result, &config.ValidationError{Message: "invalid log cursor"}
	}
	root, err := os.OpenRoot(filepath.Join(b.store.Home, "logs", "sessions"))
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return result, err
	}
	defer dir.Close()
	names := []string{}
	// Bound retained names, not directory scan batches. A capacity error is never
	// reported as an empty or complete history.
	scanned := 0
	for {
		batch, readErr := dir.ReadDir(256)
		scanned += len(batch)
		if scanned > 100000 {
			return result, fmt.Errorf("log directory scan capacity exceeded")
		}
		for _, entry := range batch {
			if !logNameFor(id, entry.Name()) {
				continue
			}
			info, e := entry.Info()
			if e != nil {
				return result, e
			}
			if !info.Mode().IsRegular() {
				continue
			}
			result.Exists = true
			if entry.Name() > after {
				names = append(names, entry.Name())
			}
			if len(names) > 10000 {
				return result, fmt.Errorf("log inventory capacity exceeded")
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return result, readErr
			}
			break
		}
	}
	sort.Strings(names)
	if len(names) > limit {
		names = names[:limit]
		result.Next = names[len(names)-1]
	}
	for _, name := range names {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return result, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		f, openErr := b.OpenLog(owner, id, name)
		if f != nil {
			f.Close()
		}
		result.Logs = append(result.Logs, LogInfo{Name: name, Size: info.Size(), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano), Readable: openErr == nil, Recording: name == active, Referenced: references[name]})
	}
	return result, nil
}
