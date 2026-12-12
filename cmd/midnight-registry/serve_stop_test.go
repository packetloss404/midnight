//go:build unix

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func stubRegistryVersion(t *testing.T) {
	t.Helper()
	oldExec := execCommandOutput
	oldNew := newRegistryProcess
	t.Cleanup(func() {
		execCommandOutput = oldExec
		newRegistryProcess = oldNew
	})
	execCommandOutput = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("registry github.com/distribution/distribution/v3 v3.0.0 deadbeef\n"), nil
	}
}

func sigtermExit(t *testing.T) error {
	t.Helper()
	err := exec.Command("sh", "-c", "kill -TERM $$").Run()
	if err == nil {
		t.Fatal("sh did not die from SIGTERM")
	}
	return err
}

var serveArgs = []string{"--registry", "/opt/registry", "--config", "/etc/midnight/registry.yml"}

// systemd's SIGTERM reaches the registry first and the wrapper's own stop
// signal lands a moment later: the stop is clean, so serve exits 0.
func TestRunServeTreatsSystemdStopAsClean(t *testing.T) {
	stubRegistryVersion(t)
	process := &registryProcessTestDouble{done: make(chan struct{}), waitErr: sigtermExit(t)}
	close(process.done)
	newRegistryProcess = func(string, string) registryProcess { return process }

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := runServe(ctx, serveArgs); err != nil {
		t.Fatalf("runServe() = %v, want nil for a stop", err)
	}
}

// The same SIGTERM death with no stop request is someone killing the
// registry, and is still reported.
func TestRunServeReportsSIGTERMWithoutStop(t *testing.T) {
	stubRegistryVersion(t)
	process := &registryProcessTestDouble{done: make(chan struct{}), waitErr: sigtermExit(t)}
	close(process.done)
	newRegistryProcess = func(string, string) registryProcess { return process }

	err := runServe(context.Background(), serveArgs)
	if err == nil || !strings.Contains(err.Error(), "registry subprocess exited") {
		t.Fatalf("runServe() = %v, want the child exit reported", err)
	}
}
