package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const openCodeV2Version = "opencode v2.4.1"

func openCodeV2Store(configuration *NativeConfiguration) string {
	// This is the stable release's default store. Other store selectors were
	// never recorded by WebMux and must not be reconstructed from a new shell.
	if _, overridden := os.LookupEnv("OPENCODE_DB"); overridden {
		return ""
	}
	return recordedOpenCodeV2Store(configuration)
}

func recordedOpenCodeV2Store(configuration *NativeConfiguration) string {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || configuration == nil ||
		configuration.Version != 2 || configuration.ManualReason != "" || configuration.Validate("opencode") != nil {
		return ""
	}
	data := configuration.Roots["XDG_DATA_HOME"]
	if data == "" {
		home := configuration.Roots["HOME"]
		if !filepath.IsAbs(home) {
			return ""
		}
		data = filepath.Join(home, ".local", "share")
	}
	if !filepath.IsAbs(data) {
		return ""
	}
	directory, err := filepath.EvalSymlinks(filepath.Join(data, "opencode"))
	if err != nil {
		return ""
	}
	return filepath.Join(directory, "opencode.db")
}

// V2's selector creates a conversation if the ID is absent. Validate the
// original store without booting a second OpenCode instance (or its plugins).
// The private server verifies the same exact ID/project again before TUI launch.
func validateOpenCodeV2State(parent context.Context, activity Activity) error {
	if activity.NativeEvidence != "native-api" || openCodeV2Store(activity.Configuration) == "" {
		return errOpenCodeStoreUnavailable
	}
	return readOpenCodeV2Store(parent, activity, false, nil)
}

var errOpenCodeStoreUnavailable = errors.New("the original OpenCode V2 conversation or project could not be verified")
var errOpenCodeStorePublication = errors.New("the OpenCode V2 store could not be made durable")
var errOpenCodeAutomaticRemote = errors.New("OpenCode continuation needs manual review: the original store has remote startup configuration")
var errOpenCodeAutomaticPendingAutomation = errors.New("OpenCode continuation needs manual review: startup would wake a pending automation input")
var errOpenCodeAutomaticActiveAutomation = errors.New("OpenCode continuation needs manual review: an active automation can run during startup")

func bindOpenCodeStoredKeys(ctx context.Context, activity Activity, connections map[string]openCodeProfileConnection, key string) error {
	needsStore := false
	for _, connection := range connections {
		if connection.Method == "key" {
			needsStore = true
			break
		}
	}
	if !needsStore {
		return nil
	}
	return readOpenCodeV2Store(ctx, activity, false, func(ctx context.Context, tx *sql.Tx) error {
		for integration, connection := range connections {
			if connection.Method != "key" {
				continue
			}
			var id string
			var raw []byte
			// Recheck the active selection and read only its bounded key
			// record. The native API lists connections in this order.
			err := tx.QueryRowContext(ctx, `SELECT id,
				CASE WHEN length(CAST(value AS BLOB)) <= 65536 THEN value END
				FROM credential WHERE integration_id = ?
				ORDER BY active DESC, time_created DESC, id DESC LIMIT 1`, integration).Scan(&id, &raw)
			var stored struct {
				Type string `json:"type"`
				Key  string `json:"key"`
			}
			if err != nil || id != connection.Reference || json.Unmarshal(raw, &stored) != nil ||
				stored.Type != "key" || stored.Key == "" {
				return ErrOpenCodeNotDispatched
			}
			// Key metadata can also affect model resolution.
			connection.KeyProof = openCodeConnectionKeyProof(key, connection.Kind, raw)
			connections[integration] = connection
		}
		return nil
	})
}

type openCodeSnapshotFiles struct {
	Config     string
	Settings   string
	Head       string
	PackedRefs []byte
	LooseRefs  map[string][]byte
}

type openCodeLocalInput struct {
	Path         string
	Present      bool
	Directory    bool `json:",omitempty"`
	Empty        bool `json:",omitempty"`
	GitConfig    bool `json:",omitempty"`
	Content      []byte
	ParentDevice uint64
	ParentInode  uint64
	ExecuteMode  *uint32 `json:",omitempty"`
}

type openCodeGitConfigFiles struct {
	Executable     *NativeExecutable
	Global         []string
	System         string
	Local          []openCodeLocalInput
	ConfigWriteKey string `json:",omitempty"`
}

type openCodeSnapshotLaunch struct {
	Root               string
	Files              map[string]openCodeSnapshotFiles
	Git                openCodeGitConfigFiles
	ModelCatalog       []byte
	StartupInputs      []openCodeLocalInput `json:",omitempty"`
	GateStartupConnect bool                 `json:",omitempty"`
}

func verifyOpenCodeAutomaticStartup(ctx context.Context, activity Activity) error {
	return openCodeAutomaticStartup(ctx, activity, nil)
}

func openCodeAutomaticStartup(ctx context.Context, activity Activity, snapshots map[string]openCodeSnapshotFiles) error {
	// The OS runs injected libraries even for a version or help probe.
	if err := verifyOpenCodeLoaderEnvironment(); err != nil {
		return err
	}
	store := openCodeV2Store(activity.Configuration)
	if activity.NativeEvidence != "native-api" || store == "" {
		return errOpenCodeStoreUnavailable
	}
	var noRemoteSources, pendingAutomation, activeAutomation bool
	err := readOpenCodeV2Store(ctx, activity, false, func(ctx context.Context, tx *sql.Tx) error {
		// OpenCode also fetches Console configuration for its selected stored
		// connection. An external credential leaves that fetch disabled. Use
		// the native connection order and return only an admission decision.
		return tx.QueryRowContext(ctx, `SELECT COALESCE(
			(SELECT COALESCE(value = '[]', 0) FROM kv WHERE key = 'wellknown:sources'), 1)
			AND COALESCE((SELECT CASE
				WHEN length(CAST(value AS BLOB)) <= 65536 AND json_valid(value)
				THEN COALESCE(json_extract(value, '$.type') = 'external', 0)
				ELSE 0 END
				FROM credential WHERE integration_id = 'opencode'
				ORDER BY active DESC, time_created DESC, id DESC LIMIT 1), 1),
			EXISTS (
				SELECT 1 FROM automation
				JOIN session_inbox ON session_inbox.id = automation.last_message_id
			),
			EXISTS (
				SELECT 1 FROM automation
				WHERE status = 'active' AND CASE
					WHEN ? AND json_valid(action)
					THEN COALESCE(json_extract(action, '$.type') <> 'shell', 1)
					ELSE 1 END
			)
			WHERE EXISTS (SELECT 1 FROM sqlite_schema WHERE name = 'kv' AND type = 'table')`, runtime.GOOS == "linux").
			Scan(&noRemoteSources, &pendingAutomation, &activeAutomation)
	})
	if err != nil {
		return err
	}
	if !noRemoteSources {
		return errOpenCodeAutomaticRemote
	}
	// Stock OpenCode wakes these inputs when its scheduler starts, even
	// on another conversation. Blocking connections does not stop delivery
	// from the inbox into the native transcript.
	if pendingAutomation {
		return errOpenCodeAutomaticPendingAutomation
	}
	// Code Mode and prompt automations can write native state without a
	// connection. Only Linux's startup connection gate has been qualified
	// against a due shell action. This check protects the observed snapshot.
	if activeAutomation {
		return errOpenCodeAutomaticActiveAutomation
	}
	return readOpenCodeSnapshotConfig(ctx, filepath.Dir(store), false, snapshots)
}

// On Unix, closing any descriptor for a SQLite database can release the
// process's advisory locks on that file. Keep our publication descriptors
// scoped to one OpenCode reader at a time, and close the SQLite reader first.
var openCodeStoreAccess = make(chan struct{}, 1)

// The identity check and optional metadata queries use the same read snapshot.
func readOpenCodeV2Store(parent context.Context, activity Activity, publish bool, inspect func(context.Context, *sql.Tx) error) error {
	store := recordedOpenCodeV2Store(activity.Configuration)
	if activity.CLIVersion != openCodeV2Version ||
		!ValidNativeID("opencode", activity.NativeSessionID) || store == "" || store != activity.NativeStateFile {
		return errOpenCodeStoreUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	select {
	case openCodeStoreAccess <- struct{}{}:
		defer func() { <-openCodeStoreAccess }()
	case <-ctx.Done():
		return ctx.Err()
	}
	before, err := os.Lstat(store)
	if err != nil || !before.Mode().IsRegular() {
		return errOpenCodeStoreUnavailable
	}
	walPresent, sharedMemoryPresent := false, false
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		info, err := os.Lstat(store + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return errOpenCodeStoreUnavailable
		}
		walPresent = walPresent || suffix == "-wal"
		sharedMemoryPresent = sharedMemoryPresent || suffix == "-shm"
	}
	if walPresent && !sharedMemoryPresent {
		return errOpenCodeStoreUnavailable
	}
	var barrier *openCodePublication
	if publish {
		barrier, err = openOpenCodePublication(store, before, walPresent)
		if err != nil {
			return errOpenCodeStorePublication
		}
		defer barrier.close()
	}
	query := url.Values{"mode": {"ro"}, "_pragma": {"query_only(1)", "busy_timeout(100)", "trusted_schema(0)"}}
	uri := url.URL{Scheme: "file", Path: store, RawQuery: query.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return errOpenCodeStoreUnavailable
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return errOpenCodeStoreUnavailable
	}
	defer tx.Rollback()
	var directory string
	err = tx.QueryRowContext(ctx, `SELECT directory FROM session_v2
		WHERE id = ? AND EXISTS (SELECT 1 FROM sqlite_schema WHERE name = 'session_v2' AND type = 'table')`,
		activity.NativeSessionID).Scan(&directory)
	if err != nil || !sameDirectory(directory, activity.Cwd) {
		return errOpenCodeStoreUnavailable
	}
	if inspect != nil && inspect(ctx, tx) != nil {
		return errOpenCodeStoreUnavailable
	}
	after, err := os.Lstat(store)
	if err != nil || !os.SameFile(before, after) {
		return errOpenCodeStoreUnavailable
	}
	if barrier != nil && barrier.sync(ctx) != nil {
		return errOpenCodeStorePublication
	}
	return nil
}
