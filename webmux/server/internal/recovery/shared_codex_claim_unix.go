//go:build linux || darwin

package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
)

func claimSharedCodexRecovery(ctx context.Context, activity Activity, control Event, task *TaskCheckpoint) error {
	boot := currentExecutionBoot()
	if !control.ExecutionBoot.valid() || !activity.ExecutionBoot.restartedOn(boot) || *boot != *control.ExecutionBoot {
		return errors.New("the shared Codex execution host has not been verified across a reboot")
	}
	home, reason := codexRecoveryHome(activity.Configuration)
	if reason != "" {
		return errors.New("cannot verify the original Codex account store")
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	path, err := filepath.EvalSymlinks(filepath.Join(home, "sessions"))
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(path, task.SourceFile)
	if err != nil || !filepath.IsLocal(relative) || filepath.Ext(relative) != ".jsonl" {
		return errors.New("the native task journal is outside the verified Codex store")
	}
	if err := requireUnloadedCodexThread(ctx, home, activity); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer store.Close()
	return reserveCodexRecovery(store, activity.NativeSessionID, boot.Boot)
}

func requireUnloadedCodexThread(ctx context.Context, home string, activity Activity) error {
	socket := filepath.Join(home, "app-server-control", "app-server-control.sock")
	// Codex can leave a symlink to a disappeared socket after the native
	// daemon's boot ends. Check the destination before probing a listener.
	if _, err := os.Stat(socket); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	_, pin, err := native.CheckLocalEndpoint(socket)
	if err != nil {
		return errors.New("the existing local Codex daemon could not be verified")
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if errors.Is(err, syscall.ECONNREFUSED) && pin() == nil {
		return nil
	}
	if err != nil {
		return errors.New("the existing local Codex daemon could not be verified")
	}
	_ = connection.Close()
	client, err := native.Dial(ctx, socket)
	if err != nil {
		return errors.New("the existing local Codex daemon could not be verified")
	}
	defer client.Close()
	if err := client.VerifyViewerDaemon(home, activity.CLIVersion); err != nil {
		return errors.New("the local Codex daemon no longer matches the verified account and protocol")
	}
	thread, err := client.ReadThread(ctx, activity.NativeSessionID)
	if err != nil || thread.Ephemeral || !sameDirectory(thread.Cwd, activity.Cwd) || thread.ObservedStatus() != "notLoaded" {
		return errors.New("the native Codex conversation is already loaded or its state is unknown")
	}
	return nil
}

func reserveCodexRecovery(store *os.Root, thread, boot string) error {
	const directory = ".webmux-automatic-recovery"
	if err := store.Mkdir(directory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := store.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("the shared Codex recovery directory is unavailable or not private")
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return errors.New("the shared Codex recovery directory belongs to another account")
	}
	claims, err := store.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer claims.Close()
	pinned, err := claims.Stat(".")
	if err != nil || !os.SameFile(info, pinned) {
		return errors.New("the shared Codex recovery directory changed during reservation")
	}

	// One reservation for this conversation across all WebMux sessions and
	// controllers on the same boot. Keep it after failures or lost replies.
	digest := sha256.Sum256([]byte(thread + "\x00" + boot))
	marker, err := claims.OpenFile(hex.EncodeToString(digest[:]), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return errors.New("this Codex conversation already has an automatic recovery reservation for this boot")
	}
	if err != nil {
		return err
	}
	if err := errors.Join(marker.Sync(), marker.Close()); err != nil {
		return fmt.Errorf("persist the shared Codex recovery reservation: %w", err)
	}
	child, err := claims.Open(".")
	if err != nil {
		return err
	}
	if err := syncDirectoryFile(child); err != nil {
		return err
	}
	parent, err := store.Open(".")
	if err != nil {
		return err
	}
	return syncDirectoryFile(parent)
}
