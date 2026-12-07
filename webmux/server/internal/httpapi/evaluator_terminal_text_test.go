package httpapi

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReviewerClockRepaintsPreserveTaskContextAndNewFailures(t *testing.T) {
	body := strings.Repeat("retained compiler context and required validation\r\n", 200) + "original compile failure: missing symbol\r\n"
	clock := func(value string) string {
		return "\x1b7\x1b[24;1H[webmux-aa0:clang*  \"task\" " + value + " 07-Dec-26\x1b8"
	}
	first := []byte(body + clock("15:13"))
	later := append(append([]byte(nil), first...), []byte(strings.Repeat(clock("15:14"), 600))...)
	read := func(raw []byte) string {
		t.Helper()
		text, err := evaluatorRecordedTail(bytes.NewReader(raw), int64(len(raw)), 2048)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	before, after := read(first), read(later)
	if before != after || !strings.Contains(after, "original compile failure") || strings.Contains(after, "15:14") {
		t.Fatal("clock traffic changed review coverage or erased task failure")
	}
	failure := append(append([]byte(nil), later...), []byte("\x1b[3;1Hnew validation failure: missing device\r\n")...)
	changed := read(failure)
	if changed == after || !strings.Contains(changed, "new validation failure") {
		t.Fatal("new task failure was hidden with presentation traffic")
	}
}

func TestReviewerTerminalTextPreservesFirstLineAndSeparatesFooter(t *testing.T) {
	for _, input := range []string{"failure without newline", "time 15:14: genuine error"} {
		if terminalReviewText(input, false) != input {
			t.Fatal("ordinary task text changed")
		}
	}
	raw := "partial old row\x1b[3;1Hpreserved task failure\x1b[24;1H[webmux-ab0:bash* status 15:13\x1b[3;1Hnew evidence"
	got := terminalReviewText(raw, true)
	if strings.Contains(got, "partial old row") || strings.Contains(got, "webmux-") || !strings.Contains(got, "preserved task failure") || !strings.Contains(got, "new evidence") {
		t.Fatal("clipped prefix or status row corrupted task evidence")
	}
	// Only a known status row can classify a pure clock fragment as presentation.
	raw = "\x1b[24;1H[webmux-ab0:bash* status 15:13\x1b[3;1Htask failure\x1b[24;1H15:14\x1b[3;1Hrequired check"
	got = terminalReviewText(raw, false)
	if strings.Contains(got, "15:14") || !strings.Contains(got, "task failure") || !strings.Contains(got, "required check") {
		t.Fatal("partial clock update escaped its established status row")
	}
	if terminalReviewText("\x1b[24;1H15:14", false) != "15:14" {
		t.Fatal("unproven status row hid ordinary text")
	}
}

func TestReviewerTerminalTextDoesNotExposeStringControls(t *testing.T) {
	for _, payload := range []string{
		"\x1b]52;c;PRIVATE_CLIPBOARD\x07",
		"\x1b]8;;PRIVATE_LINK\x1b\\",
		"\x1bPPRIVATE_DCS\x1b\\",
		"\x1b]52;c;PRIVATE\x1b[24;1H[webmux-forged\x07",
		"\u009dPRIVATE_C1\u009c",
	} {
		if got := terminalReviewText("visible"+payload+" result", false); got != "visible result" {
			t.Fatal("hidden terminal packet affected reviewer evidence", got)
		}
	}
}

type failingReviewReader struct{}

func (failingReviewReader) ReadAt([]byte, int64) (int, error) { return 0, errors.New("read failed") }

func TestReviewerRecordedTailRetainsReadFailuresAndBounds(t *testing.T) {
	if _, err := evaluatorRecordedTail(failingReviewReader{}, 100, 80); err == nil {
		t.Fatal("unreadable log became empty evidence")
	}
	if _, err := evaluatorRecordedTail(bytes.NewReader([]byte("short")), 100, 80); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("truncated file became complete evidence", err)
	}
	for _, size := range []int64{-1, 0} {
		_, err := evaluatorRecordedTail(bytes.NewReader(nil), size, 0)
		if err == nil {
			t.Fatal("invalid transcript bound accepted")
		}
	}
	text, err := evaluatorRecordedTail(bytes.NewReader(nil), 0, 80)
	if err != nil || text != "" {
		t.Fatal("an existing empty log was rejected", err)
	}
}
