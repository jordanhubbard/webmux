package recovery

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed pi_extension.mjs
var piExtension string

// PiStatus describes a native observation, not a task, goal or stop permit.
// Queued/journaled custom messages do not establish model execution or success.
type PiStatus struct {
	Session    string `json:"session"`
	File       string `json:"file"`
	Directory  string `json:"directory"`
	Generation string `json:"generation"`
	Run        string `json:"run"`
	Phase      string `json:"phase"`
}

type piObserver struct {
	extension string
	read      func(int) (PiStatus, error)
	control   func(int, piControlRequest, func() error) (piControlResponse, error)
	close     func()
}

var ErrPiNotDispatched = errors.New("native Pi input was not dispatched")
var ErrPiDeliveryUnknown = errors.New("native Pi delivery is uncertain; read back without replay")
var piAdviceID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type PiAdviceReceipt struct {
	ID         string `json:"id"`
	Outcome    string `json:"outcome"`
	Entry      string `json:"entry"`
	Run        string `json:"run"`
	Generation string `json:"generation"`
	Digest     string `json:"digest"`
}
type piControlRequest struct {
	Operation  string `json:"operation"`
	Session    string `json:"session,omitempty"`
	Generation string `json:"generation,omitempty"`
	Run        string `json:"run,omitempty"`
	ID         string `json:"id,omitempty"`
	Text       string `json:"text,omitempty"`
	Token      string `json:"token"`
	Nonce      string `json:"nonce"`
}
type piControlResponse struct {
	Nonce     string           `json:"nonce"`
	Status    *PiStatus        `json:"status,omitempty"`
	Receipt   *PiAdviceReceipt `json:"receipt,omitempty"`
	Refused   bool             `json:"refused,omitempty"`
	Uncertain bool             `json:"uncertain,omitempty"`
}

func PiAdviceDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
func validPiAdvice(id, text string) bool {
	return piAdviceID.MatchString(id) && utf8.ValidString(text) && len(text) <= 4096 && strings.TrimSpace(text) != "" && !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}
func (r PiAdviceReceipt) matches(expected PiStatus, id, text string) bool {
	return r.ID == id && r.Run == expected.Run && r.Generation == expected.Generation && r.Digest == PiAdviceDigest(text) &&
		(r.Outcome == "queued" && r.Entry == "" || r.Outcome == "journaled" && piAdviceID.MatchString(r.Entry))
}

func VerifyPiAdviceReceipt(r PiAdviceReceipt, expected PiStatus, id, text string) bool {
	return r.matches(expected, id, text)
}

// The caller supplies current authorization, not a boolean copied from a prior
// observation. The bridge checks it again after socket identity verification,
// immediately before writing; the native extension rechecks its exact live run.
func (o *piObserver) sendAdvice(pid int, expected PiStatus, id, text string, permit func() error) (PiAdviceReceipt, error) {
	if o == nil || o.control == nil || o.read == nil || permit == nil || !expected.valid() || expected.Phase != "active" || !validPiAdvice(id, text) || permit() != nil {
		return PiAdviceReceipt{}, ErrPiNotDispatched
	}
	fresh, err := o.read(pid)
	if err != nil || fresh.Phase != "active" || fresh.Session != expected.Session || fresh.Generation != expected.Generation || fresh.Run != expected.Run || fresh.Directory != expected.Directory || fresh.File != expected.File {
		return PiAdviceReceipt{}, ErrPiNotDispatched
	}
	response, err := o.control(pid, piControlRequest{Operation: "steer", Session: expected.Session, Generation: expected.Generation, Run: expected.Run, ID: id, Text: text}, permit)
	if err != nil {
		return PiAdviceReceipt{}, err
	}
	if response.Refused {
		return PiAdviceReceipt{}, ErrPiNotDispatched
	}
	if response.Uncertain || response.Receipt == nil || !response.Receipt.matches(expected, id, text) {
		return PiAdviceReceipt{}, ErrPiDeliveryUnknown
	}
	return *response.Receipt, nil
}

// Readback never sends advice or requires the old run to remain active. It
// still requires the same native conversation/extension generation and permit.
func (o *piObserver) adviceReceipt(pid int, expected PiStatus, id, text string, permit func() error) (PiAdviceReceipt, error) {
	if o == nil || o.control == nil || o.read == nil || permit == nil || !expected.valid() || !validPiAdvice(id, text) || permit() != nil {
		return PiAdviceReceipt{}, ErrPiDeliveryUnknown
	}
	fresh, err := o.read(pid)
	if err != nil || fresh.Session != expected.Session || fresh.Generation != expected.Generation {
		return PiAdviceReceipt{}, ErrPiDeliveryUnknown
	}
	response, err := o.control(pid, piControlRequest{Operation: "receipt", Session: expected.Session, Generation: expected.Generation, Run: expected.Run, ID: id}, permit)
	if err != nil || response.Receipt == nil || !response.Receipt.matches(expected, id, text) {
		return PiAdviceReceipt{}, ErrPiDeliveryUnknown
	}
	return *response.Receipt, nil
}

func piObserverEligible(version string, args []string) bool {
	if version != "0.84.2" {
		return false
	}
	for _, arg := range args {
		key, _, _ := strings.Cut(arg, "=")
		switch key {
		case "--no-extensions", "-ne", "--no-session", "--print", "-p", "--mode", "--export":
			return false
		}
	}
	return true
}

func (s PiStatus) valid() bool {
	if !nativeUUID.MatchString(s.Session) || !nativeUUID.MatchString(s.Generation) || s.Run != "" && !nativeUUID.MatchString(s.Run) {
		return false
	}
	if s.Phase != "idle" && s.Phase != "waiting" && s.Phase != "active" || s.Phase == "active" && s.Run == "" {
		return false
	}
	for _, path := range []string{s.File, s.Directory} {
		if !filepath.IsAbs(path) || len(path) > 4096 || strings.ContainsFunc(path, unicode.IsControl) {
			return false
		}
	}
	return true
}

func piObservedStateFile(s PiStatus, cwd string) string {
	if !s.valid() || !sameDirectory(s.Directory, cwd) {
		return ""
	}
	info, err := os.Lstat(s.File)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(s.File)
	if err != nil {
		return ""
	}
	defer f.Close()
	header, err := bufio.NewReaderSize(f, 16<<10).ReadSlice('\n')
	if err != nil {
		return ""
	}
	var row struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Cwd     string `json:"cwd"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(header, &row) != nil || row.Type != "session" || row.Version != 3 || row.ID != s.Session || !sameDirectory(row.Cwd, cwd) {
		return ""
	}
	return s.File
}
