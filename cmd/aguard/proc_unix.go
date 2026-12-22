//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

type procHandle struct {
	pid int
}

func prepareDetachedProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func prepareManagedProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachManagedProc(cmd *exec.Cmd) (*procHandle, error) {
	if cmd.Process == nil {
		return &procHandle{}, nil
	}
	return &procHandle{pid: cmd.Process.Pid}, nil
}

func (p *procHandle) Close() {}

func (p *procHandle) KillGraceful(done <-chan struct{}, grace time.Duration) {
	if p == nil || p.pid <= 0 {
		return
	}
	pgid := -p.pid
	_ = syscall.Kill(pgid, syscall.SIGINT)
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	_ = syscall.Kill(pgid, syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	_ = syscall.Kill(pgid, syscall.SIGKILL)
}

func (p *procHandle) ForwardSignal(sig os.Signal) {
	if p == nil || p.pid <= 0 {
		return
	}
	if s, ok := sig.(syscall.Signal); ok {
		_ = syscall.Kill(-p.pid, s)
	}
}

func waitExitInfo(waitErr error) (exitCode int, sigName string) {
	if waitErr == nil {
		return 0, ""
	}
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return 128 + int(ws.Signal()), ws.Signal().String()
			}
			return ws.ExitStatus(), ""
		}
		return ee.ExitCode(), ""
	}
	return 1, ""
}

func stopProcess(pid int) {
	if pid <= 0 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Signal(syscall.SIGTERM)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := proc.Signal(syscall.Signal(0)); err != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func notifyTermSignals(ch chan<- os.Signal) []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM}
}
