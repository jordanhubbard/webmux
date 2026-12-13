package screenstate

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"tuios.dev/vt"
)

func newScreen(t *testing.T, cols, rows int) *Screen {
	t.Helper()
	s, err := New(cols, rows)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func imageBytes(t *testing.T, s *Screen) []byte {
	t.Helper()
	image, err := s.Capture()
	if err != nil {
		t.Fatal(err)
	}
	data, err := image.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSnapshotRetainsUnchangedCellsAfterOutputTailEviction(t *testing.T) {
	s := newScreen(t, 80, 24)
	initial := []byte("SHELL_BEHIND_APP\r\n\x1b[?1049h\x1b[2J\x1b[H\x1b[31mHEADER_DRAWN_ONCE\x1b[5;4H\x1b[32m日本語 α\x1b[?25l\x1b[?2004h")
	if err := s.Feed(initial); err != nil {
		t.Fatal(err)
	}
	output := bytes.Repeat([]byte("\x1b[10;1HSTATUS_UPDATE"), 100000)
	if bytes.Contains(output[len(output)-(1<<20):], []byte("HEADER_DRAWN_ONCE")) {
		t.Fatal("fixture did not evict header")
	}
	for len(output) > 0 {
		n := min(7919, len(output))
		if err := s.Feed(output[:n]); err != nil {
			t.Fatal(err)
		}
		output = output[n:]
	}
	image, err := s.Capture()
	if err != nil {
		t.Fatal(err)
	}
	before, err := image.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"HEADER_DRAWN_ONCE", "STATUS_UPDATE", "SHELL_BEHIND_APP", "日本語"} {
		if !bytes.Contains(before, []byte(text)) {
			t.Fatalf("snapshot omitted %s", text)
		}
	}
	if len(before) > 4096 {
		t.Fatal("snapshot retained the output flood", len(before))
	}
	if err := s.Feed([]byte("\x1b[HNEW_CONTENT")); err != nil {
		t.Fatal(err)
	}
	after, err := image.Bytes()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("captured image aliased the continuing job", err)
	}
}

func TestPartialControlsCannotBecomeReplayRequests(t *testing.T) {
	for _, tc := range []struct{ prefix, suffix string }{
		{"\x1b]52;c;private-clipboard", "\aVISIBLE"},
		{"\x1b]777;webmux-recovery;private-identity", "\aVISIBLE"},
		{"\x1b]777;webmux-browser;private-browser", "\x1b\\VISIBLE"},
		{"\x1bPprivate-dcs", "\x1b\\VISIBLE"},
		{"\x1b[", "6nVISIBLE"},
		{"\x1b[\a", "6nVISIBLE"},
		{"\x1b[\n", "6nVISIBLE"},
		{"\x1b[\x7f", "6nVISIBLE"},
		{"\x1b[?2026hPARTIAL", "VISIBLE\x1b[?2026l"},
		{"\xe6\x97", "\xa5VISIBLE"},
	} {
		s := newScreen(t, 80, 24)
		input := []byte(tc.prefix)
		copyInput := bytes.Clone(input)
		if err := s.Feed(input); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(input, copyInput) {
			t.Fatal("mirror altered live bytes")
		}
		if _, err := s.Capture(); !errors.Is(err, ErrIncomplete) {
			t.Fatalf("partial control was attachable: %q %v", tc.prefix, err)
		}
		if err := s.Feed([]byte(tc.suffix)); err != nil {
			t.Fatal(err)
		}
		data := imageBytes(t, s)
		if !bytes.Contains(data, []byte("VISIBLE")) || bytes.Contains(data, []byte("private-")) || bytes.Contains(data, []byte("\x1b[6n")) || bytes.Contains(data, []byte("\x1b]52;")) {
			t.Fatalf("unsafe or incomplete replay: %q", data)
		}
	}
}

func TestSnapshotRefusesOversizeAndInvalidGeometry(t *testing.T) {
	for _, size := range [][2]int{{0, 24}, {80, 0}, {501, 24}, {80, 201}} {
		if s, err := New(size[0], size[1]); err == nil {
			_ = s.Close()
			t.Fatal("accepted invalid size", size)
		}
	}
	s := newScreen(t, 200, 200)
	cluster := "x" + strings.Repeat("\u0301", 30)
	input := []byte(strings.Repeat(cluster, 200*200))
	for len(input) > 0 {
		n := min(7919, len(input))
		if err := s.Feed(input[:n]); err != nil {
			t.Fatal(err)
		}
		input = input[n:]
	}
	image, err := s.Capture()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := image.Bytes(); !errors.Is(err, ErrTooLarge) || data != nil {
		t.Fatal("oversized viewport was attachable", len(data), err)
	}
	if err := s.Resize(0, 24); err == nil {
		t.Fatal("accepted invalid resize")
	}
}

func TestUnattendedStringsAndCombiningFloodStayBounded(t *testing.T) {
	s := newScreen(t, 80, 24)
	if err := s.Feed([]byte("\x1b]777;")); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if err := s.Feed(bytes.Repeat([]byte("private"), 1000)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Capture(); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	if err := s.Feed([]byte("\aSAFE\r\n" + "x" + strings.Repeat("\u0301", 10000))); err != nil {
		t.Fatal(err)
	}
	data := imageBytes(t, s)
	if len(data) > 4096 || bytes.Contains(data, []byte("private")) {
		t.Fatal("retained unbounded string or cluster", len(data))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Feed([]byte("late")); err == nil {
		t.Fatal("closed mirror accepted output")
	}
}

func TestContinuationPreservesHiddenDisplayState(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"saved-origin", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b[31m\x1b7\x1b[?6l\x1b[10;20H\x1b[32m", "\x1b8X"},
		{"saved-pending-wrap", "\x1b[4;80HX\x1b7\x1b[10;20H", "\x1b8Y"},
		{"saved-wide-pending-wrap", "\x1b[4;79H日\x1b7\x1b[10;20H", "\x1b8Y"},
		{"active-wide-pending-wrap", "\x1b[4;79H日", "Y"},
		{"protected-wide", "\x1b[1\"q日本\x1b[0\"qTEXT\x1b[H", "\x1b[?2K"},
		{"protected-main", "\x1b[1\"qKEEP\x1b[0\"q\x1b[?1049hAPP", "\x1b[?1049l\x1b[?2K"},
		{"protected-blank", "\x1b[41m\x1b[1\"q    \x1b[0\"q\x1b[0m\x1b[H", "\x1b[?2K"},
		{"saved-cursor", "\x1b[4;8H\x1b[31m\x1b7\x1b[10;20H\x1b[32m", "\x1b8X"},
		{"saved-alt-cursor", "SHELL\x1b[?1049h\x1b[4;8H\x1b[31m\x1b7\x1b[10;20H\x1b[32m", "\x1b8X"},
		{"main-origin-after-return", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b[31mSHELL\x1b[?1049h\x1b[32mAPP", "\x1b[?1049l\x1b[1;1HX"},
		{"saved-main-origin", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b[31mSHELL\x1b[?1049h\x1b[32mAPP", "\x1b[?1049lX"},
		{"saved-main-pen", "\x1b[31mSHELL\x1b[?1049h\x1b[32mAPP", "\x1b[?1049lX"},
		{"saved-charset", "\x1b(0\x1b[4;8H\x1b7\x1b(B\x1b[10;20H", "\x1b8q"},
		{"protected-cells", "\x1b[1\"qKEEP\x1b[0\"q\x1b[H", "\x1b[?2K"},
		{"protected-pen", "\x1b[1\"q", "KEEP\x1b[H\x1b[?2K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := newScreen(t, 80, 24)
			reference := vt.NewEmulator(80, 24)
			// This is a round-trip consistency control for the configured emulator.
			// The independent browser suite verifies the xterm semantics.
			installXtermCursorProfile(reference, false)
			defer reference.Close()
			restored := vt.NewEmulator(80, 24)
			installXtermCursorProfile(restored, false)
			defer restored.Close()
			if err := screen.Feed([]byte(tc.before)); err != nil {
				t.Fatal(err)
			}
			reference.WriteString(tc.before)
			restored.Write(imageBytes(t, screen))
			for _, part := range []string{"", tc.after} {
				reference.WriteString(part)
				restored.WriteString(part)
				if err := screen.Feed([]byte(part)); err != nil {
					t.Fatal(err)
				}
				projected := vt.NewEmulator(80, 24)
				projected.Write(imageBytes(t, screen))
				if projected.String() != reference.String() || projected.CursorPosition() != reference.CursorPosition() {
					t.Error("capture changed the continuing mirror")
				}
				projected.Close()
				if reference.String() != restored.String() || reference.CursorPosition() != restored.CursorPosition() {
					t.Fatalf("continuing output diverged: %q\nreference=%q\nrestored=%q", part, reference.String(), restored.String())
				}
				p, _ := reference.CursorPen()
				q, _ := restored.CursorPen()
				if !reflect.DeepEqual(p, q) {
					t.Fatalf("continuing pen diverged: %+v %+v", p, q)
				}
			}
		})
	}
}

func TestMirrorMatchesXtermHorizontalModeHandling(t *testing.T) {
	s := newScreen(t, 80, 24)
	// xterm ignores private mode 69. CSI 5;15s therefore saves the cursor
	// after READY, rather than setting margins and homing it.
	if err := s.Feed([]byte("READY\x1b[?25;69;1004h\x1b[5;15s\x1b[1;14H")); err != nil {
		t.Fatal(err)
	}
	restored := vt.NewEmulator(80, 24)
	defer restored.Close()
	restored.Write(imageBytes(t, s))
	restored.WriteString("ABCDE\x1b[?1049lX")
	if got := restored.CursorPosition(); got.X != 6 || got.Y != 0 {
		t.Fatal("xterm cursor-save semantics were lost", got)
	}
	if !strings.HasPrefix(restored.String(), "READYX") {
		t.Fatal("xterm restored at the wrong cell", restored.String())
	}
	if !restored.GetModes()[25] || !restored.GetModes()[1004] {
		t.Fatal("discarded supported batched modes")
	}
	if restored.GetModes()[69] {
		t.Fatal("enabled a mode xterm ignores")
	}
}

func TestNoWrapFinalColumnRetainsAddressedAndAdvancedCursor(t *testing.T) {
	for _, tc := range []struct {
		text string
		x    int
	}{
		{"\x1b[4;79HX", 79}, {"\x1b[4;80HX", 80},
		{"\x1b[4;79HXX", 80}, {"\x1b[4;80H", 79},
	} {
		s := newScreen(t, 80, 24)
		if err := s.Feed([]byte("\x1b[?7l" + tc.text)); err != nil {
			t.Fatal(err)
		}
		image, err := s.Capture()
		if err != nil {
			t.Fatal(err)
		}
		if image.state.CursorX != tc.x {
			t.Fatalf("%q cursor %d, want %d", tc.text, image.state.CursorX, tc.x)
		}
		if data, err := image.Bytes(); err != nil || len(data) == 0 {
			t.Fatal("no-wrap snapshot refused", err)
		}
	}
}

func TestXtermSavedCursorRetainsCurrentOriginAndClamps(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		x, y                int
		origin              bool
	}{
		{"retain-absolute", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b7\x1b[?6l\x1b[10;20H", "\x1b8X", 8, 5, false},
		{"clamp-top", "\x1b[H\x1b7\x1b[3;20r\x1b[?6h", "\x1b8X", 1, 2, true},
		{"clamp-bottom", "\x1b[24;1H\x1b7\x1b[3;20r\x1b[?6h", "\x1b8X", 1, 19, true},
		{"retain-saved-position", "\x1b[24;1H\x1b7\x1b[3;20r\x1b[?6h", "\x1b8X\x1b[?6l\x1b8Y", 1, 23, false},
		{"batch-reset-first", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b[?1048h", "\x1b[?6;1048lX", 8, 5, false},
		{"batch-reset-last", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b[?1048h", "\x1b[?1048;6lX", 1, 0, false},
		{"soft-reset", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b7\x1b[!p", "\x1b8X", 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for split := 0; split <= len(tc.before+tc.after); split++ {
				s := newScreen(t, 80, 24)
				data := []byte(tc.before + tc.after)
				if err := s.Feed(data[:split]); err != nil {
					t.Fatal(err)
				}
				if err := s.Feed(data[split:]); err != nil {
					t.Fatal(err)
				}
				image, err := s.Capture()
				if err != nil {
					t.Fatal(err)
				}
				st := image.state
				if st.CursorX != tc.x || st.CursorY != tc.y || st.Modes[6] != tc.origin {
					t.Fatalf("split %d cursor=(%d,%d) origin=%v", split, st.CursorX, st.CursorY, st.Modes[6])
				}
				_ = s.Close()
			}
		})
	}
}

func TestXtermSavedPendingWrapDoesNotWrapOnRestore(t *testing.T) {
	for _, before := range []string{"\x1b[4;80HX\x1b7\x1b[10;20H", "\x1b[4;79H日\x1b7\x1b[10;20H", "\x1b[4;80HX\x1b[?1049hAPP"} {
		s := newScreen(t, 80, 24)
		restore := "\x1b8"
		if strings.Contains(before, "1049") {
			restore = "\x1b[?1049l"
		}
		if err := s.Feed([]byte(before + restore)); err != nil {
			t.Fatal(err)
		}
		image, err := s.Capture()
		if err != nil {
			t.Fatal(err)
		}
		if image.state.PendingWrap || image.state.CursorX != 79 || image.state.CursorY != 3 {
			t.Fatal("saved wrap was re-armed")
		}
		if err := s.Feed([]byte("Y")); err != nil {
			t.Fatal(err)
		}
		image, err = s.Capture()
		if err != nil {
			t.Fatal(err)
		}
		if image.state.Screen[3][79].Content != "Y" || image.state.Screen[4][0].Content == "Y" {
			t.Fatal("restored cursor wrapped instead of replacing final cell")
		}
	}
}

func TestCursorRestoreDoesNotFinishSynchronizedUpdate(t *testing.T) {
	s := newScreen(t, 80, 24)
	if err := s.Feed([]byte("\x1b[?2026h\x1b7\x1b[4;8H\x1b8PARTIAL")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Capture(); !errors.Is(err, ErrIncomplete) {
		t.Fatal("cursor restore ended the active update", err)
	}
	if err := s.Feed([]byte("COMPLETE\x1b[?2026l")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(imageBytes(t, s), []byte("PARTIALCOMPLETE")) {
		t.Fatal("completed update was lost")
	}
}

// xterm can restore basic underline flags independently of the live extended
// style object. vt cannot encode contradictory or hidden flags; do not send a
// plausible but incorrect screen. Existing captures remain immutable.
func TestUnrepresentableSavedUnderlineRefusesSnapshot(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"reset", "\x1b[4:3;58;5;2mA\x1b7\x1b[0mB", "\x1b8X"},
		{"disabled", "\x1b[4:3mA\x1b7\x1b[24mB", "\x1b8X"},
		{"hidden", "A\x1b7\x1b[4:3;58;5;2mB", "\x1b8X"},
		{"color-hidden", "A\x1b7\x1b[58;5;2mB", "\x1b8X"},
		{"color-to-underline", "\x1b[58;5;2mA\x1b7\x1b[4:3mB", "\x1b8X"},
		{"csi-reset", "\x1b[4:3mA\x1b[s\x1b[0mB", "\x1b[uX"},
		{"1048-reset", "\x1b[4:3mA\x1b[?1048h\x1b[0mB", "\x1b[?1048lX"},
		{"1049-reset", "\x1b[4:3mA\x1b[?1049h\x1b[0mB", "\x1b[?1049lX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(t, 80, 24)
			if err := s.Feed([]byte(tc.before)); err != nil {
				t.Fatal(err)
			}
			before, err := s.Capture()
			if err != nil {
				t.Fatal(err)
			}
			original, err := before.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			// Feed byte by byte, including the mode callbacks' batch boundary.
			for _, b := range []byte(tc.after) {
				if err := s.Feed([]byte{b}); err != nil {
					t.Fatal(err)
				}
			}
			image, err := s.Capture()
			if err != nil {
				t.Fatal(err)
			}
			if data, err := image.Bytes(); !errors.Is(err, ErrUnsupported) || data != nil {
				t.Fatal("unsafe screen accepted", err)
			}
			if data, err := before.Bytes(); err != nil || !bytes.Equal(data, original) {
				t.Fatal("prior capture changed", err)
			}
			// Neither movement, SGR reset, erase nor DECSTR repairs already damaged
			// cell/hidden state; a full terminal reset clears both buffers safely.
			if err := s.Resize(90, 25); err != nil {
				t.Fatal(err)
			}
			if err := s.Feed([]byte("\x1b[H\x1b[0m\x1b[2J\x1b[!p")); err != nil {
				t.Fatal(err)
			}
			still, err := s.Capture()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := still.Bytes(); !errors.Is(err, ErrUnsupported) {
				t.Fatal("partial reset accepted", err)
			}
			if err := s.Feed([]byte("\x1bcSAFE")); err != nil {
				t.Fatal(err)
			}
			if data := imageBytes(t, s); !bytes.Contains(data, []byte("SAFE")) {
				t.Fatal("reset did not recover mirror")
			}
			if _, err := image.Bytes(); !errors.Is(err, ErrUnsupported) {
				t.Fatal("unsafe capture changed after reset", err)
			}
		})
	}
}

func TestColorCaptureIsImmutableAndUnsupportedColorRefuses(t *testing.T) {
	s := newScreen(t, 80, 24)
	s.Feed([]byte("\x1b]4;1;#123456\a\x1b[31mA"))
	old, err := s.Capture()
	if err != nil {
		t.Fatal(err)
	}
	before, err := old.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	s.Feed([]byte("\x1b]4;1;#abcdef\aB"))
	after, err := old.Bytes()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("palette capture changed", err)
	}
	if !bytes.Contains(imageBytes(t, s), []byte("#abcdef")) {
		t.Fatal("new image missed palette change")
	}
	s.Feed([]byte("\x1b]4;1;" + strings.Repeat("f", 9000) + "\a"))
	unsafe, err := s.Capture()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := unsafe.Bytes(); !errors.Is(err, ErrUnsupported) || data != nil {
		t.Fatal("accepted oversized color state", err)
	}
	s.Feed([]byte("\x1bcSAFE"))
	if data := imageBytes(t, s); !bytes.Contains(data, []byte("SAFE")) || bytes.Contains(data, []byte("#abcdef")) {
		t.Fatal("full reset retained colors")
	}
}

func TestXtermNoWrapEnablePreservesCursorAndContinuation(t *testing.T) {
	for _, tc := range []struct {
		text              string
		x, afterX, afterY int
	}{
		{"\x1b[4;80HX", 80, 1, 4}, {"\x1b[4;79H日", 80, 1, 4},
		{"\x1b[4;79HXX", 80, 1, 4}, {"\x1b[4;80H", 79, 79, 3},
	} {
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q/split=%v", tc.text, split), func(t *testing.T) {
				s := newScreen(t, 80, 24)
				data := []byte("\x1b[?7l" + tc.text + "\x1b[?7h")
				if split {
					for _, b := range data {
						if err := s.Feed([]byte{b}); err != nil {
							t.Fatal(err)
						}
					}
				} else if err := s.Feed(data); err != nil {
					t.Fatal(err)
				}
				image, err := s.Capture()
				if err != nil {
					t.Fatal(err)
				}
				if image.state.CursorX != tc.x {
					t.Fatalf("cursor %d, want %d", image.state.CursorX, tc.x)
				}
				if _, err := image.Bytes(); err != nil {
					t.Fatal(err)
				}
				if err := s.Feed([]byte("Y")); err != nil {
					t.Fatal(err)
				}
				later, err := s.Capture()
				if err != nil {
					t.Fatal(err)
				}
				if later.state.CursorX != tc.afterX || later.state.CursorY != tc.afterY {
					t.Fatalf("continuation cursor %d,%d, want %d,%d", later.state.CursorX, later.state.CursorY, tc.afterX, tc.afterY)
				}
				if _, err := later.Bytes(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestXtermNoWrapEnableAllowsRepresentableCursor(t *testing.T) {
	for _, text := range []string{
		"\x1b[4;80HX\x1b[?7l\x1b[?7h",          // pending wrap retained across both modes
		"\x1b[?7l\x1b[4;80HX\rSAFE\x1b[?7h",    // CR resolves the distinction before enabling
		"\x1b[?7l\x1b[4;80HX\x1bcSAFE\x1b[?7h", // RIS resets both mode and profile
	} {
		s := newScreen(t, 80, 24)
		if err := s.Feed([]byte(text)); err != nil {
			t.Fatal(err)
		}
		if len(imageBytes(t, s)) == 0 {
			t.Fatal("representable screen was refused")
		}
	}
}

func TestResizeOverlapParserRefusalPreservesMirror(t *testing.T) {
	s := newScreen(t, 8, 4)
	if err := s.Feed([]byte("\x1b[?7l\x1b[2;7H日Z")); err != nil {
		t.Fatal(err)
	}
	if err := s.Resize(12, 4); err != nil {
		t.Fatal(err)
	}
	image, err := s.Capture()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := image.Bytes(); !errors.Is(err, ErrUnsupported) || data != nil {
		t.Fatal("unrestored repeat state was accepted", err)
	}
	if err := s.Feed([]byte("\x1b[0m")); err != nil {
		t.Fatal(err)
	}
	if len(imageBytes(t, s)) == 0 {
		t.Fatal("continuing mirror did not recover after parser-state reset")
	}
	if _, err := image.Bytes(); !errors.Is(err, ErrUnsupported) {
		t.Fatal("captured refusal mutated after later output", err)
	}
}

func TestAlternateSnapshotPreservesHistoryThroughRedraw(t *testing.T) {
	s, err := NewWithProfile(32, 4, XtermUnderlineRendererProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	feed := func(data string) {
		t.Helper()
		if err := s.Feed([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	encode := func(profile string) []byte {
		t.Helper()
		image, err := s.Capture()
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := image.BytesForProfile(profile)
		if err != nil {
			t.Fatal(err)
		}
		return encoded.Data
	}
	feed("NORMAL SHELL\r\n\x1b[?1049h\x1b[HOLD ALTERNATE ROW\r\none\r\ntwo\r\nthree\r\nfour\r\n")
	feed("\x1b[2J\x1b[HLIVE ALTERNATE ROW")
	v2 := encode(XtermUnderlineRendererProfile)
	items := []string{"NORMAL SHELL", "\x1b[?1049h", "OLD ALTERNATE ROW", "LIVE ALTERNATE ROW"}
	cursor := 0
	for _, item := range items {
		offset := bytes.Index(v2[cursor:], []byte(item))
		if offset < 0 {
			t.Fatalf("snapshot omitted or misordered %q", item)
		}
		cursor += offset + len(item)
	}
	if legacy := encode(XtermRendererProfile); bytes.Contains(legacy, []byte("OLD ALTERNATE ROW")) ||
		!bytes.Contains(legacy, []byte("LIVE ALTERNATE ROW")) {
		t.Fatal("legacy painter changed its alternate-screen replay")
	}
	feed("\x1b[3J")
	if v2 := encode(XtermUnderlineRendererProfile); bytes.Contains(v2, []byte("OLD ALTERNATE ROW")) ||
		!bytes.Contains(v2, []byte("LIVE ALTERNATE ROW")) {
		t.Fatal("explicit scrollback erase changed the visible screen or left older rows behind")
	}
	feed("\x1b[?1049l\x1b[?1049h\x1b[HFRESH ALTERNATE SCREEN")
	if v2 := encode(XtermUnderlineRendererProfile); bytes.Contains(v2, []byte("OLD ALTERNATE ROW")) ||
		bytes.Contains(v2, []byte("LIVE ALTERNATE ROW")) || !bytes.Contains(v2, []byte("FRESH ALTERNATE SCREEN")) {
		t.Fatal("fresh alternate screen mixed history from the prior application")
	}
}
