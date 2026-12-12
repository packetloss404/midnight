//go:build unix

package registry

import (
	"context"
	"os/exec"
	"testing"
)

// realExit returns the wait error of a shell that ends itself with the given
// kill(1) signal, a real *exec.ExitError carrying that signal.
func realExit(t *testing.T, signal string) error {
	t.Helper()
	err := exec.Command("sh", "-c", "kill -"+signal+" $$").Run()
	if err == nil {
		t.Fatalf("sh did not die from SIG%s", signal)
	}
	return err
}

// Under systemd the whole cgroup gets SIGTERM at once, so the registry has
// usually exited before Stop signals it. That is still a clean stop.
func TestEmbeddedRegistryStopAfterSystemdSIGTERMIsClean(t *testing.T) {
	config := writeRegistryTestConfig(t)
	process := newRegistryTestProcess()
	embedded := &EmbeddedRegistry{ConfigPath: config, Runner: registryTestRunner{process: process}}
	if err := embedded.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	process.exit(realExit(t, "TERM"))
	<-embedded.Done()

	if err := embedded.Stop(); err != nil {
		t.Fatalf("Stop() after the registry died from SIGTERM = %v, want nil", err)
	}
}

// A registry that was killed, not stopped, is still reported.
func TestEmbeddedRegistryStopAfterSIGKILLReportsIt(t *testing.T) {
	config := writeRegistryTestConfig(t)
	process := newRegistryTestProcess()
	embedded := &EmbeddedRegistry{ConfigPath: config, Runner: registryTestRunner{process: process}}
	if err := embedded.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	process.exit(realExit(t, "KILL"))
	<-embedded.Done()

	if err := embedded.Stop(); err == nil {
		t.Fatal("Stop() after the registry was SIGKILLed = nil, want the kill reported")
	}
}
