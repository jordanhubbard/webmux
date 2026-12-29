package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
)

type openCodeContinuation struct {
	activity   Activity
	checkpoint *TaskCheckpoint
	actionID   string
	outcome    string
	confirm    func() error
	snapshots  map[string]openCodeSnapshotFiles
	catalog    []byte
	store      openCodeStoreIdentity
}

// OpenCodeContinuationEvent is a signed host observation tied to a consumed action ID.
const OpenCodeContinuationEvent = "opencode-continuation"

var errOpenCodeStartupChanged = errors.New("OpenCode continuation needs manual review: the original OpenCode startup configuration, plugins, or database could not be verified")
var errOpenCodeRecoveryProjectChanged = errors.New("OpenCode continuation needs manual review: the current project differs from the saved conversation project")
var errOpenCodeSnapshotChanged = errors.New("OpenCode continuation needs manual review: native snapshot Git inputs changed during startup")

const openCodeRecoveryInstruction = "Continue the interrupted task in this native conversation from its latest durable state. Verify work already completed before acting. Do not repeat side effects that may already have succeeded; if their outcome is uncertain, stop and report it. Do not start a different task."

func pinOpenCodeCommand(cmd *exec.Cmd, executable *os.File) error {
	if executable != nil {
		if runtime.GOOS == "darwin" {
			return pinMountedOpenCodeCommand(cmd, executable)
		}
		cmd.Path = "/proc/self/fd/" + strconv.Itoa(3+len(cmd.ExtraFiles))
		cmd.ExtraFiles = append(cmd.ExtraFiles, executable)
	}
	return nil
}

func verifyOpenCodeStartupProof(cwd, key string, configuration *NativeConfiguration, launch *openCodeSnapshotLaunch, catalog []byte) (openCodeStoreIdentity, error) {
	if configuration == nil {
		return openCodeStoreIdentity{}, ErrOpenCodeNotDispatched
	}
	systemGit := &openCodeGitSystemSelection{path: configuration.OpenCodeGitSystemPath, capture: launch}
	proof, err := openCodePluginProof(cwd, key, configuration.OpenCodePluginRoots, systemGit, configuration.OpenCodeSkillRoots...)
	store := currentOpenCodeStoreIdentity(openCodeV2Store(configuration))
	proof = bindOpenCodeStoreProof(key, proof, catalog, store)
	if err != nil || proof == "" || !hmac.Equal([]byte(configuration.OpenCodePluginProof), []byte(proof)) {
		return openCodeStoreIdentity{}, errOpenCodeStartupChanged
	}
	return store, nil
}

func (o *openCodeObserver) continueInterruptedTask(ctx context.Context, continuation *openCodeContinuation) error {
	a, checkpoint := continuation.activity, continuation.checkpoint
	if a.Configuration == nil || checkpoint == nil || checkpoint.NativeOpenCode == nil || checkpoint.NativeSessionID != o.session ||
		a.NativeSessionID != o.session || !sameDirectory(a.Cwd, o.directory) {
		return ErrOpenCodeNotDispatched
	}
	checkTask := func() error {
		if continuation.store != currentOpenCodeStoreIdentity(openCodeV2Store(a.Configuration)) {
			continuation.outcome = "refused"
			return errOpenCodeStartupChanged
		}
		current, err := o.readStatus(ctx, true)
		if errors.Is(err, errOpenCodeRecoveryProjectChanged) {
			continuation.outcome = "refused"
			return err
		}
		if err != nil || current.Phase != "idle" {
			return ErrOpenCodeNotDispatched
		}
		fresh := observeOpenCodeTask(ctx, a, checkpoint)
		if fresh.Status != "in-progress" || fresh.TaskID != checkpoint.TaskID || fresh.Sequence != checkpoint.Sequence {
			return errors.New("the original OpenCode task changed or is no longer unfinished")
		}
		return ctx.Err()
	}
	if err := checkTask(); err != nil {
		return err
	}
	verifyProfile := func() error {
		expected := a.Configuration.OpenCodeProfile
		current, err := o.profile(ctx, os.Getenv("WEBMUX_RECOVERY_KEY"), expected, a, nil)
		if errors.Is(err, errOpenCodeAutomaticMCP) || errors.Is(err, errOpenCodeAutomaticPlugin) ||
			errors.Is(err, errOpenCodeAutomaticProvider) || errors.Is(err, errOpenCodeAutomaticSkill) ||
			errors.Is(err, errOpenCodeAutomaticInstruction) {
			return err
		}
		if err != nil || expected == "" || !hmac.Equal([]byte(expected), []byte(current)) {
			return errors.New("the original OpenCode configuration or agent permissions could not be verified")
		}
		return nil
	}
	if err := verifyProfile(); err != nil {
		return err
	}
	// From this point an existing native continuation or a lost stage/wake
	// response is possible. Keep the user's review path distinct from a
	// refusal before touching the native continuation.
	continuation.outcome = "uncertain"
	entry := openCodeMessageID("webmux-recovery/v1:" + o.session + ":" + checkpoint.TaskID)
	path := "/api/session/" + url.PathEscape(o.session)
	pending, err := o.openCodeRecoveryPending(ctx, path, entry)
	if err != nil {
		return err
	}
	if !pending {
		// Store the item without authorizing execution. A lost stage reply can
		// be reconciled by reading the original stable ID on a later start.
		stage := map[string]any{
			"id": entry, "text": openCodeRecoveryInstruction, "description": "WebMux task recovery",
			"delivery": "queue", "resume": false,
		}
		var queued openCodeInboxItem
		if _, err := o.request(ctx, http.MethodPost, path+"/synthetic", stage, &queued); err != nil ||
			!o.matchesRecoveryItem(queued, entry) {
			return ErrOpenCodeDeliveryUnknown
		}
	}
	if pending, err = o.openCodeRecoveryPending(ctx, path, entry); err != nil || !pending {
		return ErrOpenCodeDeliveryUnknown
	}
	if err := checkTask(); err != nil {
		return err
	}
	if err := reserveOpenCodeWake(a, entry); err != nil {
		return err
	}
	if pending, err = o.openCodeRecoveryPending(ctx, path, entry); err != nil || !pending {
		return ErrOpenCodeDeliveryUnknown
	}
	if err := checkTask(); err != nil {
		return err
	}
	if err := verifyProfile(); err != nil {
		return err
	}
	// The backend may still report its cached profile after a startup input
	// changed. The item is still queued, and we hold the only wake
	// reservation. A failed local check is a refusal before dispatch.
	if _, err := verifyOpenCodeStartupProof(a.Cwd, os.Getenv("WEBMUX_RECOVERY_KEY"), a.Configuration, nil, continuation.catalog); err != nil {
		continuation.outcome = "refused"
		return err
	}
	snapshots := make(map[string]openCodeSnapshotFiles)
	if err := openCodeAutomaticStartup(ctx, a, snapshots); err != nil {
		continuation.outcome = "refused"
		return err
	}
	if !maps.EqualFunc(continuation.snapshots, snapshots, func(before, after openCodeSnapshotFiles) bool {
		return before.Config == after.Config && before.Settings == after.Settings && before.Head == after.Head &&
			(before.PackedRefs == nil) == (after.PackedRefs == nil) && bytes.Equal(before.PackedRefs, after.PackedRefs) &&
			maps.EqualFunc(before.LooseRefs, after.LooseRefs, bytes.Equal)
	}) {
		continuation.outcome = "refused"
		return errOpenCodeSnapshotChanged
	}
	// Release the startup restrictions for the verified backend while the
	// task is still queued. The native wake can run a tool before replying.
	if err := o.grantStartupEffects(ctx); err != nil {
		continuation.outcome = "refused"
		return err
	}
	if status, err := o.request(ctx, http.MethodPatch, path+"/inbox/"+entry, map[string]string{"delivery": "steer"}, nil); err != nil || status != http.StatusNoContent {
		return ErrOpenCodeDeliveryUnknown
	}
	continuation.outcome = "confirmed"
	return nil
}

func (o *openCodeObserver) matchesRecoveryItem(item openCodeInboxItem, entry string) bool {
	return item.ID == entry && item.Session == o.session && item.Type == "synthetic" &&
		item.Delivery == "queue" && item.Payload.Text == openCodeRecoveryInstruction
}

func (o *openCodeObserver) openCodeRecoveryPending(ctx context.Context, path, entry string) (bool, error) {
	var message struct{ ID, Type, Text string }
	status, err := o.request(ctx, http.MethodGet, path+"/message/"+entry, nil, &message)
	if err == nil && message.ID == entry && message.Type == "synthetic" && message.Text == openCodeRecoveryInstruction {
		return false, errors.New("the original OpenCode continuation is already in the conversation")
	}
	if status != http.StatusNotFound {
		return false, ErrOpenCodeDeliveryUnknown
	}
	var inbox []openCodeInboxItem
	if _, err := o.request(ctx, http.MethodGet, path+"/inbox", nil, &inbox); err != nil {
		return false, err
	}
	switch {
	case len(inbox) == 0:
		return false, nil
	case len(inbox) == 1 && o.matchesRecoveryItem(inbox[0], entry):
		return true, nil
	default:
		return false, errors.New("the OpenCode inbox contains other work or an uncertain continuation")
	}
}
