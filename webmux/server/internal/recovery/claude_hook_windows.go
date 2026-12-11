package recovery

import (
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const claudePipePrefix = `\\.\pipe\webmux-claude-`

func newClaudeObserver(version string, args []string) *claudeObserver {
	release, _, _ := strings.Cut(version, " ")
	if release != claudeTaskObservationVersion || !claudeHookEligible(version, args) {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return nil
	}
	instance, err := NewInstance()
	if err != nil {
		return nil
	}
	token, err := NewInstance()
	if err != nil {
		return nil
	}
	owner, err := windowsProcessUser(windows.CurrentProcess())
	if err != nil {
		return nil
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + owner + ")")
	if err != nil {
		return nil
	}
	endpoint := claudePipePrefix + instance
	name, err := windows.UTF16PtrFromString(endpoint)
	if err != nil {
		return nil
	}
	handle, err := windows.CreateNamedPipe(name,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 4096, 4096, 0,
		&windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor})
	if err != nil {
		return nil
	}
	pipe := os.NewFile(uintptr(handle), endpoint)
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = pipe.Close()
		return nil
	}
	command := map[string]any{
		"type": "command", "command": self, "timeout": 2,
		"args": []string{"--recovery-claude-hook", endpoint, token},
	}
	o := &claudeObserver{
		hooks: claudeHookSettings(version, command), endpoint: endpoint, token: token,
		observations: make(chan claudeSessionObservation, 8),
	}
	var root *codexProcessPin
	o.pin = func(pid int) {
		root, _ = pinCodexProcess(pid)
	}
	var start, closeOnce sync.Once
	done := make(chan struct{})
	o.start = func(_ int) {
		start.Do(func() {
			if root == nil {
				close(done)
				return
			}
			go func() {
				defer close(done)
				var binding claudeSessionObservation
				for connectClaudePipe(handle, stop) == nil {
					var peer uint32
					if windows.GetNamedPipeClientProcessId(handle, &peer) == nil &&
						pipe.SetDeadline(time.Now().Add(time.Second)) == nil {
						o.receive(pipe, &binding, func() bool {
							return windowsClaudeDescendant(peer, root, owner)
						})
					}
					_ = windows.DisconnectNamedPipe(handle)
				}
			}()
		})
	}
	o.close = func() {
		closeOnce.Do(func() {
			_ = windows.SetEvent(stop)
			o.start(0)
			<-done
			if root != nil {
				_ = root.Close()
			}
			_ = pipe.Close()
			_ = windows.CloseHandle(stop)
		})
	}
	return o
}

func connectClaudePipe(pipe, stop windows.Handle) error {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	// The connect operation uses its own event. Suppress its completion
	// packet because the Go poller owns the pipe's read and write packets.
	overlap := windows.Overlapped{HEvent: event | 1}
	err = windows.ConnectNamedPipe(pipe, &overlap)
	if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err
	}
	state, err := windows.WaitForMultipleObjects([]windows.Handle{stop, event}, false, windows.INFINITE)
	var transferred uint32
	if err != nil || state != windows.WAIT_OBJECT_0+1 {
		_ = windows.CancelIoEx(pipe, &overlap)
		_ = windows.GetOverlappedResult(pipe, &overlap, &transferred, true)
		return os.ErrClosed
	}
	return windows.GetOverlappedResult(pipe, &overlap, &transferred, false)
}

func windowsClaudeDescendant(pid uint32, root *codexProcessPin, owner string) bool {
	var childBirth uint64
	for depth := 0; depth < 16 && pid != 0; depth++ {
		current, err := pinCodexProcess(int(pid))
		if err != nil {
			return false
		}
		defer current.Close()
		birth := current.identity.Created
		if !processAlive(current.handle) || birth < root.identity.Created || childBirth != 0 && birth > childBirth {
			return false
		}
		user, err := windowsProcessUser(current.handle)
		if err != nil || user != owner {
			return false
		}
		if pid == root.identity.PID {
			return depth > 0 && birth == root.identity.Created && processAlive(root.handle)
		}
		var info windows.PROCESS_BASIC_INFORMATION
		var size uint32
		err = windows.NtQueryInformationProcess(current.handle, windows.ProcessBasicInformation,
			unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), &size)
		if err != nil || size != uint32(unsafe.Sizeof(info)) || info.UniqueProcessId != uintptr(pid) {
			return false
		}
		pid, childBirth = uint32(info.InheritedFromUniqueProcessId), birth
	}
	return false
}

func dialClaudeHook(endpoint string) (io.ReadWriteCloser, error) {
	suffix, found := strings.CutPrefix(endpoint, claudePipePrefix)
	decoded, err := hex.DecodeString(suffix)
	if !found || err != nil || len(decoded) != 16 {
		return nil, os.ErrInvalid
	}
	name, err := windows.UTF16PtrFromString(endpoint)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			conn := os.NewFile(uintptr(handle), endpoint)
			if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return conn, nil
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(12 * time.Millisecond)
	}
}
