//go:build darwin

package session

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"regexp"
)

var externalMacUUID = regexp.MustCompile(`"IOPlatformUUID" = "([0-9A-Fa-f-]+)"`)
var externalMacBoot = regexp.MustCompile(`sec = ([0-9]+), usec = ([0-9]+)`)

func externalTmuxScope(ctx context.Context) (string, error) {
	data, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return "", err
	}
	uuid := externalMacUUID.FindSubmatch(data)
	data, err = exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "kern.boottime").Output()
	if err != nil {
		return "", err
	}
	boot := externalMacBoot.FindSubmatch(data)
	if len(uuid) != 2 || len(boot) != 3 {
		return "", ErrExternalTmuxReview
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("darwin|%s|%s|%s|%d", uuid[1], boot[1], boot[2], os.Geteuid())))), nil
}
