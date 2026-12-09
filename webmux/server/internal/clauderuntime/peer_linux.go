package clauderuntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

var nativeID = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)
var adviceID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// Each exact version requires isolated native accept/hold/refuse and Go sender
// receipt qualification. A protocol number alone does not establish compatibility.
func qualifiedPeerVersion(version string) bool {
	return version == "2.1.278" || version == "2.1.337" || version == "2.1.339"
}

type Catalog struct {
	enrollment Enrollment
	root       os.FileInfo
}
type registry struct {
	PID           int    `json:"pid"`
	ID            string `json:"sessionId"`
	Cwd           string `json:"cwd"`
	Started       int64  `json:"startedAt"`
	Process       string `json:"procStart"`
	Domain        string `json:"pidDomain"`
	Version       string `json:"version"`
	Protocol      int    `json:"peerProtocol"`
	Socket        string `json:"messagingSocketPath"`
	Kind          string `json:"kind"`
	Entrypoint    string `json:"entrypoint"`
	Status        string `json:"status"`
	StatusChanged int64  `json:"statusUpdatedAt"`
}

func digest(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func protectedDirectory(path string) bool {
	for {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (owner.Uid != 0 && owner.Uid != uint32(os.Geteuid())) {
			return false
		}
		if info.Mode().Perm()&0022 != 0 && !(owner.Uid == 0 && info.Mode()&os.ModeSticky != 0) {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}
func New(enrollment Enrollment) (*Catalog, error) {
	if enrollment.Owner == "" || len(enrollment.Owner) > 256 || enrollment.UID != uint32(os.Geteuid()) || !filepath.IsAbs(enrollment.ConfigDir) || len(enrollment.SessionIDs) < 1 || len(enrollment.SessionIDs) > 64 {
		return nil, ErrUnavailable
	}
	root, err := filepath.EvalSymlinks(enrollment.ConfigDir)
	if err != nil || !protectedDirectory(root) {
		return nil, ErrUnavailable
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, ErrUnavailable
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != enrollment.UID {
		return nil, ErrUnavailable
	}
	seen := map[string]bool{}
	for _, id := range enrollment.SessionIDs {
		if !nativeID.MatchString(id) || seen[id] {
			return nil, ErrUnavailable
		}
		seen[id] = true
	}
	enrollment.SessionIDs = append([]string{}, enrollment.SessionIDs...)
	enrollment.ConfigDir = root
	return &Catalog{enrollment: enrollment, root: info}, nil
}
func (c *Catalog) allowed(ctx context.Context, owner, id string, assert func() error) bool {
	if ctx.Err() != nil || owner != c.enrollment.Owner || assert == nil || assert() != nil {
		return false
	}
	found := false
	for _, selected := range c.enrollment.SessionIDs {
		found = found || selected == id
	}
	if !found {
		return false
	}
	current, err := os.Lstat(c.enrollment.ConfigDir)
	return err == nil && os.SameFile(c.root, current) && protectedDirectory(c.enrollment.ConfigDir)
}
func ownedFile(path string, limit int64, secret bool) ([]byte, os.FileInfo, error) {
	if !protectedDirectory(filepath.Dir(path)) {
		return nil, nil, ErrUnavailable
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, nil, ErrUnavailable
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 || secret && info.Mode().Perm()&0077 != 0 {
		return nil, nil, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, nil, ErrUnavailable
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) {
		return nil, nil, ErrUnavailable
	}
	return raw, info, nil
}
func processStart(pid int) string {
	if pid <= 1 {
		return ""
	}
	path := "/proc/" + strconv.Itoa(pid)
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return ""
	}
	raw, err := os.ReadFile(path + "/stat")
	if err != nil || len(raw) > 8192 {
		return ""
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return ""
	}
	return fields[19]
}
func (c *Catalog) Read(ctx context.Context, owner, id string, assert func() error) (Snapshot, error) {
	if !c.allowed(ctx, owner, id, assert) {
		return Snapshot{}, ErrUnavailable
	}
	if !protectedDirectory(filepath.Join(c.enrollment.ConfigDir, "sessions")) {
		return Snapshot{}, ErrUnavailable
	}
	dir, err := os.Open(filepath.Join(c.enrollment.ConfigDir, "sessions"))
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	entries, err := dir.ReadDir(513)
	dir.Close()
	if err != nil && err != io.EOF || len(entries) > 512 {
		return Snapshot{}, ErrUnavailable
	}
	var selected *registry
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, _, err := ownedFile(filepath.Join(c.enrollment.ConfigDir, "sessions", entry.Name()), 16384, false)
		if err != nil {
			continue
		}
		var row registry
		if json.Unmarshal(raw, &row) != nil || row.ID != id {
			continue
		}
		if selected != nil {
			return Snapshot{}, ErrUnavailable
		}
		if row.PID <= 1 || entry.Name() != strconv.Itoa(row.PID)+".json" || row.Process == "" || row.Process != processStart(row.PID) || row.Started <= 0 || row.Protocol != 1 || !qualifiedPeerVersion(row.Version) || !filepath.IsAbs(row.Cwd) || strings.ContainsAny(row.Cwd, "\x00\r\n") || row.Kind != "interactive" && row.Kind != "bg" || row.Entrypoint != "cli" && row.Entrypoint != "sdk-cli" {
			return Snapshot{}, ErrUnavailable
		}
		selected = &row
	}
	if selected == nil || !c.allowed(ctx, owner, id, assert) {
		return Snapshot{}, ErrUnavailable
	}
	row := *selected
	if !filepath.IsAbs(row.Socket) || filepath.Clean(row.Socket) != row.Socket || !protectedDirectory(filepath.Dir(row.Socket)) {
		return Snapshot{}, ErrUnavailable
	}
	parent, err := os.Stat(filepath.Dir(row.Socket))
	if err != nil || parent.Mode().Perm()&0077 != 0 {
		return Snapshot{}, ErrUnavailable
	}
	info, err := os.Lstat(row.Socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0077 != 0 {
		return Snapshot{}, ErrUnavailable
	}
	socketOwner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || socketOwner.Uid != c.enrollment.UID {
		return Snapshot{}, ErrUnavailable
	}
	status := "unknown"
	if row.Status == "busy" || row.Status == "idle" || row.Status == "shell" {
		status = row.Status
	}
	if row.Process != processStart(row.PID) || !c.allowed(ctx, owner, id, assert) {
		return Snapshot{}, ErrUnavailable
	}
	instance := digest([]any{row.PID, row.Process, row.Domain, row.Started, row.ID, row.Cwd, row.Socket, socketOwner.Dev, socketOwner.Ino})
	return Snapshot{ID: id, Instance: instance, Version: row.Version, Status: status, StatusChangedAt: row.StatusChanged, ObservedAt: time.Now().UTC(), cwd: row.Cwd, socket: row.Socket, processStart: row.Process, processDomain: row.Domain, pid: row.PID}, nil
}
func adviceBody(id, text string) string {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(text))
	return "<cross-session-message from-name=\"WebMux independent evaluator\">[WebMux advisory " + id + "]\n" + escaped.String() + "</cross-session-message>"
}

// SendAdvice attempts one session-bound native peer message. A write is always
// uncertain until native transcript evidence confirms it. No permission class,
// own-child identity, policy override, interrupt or execution completion is sent.
func (c *Catalog) SendAdvice(ctx context.Context, owner string, expected Snapshot, id, text string, permit func() error) (Advice, error) {
	result, err := PrepareAdvice(id, text)
	if err != nil || !c.enrollment.AllowMessages || permit == nil {
		return result, ErrNotDispatched
	}
	fresh, err := c.Read(ctx, owner, expected.ID, permit)
	if err != nil || fresh.Instance != expected.Instance || fresh.Status != expected.Status || !fresh.CanAdvise() {
		return result, ErrNotDispatched
	}
	body := adviceBody(id, text)
	keyHash := sha256.Sum256([]byte(fresh.socket))
	keyPath := filepath.Join(c.enrollment.ConfigDir, "sessions", fmt.Sprintf("%d.%x.key", fresh.pid, keyHash))
	raw, _, err := ownedFile(keyPath, 2048, true)
	var key struct {
		Token   string `json:"peerToken"`
		Process string `json:"procStart"`
		Domain  string `json:"pidDomain"`
	}
	if err != nil || json.Unmarshal(raw, &key) != nil || len(key.Token) != 32 || key.Process != fresh.processStart || key.Domain != fresh.processDomain {
		return result, ErrNotDispatched
	}
	if _, err = hex.DecodeString(key.Token); err != nil {
		return result, ErrNotDispatched
	}
	deadline := time.Now().Add(3 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "unix", fresh.socket)
	if err != nil {
		return result, ErrNotDispatched
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return result, ErrNotDispatched
	}
	control, err := unixConn.SyscallConn()
	if err != nil {
		return result, ErrNotDispatched
	}
	var peer *unix.Ucred
	var credentialErr error
	err = control.Control(func(fd uintptr) {
		peer, credentialErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	})
	if err != nil || credentialErr != nil || peer == nil || int(peer.Pid) != fresh.pid || peer.Uid != c.enrollment.UID {
		return result, ErrNotDispatched
	}
	auth, _ := json.Marshal(map[string]any{"type": "auth", "token": key.Token})
	if _, err = conn.Write(append(auth, '\n')); err != nil {
		return result, ErrNotDispatched
	}
	last, err := c.Read(ctx, owner, expected.ID, permit)
	if err != nil || last.Instance != fresh.Instance || last.Status != fresh.Status || !last.CanAdvise() || permit() != nil {
		return result, ErrNotDispatched
	}
	frame, _ := json.Marshal(map[string]any{"msgV": 1, "msg_id": result.MessageID, "type": "user", "session_id": fresh.ID, "priority": "next", "message": map[string]any{"role": "user", "content": body}})
	n, err := conn.Write(append(frame, '\n'))
	if n == 0 && err != nil {
		return result, ErrNotDispatched
	}
	result.Outcome = "uncertain"
	if err != nil {
		return result, ErrUnavailable
	}
	_ = unixConn.CloseWrite()
	return result, nil
}

// PrepareAdvice binds the current sender identity and exact native body before
// durable admission. It grants no write permission and performs no native I/O.
func PrepareAdvice(id, text string) (Advice, error) {
	result := Advice{ID: id, Outcome: "not_attempted", SenderPID: os.Getpid(), SenderStart: processStart(os.Getpid())}
	if !adviceID.MatchString(id) || !utf8.ValidString(text) || len(text) > 4096 || strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\x00\x1b") || result.SenderStart == "" {
		return result, ErrNotDispatched
	}
	body := adviceBody(id, text)
	sum := sha256.Sum256([]byte(body))
	result.InputDigest = hex.EncodeToString(sum[:])
	result.MessageID = "cc-msg-" + digest(id)[:32]
	return result, nil
}
