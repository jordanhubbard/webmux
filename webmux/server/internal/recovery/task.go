package recovery

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
)

// TaskCheckpoint retains provider task boundaries, never prompts, answers or
// tool output. Byte positions order records within the exact native journal;
// wall-clock times and terminal repaint cannot establish a new task.
type TaskCheckpoint struct {
	NativeOpenCode       *OpenCodeTaskBoundary `json:"native_opencode,omitempty" yaml:"native_opencode,omitempty"`
	NativeGoal           *NativeGoalState      `json:"native_goal,omitempty" yaml:"native_goal,omitempty"`
	ClaudePermissionMode string                `json:"claude_permission_mode,omitempty" yaml:"claude_permission_mode,omitempty"`
	ClaudeSettingsProof  string                `json:"claude_settings_proof,omitempty" yaml:"claude_settings_proof,omitempty"`
	ClaudeTransportProof string                `json:"claude_transport_proof,omitempty" yaml:"claude_transport_proof,omitempty"`
	Signature            string                `json:"signature,omitempty" yaml:"signature,omitempty"`
	Provider             string                `json:"provider" yaml:"provider"`
	NativeSessionID      string                `json:"native_session_id,omitempty" yaml:"native_session_id,omitempty"`
	TaskID               string                `json:"task_id,omitempty" yaml:"task_id,omitempty"`
	Scope                string                `json:"scope,omitempty" yaml:"scope,omitempty"`
	Status               string                `json:"status" yaml:"status"`
	Reason               string                `json:"reason,omitempty" yaml:"reason,omitempty"`
	SourceFile           string                `json:"source_file,omitempty" yaml:"source_file,omitempty"`
	SourceBytes          int64                 `json:"source_bytes,omitempty" yaml:"source_bytes,omitempty"`
	SourceModified       int64                 `json:"source_modified,omitempty" yaml:"source_modified,omitempty"`
	SourceDigest         string                `json:"source_digest,omitempty" yaml:"source_digest,omitempty"`
	BoundaryOffset       int64                 `json:"boundary_offset,omitempty" yaml:"boundary_offset,omitempty"`
	Sequence             uint64                `json:"sequence,omitempty" yaml:"sequence,omitempty"`
}

const (
	codexToolOutcomeUncertainReason      = "native-codex-tool-outcome-uncertain"
	codexShellExitUnverifiedReason       = "native-codex-shell-exit-unverified"
	codexCodeModeEffectsUnverifiedReason = "native-codex-code-mode-effects-unverified"
)

// DiagnosticReason returns a known reason code safe for the server log.
// A checkpoint received from a worker may contain free-form reason text.
func (t *TaskCheckpoint) DiagnosticReason() string {
	if t.Status == "blocked" && t.Provider == "codex" {
		switch t.Reason {
		case codexToolOutcomeUncertainReason, codexShellExitUnverifiedReason, codexCodeModeEffectsUnverifiedReason:
			return t.Reason
		}
	}
	if t.Status != "unknown" {
		return ""
	}
	if t.Provider == "claude" {
		switch t.Reason {
		case claudeToolOutcomeUncertainReason, claudeUserInterruptedReason:
			return t.Reason
		}
	}
	switch t.Reason {
	case claudeBackgroundPendingReason,
		"incomplete-or-unreadable-task-record",
		"malformed-task-record",
		"native-configuration-unavailable",
		"native-goal-binding-mismatch",
		"native-goal-history-conflict",
		"native-goal-later-turn-ambiguous",
		"native-goal-store-unavailable",
		"native-identity-unavailable",
		"native-journal-behind-checkpoint",
		"native-journal-binding-mismatch",
		"native-journal-changed-during-observation",
		"native-journal-durability-unavailable",
		"native-journal-history-conflict",
		"native-journal-outside-account",
		"native-journal-unavailable",
		"native-opencode-history-conflict",
		"native-opencode-identity-unavailable",
		"native-opencode-store-durability-unavailable",
		"native-opencode-store-unavailable",
		"native-opencode-task-boundary-unavailable",
		"no-structured-task-boundary",
		"provider-goal-status-unavailable",
		"provider-history-rolled-back",
		"provider-task-evidence-unavailable",
		"recording-paused",
		"task-checkpoint-integrity-unavailable",
		"task-identity-unavailable":
		return t.Reason
	default:
		return "unclassified"
	}
}

func sealTaskCheckpoint(checkpoint *TaskCheckpoint, key string) *TaskCheckpoint {
	copy := checkpoint.Clone()
	copy.Signature = ""
	data, _ := json.Marshal(copy)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(data)
	copy.Signature = base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return copy
}

func authenticTaskCheckpoint(checkpoint *TaskCheckpoint, key string) bool {
	if checkpoint == nil || key == "" || checkpoint.Signature == "" {
		return false
	}
	want := sealTaskCheckpoint(checkpoint, key)
	return hmac.Equal([]byte(checkpoint.Signature), []byte(want.Signature))
}

func (t *TaskCheckpoint) Clone() *TaskCheckpoint {
	if t == nil {
		return nil
	}
	copy := *t
	if t.NativeOpenCode != nil {
		native := *t.NativeOpenCode
		copy.NativeOpenCode = &native
	}
	if t.NativeGoal != nil {
		goal := *t.NativeGoal
		copy.NativeGoal = &goal
	}
	return &copy
}

func (t *TaskCheckpoint) AllowsAutomaticNative(a *Activity) bool {
	return t.AllowsAutomaticNativeOnHost(a, nil)
}

func (t *TaskCheckpoint) AllowsAutomaticNativeOnHost(a *Activity, control *Event) bool {
	if t == nil || !a.NativeRecoverable() || a.Configuration == nil || a.Configuration.Version != 2 ||
		a.Configuration.Validate(a.CLI) != nil || t.Status != "in-progress" || t.Validate() != nil ||
		t.Provider != a.CLI || t.NativeSessionID != a.NativeSessionID {
		return false
	}
	if t.Provider == "opencode" {
		return (a.Platform == "linux" || a.Platform == "darwin") && a.CLIVersion == openCodeV2Version &&
			a.NativeEvidence == "native-api" && currentOpenCodeProfile(a.Configuration.OpenCodeProfile) && a.Configuration.OpenCodePluginProof != "" &&
			t.NativeOpenCode != nil && t.SourceFile == a.NativeStateFile && t.Reason != openCodeSnapshotDurabilityUnavailable &&
			control != nil && control.Mode == "waiting" && a.ExecutionBoot.valid() &&
			control.ExecutionBoot.valid() && a.ExecutionBoot.Host == control.ExecutionBoot.Host
	}
	// Legacy snapshots can still be reviewed and resumed manually, but cannot
	// identify which runtime an unattended continuation would execute.
	sharedRestart := a.NativeEvidence == "native-selection" && control != nil &&
		control.Mode == "waiting" && a.ExecutionBoot.restartedOn(control.ExecutionBoot)
	windowsRestart := a.Platform == "windows" && a.NativeEvidence == rebootCheckpointEvidence &&
		control != nil && control.Mode == "waiting" && a.ExecutionBoot.restartedOn(control.ExecutionBoot)
	linuxExit := a.Platform == "linux" && a.NativeEvidence == codexWriterExitEvidence &&
		control != nil && control.Mode == "waiting" && control.Instance != a.ShellInstance
	return t.Provider == "codex" && (a.CanAutoResumeNative() || sharedRestart || windowsRestart || linuxExit)
}

func (t *TaskCheckpoint) Validate() error {
	if t == nil || len(t.Provider) > 4096 || t.SourceBytes < 0 || t.BoundaryOffset < 0 || t.BoundaryOffset > t.SourceBytes {
		return errors.New("invalid task checkpoint")
	}
	switch t.Status {
	case "unknown", "in-progress", "complete", "paused", "blocked":
	default:
		return errors.New("unknown task checkpoint status")
	}
	for _, value := range []string{t.Provider, t.NativeSessionID, t.TaskID, t.Reason, t.SourceFile} {
		if len(value) > 4096 || strings.ContainsFunc(value, unicode.IsControl) {
			return errors.New("invalid task checkpoint metadata")
		}
	}
	if t.Scope != "" && t.Scope != "turn" && t.Scope != "goal" {
		return errors.New("invalid task checkpoint scope")
	}
	if t.NativeGoal != nil && (t.Provider != "codex" || !ValidNativeID("codex", t.NativeSessionID) || t.NativeGoal.validate(t.NativeSessionID) != nil || t.NativeGoal.ObservedTurnOffset > t.SourceBytes) {
		return errors.New("invalid native goal checkpoint")
	}
	claudePending := t.Provider == "claude" && t.Status == "in-progress" && t.Scope == "turn" &&
		(t.Reason == claudePromptPendingReason || t.Reason == claudeFollowupPendingReason)
	if t.ClaudeTransportProof != "" && (!claudePending || !validBootDigest(t.ClaudeTransportProof)) {
		return errors.New("invalid Claude transport proof")
	}
	if t.ClaudePermissionMode != "" && (!claudePending || !validClaudePermissionMode(t.ClaudePermissionMode)) ||
		t.ClaudeSettingsProof != "" && (!claudePending || !validBootDigest(t.ClaudeSettingsProof)) {
		return errors.New("invalid Claude launch policy evidence")
	}
	if t.NativeOpenCode != nil {
		return t.validateOpenCodeBoundary()
	}
	if t.Status != "unknown" {
		digest, err := hex.DecodeString(t.SourceDigest)
		nativeStatus := t.Provider == "codex" ||
			t.Provider == "claude" && t.Status == "complete" && t.Scope == "turn" && t.Reason == claudeCompleteReason ||
			claudePending
		if !nativeStatus || !ValidNativeID(t.Provider, t.NativeSessionID) || !validTaskID(t.TaskID) || !filepath.IsAbs(t.SourceFile) || err != nil || len(digest) != sha256.Size || t.BoundaryOffset == 0 || t.Sequence == 0 || t.Sequence == 1 && !claudePending {
			return errors.New("task checkpoint lacks native evidence")
		}
	}
	return nil
}

func validTaskID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-", r))
	}) < 0
}

func unknownTask(a Activity, reason string) *TaskCheckpoint {
	return &TaskCheckpoint{Provider: a.CLI, NativeSessionID: a.NativeSessionID, Status: "unknown", Reason: reason}
}

// observeNativeTask reads provider evidence without publishing a checkpoint.
func observeNativeTask(ctx context.Context, a Activity, previous *TaskCheckpoint) *TaskCheckpoint {
	return inspectNativeTask(ctx, a, previous, false)
}

func inspectNativeTask(ctx context.Context, a Activity, previous *TaskCheckpoint, publish bool) *TaskCheckpoint {
	if a.CLI == "opencode" {
		return inspectOpenCodeTask(ctx, a, previous, publish)
	}
	if a.CLI == "claude" {
		return inspectClaudeTask(ctx, a, previous)
	}
	if a.CLI != "codex" {
		return unknownTask(a, "provider-task-evidence-unavailable")
	}
	trustedIdentity := a.NativeEvidence == "process-state" || a.NativeEvidence == "native-selection"
	// An exact-ID launch or a waiting worker can retain the previously
	// authenticated journal after the observer loses the writer. Reconcile the
	// task history without granting authority to resume it automatically.
	readOnlyIdentity := a.NativeEvidence == "launch-selector" ||
		a.NativeEvidence == rebootCheckpointEvidence ||
		a.NativeEvidence == codexWriterExitEvidence ||
		(a.NativeEvidence == "unavailable" && a.waiting)
	continuity := readOnlyIdentity && previous != nil && previous.Provider == a.CLI &&
		previous.NativeSessionID == a.NativeSessionID && taskHistoryAnchor(previous)
	if !ValidNativeID(a.CLI, a.NativeSessionID) || !trustedIdentity && !continuity {
		return unknownTask(a, "native-identity-unavailable")
	}
	home, reason := codexRecoveryHome(a.Configuration)
	if reason != "" {
		return unknownTask(a, reason)
	}
	root, err := filepath.EvalSymlinks(filepath.Join(home, "sessions"))
	if err != nil || !filepath.IsAbs(a.NativeStateFile) {
		return unknownTask(a, "native-journal-unavailable")
	}
	// Classify the path lexically before opening or resolving it. An unrelated
	// path (including a remote share) must not trigger filesystem access.
	relative, err := filepath.Rel(filepath.Join(home, "sessions"), a.NativeStateFile)
	if err != nil || !filepath.IsLocal(relative) {
		relative, err = filepath.Rel(root, a.NativeStateFile)
	}
	if err != nil || !filepath.IsLocal(relative) || !strings.HasSuffix(relative, ".jsonl") {
		return unknownTask(a, "native-journal-outside-account")
	}
	real := filepath.Join(root, relative)
	if !trustedIdentity && previous.SourceFile != real {
		return unknownTask(a, "native-identity-unavailable")
	}
	directory, err := os.OpenRoot(root)
	if err != nil {
		return unknownTask(a, "native-journal-unavailable")
	}
	defer directory.Close()
	if info, err := directory.Stat(relative); err != nil || !info.Mode().IsRegular() {
		return unknownTask(a, "native-journal-unavailable")
	}
	file, err := directory.Open(relative)
	if err != nil {
		return unknownTask(a, "native-journal-unavailable")
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return unknownTask(a, "native-journal-unavailable")
	}
	if a.codexWriter != nil && !matchesCodexWriterJournal(*a.codexWriter, before) {
		return unknownTask(a, "native-journal-binding-mismatch")
	}
	reader := bufio.NewReaderSize(file, 64<<10)
	header, complete, err := taskRecord(ctx, reader)
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if err != nil || !complete || json.Unmarshal(header, &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != a.NativeSessionID || !sameDirectory(meta.Payload.Cwd, a.Cwd) {
		return unknownTask(a, "native-journal-binding-mismatch")
	}
	if previous != nil && ((previous.Status == "unknown" && !taskHistoryAnchor(previous)) || previous.Provider != a.CLI || previous.NativeSessionID != a.NativeSessionID) {
		previous = nil
	}
	checkpoint := unknownTask(a, "no-structured-task-boundary")
	if previous != nil && previous.NativeGoal != nil {
		goal := *previous.NativeGoal
		checkpoint.NativeGoal = &goal
	}
	checkpoint.SourceFile, checkpoint.SourceBytes, checkpoint.SourceModified = real, before.Size(), before.ModTime().UnixNano()
	hash := sha256.New()
	_, _ = hash.Write(header)
	offset, sequence := int64(len(header)), uint64(1)
	prefixMatches := previous == nil || (offset == previous.SourceBytes && hex.EncodeToString(hash.Sum(nil)) == previous.SourceDigest)
	var goalID, goalStatus string
	var goalOffset int64
	var goalSequence uint64
	var hintOffset int64
	var hintSequence uint64
	var hintTurn, lastTurn, turnTrigger string
	var turnOffset int64
	var goalCompletion codexGoalCompletion
	type toolResult struct{ kind, id string }
	type shellCall struct {
		startsSession bool
		pollsSession  uint64
		completesGoal bool
	}
	var pendingTools map[toolResult]shellCall
	var runningShells map[uint64]struct{}
	var unidentifiedTool bool
	var codeModeEffectsUnverified bool
	var line []byte
	for {
		var committed bool
		var readErr error
		line, committed, readErr = readTaskRecord(ctx, reader, line[:0], maxCodexTaskRecordBytes)
		if len(line) == 0 && readErr == io.EOF {
			break
		}
		_, _ = hash.Write(line)
		offset += int64(len(line))
		if previous != nil && offset == previous.SourceBytes {
			prefixMatches = hex.EncodeToString(hash.Sum(nil)) == previous.SourceDigest
		}
		sequence++
		if !committed || readErr != nil {
			checkpoint.Status, checkpoint.Reason = "unknown", "incomplete-or-unreadable-task-record"
			break
		}
		var record struct {
			Type    string `json:"type"`
			Payload struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
				Status    string `json:"status"`
				Metadata  struct {
					TurnID string `json:"turn_id"`
				} `json:"internal_chat_message_metadata_passthrough"`
				Attribution struct {
					TurnID  string `json:"turn_id"`
					Trigger string `json:"turn_trigger"`
				} `json:"turn_attribution"`
				Type      string          `json:"type"`
				CallID    string          `json:"call_id"`
				Arguments json.RawMessage `json:"arguments"`
				Output    codexToolOutput `json:"output"`
				TurnID    string          `json:"turn_id"`
				Error     json.RawMessage `json:"error"`
				ThreadID  string          `json:"threadId"`
				Goal      struct {
					ThreadID  string `json:"threadId"`
					CreatedAt int64  `json:"createdAt"`
					Status    string `json:"status"`
				} `json:"goal"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &record) != nil {
			if len(line) > maxTaskRecordBytes {
				// The old observer could not establish what this record contained.
				// A larger bound does not make a corrupt record usable evidence.
				checkpoint.Status, checkpoint.Reason = "unknown", "incomplete-or-unreadable-task-record"
				break
			}
			checkpoint.Status, checkpoint.Reason = "unknown", "malformed-task-record"
			goalID, goalStatus = "", ""
			continue
		}
		if record.Type != "event_msg" {
			if record.Type == "response_item" && lastTurn != "" {
				kind, id := record.Payload.Type, record.Payload.CallID
				if kind == "custom_tool_call" && record.Payload.Namespace == "" && record.Payload.Name == "exec" {
					// The native cell result can report completion while a nested shell still runs.
					codeModeEffectsUnverified = true
				}
				if resultKind := codexToolResultKind(kind); resultKind != "" {
					if !validTaskID(id) {
						unidentifiedTool = true
					} else {
						if pendingTools == nil {
							pendingTools = make(map[toolResult]shellCall)
						}
						var call shellCall
						key := toolResult{resultKind, id}
						if kind == "function_call" && record.Payload.Namespace == "" {
							call.startsSession = record.Payload.Name == "exec_command"
							if record.Payload.Name == "write_stdin" {
								call.pollsSession = codexShellPollSession(record.Payload.Arguments)
							}
						}
						if a.CLIVersion == "codex-cli 0.177.1" && turnTrigger == "goal" && kind == "function_call" &&
							record.Payload.Namespace == "goals" && record.Payload.Name == "update_goal" &&
							record.Payload.Status == "completed" && record.Payload.Metadata.TurnID == lastTurn {
							_, duplicate := pendingTools[key]
							call.completesGoal = !duplicate && codexGoalCompleteRequest(record.Payload.Arguments)
						}
						pendingTools[key] = call
					}
				} else if output := record.Payload.Output; output.present {
					key := toolResult{kind, id}
					call := pendingTools[key]
					delete(pendingTools, key)
					if call.completesGoal && record.Payload.Metadata.TurnID == lastTurn {
						goalCompletion = decodeCodexGoalCompletion(line)
					}
					if output.runningSession != 0 && (call.startsSession || call.pollsSession == output.runningSession) {
						if runningShells == nil {
							runningShells = make(map[uint64]struct{})
						}
						runningShells[output.runningSession] = struct{}{}
					}
					if output.exited && call.pollsSession != 0 {
						delete(runningShells, call.pollsSession)
					}
				}
			}
			if record.Type == "response_item" && record.Payload.Type == "function_call_output" && record.Payload.Name == "goal_objective" && record.Payload.Namespace == "agent" && validTaskID(lastTurn) && record.Payload.Metadata.TurnID == lastTurn {
				// Codex can repeat the objective after starting a goal-triggered
				// continuation. Keep the earlier hint so that this turn must still
				// earn its own witness against the original goal boundary.
				if turnTrigger != "goal" || hintOffset == 0 {
					hintOffset, hintSequence, hintTurn = offset, sequence, lastTurn
				}
			}
			continue
		}
		switch record.Payload.Type {
		case "thread_goal_updated":
			g := record.Payload.Goal
			if record.Payload.ThreadID != a.NativeSessionID || g.ThreadID != a.NativeSessionID || g.CreatedAt <= 0 {
				checkpoint.Status, checkpoint.Reason = "unknown", "native-goal-binding-mismatch"
				goalID, goalStatus = "", ""
				continue
			}
			id := "goal:" + strconv.FormatInt(g.CreatedAt, 10)
			// Accounting updates repeat the same lifecycle status. They cannot revive
			// an aborted task or erase a later explicit task boundary.
			if id == goalID && g.Status == goalStatus {
				continue
			}
			goalID, goalStatus, goalOffset, goalSequence = id, g.Status, offset, sequence
			checkpoint.TaskID, checkpoint.Scope, checkpoint.BoundaryOffset, checkpoint.Sequence = id, "goal", offset, sequence
			switch g.Status {
			case "active":
				checkpoint.Status, checkpoint.Reason = "in-progress", "provider-goal-active"
			case "complete":
				checkpoint.Status, checkpoint.Reason = "complete", "provider-goal-complete"
			case "paused":
				checkpoint.Status, checkpoint.Reason = "paused", "provider-goal-paused"
			case "blocked", "usageLimited", "budgetLimited":
				checkpoint.Status, checkpoint.Reason = "blocked", "provider-goal-stopped"
			default:
				checkpoint.Status, checkpoint.Reason = "unknown", "provider-goal-status-unavailable"
			}
		case "task_started", "turn_started", "task_complete", "turn_complete", "turn_aborted":
			if !validTaskID(record.Payload.TurnID) {
				checkpoint.Status, checkpoint.Reason = "unknown", "task-identity-unavailable"
				continue
			}
			if record.Payload.Type != "task_started" && record.Payload.Type != "turn_started" && lastTurn != "" && record.Payload.TurnID != lastTurn {
				// A delayed end event belongs to its own turn. It cannot end a
				// newer task, even though it occurs later in the journal. Keep
				// hashing it into source evidence without replacing the boundary.
				continue
			}
			goalCanContinue := goalStatus == "active" && checkpoint.Status != "paused" && checkpoint.Status != "blocked" && checkpoint.Status != "unknown"
			checkpoint.TaskID, checkpoint.Scope, checkpoint.BoundaryOffset, checkpoint.Sequence = record.Payload.TurnID, "turn", offset, sequence
			checkpoint.Reason = ""
			switch record.Payload.Type {
			case "task_started", "turn_started":
				checkpoint.Status = "in-progress"
				if record.Payload.TurnID != lastTurn {
					goalCompletion = codexGoalCompletion{}
					clear(pendingTools)
					if !goalCanContinue {
						clear(runningShells)
						codeModeEffectsUnverified = false
					}
					unidentifiedTool = false
				}
				lastTurn, turnTrigger = record.Payload.TurnID, ""
				turnOffset = offset
				if record.Payload.Attribution.TurnID == lastTurn {
					turnTrigger = record.Payload.Attribution.Trigger
				}
			case "turn_aborted":
				checkpoint.Status, checkpoint.Reason = "paused", "provider-task-aborted"
			default:
				checkpoint.Status = "complete"
				if len(record.Payload.Error) != 0 && !bytes.Equal(record.Payload.Error, []byte("null")) {
					checkpoint.Status, checkpoint.Reason = "blocked", "provider-task-error"
				} else if goalCanContinue {
					// A completed turn is not completion of a persistent native goal.
					checkpoint.TaskID, checkpoint.Scope = goalID, "goal"
					checkpoint.Status, checkpoint.Reason = "in-progress", "provider-goal-active"
					checkpoint.BoundaryOffset, checkpoint.Sequence = goalOffset, goalSequence
				}
			}
		case "thread_rolled_back":
			checkpoint.Status, checkpoint.Reason = "unknown", "provider-history-rolled-back"
			goalID, goalStatus = "", ""
		}
	}
	after, err := file.Stat()
	changed := err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime())
	if changed {
		checkpoint.Status, checkpoint.Reason = "unknown", "native-journal-changed-during-observation"
		checkpoint.TaskID, checkpoint.BoundaryOffset, checkpoint.Sequence = "", 0, 0
	}
	if !changed && offset == before.Size() {
		checkpoint.SourceDigest = hex.EncodeToString(hash.Sum(nil))
		if !prefixMatches {
			// Never let older or rewritten logs turn a durable completion into
			// new work. Retain the original checkpoint across observation errors.
			if previous.Status == "complete" && before.Size() < previous.SourceBytes {
				retained := previous.Clone()
				retained.Reason = "native-journal-behind-checkpoint"
				return retained
			}
			checkpoint.Status, checkpoint.Reason = "unknown", "native-journal-history-conflict"
			checkpoint.TaskID, checkpoint.BoundaryOffset, checkpoint.Sequence = "", 0, 0
		}
	} else {
		checkpoint.Status = "unknown"
	}
	if !trustedIdentity && checkpoint.Status != "unknown" && checkpoint.Reason == "" {
		checkpoint.Reason = "native-journal-continuity-only"
	}
	if hintOffset != 0 && checkpoint.Status != "unknown" && checkpoint.Reason != "native-journal-behind-checkpoint" {
		checkpoint = reconcileCodexGoal(ctx, a, checkpoint, previous, hintOffset, hintSequence, hintTurn, turnTrigger, lastTurn, turnOffset, goalCompletion, home, publish)
	}
	if checkpoint.Status == "in-progress" && (unidentifiedTool || len(pendingTools) != 0) {
		// The tool may have changed external state before Codex recorded its result.
		checkpoint.Status, checkpoint.Reason = "blocked", codexToolOutcomeUncertainReason
	}
	if checkpoint.Status == "in-progress" && len(runningShells) != 0 {
		checkpoint.Status, checkpoint.Reason = "blocked", codexShellExitUnverifiedReason
	}
	if checkpoint.Status == "in-progress" && codeModeEffectsUnverified {
		checkpoint.Status, checkpoint.Reason = "blocked", codexCodeModeEffectsUnverifiedReason
	}
	if publish && taskHistoryAnchor(checkpoint) && checkpoint.Reason != "native-journal-behind-checkpoint" {
		if err := syncNativeJournal(ctx, directory, relative, file, before); err != nil {
			return unknownTask(a, "native-journal-durability-unavailable")
		}
	}
	return checkpoint
}

// Stock Codex 0.174 emits these headers before any shell output. Match the
// JSON string envelope through its Output delimiter, never the command body.
var codexExecHeader = regexp.MustCompile(`^"(?:Chunk ID: [0-9a-f]+\\n)?Wall time: [0-9]+\.[0-9]{4} seconds\\n(?:(Process exited with code -?[0-9]+)\\n)?(?:Process running with session ID ([0-9]{1,20})\\n)?(?:Original token count: [0-9]+\\n)?Output:\\n`)

type codexToolOutput struct {
	runningSession  uint64
	present, exited bool
}

func (output *codexToolOutput) UnmarshalJSON(value []byte) error {
	output.present = !bytes.Equal(value, []byte("null"))
	if header := codexExecHeader.FindSubmatch(value); header != nil {
		if session, err := strconv.ParseUint(string(header[2]), 10, 64); err == nil {
			output.runningSession = session
		}
		output.exited = len(header[1]) != 0 && len(header[2]) == 0
	}
	return nil
}

func codexShellPollSession(value json.RawMessage) uint64 {
	var arguments string
	var poll struct {
		SessionID uint64 `json:"session_id"`
	}
	if json.Unmarshal(value, &arguments) != nil || json.Unmarshal([]byte(arguments), &poll) != nil {
		return 0
	}
	return poll.SessionID
}

func codexToolResultKind(callKind string) string {
	switch callKind {
	case "function_call", "local_shell_call":
		return "function_call_output"
	case "custom_tool_call":
		return "custom_tool_call_output"
	default:
		return ""
	}
}

func codexRecoveryHome(configuration *NativeConfiguration) (home, reason string) {
	home = os.Getenv("CODEX_HOME")
	if configuration != nil {
		if configuration.ManualReason != "" {
			return "", "native-configuration-unavailable"
		}
		// A captured absence must not inherit another controller's override.
		home = configuration.Roots["CODEX_HOME"]
		if home == "" {
			userHome := configuration.Roots["HOME"]
			if runtime.GOOS == "windows" {
				userHome = configuration.Roots["USERPROFILE"]
			}
			if !filepath.IsAbs(userHome) {
				return "", "native-configuration-unavailable"
			}
			home = filepath.Join(userHome, ".codex")
		}
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return "", "native-journal-unavailable"
		}
		home = filepath.Join(userHome, ".codex")
	}
	if !filepath.IsAbs(home) {
		return "", "native-configuration-unavailable"
	}
	return home, ""
}

const (
	maxTaskRecordBytes      = 1 << 20
	maxCodexTaskRecordBytes = 16 << 20
)

func taskRecord(ctx context.Context, reader *bufio.Reader) ([]byte, bool, error) {
	return readTaskRecord(ctx, reader, nil, maxTaskRecordBytes)
}

// Codex emits multi-megabyte results in single records. Reuse the buffer and
// refuse oversized records rather than dropping possible task evidence.
func readTaskRecord(ctx context.Context, reader *bufio.Reader, line []byte, limit int) ([]byte, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return line, false, err
		}
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > limit {
			return line, false, errors.New("task record exceeds observation limit")
		}
		line = append(line, fragment...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return line, err == nil, err
	}
}

func reconcileHostTask(ctx context.Context, id, key string, observed HostState) (HostState, error) {
	if err := ctx.Err(); err != nil {
		return observed, err
	}
	if observed.CLI == nil {
		return observed, nil
	}
	a := checkpointActivity(observed, key)
	checkpoint := unknownTask(a, "recording-paused")
	var pkg *codexWriterPackage
	if observed.Recording {
		previous := observed.TaskCheckpoint
		if observed.TaskHistory != nil {
			previous = observed.TaskHistory
		}
		if previous != nil && (!authenticTaskCheckpoint(previous, key) || previous.Validate() != nil) {
			checkpoint = unknownTask(a, "task-checkpoint-integrity-unavailable")
		} else {
			checkpoint = inspectNativeTask(ctx, a, previous, true)
			if taskHistoryAnchor(checkpoint) && a.NativeEvidence == "process-state" {
				pkg = persistCodexWriterPackage(ctx, observed, a, key)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return observed, err
	}
	return commitHostTaskObservation(id, key, observed, checkpoint, pkg)
}

func commitHostTaskObservation(id, key string, observed HostState, checkpoint *TaskCheckpoint, pkg *codexWriterPackage) (HostState, error) {
	var boot *ExecutionBoot
	if observed.CLI != nil && observed.CLI.Platform == "windows" && taskHistoryAnchor(checkpoint) {
		boot = currentExecutionBoot()
	}
	return updateHostState(id, key, false, func(current *HostState) error {
		// A concurrent provider switch, pause or newer task observation invalidates
		// this result. An older reader cannot roll a completion back to running.
		if current.Recording == observed.Recording && reflect.DeepEqual(current.CLI, observed.CLI) &&
			reflect.DeepEqual(current.Task, observed.Task) && reflect.DeepEqual(current.TaskCheckpoint, observed.TaskCheckpoint) &&
			reflect.DeepEqual(current.TaskHistory, observed.TaskHistory) &&
			reflect.DeepEqual(current.Control, observed.Control) &&
			reflect.DeepEqual(current.ClaudeTurn, observed.ClaudeTurn) &&
			reflect.DeepEqual(current.WindowsRebootCheckpoint, observed.WindowsRebootCheckpoint) {
			if pkg != nil && current.CodexWriter != nil && reflect.DeepEqual(current.CodexWriter, observed.CodexWriter) {
				current.CodexWriter.Package = pkg
				current.CodexWriter.Signature = current.CodexWriter.sign(key)
			}
			current.Task = sealTaskCheckpoint(checkpoint, key)
			if taskHistoryAnchor(checkpoint) {
				current.WindowsRebootCheckpoint = current.bindWindowsRebootCheckpoint(key, boot, current.Task)
				current.TaskHistory = current.Task.Clone()
			}
			if checkpoint.Status != "unknown" && checkpoint.Reason != "native-journal-behind-checkpoint" {
				current.TaskCheckpoint = current.Task.Clone()
			}
		}
		return nil
	})
}

// Only a complete, stable, committed observation advances the history fence.
// Preserve unknown outcomes too: deleting an abort, rollback or corrupt record
// must not expose an earlier unfinished task as fresh recovery authority.
func taskHistoryAnchor(t *TaskCheckpoint) bool {
	if t != nil && t.NativeOpenCode != nil {
		return t.Validate() == nil
	}
	if t == nil || t.SourceBytes == 0 || !filepath.IsAbs(t.SourceFile) {
		return false
	}
	digest, err := hex.DecodeString(t.SourceDigest)
	if err != nil || len(digest) != sha256.Size {
		return false
	}
	switch t.Reason {
	case "incomplete-or-unreadable-task-record", "native-journal-changed-during-observation", "native-journal-history-conflict", "native-journal-behind-checkpoint":
		return false
	}
	return true
}
