//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type procHandle struct {
	pid int
	job windows.Handle
}

func prepareDetachedProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
}

func prepareManagedProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
}

// attachManagedProc creates a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE and assigns the child process tree to it
// so circuit-breaker trips cleanly terminate descendant subagent processes.
func attachManagedProc(cmd *exec.Cmd) (*procHandle, error) {
	if cmd.Process == nil {
		return &procHandle{}, nil
	}
	pid := cmd.Process.Pid
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &procHandle{pid: pid}, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return &procHandle{pid: pid}, err
	}

	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return &procHandle{pid: pid}, err
	}
	defer windows.CloseHandle(proc)

	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return &procHandle{pid: pid}, err
	}
	return &procHandle{pid: pid, job: job}, nil
}

func (p *procHandle) Close() {
	if p != nil && p.job != 0 {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
}

func (p *procHandle) KillGraceful(done <-chan struct{}, grace time.Duration) {
	if p == nil || p.pid <= 0 {
		return
	}
	// Attempt CTRL_BREAK_EVENT to the process group first, then terminate the Job Object.
	_ = windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.pid))
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	if p.job != 0 {
		_ = windows.TerminateJobObject(p.job, 1)
		select {
		case <-done:
			return
		case <-time.After(grace):
		}
	}
	if proc, err := os.FindProcess(p.pid); err == nil {
		_ = proc.Kill()
	}
}

func (p *procHandle) ForwardSignal(_ os.Signal) {
	if p == nil || p.pid <= 0 {
		return
	}
	_ = windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.pid))
}

func waitExitInfo(waitErr error) (exitCode int, sigName string) {
	if waitErr == nil {
		return 0, ""
	}
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		return ee.ExitCode(), ""
	}
	return 1, ""
}

func stopProcess(pid int) {
	if pid <= 0 {
		return
	}
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
}

func notifyTermSignals(_ chan<- os.Signal) []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
