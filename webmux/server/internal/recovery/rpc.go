package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

const maxRPCBytes = 256 << 10
const recoveryWorkerTimeout = 25 * time.Second

// RPCRequest travels through a local pipe or authenticated SSH stdin. Keys must
// never appear in a URL, command-line argument, terminal input or transcript.
type RPCRequest struct {
	ReceiptFor               *ActionReceiptQuery        `json:"receipt_for,omitempty"`
	OpenCodeAction           *OpenCodeAdviceAction      `json:"opencode_action,omitempty"`
	PiAction                 *PiAdviceAction            `json:"pi_action,omitempty"`
	WorkerInstance           string                     `json:"worker_instance,omitempty"`
	TaskEvidence             bool                       `json:"task_evidence,omitempty"`
	WindowsRebootEvidence    bool                       `json:"windows_reboot_evidence,omitempty"`
	ExecutionBootEvidence    bool                       `json:"execution_boot_evidence,omitempty"`
	ClaudeTaskEvidence       bool                       `json:"claude_task_evidence,omitempty"`
	ClaudePendingEvidence    bool                       `json:"claude_pending_evidence,omitempty"`
	CodexWriterExitEvidence  bool                       `json:"codex_writer_exit_evidence,omitempty"`
	OpenCodeBootEvidence     bool                       `json:"opencode_boot_evidence,omitempty"`
	OpenCodeTaskEvidence     bool                       `json:"opencode_task_evidence,omitempty"`
	OpenCodeRecoveryEvidence bool                       `json:"opencode_recovery_evidence,omitempty"`
	CoordinationAccess       *coordinationclient.Access `json:"coordination_access,omitempty"`
	CoordinationChannel      string                     `json:"coordination_channel,omitempty"`
	CoordinationDirectory    string                     `json:"coordination_directory,omitempty"`
	BrowserControl           bool                       `json:"browser_control,omitempty"`
	BrowserAck               string                     `json:"browser_ack,omitempty"`
	Protocol                 int                        `json:"protocol"`
	SessionID                string                     `json:"session_id"`
	Key                      string                     `json:"key"`
	Operation                string                     `json:"operation"`
	Recording                *bool                      `json:"recording,omitempty"`
	Action                   *RecoveryAction            `json:"action,omitempty"`
	Seed                     *Activity                  `json:"seed,omitempty"`
}

// ActionReceiptQuery is a read-only lookup for one previously issued action.
type ActionReceiptQuery struct {
	ID       string `json:"id"`
	Instance string `json:"instance"`
}

// NativeTaskAction is versioned so old workers reject instead of ignoring task evidence.
const NativeTaskAction = "native-task-v1"

// Old waiting workers must reject these actions instead of ignoring a selector
// or opening a different saved conversation.
const NativePickerAction = "native-picker-v1"
const NativeSelectAction = "native-select-v1"

// Older waiting workers must never replace a named checkpoint with their
// current conversation when they do not understand the retained activity.
const NativeCheckpointAction = "native-checkpoint-v1"

// RefreshSameTask is emitted only for a refusal known to precede consumption.
const RefreshSameTask = "refresh-same-task"

type RecoveryAction struct {
	Checkpoint      *Activity       `json:"checkpoint,omitempty"`
	NativeSessionID string          `json:"native_session_id,omitempty"`
	Task            *TaskCheckpoint `json:"task,omitempty"`
	ID              string          `json:"id"`
	Instance        string          `json:"instance"`
	Revision        uint64          `json:"revision"`
	Kind            string          `json:"kind"` // native, replay, or shell
	Confirm         bool            `json:"confirm"`
	Context         string          `json:"context,omitempty"`
}

type RPCResponse struct {
	ActionReceipt          *Event                `json:"action_receipt,omitempty"`
	OpenCodeResult         *OpenCodeActionResult `json:"opencode_result,omitempty"`
	OpenCodeSources        []WorkSourceSnapshot  `json:"opencode_sources,omitempty"`
	OpenCodeSourcesPartial bool                  `json:"opencode_sources_partial,omitempty"`
	PiResult               *PiActionResult       `json:"pi_result,omitempty"`
	PiSources              []WorkSourceSnapshot  `json:"pi_sources,omitempty"`
	PiSourcesPartial       bool                  `json:"pi_sources_partial,omitempty"`
	WorkSource             *WorkSourceSnapshot   `json:"work_source,omitempty"`
	Retry                  string                `json:"retry,omitempty"`
	RefusalStage           string                `json:"refusal_stage,omitempty"`
	RestartSelection       string                `json:"restart_selection,omitempty"`
	LocalStopSelection     string                `json:"local_stop_selection,omitempty"`
	CoordinationDirectory  string                `json:"coordination_directory,omitempty"`
	CoordinationPlatform   string                `json:"coordination_platform,omitempty"`
	CoordinationSocket     string                `json:"coordination_socket,omitempty"`
	CoordinationProject    *coordination.Binding `json:"coordination_project,omitempty"`
	BrowserRequest         *BrowserRequest       `json:"browser_request,omitempty"`
	BrowserObservedAt      int64                 `json:"browser_observed_at,omitempty"`
	Protocol               int                   `json:"protocol"`
	Revision               uint64                `json:"revision,omitempty"`
	Recording              bool                  `json:"recording"`
	Events                 []Event               `json:"events,omitempty"`
	Outcome                string                `json:"outcome,omitempty"`
	Error                  string                `json:"error,omitempty"`
}

// AutomaticRefusalStage returns only known stage names for diagnostics. Older
// workers and unknown values get the same bounded fallback.
func (r RPCResponse) AutomaticRefusalStage() string {
	switch r.RefusalStage {
	case refusalWaitingState, refusalCheckpointObservation, refusalNativePreflight, refusalCheckpointPublication, refusalIntentPublication:
		return r.RefusalStage
	default:
		return "unspecified"
	}
}

func readRPC(input io.Reader, value any) error {
	data, err := io.ReadAll(io.LimitReader(input, maxRPCBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxRPCBytes {
		return errors.New("recovery control message exceeds its limit")
	}
	if err := json.Unmarshal(data, value); err != nil {
		return errors.New("invalid recovery control message")
	}
	return nil
}

// Waiting sockets carry one newline-terminated JSON value in each direction.
// Both old and new writers use json.Encoder, so the delimiter is compatible
// with existing workers without depending on delivery of an AF_UNIX half-close.
// The stdio RPC above retains its whole-input, exactly-one-object contract.
func readWorkerRPC(input io.Reader, value any) error {
	data, err := bufio.NewReader(io.LimitReader(input, maxRPCBytes+1)).ReadBytes('\n')
	if len(data) > maxRPCBytes {
		return errors.New("recovery control message exceeds its limit")
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return errors.New("invalid recovery control message")
	}
	return nil
}

// ServeRPC deliberately processes exactly one bounded JSON object. Closing
// stdin completes a request; no remote shell evaluation carries its payload.
func ServeRPC(ctx context.Context, input io.Reader, output io.Writer) error {
	var request RPCRequest
	response := RPCResponse{Protocol: 1}
	if err := readRPC(input, &request); err != nil {
		response.Error = err.Error()
	} else {
		response = HostRPC(ctx, request)
	}
	return json.NewEncoder(output).Encode(response)
}

func HostRPC(ctx context.Context, request RPCRequest) RPCResponse {
	response, err := hostRPC(ctx, request)
	response.Protocol = 1
	if err != nil {
		response.Error = err.Error()
		if response.Outcome == "" {
			response.Outcome = "rejected"
		}
	}
	return response
}

func rpcReconcilesHostTask(request RPCRequest, state *HostState) bool {
	return (request.Operation == "snapshot" || request.Operation == "policy") &&
		request.TaskEvidence && (state.CLI == nil || state.CLI.CLI != "opencode" || request.OpenCodeTaskEvidence)
}

func readRecoveryRPCState(request RPCRequest, change func(*HostState) error) (HostState, error) {
	if runtime.GOOS != "windows" || request.ReceiptFor != nil || !request.TaskEvidence || (request.Operation != "snapshot" && request.Operation != "policy") {
		return updateHostState(request.SessionID, request.Key, false, change)
	}
	return withAuthenticatedHostState(request.SessionID, request.Key, false, func(root *os.Root, cache string, state *HostState, missing bool) (func() error, error) {
		// A snapshot that observes native task evidence must reauthenticate the
		// state and complete publication in commitHostTaskObservation before
		// signing its reply. An unchanged first read needs no second barrier.
		return publishHostState(root, cache, request.SessionID, state, missing, false, change, state.CLI != nil && rpcReconcilesHostTask(request, state))
	})
}

func hostRPC(ctx context.Context, request RPCRequest) (RPCResponse, error) {
	if request.Protocol != 1 {
		return RPCResponse{}, errors.New("unsupported recovery control protocol")
	}
	switch request.Operation {
	case "local-stop-preview":
		selection, err := localStopSelection(ctx, request.SessionID, request.Key)
		return RPCResponse{LocalStopSelection: selection}, err
	case "local-stop", "local-stop-inspect", "local-stop-continue":
		return localStopWorkload(ctx, request)
	case "coordination-observe", "coordination-project":
		// These observations authenticate the execution session, then inspect
		// its live provider or directory. They return no recovery snapshot.
		if err := authenticateCoordinationObservation(request.SessionID, request.Key); err != nil {
			return RPCResponse{}, err
		}
		if request.Operation == "coordination-observe" {
			directory, err := coordinationProviderDirectory(ctx, request.SessionID)
			return RPCResponse{CoordinationDirectory: directory, CoordinationPlatform: runtime.GOOS}, err
		}
		// The authenticated controller supplies the directory from its signed
		// live shell observation. The agent API never accepts a path or Git command.
		project, err := coordination.InspectRepository(ctx, request.CoordinationDirectory)
		return RPCResponse{CoordinationProject: project}, err
	}
	// Provisioning is invoked only by the authenticated execution-host account.
	// It can create a new identity, but cannot replace a differently keyed one.
	if request.Operation == "ensure" {
		if request.Recording == nil {
			return RPCResponse{}, errors.New("missing recovery recording policy")
		}
		if err := InitializeHostEvidence(request.SessionID, request.Key, *request.Recording, request.Seed); err != nil {
			return RPCResponse{}, err
		}
		if request.BrowserControl {
			if _, err := updateHostState(request.SessionID, request.Key, false, func(state *HostState) error {
				state.BrowserControl = true
				return nil
			}); err != nil {
				return RPCResponse{}, err
			}
		}
		if _, err := EnsureProvider(ctx, request.SessionID, request.Key); err != nil {
			return RPCResponse{}, err
		}
		request.Operation = "snapshot"
	}
	if request.Operation == "coordination-prepare" {
		// Same authenticated execution-account provisioning boundary as ensure,
		// without starting a provider before its scoped channel is ready.
		if err := InitializeHostEvidence(request.SessionID, request.Key, false, nil); err != nil {
			return RPCResponse{}, err
		}
	}
	// Policy authenticates and persists state in its update below.
	// Other operations authenticate before using the current snapshot.
	var state HostState
	var err error
	if request.Operation != "policy" {
		state, err = readRecoveryRPCState(request, nil)
		if err != nil {
			return RPCResponse{}, err
		}
	}
	switch request.Operation {
	case "opencode-sources-v1":
		out := RPCResponse{OpenCodeSources: []WorkSourceSnapshot{}}
		for _, info := range state.WorkSources {
			if info.CLI == "" {
				out.OpenCodeSourcesPartial = true
			}
			if info.CLI != "opencode" {
				continue
			}
			if ctx.Err() != nil {
				out.OpenCodeSourcesPartial = true
				break
			}
			source, e := readCLIWorkSource(ctx, request.SessionID, request.Key, &info)
			if e != nil || source.OpenCode == nil {
				out.OpenCodeSourcesPartial = true
				continue
			}
			out.OpenCodeSources = append(out.OpenCodeSources, source)
		}
		return out, nil
	case "opencode-advice-v1", "opencode-readback-v1":
		info, exists := state.WorkSources[request.WorkerInstance]
		if !exists || info.CLI != "opencode" || request.OpenCodeAction == nil || request.Operation == "opencode-advice-v1" && request.OpenCodeAction.Permit.Operation != "steer" || request.Operation == "opencode-readback-v1" && request.OpenCodeAction.Permit.Operation != "receipt" {
			return RPCResponse{}, ErrOpenCodeNotDispatched
		}
		result, e := readOpenCodeSourceAction(ctx, request.SessionID, request.Key, info, *request.OpenCodeAction)
		if e != nil {
			return RPCResponse{}, e
		}
		return RPCResponse{OpenCodeResult: &result}, nil
	case "pi-sources-v1":
		out := RPCResponse{PiSources: []WorkSourceSnapshot{}}
		for _, info := range state.WorkSources {
			if info.CLI == "" {
				out.PiSourcesPartial = true
			}
			if info.CLI != "pi" {
				continue
			}
			if ctx.Err() != nil {
				out.PiSourcesPartial = true
				break
			}
			source, e := readCLIWorkSource(ctx, request.SessionID, request.Key, &info)
			if e != nil || source.Pi == nil {
				out.PiSourcesPartial = true
				continue
			}
			out.PiSources = append(out.PiSources, source)
		}
		return out, nil
	case "pi-advice-v1", "pi-readback-v1":
		info, exists := state.WorkSources[request.WorkerInstance]
		if !exists || info.CLI != "pi" || request.PiAction == nil || request.Operation == "pi-advice-v1" && request.PiAction.Permit.Operation != "steer" || request.Operation == "pi-readback-v1" && request.PiAction.Permit.Operation != "receipt" {
			return RPCResponse{}, ErrPiNotDispatched
		}
		result, e := readPiSourceAction(ctx, request.SessionID, request.Key, info, *request.PiAction)
		if e != nil {
			return RPCResponse{}, e
		}
		return RPCResponse{PiResult: &result}, nil
	case "restart-preview":
		selection, err := liveRestartSelection(ctx, request.SessionID)
		return RPCResponse{RestartSelection: selection}, err
	case "restart":
		return restartLiveProvider(ctx, request)
	case "work-source":
		info, exists := state.WorkSources[request.WorkerInstance]
		if !exists || !sourceOpaque(request.WorkerInstance) {
			return RPCResponse{}, errors.New("native worker source is unavailable")
		}
		source, e := readCLIWorkSource(ctx, request.SessionID, request.Key, &info)
		if e != nil {
			return RPCResponse{}, e
		}
		_, e = updateHostState(request.SessionID, request.Key, false, func(current *HostState) error {
			if now, exists := current.WorkSources[request.WorkerInstance]; !exists || now != info {
				return errors.New("native worker changed during observation")
			}
			return nil
		})
		if e != nil {
			return RPCResponse{}, e
		}
		return RPCResponse{WorkSource: &source}, nil
	case "coordination-prepare":
		name, err := coordinationclient.PrepareSocket(request.SessionID, request.Key, request.CoordinationChannel)
		return RPCResponse{CoordinationSocket: name}, err
	case "coordination-install":
		if request.CoordinationAccess == nil {
			return RPCResponse{}, errors.New("missing scoped coordination access")
		}
		err := coordinationclient.InstallSocket(ctx, request.SessionID, request.Key, request.CoordinationChannel, *request.CoordinationAccess)
		if err != nil {
			return RPCResponse{}, err
		}
		return RPCResponse{Outcome: "coordination-installed"}, nil
	case "snapshot":
	case "policy":
		if request.Recording == nil {
			return RPCResponse{}, errors.New("missing recovery recording policy")
		}
		state, err = readRecoveryRPCState(request, func(state *HostState) error {
			state.Recording = *request.Recording
			if !state.Recording {
				state.WindowsRebootCheckpoint = nil
			}
			if pending := state.BrowserRequest; pending != nil && (pending.ID == request.BrowserAck || pending.Expires <= time.Now().UnixMilli()) {
				state.BrowserRequest = nil
			}
			return nil
		})
	case "action":
		if request.Action == nil || !nativeUUID.MatchString(request.Action.ID) {
			return RPCResponse{}, errors.New("missing recovery action identity")
		}
		for _, consumed := range state.Consumed {
			if consumed == request.Action.ID {
				return RPCResponse{Outcome: "consumed"}, nil
			}
		}
		if state.Control == nil || state.Control.Mode != "waiting" || state.Control.Endpoint == "" || state.Control.Instance != request.Action.Instance {
			return RPCResponse{}, errors.New("this provider is not waiting for recovery; reconnect and refresh its state")
		}
		return callWaitingWorker(ctx, state.Control.Endpoint, request)
	default:
		return RPCResponse{}, errors.New("unknown recovery control operation")
	}
	if err != nil {
		return RPCResponse{}, err
	}
	openCodeTask := state.CLI != nil && state.CLI.CLI == "opencode"
	if rpcReconcilesHostTask(request, &state) {
		state, err = reconcileHostTask(ctx, request.SessionID, request.Key, state)
		if err != nil {
			return RPCResponse{}, err
		}
	}
	wireState := state
	if !request.OpenCodeRecoveryEvidence {
		wireState.OpenCodeContinuation = nil
	}
	if cli := state.waitingCodexWriterCLI(request.Key, request.TaskEvidence && request.CodexWriterExitEvidence); cli != nil {
		wireState.CLI = cli
	}
	if request.TaskEvidence && request.ExecutionBootEvidence && request.WindowsRebootEvidence && state.WindowsRebootCheckpoint != nil && state.Control != nil && state.Control.Mode == "waiting" {
		if verified := state.rebootCheckpointCLI(request.Key, currentExecutionBoot()); verified != nil {
			wireState.CLI = verified
		}
	}
	if !request.ExecutionBootEvidence || !request.WindowsRebootEvidence && wireState.CLI != nil && wireState.CLI.Platform == "windows" {
		// Older clients verify the original signed event shape. Strip this
		// optional field from the copy before signing their response.
		wireState.CLI = withoutExecutionBoot(wireState.CLI)
		wireState.Control = withoutExecutionBoot(wireState.Control)
	}
	if !request.OpenCodeBootEvidence && wireState.CLI != nil && wireState.CLI.CLI == "opencode" {
		wireState.CLI = withoutOpenCodeProfile(withoutExecutionBoot(wireState.CLI))
	}
	if !request.TaskEvidence {
		// Older readers cannot verify signatures on an unknown event schema.
		// Negotiation adds observations, never execution authority.
		wireState.Task = nil
	} else if openCodeTask && !request.OpenCodeTaskEvidence ||
		wireState.Task != nil && wireState.Task.Provider == "claude" && wireState.Task.Status != "unknown" &&
			(!request.ClaudeTaskEvidence || wireState.Task.Status == "in-progress" && !request.ClaudePendingEvidence) {
		// Older readers cannot validate newer provider-specific task evidence.
		wireState.Task = sealTaskCheckpoint(unknownTask(cachedActivity(state), "provider-task-evidence-unavailable"), request.Key)
	}
	events, err := SignedHostEvents(wireState, request.Key)
	var observedAt int64
	if state.BrowserRequest != nil {
		observedAt = time.Now().UnixMilli()
	}
	if err != nil {
		return RPCResponse{}, err
	}
	var receipt *Event
	query, control := request.ReceiptFor, state.Control
	if (request.Operation == "snapshot" || request.Operation == "policy") && query != nil &&
		nativeUUID.MatchString(query.ID) && query.Instance != "" && control != nil &&
		control.Instance == query.Instance && (control.Mode == "consumed" || control.Mode == "active") &&
		len(state.Consumed) > 0 && state.Consumed[len(state.Consumed)-1] == query.ID {
		signed, err := signEvent(Event{Kind: "control", Mode: ActionConsumedControl, Instance: query.Instance, SessionID: query.ID}, request.Key)
		if err != nil {
			return RPCResponse{}, err
		}
		receipt = &signed
	}
	return RPCResponse{Revision: state.Revision, Recording: state.Recording, Events: events, ActionReceipt: receipt, BrowserRequest: state.BrowserRequest, BrowserObservedAt: observedAt}, nil
}

func withoutExecutionBoot(event *Event) *Event {
	if event == nil || event.ExecutionBoot == nil {
		return event
	}
	legacy := *event
	legacy.ExecutionBoot = nil
	return &legacy
}

func withoutOpenCodeProfile(event *Event) *Event {
	if event == nil || event.Configuration == nil || (event.Configuration.OpenCodeProfile == "" && event.Configuration.OpenCodePluginProof == "") {
		return event
	}
	legacy := *event
	legacy.Configuration = event.Configuration.Clone()
	legacy.Configuration.OpenCodeProfile = ""
	legacy.Configuration.OpenCodePluginProof = ""
	legacy.Configuration.OpenCodePluginRoots = nil
	legacy.Configuration.OpenCodeSkillRoots = nil
	legacy.Configuration.OpenCodeGitSystemPath = ""
	return &legacy
}

func callWaitingWorker(ctx context.Context, endpoint string, request RPCRequest) (RPCResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, recoveryWorkerTimeout)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", endpoint)
	if err != nil {
		return RPCResponse{}, errors.New("the recovery worker is unavailable; reconnect to create a new waiting provider")
	}
	defer connection.Close()
	deadline, _ := ctx.Deadline()
	_ = connection.SetDeadline(deadline)
	// Cancellation can arrive after DialContext succeeds. Wake an established
	// socket read promptly too; a missing reply remains an uncertain outcome.
	stopCancellation := context.AfterFunc(ctx, func() { _ = connection.SetDeadline(time.Now()) })
	defer stopCancellation()
	response, err := exchangeWaitingWorker(connection.(*net.UnixConn), request)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return response, err
}

func exchangeWaitingWorker(connection interface {
	io.ReadWriter
	CloseWrite() error
}, request RPCRequest) (RPCResponse, error) {
	if err := json.NewEncoder(connection).Encode(request); err != nil {
		return RPCResponse{Outcome: "uncertain"}, err
	}
	// Older workers use EOF to finish reading the request. A framed worker can
	// already have replied and closed by the time the half-close runs.
	_ = connection.CloseWrite()
	var response RPCResponse
	if err := readWorkerRPC(connection, &response); err != nil {
		response.Outcome = "uncertain"
		return response, err
	}
	return response, nil
}
