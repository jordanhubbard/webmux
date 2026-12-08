package handoffpolicy

import (
	"encoding/hex"
	"path"
	"strings"
)

// Worker selects existing receiver-local operator configuration. It never
// comes from a source peer or completing coding agent. Auth files are copied
// only from TemplateHome on this same host into a fresh private native home.
type Worker struct {
	Binary       string `json:"binary" yaml:"binary"`
	BinarySHA256 string `json:"binary_sha256" yaml:"binary_sha256"`
	AccountHome  string `json:"account_home" yaml:"account_home"`
	TemplateHome string `json:"template_home" yaml:"template_home"`
	WorkRoot     string `json:"work_root" yaml:"work_root"`
	RuntimeRoot  string `json:"runtime_root" yaml:"runtime_root"`
}

func (w Worker) valid() bool {
	raw, err := hex.DecodeString(w.BinarySHA256)
	if err != nil || len(raw) != 32 || strings.ToLower(w.BinarySHA256) != w.BinarySHA256 {
		return false
	}
	for _, p := range []string{w.Binary, w.AccountHome, w.TemplateHome, w.WorkRoot, w.RuntimeRoot} {
		if !path.IsAbs(p) || path.Clean(p) != p || p == "/" || !text(p, 4096) {
			return false
		}
	}
	return w.WorkRoot != w.TemplateHome && w.RuntimeRoot != w.TemplateHome && !strings.HasPrefix(w.WorkRoot, w.TemplateHome+"/") && !strings.HasPrefix(w.RuntimeRoot, w.TemplateHome+"/")
}
