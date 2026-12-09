package recovery

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const openCodeV2Version = "opencode v2.4.1"

func openCodeV2Store(configuration *NativeConfiguration) string {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || configuration == nil || configuration.Version != 2 || configuration.ManualReason != "" {
		return ""
	}
	// This is the stable release's default store. Other store selectors were
	// never recorded by WebMux and must not be reconstructed from a new shell.
	if _, overridden := os.LookupEnv("OPENCODE_DB"); overridden {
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
	unavailable := errors.New("the original OpenCode V2 conversation or project could not be verified")
	store := openCodeV2Store(activity.Configuration)
	if activity.CLIVersion != openCodeV2Version || activity.NativeEvidence != "native-api" ||
		!ValidNativeID("opencode", activity.NativeSessionID) || store == "" || store != activity.NativeStateFile {
		return unavailable
	}
	before, err := os.Lstat(store)
	if err != nil || !before.Mode().IsRegular() {
		return unavailable
	}
	walPresent, sharedMemoryPresent := false, false
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		info, err := os.Lstat(store + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return unavailable
		}
		walPresent = walPresent || suffix == "-wal"
		sharedMemoryPresent = sharedMemoryPresent || suffix == "-shm"
	}
	if walPresent && !sharedMemoryPresent {
		return unavailable
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	query := url.Values{"mode": {"ro"}, "_pragma": {"query_only(1)", "busy_timeout(100)", "trusted_schema(0)"}}
	uri := url.URL{Scheme: "file", Path: store, RawQuery: query.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return unavailable
	}
	defer db.Close()
	var directory string
	err = db.QueryRowContext(ctx, `SELECT directory FROM session_v2
		WHERE id = ? AND EXISTS (SELECT 1 FROM sqlite_schema WHERE name = 'session_v2' AND type = 'table')`,
		activity.NativeSessionID).Scan(&directory)
	if err != nil || !sameDirectory(directory, activity.Cwd) {
		return unavailable
	}
	after, err := os.Lstat(store)
	if err != nil || !os.SameFile(before, after) {
		return unavailable
	}
	return nil
}
