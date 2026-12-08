//go:build linux

package handoffdestination

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestPreparedAccountingReceiptIsImmutableAndRejectsChangedProof(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"execution_generation":1,"prior_tokens_used":22,"prior_time_used_seconds":3,"original":{},"current":{}}`)
	if err := retainAccounting(dir, raw); err != nil {
		t.Fatal(err)
	}
	if err := retainAccounting(dir, raw); err != nil {
		t.Fatal("identical reply recovery", err)
	}
	got, err := readAccounting(dir, accountingDigest(raw))
	if err != nil || got.PriorTokens != 22 || got.Generation != 1 {
		t.Fatal("retained accounting", got, err)
	}
	if _, err = readAccounting(dir, accountingDigest([]byte("different"))); err == nil {
		t.Fatal("changed ledger digest accepted")
	}
	if err = retainAccounting(dir, []byte(`{"execution_generation":2}`)); err == nil {
		t.Fatal("existing accounting overwritten")
	}
	actual, err := os.ReadFile(filepath.Join(dir, accountingReceipt))
	if err != nil || string(actual) != string(raw) {
		t.Fatal("failed retry changed receipt", err)
	}
}
func TestPreparedAccountingRefusesSymlinkHardlinkAndSpecialFile(t *testing.T) {
	raw := []byte(`{"execution_generation":1}`)
	for _, kind := range []string{"symlink", "hardlink", "fifo", "partial"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			name := filepath.Join(dir, accountingReceipt)
			original := filepath.Join(t.TempDir(), "original.json")
			if err := os.WriteFile(original, raw, 0400); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(original, name)
			case "hardlink":
				err = os.Link(original, name)
			case "fifo":
				err = syscall.Mkfifo(name, 0600)
			case "partial":
				err = os.WriteFile(name, raw[:5], 0400)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = readAccounting(dir, accountingDigest(raw)); err == nil {
				t.Fatal("unqualified receipt accepted", kind)
			}
		})
	}
}
