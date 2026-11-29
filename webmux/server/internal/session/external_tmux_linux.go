//go:build linux

package session

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
)

func externalTmuxScope(context.Context) (string, error) {
	machine, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return "", err
	}
	boot := currentBootID()
	if strings.TrimSpace(string(machine)) == "" || boot == "" {
		return "", ErrExternalTmuxReview
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("linux|%s|%s|%d", strings.TrimSpace(string(machine)), boot, os.Geteuid())))), nil
}
