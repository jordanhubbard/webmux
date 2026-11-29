package session

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ExternalTmuxAttach reports whether argv only reattaches a tmux session that
// already exists. WebMux may run that command again after an upgrade. It does
// not match Agent Deck or OpenRig launchers, SSH wrappers, or any tmux command
// that creates or destroys a session.
func ExternalTmuxAttach(argv []string) bool {
	_, ok := externalTmuxAttachArgv(argv)
	return ok
}

// Parse exactly one attach command. A blacklist cannot establish this: tmux
// also accepts command lists, abbreviations and configuration-executing options.
// The launch copy never starts a missing server or selects a session by prefix.
// Persisted argv is left unchanged for history and manual recovery.
func externalTmuxAttachArgv(argv []string) ([]string, bool) {
	if len(argv) < 4 || len(argv) > 32 || filepath.Base(argv[0]) != "tmux" {
		return nil, false
	}
	for _, arg := range argv {
		if arg == "" || len(arg) > 4096 || !utf8.ValidString(arg) || strings.ContainsAny(arg, ";#") || strings.ContainsFunc(arg, unicode.IsControl) {
			return nil, false
		}
	}
	result := append([]string{argv[0], "-N"}, argv[1:]...)
	i, server := 1, false
	for i < len(argv) && strings.HasPrefix(argv[i], "-") {
		switch argv[i] {
		case "-N", "-u", "-2":
			i++
		case "-L", "-S", "-T":
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "-") {
				return nil, false
			}
			if argv[i] != "-T" {
				if server {
					return nil, false
				}
				server = true
			}
			i += 2
		default:
			return nil, false
		}
	}
	if i == len(argv) || (argv[i] != "attach-session" && argv[i] != "attach" && argv[i] != "a") {
		return nil, false
	}
	i++
	target := false
	for i < len(argv) {
		switch argv[i] {
		case "-E", "-r", "-Er", "-rE":
			i++
		case "-t", "-c", "-f":
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "-") {
				return nil, false
			}
			if argv[i] == "-t" {
				if target || argv[i+1] == "=" {
					return nil, false
				}
				target = true
				if !strings.HasPrefix(argv[i+1], "=") && !strings.HasPrefix(argv[i+1], "$") {
					result[i+2] = "=" + argv[i+1]
				}
			}
			i += 2
		default:
			// In particular, -d/-x must not detach or signal other viewers.
			return nil, false
		}
	}
	return result, target
}
