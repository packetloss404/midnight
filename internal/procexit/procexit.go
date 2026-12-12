// Package procexit helps a service wrapper tell a requested stop apart from
// a crash when the child process it supervises exits.
//
// systemd stops a unit by sending SIGTERM to every process in its cgroup at
// once (KillMode=control-group, the default). The wrapper and its child are
// therefore signalled together, and the child often exits before the
// wrapper's own signal handler has run. Without this package the wrapper
// reports that exit as a failure, and systemd records an ordinary stop as
// "Failed with result 'exit-code'".
package procexit

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// ShutdownRaceGrace is how long a wrapper whose child has just exited waits
// for its own stop signal before deciding the exit was not part of a stop.
// systemd delivers both signals in the same instant, so this only needs to
// cover goroutine scheduling, not a second actor.
const ShutdownRaceGrace = 2 * time.Second

// StoppedBySignal reports whether err is the wait result of a child that was
// ended by SIGINT or SIGTERM, the two signals used to stop a service. SIGKILL
// and every other signal are not counted: they mean the child was killed, not
// stopped.
func StoppedBySignal(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return false
	}
	switch status.Signal() {
	case syscall.SIGINT, syscall.SIGTERM:
		return true
	}
	return false
}

// ExitCode returns the exit status of a child that exited normally, and
// false if err is not an exit status (nil, killed by a signal, or a start or
// wait error).
func ExitCode(err error) (int, bool) {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return 0, false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !status.Exited() {
		return 0, false
	}
	return status.ExitStatus(), true
}

// StopRequested reports whether ctx, the wrapper's stop-signal context, is
// done or becomes done within grace. Call it after the child has exited: if
// the wrapper is being stopped, the child's exit was part of that stop.
func StopRequested(ctx context.Context, grace time.Duration) bool {
	if ctx.Err() != nil {
		return true
	}
	if grace <= 0 {
		return false
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return true
	case <-timer.C:
		return false
	}
}
