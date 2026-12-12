//go:build unix

package procexit

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// exitOf runs a shell snippet and returns its real wait error, so the tests
// classify the same *exec.ExitError values a wrapper sees in production.
func exitOf(t *testing.T, script string) error {
	t.Helper()
	err := exec.Command("sh", "-c", script).Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("sh -c %q: %v", script, err)
	}
	return err
}

func TestStoppedBySignal(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"SIGTERM", exitOf(t, "kill -TERM $$"), true},
		{"SIGINT", exitOf(t, "kill -INT $$"), true},
		{"SIGKILL", exitOf(t, "kill -KILL $$"), false},
		{"exit 1", exitOf(t, "exit 1"), false},
		{"clean exit", nil, false},
		{"not an exit", errors.New("start failed"), false},
	}
	for _, tc := range cases {
		if got := StoppedBySignal(tc.err); got != tc.want {
			t.Errorf("%s: StoppedBySignal(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}

func TestExitCode(t *testing.T) {
	if code, ok := ExitCode(exitOf(t, "exit 3")); !ok || code != 3 {
		t.Fatalf("ExitCode(exit 3) = %d, %v; want 3, true", code, ok)
	}
	if _, ok := ExitCode(exitOf(t, "kill -TERM $$")); ok {
		t.Fatal("ExitCode(SIGTERM) reported an exit code for a signal death")
	}
	if _, ok := ExitCode(nil); ok {
		t.Fatal("ExitCode(nil) reported an exit code")
	}
}

func TestStopRequested(t *testing.T) {
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if !StopRequested(done, 0) {
		t.Fatal("StopRequested on a done context = false")
	}

	// The stop signal lands just after the child's exit was seen: systemd's
	// SIGTERM reached both, and the wrapper's handler ran second.
	late, cancelLate := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancelLate)
	if !StopRequested(late, time.Second) {
		t.Fatal("StopRequested missed a stop that arrived within the grace period")
	}

	never, cancelNever := context.WithCancel(context.Background())
	defer cancelNever()
	start := time.Now()
	if StopRequested(never, 30*time.Millisecond) {
		t.Fatal("StopRequested = true with no stop signal")
	}
	if waited := time.Since(start); waited < 30*time.Millisecond {
		t.Fatalf("StopRequested returned after %s, before the grace period", waited)
	}
}
