package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func run(ctx context.Context, binary string, out *os.File) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		return err
	}
	command := exec.CommandContext(ctx, binary, "-test.v", "-test.run=^TestWindowsOwnedGit", "-test.timeout=25s")
	command.Stdout, command.Stderr = out, out
	command.Env = append(os.Environ(), "PATH="+filepath.Join(os.Getenv("ProgramFiles"), "Git", "cmd")+";"+os.Getenv("PATH"))
	return command.Run()
}

type fixtureService struct {
	command, log string
}

func (s fixtureService) Execute(_ []string, changes <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	out, err := os.Create(s.log)
	if err != nil {
		return true, 1
	}
	defer out.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	done := make(chan error, 1)
	go func() { done <- run(ctx, s.command, out) }()
	for {
		select {
		case event := <-changes:
			if event.Cmd == svc.Interrogate {
				status <- event.CurrentStatus
			}
			if event.Cmd == svc.Stop {
				cancel()
			}
		case result := <-done:
			status <- svc.Status{State: svc.StopPending}
			if result != nil {
				fmt.Fprintln(out, result)
				return true, 2
			}
			return false, 0
		}
	}
}

func main() {
	inside, err := svc.IsWindowsService()
	if err == nil && inside {
		err = svc.Run(os.Args[1], fixtureService{command: os.Args[2], log: os.Args[3]})
	} else if err == nil {
		err = run(context.Background(), os.Args[1], os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
