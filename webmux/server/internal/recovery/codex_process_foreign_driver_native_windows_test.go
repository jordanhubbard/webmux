//go:build windows && webmux_native_foreign_process

package recovery

import (
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

type fixtureDriverPrivilege struct{ Present, Enabled bool }

// Package variables initialize before TestMain's fixture callback. This separate
// file remains present when qualification overlays the exact old harness.
var fixtureDriverInitialPrivilege, fixtureDriverInitialError = readFixtureDriverPrivilege()

func readFixtureDriverPrivilege() (fixtureDriverPrivilege, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return fixtureDriverPrivilege{}, err
	}
	defer token.Close()
	name, _ := windows.UTF16PtrFromString("SeDebugPrivilege")
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, name, &luid); err != nil {
		return fixtureDriverPrivilege{}, err
	}
	data := make([]byte, 4096)
	var size uint32
	if err := windows.GetTokenInformation(token, windows.TokenPrivileges, &data[0], uint32(len(data)), &size); err != nil {
		return fixtureDriverPrivilege{}, err
	}
	offset := uint32(unsafe.Offsetof(windows.Tokenprivileges{}.Privileges))
	if size < offset || size > uint32(len(data)) {
		return fixtureDriverPrivilege{}, errors.New("invalid driver privilege inventory")
	}
	values := (*windows.Tokenprivileges)(unsafe.Pointer(&data[0]))
	if values.PrivilegeCount > (size-offset)/uint32(unsafe.Sizeof(windows.LUIDAndAttributes{})) {
		return fixtureDriverPrivilege{}, errors.New("invalid driver privilege count")
	}
	for _, value := range values.AllPrivileges() {
		if value.Luid == luid {
			return fixtureDriverPrivilege{true, value.Attributes&windows.SE_PRIVILEGE_ENABLED != 0}, nil
		}
	}
	return fixtureDriverPrivilege{}, nil
}

func assertFixtureDriverPrivilege(t *testing.T) {
	t.Helper()
	if fixtureDriverInitialError != nil {
		t.Fatal("initial driver privilege metadata unavailable")
	}
	current, err := readFixtureDriverPrivilege()
	if err != nil {
		t.Fatal("current driver privilege metadata unavailable")
	}
	if current != fixtureDriverInitialPrivilege {
		t.Fatalf("foreign fixture changed test-driver debug privilege: initialPresent=%t initialEnabled=%t currentPresent=%t currentEnabled=%t", fixtureDriverInitialPrivilege.Present, fixtureDriverInitialPrivilege.Enabled, current.Present, current.Enabled)
	}
}

func TestWindowsCodexForeignFixturePreservesDriverPrivilege(t *testing.T) {
	assertFixtureDriverPrivilege(t)
}
