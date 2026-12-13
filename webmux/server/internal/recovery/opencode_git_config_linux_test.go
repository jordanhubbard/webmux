//go:build linux

package recovery

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenCodeGitConfigRecoversOnlyOwnedLocks(t *testing.T) {
	now := currentExecutionBoot()
	if !now.valid() {
		t.Skip("boot identity unavailable")
	}
	for _, name := range []string{"owned_stale", "current_owner", "forged", "replaced"} {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			root := filepath.Join(project, ".git")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			parent, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(parent)
			var directory unix.Stat_t
			if err := unix.Fstat(parent, &directory); err != nil {
				t.Fatal(err)
			}
			const recoveryKey = "test-config-recovery-key"
			key := workSourceMAC(recoveryKey, "open-code-git-config/v1")
			config := filepath.Join(root, "config")
			lock := config + ".lock"
			original := []byte("[fixture]\nvalue=preserved\n")
			if err := os.WriteFile(config, original, 0600); err != nil {
				t.Fatal(err)
			}
			stageName, stage, err := gitConfigStage(parent, "config", key)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(stage)
			data := []byte("[fixture]\nvalue=abandoned\n")
			info, err := gitConfigWriteFile(stage, "candidate", 0600, data)
			if err != nil {
				t.Fatal(err)
			}
			birth, _, err := codexProcessState(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			boot := *now
			if name != "current_owner" {
				boot.Boot = strings.Repeat("a", 64)
				if boot.Boot == now.Boot {
					boot.Boot = strings.Repeat("b", 64)
				}
			}
			proof := gitConfigPublication{Boot: &boot, PID: os.Getpid(), Birth: birth, Name: "config",
				ParentDevice: uint64(directory.Dev), ParentInode: directory.Ino,
				Device: uint64(info.Dev), Inode: info.Ino, Bytes: sha256.Sum256(data)}
			mac := workSourceMAC(key, proof)
			if name == "forged" {
				mac = workSourceMAC("different-key", proof)
			}
			record, err := json.Marshal(signedGitConfigPublication{Publication: proof, MAC: mac})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := gitConfigWriteFile(stage, "record", 0600, record); err != nil {
				t.Fatal(err)
			}
			if name == "replaced" {
				if err := os.WriteFile(lock, []byte("another Git owner"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := unix.Linkat(stage, "candidate", parent, "config.lock", 0); err != nil {
				t.Fatal(err)
			}
			if err := recoverOpenCodeGitTransactions(project, recoveryKey); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(config); err != nil || string(got) != string(original) {
				t.Fatalf("abandoned config was published: %q, %v", got, err)
			}
			got, err := os.ReadFile(lock)
			switch name {
			case "owned_stale":
				if !os.IsNotExist(err) {
					t.Fatalf("stale owned lock was retained: %v", err)
				}
			case "forged", "current_owner":
				if err != nil || string(got) != string(data) {
					t.Fatalf("unverified lock was affected: %q, %v", got, err)
				}
			case "replaced":
				if err != nil || string(got) != "another Git owner" {
					t.Fatalf("foreign replacement was affected: %q, %v", got, err)
				}
			}
			if name == "owned_stale" || name == "replaced" {
				if _, err := os.Stat(filepath.Join(root, stageName)); !os.IsNotExist(err) {
					t.Fatalf("authenticated staging directory was retained: %v", err)
				}
			}
		})
	}
}
