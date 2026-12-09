//go:build linux

package workersupervisor

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func privateDirectory(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return ErrInvalid
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return ErrInvalid
	}
	first := true
	for {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return ErrInvalid
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || first && (stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0) || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
			return ErrInvalid
		}
		if info.Mode().Perm()&0022 != 0 && !(stat.Uid == 0 && info.Mode()&os.ModeSticky != 0) {
			return ErrInvalid
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir, first = parent, false
	}
}

func decode(raw []byte, out any) error {
	if _, err := protocol.DecodeObject(raw, 128<<10, 32); err != nil {
		return ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil {
		return ErrInvalid
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return ErrInvalid
	}
	return nil
}

func decodeRequest(raw []byte, out *request) error {
	fields, err := protocol.DecodeObject(raw, 16<<10, 3)
	if err != nil {
		return ErrInvalid
	}
	for key := range fields {
		if key != "binding" && key != "checkpoint_sha256" && key != "accounting_sha256" {
			return ErrInvalid
		}
	}
	binding, err := protocol.DecodeObject(fields["binding"], 8<<10, 5)
	if err != nil || len(binding) != 5 {
		return ErrInvalid
	}
	for key := range binding {
		if key != "handoff" && key != "task" && key != "scope_sha256" && key != "native_instance" && key != "fence" {
			return ErrInvalid
		}
	}
	return decode(raw, out)
}

func readPrivate(root *os.Root, name string, out any) error {
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 128<<10 {
		return ErrInvalid
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return ErrInvalid
	}
	return decode(raw, out)
}

func syncDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func writeState(dir string, state State) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".state-")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if _, err = file.Write(raw); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(name, filepath.Join(dir, "state.json")); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func exclusive(dir, name string, raw []byte) error {
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = file.Write(raw); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return syncDirectory(dir)
}

func executableSHA(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > 512<<20 {
		return "", ErrInvalid
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, before.Size()+1))
	after, statErr := file.Stat()
	if err != nil || statErr != nil || n != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", ErrInvalid
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func archiveSHA(root *os.Root, checkpoint string, binding Binding, accounting string) (string, error) {
	if !hexadecimal(checkpoint, 32) {
		return "", ErrInvalid
	}
	file, err := root.OpenFile("capsules/"+checkpoint+".tar", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 1<<30 || info.Mode().Perm()&0077 != 0 {
		return "", ErrInvalid
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return "", ErrInvalid
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, info.Size()+1))
	if err != nil || n != info.Size() {
		return "", ErrInvalid
	}
	after, err := file.Stat()
	if err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return "", ErrInvalid
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return "", ErrInvalid
	}
	archive := tar.NewReader(file)
	header, err := archive.Next()
	if err != nil || header.Name != "manifest.json" || header.Typeflag != tar.TypeReg || header.Size < 1 || header.Size > 16<<20 {
		return "", ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(archive, header.Size+1))
	if err != nil || int64(len(raw)) != header.Size {
		return "", ErrInvalid
	}
	var manifest handoffcheckpoint.Manifest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&manifest) != nil || manifest.Contract != handoffcheckpoint.Contract || manifest.Binding.Task != binding.Task || manifest.Binding.ScopeSHA256 != binding.Scope || manifest.Binding.NativeIncarnation != binding.NativeInstance || manifest.AccountingSHA256 != accounting {
		return "", ErrInvalid
	}
	header, err = archive.Next()
	if err != nil || header.Name != "context/accounting.json" || header.Typeflag != tar.TypeReg || header.Size < 1 || header.Size > 4<<20 {
		return "", ErrInvalid
	}
	goal := sha256.New()
	n, err = io.Copy(goal, io.LimitReader(archive, header.Size+1))
	if err != nil || n != header.Size || hex.EncodeToString(goal.Sum(nil)) != accounting {
		return "", ErrInvalid
	}
	if err = file.Chmod(0400); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
