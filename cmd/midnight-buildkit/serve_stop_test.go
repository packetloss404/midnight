//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/build"
)

// fakeBuildkitd writes an executable stand-in for buildkitd that runs body. Like
// the real buildkitd it ignores its flags. The body calls ready, which records
// its PID, once its signal trap is set: a signal before that just kills it.
func fakeBuildkitd(t *testing.T, body string) (path, dir string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "buildkitd")
	script := "#!/bin/sh\nready() { echo $$ > " + filepath.Join(dir, "pid") + "; }\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

// Real buildkitd exits 1 after a clean SIGTERM shutdown ("got 1
// SIGTERM/SIGINTs, forcing shutdown").
const buildkitdLike = `trap 'touch "$(dirname "$0")/got-term"; exit 1' TERM
ready
while :; do sleep 0.05; done`

func startFake(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func waitForPID(t *testing.T, dir string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fake buildkitd never became ready")
	return 0
}

// The wrapper's stop sends SIGTERM, not SIGKILL, and buildkitd's normal
// exit 1 after it is a clean stop.
func TestSuperviseBuildkitdStopsWithSIGTERM(t *testing.T) {
	path, dir := fakeBuildkitd(t, buildkitdLike)
	cmd := startFake(t, path)
	waitForPID(t, dir)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := superviseBuildkitd(ctx, cmd, 5*time.Second); err != nil {
		t.Fatalf("superviseBuildkitd() = %v, want nil for a stop", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "got-term")); err != nil {
		t.Fatal("buildkitd never saw SIGTERM; it was killed instead of stopped")
	}
}

// systemd signals buildkitd directly, so it can be gone before the wrapper's
// own stop signal is handled. That is still a clean stop.
func TestSuperviseBuildkitdTreatsSystemdStopAsClean(t *testing.T) {
	path, dir := fakeBuildkitd(t, buildkitdLike)
	cmd := startFake(t, path)
	pid := waitForPID(t, dir)

	ctx, cancel := context.WithCancel(context.Background())
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	if err := superviseBuildkitd(ctx, cmd, 5*time.Second); err != nil {
		t.Fatalf("superviseBuildkitd() = %v, want nil for a systemd stop", err)
	}
}

func TestSuperviseBuildkitdKillsAfterStopGrace(t *testing.T) {
	path, dir := fakeBuildkitd(t, `trap '' TERM
ready
while :; do sleep 0.05; done`)
	cmd := startFake(t, path)
	waitForPID(t, dir)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := superviseBuildkitd(ctx, cmd, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not exit") {
		t.Fatalf("superviseBuildkitd() = %v, want a stop-timeout error", err)
	}
}

func TestSuperviseBuildkitdReportsCrash(t *testing.T) {
	path, _ := fakeBuildkitd(t, `exit 3`)
	cmd := startFake(t, path)

	err := superviseBuildkitd(context.Background(), cmd, time.Second)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("superviseBuildkitd() = %v, want the crash reported", err)
	}
}

// End to end through runServe: before this fix, exec.CommandContext SIGKILLed
// buildkitd on stop and serve exited 1 with "signal: killed".
func TestRunServeStopsBuildkitdCleanly(t *testing.T) {
	oldExec := execCommandOutput
	t.Cleanup(func() { execCommandOutput = oldExec })
	execCommandOutput = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("buildkitd github.com/moby/buildkit " + build.RequiredBuildKitVersion + " deadbeef\n"), nil
	}
	path, dir := fakeBuildkitd(t, buildkitdLike)
	devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { devnull.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		waitForPID(t, dir)
		cancel()
	}()
	args := []string{"--buildkitd", path, "--addr", "unix://" + filepath.Join(dir, "s.sock"), "--root", filepath.Join(dir, "root")}
	if err := runServe(ctx, args, devnull, devnull); err != nil {
		t.Fatalf("runServe() = %v, want nil for a stop", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "got-term")); err != nil {
		t.Fatal("buildkitd never saw SIGTERM")
	}
}
