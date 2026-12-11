//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

const templateRecordName = ".webmux-mcp-template.json"
const templateContract = "webmux-codex-template/v1"

func (c *Client) qualifiedTemplateHome(home string) bool {
	return c.qualifiedViewerHome(home, workerbinding.CodexVersion)
}

// SupportsSharedViewerCLI admits versions qualified for observing and recovering
// a conversation through the stock shared daemon. Coordination uses its own
// version check for configuration and worker binding.
func SupportsSharedViewerCLI(cliVersion string) bool {
	return cliVersion == "codex-cli "+workerbinding.CodexVersion || cliVersion == "codex-cli 0.177.0" || cliVersion == "codex-cli 0.177.1"
}

func (c *Client) qualifiedViewerHome(home, expectedVersion string) bool {
	osName := runtime.GOOS
	if osName == "darwin" {
		osName = "macos"
	}
	// Native originator is process-wide: a different first frontend can supply
	// its name. The exact advertised runtime version belongs after that name.
	first, _, separated := strings.Cut(c.nativeAgent, " ")
	originator, version, versioned := strings.Cut(first, "/")
	return (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && c.nativeHome == home && c.nativeFamily == "unix" && c.nativeOS == osName &&
		safeText(c.nativeAgent, 512) && separated && versioned && originator != "" && version == expectedVersion
}

// QualifyViewerDaemon checks the same-account native socket and the exact
// protocol and home advertised on its authenticated local connection.
func QualifyViewerDaemon(ctx context.Context, socket, home, cliVersion string) error {
	client, err := Dial(ctx, socket)
	if err != nil {
		return err
	}
	defer client.Close()
	return client.VerifyViewerDaemon(home, cliVersion)
}

// VerifyViewerDaemon verifies the configured local home and supported protocol
// on a pinned native metadata connection.
func (c *Client) VerifyViewerDaemon(home, cliVersion string) error {
	if !SupportsSharedViewerCLI(cliVersion) {
		return ErrProtocol
	}
	if !c.qualifiedViewerHome(home, strings.TrimPrefix(cliVersion, "codex-cli ")) {
		return ErrProtocol
	}
	return nil
}

type templateSpec struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Enabled bool     `json:"enabled"`
}

func (s templateSpec) valid() bool {
	return filepath.IsAbs(s.Command) && filepath.Clean(s.Command) == s.Command && safeText(s.Command, 4096) &&
		!s.Enabled && reflect.DeepEqual(s.Args, []string{"coordinate", "mcp"})
}

func safeTemplateHelper(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0111 == 0 || !protectedPath(filepath.Dir(path)) {
		return false
	}
	uid := info.Sys().(*syscall.Stat_t).Uid
	return uid == 0 || uid == uint32(os.Geteuid())
}

type templateRecord struct {
	Contract string        `json:"contract"`
	Current  *templateSpec `json:"current"`
	Pending  *templateSpec `json:"pending"`
	Reload   bool          `json:"reload"`
}

type templateReadParams struct {
	IncludeLayers bool   `json:"includeLayers"`
	Cwd           string `json:"cwd"`
}
type templateEdit struct {
	KeyPath       string       `json:"keyPath"`
	MergeStrategy string       `json:"mergeStrategy"`
	Value         templateSpec `json:"value"`
}
type templateWriteParams struct {
	FilePath         string         `json:"filePath"`
	ExpectedVersion  string         `json:"expectedVersion"`
	ReloadUserConfig bool           `json:"reloadUserConfig"`
	Edits            []templateEdit `json:"edits"`
}

// This role cannot submit caller-authored config, enable a shared server, add
// credentials, approve tools or alter an unrelated table. Ordinary metadata and
// owner execution connections never receive this role.
func (c *Client) validTemplateRPC(method string, params any) bool {
	if c.templateHome == "" || c.ownerTransport {
		return false
	}
	switch method {
	case "config/read":
		p, ok := params.(templateReadParams)
		return ok && p.IncludeLayers && p.Cwd == c.templateDir
	case "config/batchWrite":
		p, ok := params.(templateWriteParams)
		return ok && p.FilePath == filepath.Join(c.templateHome, "config.toml") && safeText(p.ExpectedVersion, 256) && !p.ReloadUserConfig && len(p.Edits) == 1 &&
			p.Edits[0].KeyPath == "mcp_servers."+workerbinding.SharedServer && p.Edits[0].MergeStrategy == "replace" && p.Edits[0].Value.valid() && p.Edits[0].Value.Command == c.templateHelper
	case "config/mcpServer/reload":
		return params == nil
	}
	return false
}

type templateLayer struct {
	Config map[string]json.RawMessage `json:"config"`
	Name   struct {
		Type    string  `json:"type"`
		File    string  `json:"file"`
		Profile *string `json:"profile"`
	} `json:"name"`
	Version        string  `json:"version"`
	DisabledReason *string `json:"disabledReason"`
}

func templateTable(config map[string]json.RawMessage) (json.RawMessage, error) {
	raw, ok := config["mcp_servers"]
	if !ok {
		return nil, nil
	}
	var servers map[string]json.RawMessage
	if json.Unmarshal(raw, &servers) != nil || servers == nil {
		return nil, ErrProtocol
	}
	return servers[workerbinding.SharedServer], nil
}

func matchesTemplate(raw json.RawMessage, spec *templateSpec) bool {
	if spec == nil {
		return len(raw) == 0
	}
	var actual, expected any
	encoded, _ := json.Marshal(spec)
	return json.Unmarshal(raw, &actual) == nil && json.Unmarshal(encoded, &expected) == nil && reflect.DeepEqual(actual, expected)
}

func (c *Client) readTemplate(ctx context.Context, assert func() error) (json.RawMessage, string, error) {
	var result struct {
		Layers []templateLayer `json:"layers"`
	}
	if err := c.call(ctx, 31, "config/read", templateReadParams{true, c.templateDir}, &result, assert); err != nil {
		return nil, "", err
	}
	var table json.RawMessage
	version, count := "", 0
	for _, layer := range result.Layers {
		if layer.DisabledReason != nil {
			continue
		}
		value, err := templateTable(layer.Config)
		if err != nil {
			return nil, "", err
		}
		if layer.Name.Type == "user" && layer.Name.File == filepath.Join(c.templateHome, "config.toml") && layer.Name.Profile == nil {
			count++
			table, version = value, layer.Version
		} else if len(value) != 0 {
			// Never override project/profile/managed or explicit CLI MCP policy.
			return nil, "", ErrNotAuthorized
		}
	}
	if count != 1 || !safeText(version, 256) {
		return nil, "", ErrProtocol
	}
	return table, version, nil
}

func privateTemplateFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, ErrNotAuthorized
	}
	return f, nil
}

func readTemplateRecord(home string) (*templateRecord, error) {
	f, err := privateTemplateFile(filepath.Join(home, templateRecordName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	var r templateRecord
	if err != nil || len(raw) > 16384 || !uniqueJSON(raw) || json.Unmarshal(raw, &r) != nil || r.Contract != templateContract ||
		r.Current == nil && r.Pending == nil || r.Current != nil && !r.Current.valid() || r.Pending != nil && !r.Pending.valid() || r.Reload && r.Pending == nil {
		return nil, ErrProtocol
	}
	return &r, nil
}

func writeTemplateRecord(home string, record templateRecord) error {
	raw, _ := json.Marshal(record)
	f, err := os.CreateTemp(home, ".webmux-mcp-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(home, templateRecordName)); err != nil {
		return err
	}
	dir, err := os.Open(home)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// EnsureCoordinationTemplate creates a single disabled, credential-free launch
// template. A wrapper sets upgrade=false and reuses a managed newer helper;
// it cannot roll that helper back. Only the coordinator's upgrade lifecycle may
// request upgrade=true. Removing or editing a managed table is an owner opt-out.
// A lost write reply is followed by readback, never blind mutation replay.
func EnsureCoordinationTemplate(ctx context.Context, socket, home, directory, helper string, upgrade bool, permit func() error) error {
	return ensureCoordinationTemplate(ctx, socket, home, directory, helper, upgrade, false, permit)
}

// RefreshManagedCoordinationTemplate is the coordinator startup path. It never
// creates enrollment or starts a daemon. A missing ownership record is inert.
func RefreshManagedCoordinationTemplate(ctx context.Context, socket, home, directory, helper string, permit func() error) (bool, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return false, ErrNotAuthorized
	}
	if _, err := os.Lstat(filepath.Join(home, templateRecordName)); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, ErrUnavailable
	}
	err := ensureCoordinationTemplate(ctx, socket, home, directory, helper, true, true, permit)
	return true, err
}

func ensureCoordinationTemplate(ctx context.Context, socket, home, directory, helper string, upgrade, existingOnly bool, permit func() error) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	want := templateSpec{helper, []string{"coordinate", "mcp"}, false}
	if permit == nil || permit() != nil || !want.valid() || !safeTemplateHelper(helper) || !filepath.IsAbs(home) || filepath.Clean(home) != home || !filepath.IsAbs(directory) ||
		socket != filepath.Join(home, "app-server-control", "app-server-control.sock") || !protectedPath(home) {
		return ErrNotAuthorized
	}
	homeInfo, err := os.Stat(home)
	if err != nil {
		return ErrUnavailable
	}
	_, pin, err := CheckLocalEndpoint(socket)
	if err != nil {
		return err
	}
	assert := func() error {
		info, e := os.Stat(home)
		if e != nil || !os.SameFile(info, homeInfo) || !protectedPath(home) || pin() != nil || permit() != nil {
			return ErrNotAuthorized
		}
		return nil
	}
	lockPath := filepath.Join(home, ".webmux-mcp-template.lock")
	fd, err := syscall.Open(lockPath, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return ErrUnavailable
	}
	lock := os.NewFile(uintptr(fd), lockPath)
	defer lock.Close()
	info, err := lock.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ErrNotAuthorized
	}
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return ErrUnavailable
		}
		select {
		case <-ctx.Done():
			return ErrUnavailable
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer syscall.Flock(fd, syscall.LOCK_UN)
	if assert() != nil {
		return ErrNotAuthorized
	}
	// Avoid redirecting native writes through an owner config symlink.
	configInfo, err := os.Lstat(filepath.Join(home, "config.toml"))
	if err != nil || !configInfo.Mode().IsRegular() || configInfo.Mode().Perm()&0022 != 0 || configInfo.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ErrNotAuthorized
	}
	dial := func() (*Client, error) {
		if assert() != nil {
			return nil, ErrNotAuthorized
		}
		c, e := Dial(ctx, socket)
		if e == nil {
			if !c.qualifiedTemplateHome(home) {
				c.Close()
				return nil, ErrProtocol
			}
			c.templateHome, c.templateHelper, c.templateDir = home, helper, directory
		}
		return c, e
	}
	c, err := dial()
	if err != nil {
		return err
	}
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	table, version, err := c.readTemplate(ctx, assert)
	if err != nil {
		return err
	}
	r, err := readTemplateRecord(home)
	if err != nil {
		return err
	}
	if r == nil {
		if existingOnly {
			return ErrNotAuthorized
		}
		if len(table) != 0 {
			return ErrNotAuthorized // Never adopt an unowned same-name entry.
		}
		r = &templateRecord{Contract: templateContract}
	} else if !matchesTemplate(table, r.Current) && (r.Pending == nil || !matchesTemplate(table, r.Pending)) {
		return ErrNotAuthorized
	}
	if len(table) == 0 && r.Pending != nil && !reflect.DeepEqual(r.Pending, &want) {
		// A different launch must not erase an unresolved first installation:
		// the original native write may still commit after losing its reply.
		return ErrUnavailable
	}
	if len(table) != 0 {
		var current templateSpec
		_ = json.Unmarshal(table, &current)
		if !upgrade || matchesTemplate(table, &want) {
			if !safeTemplateHelper(current.Command) {
				return ErrNotAuthorized
			}
			if assert() != nil {
				return ErrNotAuthorized
			}
			if r.Pending != nil {
				if !upgrade {
					return nil // A launch cannot clear an uncertain owner upgrade.
				}
				if r.Reload {
					var result json.RawMessage
					if err := c.call(ctx, 33, "config/mcpServer/reload", nil, &result, assert); err != nil {
						return err
					}
				}
			}
			if r.Pending == nil && matchesTemplate(table, r.Current) {
				return nil
			}
			return writeTemplateRecord(home, templateRecord{Contract: templateContract, Current: &current})
		}
		r.Current = &current
	}
	// Persist intent before dispatch, so a later invocation can distinguish an
	// interrupted managed write from an unowned collision without storing secrets.
	r.Pending = &want
	r.Reload = upgrade
	if assert() != nil {
		return ErrNotAuthorized
	}
	if err := writeTemplateRecord(home, *r); err != nil {
		return err
	}
	var result json.RawMessage
	err = c.call(ctx, 32, "config/batchWrite", templateWriteParams{filepath.Join(home, "config.toml"), version, false, []templateEdit{{"mcp_servers." + workerbinding.SharedServer, "replace", want}}}, &result, assert)
	if err != nil {
		c.Close()
		c, err = dial() // Readback on a separately pinned connection, no replay.
		if err != nil {
			return err
		}
	}
	table, _, err = c.readTemplate(ctx, assert)
	if err != nil || !matchesTemplate(table, &want) || assert() != nil {
		return ErrUnavailable
	}
	if upgrade {
		if err := c.call(ctx, 33, "config/mcpServer/reload", nil, &result, assert); err != nil {
			return err
		}
	}
	if assert() != nil {
		return ErrNotAuthorized
	}
	return writeTemplateRecord(home, templateRecord{Contract: templateContract, Current: &want})
}
