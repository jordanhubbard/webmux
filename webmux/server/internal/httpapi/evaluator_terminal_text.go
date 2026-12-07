package httpapi

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// terminalReviewText keeps cursor-addressed rows separate before removing
// presentation controls. Flattening CUP into nothing joins tmux's status clock
// to task output, defeating the existing status-line filter on every repaint.
// Original logs are never changed. A byte tail's incomplete first row is ignored.
func terminalReviewText(input string, clipped bool) string {
	var out, line, params strings.Builder
	state := byte(0)
	row, saved := 0, 0
	ready := !clipped
	footerRows := map[int]bool{}
	flush := func() {
		text := line.String()
		line.Reset()
		trim := strings.TrimSpace(text)
		if strings.HasPrefix(trim, "[webmux-") {
			if row > 0 {
				footerRows[row] = true
			}
			return
		}
		if footerRows[row] && reviewClockFragment(trim) {
			return
		}
		if text != "" {
			out.WriteString(text)
			out.WriteByte('\n')
		}
	}
	move := func(next int) {
		if row != next || !ready {
			flush()
		}
		row = next
		ready = true
	}
	for len(input) > 0 {
		r, n := utf8.DecodeRuneInString(input)
		input = input[n:]
		switch state {
		case 0:
			switch {
			case r == '\x1b':
				state = 'e'
			case r == 0x9b:
				state = 'c'
				params.Reset()
			case r == 0x90 || r == 0x98 || r == 0x9d || r == 0x9e || r == 0x9f:
				state = 's'
			case r == '\n':
				flush()
				if row > 0 {
					row++
				}
				ready = true
			case r == '\r':
				if ready {
					line.WriteByte('\r')
				}
			case r == '\t' || r >= 32 && r != 127 && !(r >= 0x80 && r <= 0x9f):
				if ready {
					line.WriteRune(r)
				}
			}
		case 'e':
			switch r {
			case '[':
				state = 'c'
				params.Reset()
			case ']', 'P', '^', '_', 'X':
				state = 's'
			case '7':
				saved = row
				state = 0
			case '8':
				move(saved)
				state = 0
			default:
				if r >= 0x20 && r <= 0x2f {
					state = 'g'
				} else {
					state = 0
				}
			}
		case 'g':
			if r >= 0x30 && r <= 0x7e {
				state = 0
			} else if r == '\x1b' {
				state = 'e'
			}
		case 'c':
			if r >= 0x40 && r <= 0x7e {
				switch r {
				case 'H', 'f', 'd':
					value, _, _ := strings.Cut(params.String(), ";")
					next, err := strconv.Atoi(value)
					if value == "" || value == "0" {
						next = 1
						err = nil
					}
					if err == nil && next > 0 && next <= 10000 {
						move(next)
					}
				case 's':
					saved = row
				case 'u':
					move(saved)
				}
				state = 0
			} else if r == '\x1b' {
				state = 'e'
			} else if params.Len() < 128 {
				params.WriteRune(r)
			}
		case 's':
			if r == '\a' || r == 0x9c {
				state = 0
			} else if r == '\x1b' {
				state = 't'
			}
		case 't':
			if r == '\\' {
				state = 0
			} else if r != '\x1b' {
				state = 's'
			}
		}
	}
	flush()
	return strings.TrimRight(out.String(), " \r\n\t")
}

func reviewClockFragment(text string) bool {
	if len(text) != 5 && len(text) != 15 {
		return false
	}
	if text[2] != ':' {
		return false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	if (text[0]-'0')*10+(text[1]-'0') > 23 || (text[3]-'0')*10+(text[4]-'0') > 59 {
		return false
	}
	if len(text) == 5 {
		return true
	}
	if text[5] != ' ' || text[8] != '-' || text[12] != '-' {
		return false
	}
	for _, i := range []int{6, 7, 13, 14} {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	for _, i := range []int{9, 10, 11} {
		if !(text[i] >= 'A' && text[i] <= 'Z' || text[i] >= 'a' && text[i] <= 'z') {
			return false
		}
	}
	return true
}

// Read enough raw bytes for a bounded amount of actual text. A fixed raw-byte
// tail slides through old work on every status repaint, even after clocks are
// removed. Expand only when presentation overhead leaves too little context.
func evaluatorRecordedTail(file io.ReaderAt, size int64, limit int) (string, error) {
	const maxRaw = 1 << 20
	if size < 0 || limit < 1 || limit > maxRaw {
		return "", errors.New("invalid reviewer transcript bound")
	}
	for budget := int64(16384); ; budget *= 2 {
		if budget > maxRaw {
			budget = maxRaw
		}
		offset := max(int64(0), size-budget)
		raw := make([]byte, size-offset)
		n, err := file.ReadAt(raw, offset)
		if err != nil && err != io.EOF {
			return "", err
		}
		if n != len(raw) {
			return "", io.ErrUnexpectedEOF
		}
		text := cleanEvaluatorEvidence(terminalReviewText(string(raw[:n]), offset > 0), maxRaw)
		if offset == 0 || len(text) >= limit || budget == maxRaw {
			return cleanEvaluatorEvidence(text, limit), nil
		}
	}
}
