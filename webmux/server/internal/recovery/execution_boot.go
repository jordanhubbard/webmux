package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"strings"
)

// ExecutionBoot identifies the OS boot on which the execution host captured
// evidence. Hash the host and boot identifiers before including them in a
// recovery record.
type ExecutionBoot struct {
	Host string `json:"host" yaml:"host"`
	Boot string `json:"boot" yaml:"boot"`
}

func (b *ExecutionBoot) valid() bool {
	return b != nil && validBootDigest(b.Host) && validBootDigest(b.Boot)
}

func (b *ExecutionBoot) restartedOn(current *ExecutionBoot) bool {
	return b.valid() && current.valid() && b.Host == current.Host && b.Boot != current.Boot
}

func validBootDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}

func executionBoot(machine, boot string) *ExecutionBoot {
	machine, boot = strings.ToLower(strings.TrimSpace(machine)), strings.ToLower(strings.TrimSpace(boot))
	if machine == "" || !ValidNativeID("codex", boot) {
		return nil
	}
	return hashExecutionBoot(machine, boot)
}

func hashExecutionBoot(machine, boot string) *ExecutionBoot {
	hostHash := sha256.Sum256([]byte("webmux/recovery/host/" + runtime.GOOS + "/" + machine))
	bootHash := sha256.Sum256([]byte("webmux/recovery/boot/" + boot))
	return &ExecutionBoot{Host: hex.EncodeToString(hostHash[:]), Boot: hex.EncodeToString(bootHash[:])}
}
