package gitobserve

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcThreadAttributeValue(ProcThreadAttributeJobList, FALSE, TRUE, FALSE).
const jobListAttribute = 0x2000d

var getProcessIoCounters = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")

func startCommand(ctx context.Context, command *exec.Cmd, ownedGit bool, trace *Event) (func() error, error) {
	if !ownedGit {
		return command.Wait, command.Start()
	}
	if command.Err != nil {
		return nil, command.Err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if command.Process != nil || command.SysProcAttr != nil {
		return nil, errors.New("invalid Windows Git witness command")
	}
	var launch *WindowsLaunchTiming
	var launchStarted time.Time
	if trace != nil {
		launch = &WindowsLaunchTiming{}
		trace.WindowsLaunch = launch
		launchStarted = time.Now()
	}
	streams, err := newGitStreams(command)
	if launch != nil {
		launch.Streams = time.Since(launchStarted)
	}
	if err != nil {
		return nil, err
	}
	defer streams.closeChildFiles()

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		streams.closeReaders()
		return nil, err
	}
	wait, err := startGitJob(ctx, command, job, streams, trace, launch, launchStarted)
	if err != nil {
		_ = windows.CloseHandle(job)
		streams.closeReaders()
	}
	return wait, err
}

func startGitJob(ctx context.Context, command *exec.Cmd, job windows.Handle, streams *gitStreams, trace *Event, launch *WindowsLaunchTiming, launchStarted time.Time) (func() error, error) {
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, err
	}
	defer attributes.Delete()
	// Establish job membership before Git can create a child. Only the listed
	// standard handles are inheritable, and the job handle belongs to WebMux.
	if err := attributes.Update(jobListAttribute, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, err
	}
	handles := streams.childHandles
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
		return nil, err
	}
	startup := windows.StartupInfoEx{}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	startup.Flags = windows.STARTF_USESTDHANDLES
	startup.ProcThreadAttributeList = attributes.List()
	startup.StdInput, startup.StdOutput, startup.StdErr = handles[0], handles[1], handles[2]

	executable := command.Path
	if !filepath.IsAbs(executable) {
		executable, err = filepath.Abs(filepath.Join(command.Dir, executable))
		if err != nil {
			return nil, err
		}
	}
	application, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(command.Args))
	if err != nil {
		return nil, err
	}
	var directory *uint16
	if command.Dir != "" {
		directory, err = windows.UTF16PtrFromString(command.Dir)
		if err != nil {
			return nil, err
		}
	}
	env, err := gitEnvironmentBlock(command.Environ())
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var info windows.ProcessInformation
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW
	var createStarted time.Time
	if launch != nil {
		createStarted = time.Now()
		launch.BeforeCreate = createStarted.Sub(launchStarted)
	}
	err = windows.CreateProcess(application, line, nil, nil, true, flags, &env[0], directory, &startup.StartupInfo, &info)
	if launch != nil {
		elapsed := time.Since(createStarted)
		launch.CreateProcess = &elapsed
	}
	runtime.KeepAlive(&job)
	runtime.KeepAlive(&handles)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(info.Thread)
	defer windows.CloseHandle(info.Process)
	var root gitJobRoot
	if trace != nil {
		root = newGitJobRoot(info.Process, info.ProcessId)
	}
	// Keep the process returned by CreateProcess pinned while FindProcess
	// opens its own handle for the existing ProcessState and timing consumers.
	command.Process, err = os.FindProcess(int(info.ProcessId))
	if err != nil {
		return nil, err
	}

	copies := streams.copyOutput()
	var accounting *WindowsJobAccounting
	var timing WindowsWaitTiming
	closeJob := sync.OnceFunc(func() {
		if trace == nil {
			_ = windows.CloseHandle(job)
			return
		}
		started := time.Now()
		if deadline, ok := ctx.Deadline(); ok && !started.Before(deadline) {
			elapsed := started.Sub(deadline)
			timing.DeadlineToJobClose = &elapsed
		}
		accounting = readGitJobAccounting(job, root)
		closing := time.Now()
		timing.JobAccounting = closing.Sub(started)
		_ = windows.CloseHandle(job)
		timing.JobHandleClose = time.Since(closing)
	})
	stopWatching := context.AfterFunc(ctx, closeJob)
	// Parallel witnesses may be joined in a different order than they exit.
	// Observe each process and finish its job independently of the caller.
	type result struct {
		state *os.ProcessState
		err   error
	}
	finished := make(chan result, 1)
	go func() {
		state, waitErr := command.Process.Wait()
		var exitObserved, outputDrained time.Time
		if trace != nil {
			exitObserved = time.Now()
		}
		copyErr := waitGitOutput(closeJob, copies, len(streams.readers), command.WaitDelay)
		if trace != nil {
			outputDrained = time.Now()
		}
		stopWatching()
		closeJob()
		if trace != nil {
			trace.WindowsJob = accounting
			timing.OutputDrain = outputDrained.Sub(exitObserved)
			timing.JobCleanup = time.Since(outputDrained)
			if process := windowsProcessTiming(state, exitObserved); process != nil {
				timing.ExitObservedAfter = &process.AfterExit
			}
			trace.WindowsWait = &timing
		}
		err := waitErr
		if err == nil {
			if state.Success() {
				err = copyErr
			} else {
				err = &exec.ExitError{ProcessState: state}
			}
		}
		finished <- result{state: state, err: err}
	}()
	return func() error {
		result := <-finished
		command.ProcessState = result.state
		if err := ctx.Err(); err != nil {
			return err
		}
		return result.err
	}, nil
}

// gitJobRoot identifies the process WebMux created for relative child timing.
type gitJobRoot struct {
	pid     uint32
	created int64
}

func newGitJobRoot(process windows.Handle, pid uint32) gitJobRoot {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) != nil {
		return gitJobRoot{pid: pid}
	}
	return gitJobRoot{pid: pid, created: created.Nanoseconds()}
}

func readGitJobAccounting(job windows.Handle, root gitJobRoot) *WindowsJobAccounting {
	// JOBOBJECT_BASIC_AND_IO_ACCOUNTING_INFORMATION stores time in 100 ns ticks.
	var stats struct {
		UserTime, KernelTime, PeriodUserTime, PeriodKernelTime  int64
		PageFaults, TotalProcesses, ActiveProcesses, Terminated uint32
		IO                                                      windows.IO_COUNTERS
	}
	err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAndIoAccountingInformation,
		uintptr(unsafe.Pointer(&stats)), uint32(unsafe.Sizeof(stats)), nil)
	if err != nil {
		return nil
	}
	accounting := &WindowsJobAccounting{
		CPU:            time.Duration(stats.UserTime+stats.KernelTime) * 100 * time.Nanosecond,
		TotalProcesses: stats.TotalProcesses, ActiveProcesses: stats.ActiveProcesses,
		ReadOperations: stats.IO.ReadOperationCount, ReadBytes: stats.IO.ReadTransferCount,
	}
	if stats.ActiveProcesses != 0 {
		accounting.Processes = readGitJobProcesses(job, root)
	}
	return accounting
}

// readGitJobProcesses snapshots live members before the job is closed. A
// member that exits or cannot be opened in the meantime is omitted.
func readGitJobProcesses(job windows.Handle, root gitJobRoot) []WindowsJobProcess {
	var list struct {
		Assigned, Listed uint32
		IDs              [MaxWindowsJobProcesses]uintptr
	}
	err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList,
		uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil)
	if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
		return nil
	}
	processes := make([]WindowsJobProcess, 0, min(int(list.Listed), MaxWindowsJobProcesses))
	for _, id := range list.IDs[:min(int(list.Listed), MaxWindowsJobProcesses)] {
		if process, ok := readGitJobProcess(uint32(id), root); ok {
			processes = append(processes, process)
		}
	}
	return processes
}

func readGitJobProcess(pid uint32, root gitJobRoot) (WindowsJobProcess, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return WindowsJobProcess{}, false
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) != nil {
		return WindowsJobProcess{}, false
	}
	process := WindowsJobProcess{
		Root: pid == root.pid,
		CPU:  time.Duration(filetimeTicks(kernel)+filetimeTicks(user)) * 100 * time.Nanosecond,
	}
	if root.created != 0 {
		process.CreatedAfterRoot = time.Duration(created.Nanoseconds() - root.created)
	}
	var io windows.IO_COUNTERS
	if ok, _, _ := getProcessIoCounters.Call(uintptr(handle), uintptr(unsafe.Pointer(&io))); ok != 0 {
		process.ReadOperations, process.ReadBytes = io.ReadOperationCount, io.ReadTransferCount
	}
	return process, true
}

// Process CPU times are durations, not dates, in the FILETIME layout.
func filetimeTicks(value windows.Filetime) int64 {
	return int64(value.HighDateTime)<<32 | int64(value.LowDateTime)
}

func gitEnvironmentBlock(entries []string) ([]uint16, error) {
	slices.SortFunc(entries, func(a, b string) int {
		return strings.Compare(gitEnvironmentName(a), gitEnvironmentName(b))
	})
	block := make([]uint16, 0)
	for _, entry := range entries {
		encoded, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		block = append(block, encoded...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

func gitEnvironmentName(entry string) string {
	// A Windows drive directory entry has the form =C:=C:\directory.
	name, _, _ := strings.Cut(strings.TrimPrefix(entry, "="), "=")
	if strings.HasPrefix(entry, "=") {
		name = "=" + name
	}
	return strings.ToUpper(name)
}

type gitStreams struct {
	childFiles   []*os.File
	childHandles [3]windows.Handle
	readers      []*os.File
	writers      []io.Writer
}

func newGitStreams(command *exec.Cmd) (*gitStreams, error) {
	streams := &gitStreams{}
	if err := streams.prepare(command); err != nil {
		streams.closeChildFiles()
		streams.closeReaders()
		return nil, err
	}
	return streams, nil
}

func (s *gitStreams) prepare(command *exec.Cmd) error {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	s.childFiles = append(s.childFiles, null)
	input := null
	if command.Stdin != nil {
		var ok bool
		input, ok = command.Stdin.(*os.File)
		if !ok {
			return errors.New("Windows Git witness input must be a file")
		}
	}
	if err := s.inherit(0, input); err != nil {
		return err
	}
	for i, output := range []io.Writer{command.Stdout, command.Stderr} {
		file := null
		switch value := output.(type) {
		case *os.File:
			file = value
		default:
			if output != nil && output != io.Discard {
				reader, writer, err := os.Pipe()
				if err != nil {
					return err
				}
				s.childFiles = append(s.childFiles, writer)
				s.readers = append(s.readers, reader)
				s.writers = append(s.writers, output)
				file = writer
			}
		}
		if err := s.inherit(i+1, file); err != nil {
			return err
		}
	}
	return nil
}

func (s *gitStreams) inherit(index int, file *os.File) error {
	self := windows.CurrentProcess()
	err := windows.DuplicateHandle(self, windows.Handle(file.Fd()), self, &s.childHandles[index], 0, true, windows.DUPLICATE_SAME_ACCESS)
	runtime.KeepAlive(file)
	return err
}

func (s *gitStreams) closeChildFiles() {
	for _, handle := range s.childHandles {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
	}
	for _, file := range s.childFiles {
		_ = file.Close()
	}
}

func (s *gitStreams) closeReaders() {
	for _, file := range s.readers {
		_ = file.Close()
	}
}

func (s *gitStreams) copyOutput() <-chan error {
	done := make(chan error, len(s.readers))
	for i, reader := range s.readers {
		go func() {
			_, err := io.Copy(s.writers[i], reader)
			_ = reader.Close()
			done <- err
		}()
	}
	return done
}

func waitGitOutput(closeJob func(), copies <-chan error, remaining int, delay time.Duration) error {
	var limit <-chan time.Time
	if remaining != 0 && delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		limit = timer.C
	}
	var outputErr error
	for remaining > 0 {
		select {
		case err := <-copies:
			if err != nil && outputErr == nil {
				outputErr = err
			}
			remaining--
		case <-limit:
			closeJob()
			outputErr = exec.ErrWaitDelay
			limit = nil
		}
	}
	return outputErr
}
