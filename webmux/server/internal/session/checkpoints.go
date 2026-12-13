package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/config"
)

const maxSavedCheckpoints = 64

type savedCheckpoint struct {
	ID        string `yaml:"id"`
	Name      string `yaml:"name"`
	CreatedAt string `yaml:"created_at"`
	Subject   string `yaml:"subject"`
}

type Checkpoint struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  string `json:"created_at,omitempty"`
	Automatic  bool   `json:"automatic"`
	CanRestore bool   `json:"can_restore"`
}

type CheckpointList struct {
	Items     []Checkpoint `json:"items"`
	CanCreate bool         `json:"can_create"`
}

func (s Session) managesCheckpoints() bool {
	return s.Persistent && !s.Agent() && !s.HasSavedFields() && s.ManagedThread == "" &&
		s.Transport != "exec" && s.LocalStop == nil && (!s.LocalOwnerManaged || s.LocalOwnerAvailable)
}

func checkpointDigest(fields ...string) string {
	encoded, _ := json.Marshal(fields)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (s Session) checkpointSubject() string {
	if s.Recovery == nil || !s.Recovery.Activity.NativeRecoverable() {
		return ""
	}
	a := s.Recovery.Activity
	return checkpointDigest(a.CLI, a.NativeSessionID, a.Cwd)
}

func (s Session) automaticCheckpoint() string {
	if s.Recovery == nil || s.checkpointSubject() == "" {
		return ""
	}
	a, task := s.Recovery.Activity, s.Recovery.Task
	if task == nil || task.Status != "in-progress" || task.Validate() != nil ||
		task.NativeSessionID != a.NativeSessionID || task.Provider != a.CLI {
		return ""
	}
	// Source refreshes for the same task must not resurrect a deleted point.
	return "automatic-" + checkpointDigest(task.Provider, task.NativeSessionID, task.Scope, task.TaskID)
}

func (s Session) automaticCheckpointDiscarded() bool {
	id := s.automaticCheckpoint()
	return id != "" && slices.Contains(s.DiscardedCheckpoints, id)
}

func (s Session) canRestoreCheckpoint(id string) bool {
	subject := s.checkpointSubject()
	if subject == "" || !s.managesCheckpoints() {
		return false
	}
	if id == s.automaticCheckpoint() {
		return !s.automaticCheckpointDiscarded()
	}
	return slices.ContainsFunc(s.Checkpoints, func(saved savedCheckpoint) bool {
		return saved.ID == id && saved.Subject == subject
	})
}

func (b *Broker) Checkpoints(owner, id string) (CheckpointList, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return CheckpointList{}, err
	}
	s := e.value
	list := CheckpointList{Items: []Checkpoint{}}
	if !s.managesCheckpoints() {
		return list, nil
	}
	list.CanCreate = s.checkpointSubject() != "" && len(s.Checkpoints) < maxSavedCheckpoints
	r := e.run
	waiting := r != nil && r.recoveryReady && r.recoveryControl != nil && r.recoveryControl.Mode == "waiting" &&
		(s.Recovery == nil || s.Recovery.Intent == nil ||
			(s.Recovery.Intent.Outcome != "requested" && s.Recovery.Intent.Outcome != "uncertain"))
	if automatic := s.automaticCheckpoint(); automatic != "" && !s.automaticCheckpointDiscarded() {
		list.Items = append(list.Items, Checkpoint{ID: automatic, Name: "Automatic checkpoint", Automatic: true, CanRestore: waiting})
	}
	for _, saved := range s.Checkpoints {
		list.Items = append(list.Items, Checkpoint{
			ID: saved.ID, Name: saved.Name, CreatedAt: saved.CreatedAt,
			CanRestore: waiting && s.canRestoreCheckpoint(saved.ID),
		})
	}
	return list, nil
}

func (b *Broker) EditCheckpoint(owner, id, checkpointID, name string, deletePoint bool) error {
	name = strings.TrimSpace(name)
	if !deletePoint && (name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, unicode.IsControl)) {
		return &config.ValidationError{Message: "Use a checkpoint name between 1 and 80 characters."}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return err
	}
	if b.closed {
		return ErrClosed
	}
	s := &e.value
	if !s.managesCheckpoints() {
		return &config.ValidationError{Message: "This terminal does not support checkpoint management."}
	}
	previous, discarded := s.Checkpoints, s.DiscardedCheckpoints
	switch {
	case checkpointID == "" && !deletePoint:
		subject := s.checkpointSubject()
		if subject == "" || len(previous) >= maxSavedCheckpoints {
			return &config.ValidationError{Message: "A verified native conversation and a free checkpoint slot are required."}
		}
		newID, err := uuid()
		if err != nil {
			return err
		}
		s.Checkpoints = append(slices.Clone(previous), savedCheckpoint{ID: newID, Name: name, CreatedAt: now(), Subject: subject})
	case deletePoint && checkpointID != "" && checkpointID == s.automaticCheckpoint():
		if slices.Contains(discarded, checkpointID) {
			return nil
		}
		s.DiscardedCheckpoints = append(slices.Clone(discarded), checkpointID)
	default:
		index := slices.IndexFunc(previous, func(saved savedCheckpoint) bool { return saved.ID == checkpointID })
		if index < 0 {
			return ErrNotFound
		}
		s.Checkpoints = slices.Clone(previous)
		if deletePoint {
			s.Checkpoints = slices.Delete(s.Checkpoints, index, index+1)
		} else {
			s.Checkpoints[index].Name = name
		}
	}
	if err := b.persistLocked(); err != nil {
		s.Checkpoints, s.DiscardedCheckpoints = previous, discarded
		return err
	}
	return nil
}

func (b *Broker) RestoreCheckpoint(owner, id, checkpointID string, input RecoveryRequest) (RecoveryResult, error) {
	if checkpointID == "" {
		return RecoveryResult{}, ErrNotFound
	}
	if input.Kind != "native" || input.Context != "" || input.NativeSessionID != "" {
		return RecoveryResult{}, &config.ValidationError{Message: "A checkpoint restores its original native conversation."}
	}
	input.checkpointID = checkpointID
	result, err := b.Recover(owner, id, input)
	if errors.Is(err, ErrRecoveryPreviewStale) {
		return RecoveryResult{}, ErrRecoveryConflict
	}
	return result, err
}
