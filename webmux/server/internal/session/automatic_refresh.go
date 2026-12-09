package session

import (
	"reflect"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

// A refresh belongs to this in-memory provider generation and an explicitly
// rejected intent. Durable requested/uncertain/consumed intents never grant it.
// A controller restart instead uses normal restored-session admission.
type automaticRefresh struct {
	intent       string
	instance     string
	hostRevision uint64
	task         *recovery.TaskCheckpoint
	activity     recovery.Activity
}

func automaticSubject(a *recovery.Activity) recovery.Activity {
	copy := *a
	copy.ObservedAt, copy.Command, copy.Source = "", "", ""
	copy.Running, copy.Replayable = false, false
	copy.Argv = append([]string(nil), a.Argv...)
	copy.Configuration = a.Configuration.Clone()
	return copy
}

func (r *run) sameTaskRefresh(state *recovery.State, control *recovery.Event, recording bool) bool {
	pending := r.autoRefresh
	if pending == nil {
		return false
	}
	if !recording || state == nil || state.Intent == nil || state.Intent.ID != pending.intent || state.Intent.Outcome != "rejected" || control == nil || control.Mode != "waiting" || control.Instance != pending.instance || state.Activity == nil || !reflect.DeepEqual(automaticSubject(state.Activity), pending.activity) {
		r.autoRefresh = nil
		return false
	}
	next, old := state.Task, pending.task
	if next == nil || next.Status == "unknown" {
		return false
	}
	if !next.AllowsAutomaticNativeOnHost(state.Activity, control) || next.Provider != old.Provider || next.NativeSessionID != old.NativeSessionID || next.Scope != old.Scope || next.TaskID != old.TaskID || next.SourceFile != old.SourceFile || next.BoundaryOffset != old.BoundaryOffset || next.Sequence != old.Sequence || next.SourceBytes < old.SourceBytes {
		r.autoRefresh = nil
		return false
	}
	if next.SourceBytes == old.SourceBytes && next.SourceDigest != old.SourceDigest {
		r.autoRefresh = nil
		return false
	}
	if (next.NativeGoal == nil) != (old.NativeGoal == nil) {
		r.autoRefresh = nil
		return false
	}
	goalAdvanced := false
	if next.NativeGoal != nil {
		n, o := next.NativeGoal, old.NativeGoal
		if n.ID != o.ID || n.Store != o.Store || n.ThreadID != o.ThreadID || n.CreatedAt != o.CreatedAt || n.UpdatedAt < o.UpdatedAt {
			r.autoRefresh = nil
			return false
		}
		goalAdvanced = n.UpdatedAt > o.UpdatedAt
	}
	// Same proof/permanent refusal cannot produce an automatic busy loop. Every
	// new intent needs a newer authenticated host revision or native source.
	return r.recoveryRevision > pending.hostRevision || next.SourceBytes > old.SourceBytes || goalAdvanced
}
