//go:build linux

package handoffresult

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"syscall"

	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func writeRecord(directory string, value record) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile("final-result.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if _, err = file.Write(raw); err == nil {
		err = file.Sync()
	}
	closed := file.Close()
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
func readRecord(directory string) (record, error) {
	var receipt record
	root, err := os.OpenRoot(directory)
	if err != nil {
		return receipt, err
	}
	defer root.Close()
	file, err := root.OpenFile("final-result.json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return receipt, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return receipt, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || info.Size() > 32<<10 {
		return receipt, checkpoint.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, (32<<10)+1))
	if err != nil || len(raw) > 32<<10 {
		return receipt, checkpoint.ErrInvalid
	}
	if _, err = sessionprotocol.DecodeObject(raw, 32<<10, 16); err != nil {
		return receipt, checkpoint.ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&receipt); err != nil {
		return receipt, err
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return record{}, checkpoint.ErrInvalid
	}
	// A previous controller may have lost the write/directory-sync reply. Reconcile
	// durability before a seal can authorize irreversible source termination.
	if err = file.Sync(); err != nil {
		return record{}, err
	}
	dir, err := root.Open(".")
	if err != nil {
		return record{}, err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return record{}, err
	}
	return receipt, nil
}
