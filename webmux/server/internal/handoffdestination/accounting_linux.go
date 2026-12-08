//go:build linux

package handoffdestination

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"io"
	"os"
	"syscall"
)

const accountingReceipt = "continuation-accounting.json"

func accountingDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Retain the prepared cumulative context before publishing its ledger digest.
// Unlike the live workspace, this receipt must remain identical after execution.
func retainAccounting(directory string, raw []byte) error {
	if len(raw) == 0 || len(raw) > 4<<20 {
		return workersupervisor.ErrInvalid
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(accountingReceipt, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0400)
	if os.IsExist(err) {
		_, err = readAccounting(directory, accountingDigest(raw))
		return err
	}
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func readAccounting(directory, expected string) (checkpoint.Accounting, error) {
	var out checkpoint.Accounting
	root, err := os.OpenRoot(directory)
	if err != nil {
		return out, err
	}
	defer root.Close()
	f, err := root.OpenFile(accountingReceipt, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return out, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return out, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || info.Size() > 4<<20 {
		return out, workersupervisor.ErrRetained
	}
	raw, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 || accountingDigest(raw) != expected {
		return out, workersupervisor.ErrRetained
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF {
		return checkpoint.Accounting{}, workersupervisor.ErrRetained
	}
	// A lost file/directory sync acknowledgement can be completed without
	// replaying preparation or changing the retained accounting bytes.
	if err = f.Sync(); err != nil {
		return checkpoint.Accounting{}, err
	}
	dir, err := root.Open(".")
	if err != nil {
		return checkpoint.Accounting{}, err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return checkpoint.Accounting{}, err
	}
	return out, nil
}
