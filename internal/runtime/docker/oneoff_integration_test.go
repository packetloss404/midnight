//go:build integration

package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	midnightnetwork "github.com/midnight/midnight/internal/network"
	"github.com/midnight/midnight/internal/runtime"
)

func TestRunOneOffAgainstDockerSurvivesAdapterRestartWithoutRerun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	engine, err := NewEngineClient("")
	if err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	if err := engine.Ping(ctx); err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	// Docker Desktop intentionally differs from Midnight's production daemon
	// baseline (live-restore/no-new-privileges). This integration test builds
	// the adapter internals directly so it exercises the real Engine one-off
	// protocol without weakening New's production admission gate.
	adapter := realOneOffTestAdapter(t, engine)
	const image = "alpine@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	adapter.SetSignatureVerifier(StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
	token := time.Now().UTC().Format("20060102150405.000000000")
	sum := sha256.Sum256([]byte(token))
	spec := hex.EncodeToString(sum[:])
	projectID, environmentID := "prj-predeploy-"+token, "env-predeploy-"+token
	request := runtime.OneOffRequest{
		ScheduleRequest: runtime.ScheduleRequest{
			DeploymentID: "dep-predeploy-" + token,
			InstanceID:   "inst-predeploy-" + token,
			ProjectID:    projectID, EnvironmentID: environmentID, ServiceID: "svc-predeploy",
			Image: image, Env: []string{"PROOF=immutable"},
		},
		Command:    "test \"$PROOF\" = immutable",
		SpecSHA256: spec,
		Timeout:    30 * time.Second,
		Deadline:   time.Now().UTC().Add(30 * time.Second),
	}
	first, err := adapter.RunOneOff(ctx, request)
	if err != nil {
		t.Fatalf("first RunOneOff: %v", err)
	}
	if first.ExitCode != 0 || first.TimedOut {
		t.Fatalf("first result = %+v", first)
	}
	t.Cleanup(func() {
		_ = engine.ContainerRemove(context.Background(), first.ContainerID, true)
		networkName := (midnightnetwork.ProjectNetwork{
			ProjectID: projectID, EnvironmentID: environmentID,
		}).Name()
		networks, _ := engine.NetworkList(context.Background(), map[string]string{
			midnightnetwork.LabelManagedBy: midnightnetwork.LabelManagedByV,
		})
		for _, item := range networks {
			if item.Name == networkName {
				_ = engine.NetworkRemove(context.Background(), item.ID)
			}
		}
	})
	before, err := engine.ContainerInspect(ctx, first.ContainerID)
	if err != nil || before.State == nil {
		t.Fatalf("inspect first: %+v, %v", before.State, err)
	}

	// A fresh adapter models a worker restart after the command completed but
	// before the durable success write. It must inspect, not start, the
	// retained deterministic container.
	restarted := realOneOffTestAdapter(t, engine)
	restarted.SetSignatureVerifier(StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
	second, err := restarted.RunOneOff(ctx, request)
	if err != nil {
		t.Fatalf("retry RunOneOff: %v", err)
	}
	after, err := engine.ContainerInspect(ctx, first.ContainerID)
	if err != nil || after.State == nil {
		t.Fatalf("inspect retry: %+v, %v", after.State, err)
	}
	if second.ContainerID != first.ContainerID || second.ExitCode != 0 ||
		after.State.StartedAt != before.State.StartedAt ||
		after.State.FinishedAt != before.State.FinishedAt {
		t.Fatalf("one-off reran across adapter restart: first=%+v second=%+v before=%+v after=%+v",
			first, second, before.State, after.State)
	}
}

func realOneOffTestAdapter(t *testing.T, engine EngineClient) *Adapter {
	t.Helper()
	provisioner, err := midnightnetwork.NewDockerProvisioner(engineNetworkClient{client: engine})
	if err != nil {
		t.Fatalf("network provisioner: %v", err)
	}
	return &Adapter{
		cfg: Config{
			AgentID: "agent-predeploy-test", HostID: "host-predeploy-test", Engine: engine,
		},
		client: engine, provisioner: provisioner,
		records: make(map[string]*record), networks: make(map[string]runtime.NetworkPolicy),
		now: func() time.Time { return time.Now().UTC() },
	}
}

func TestStopOneOffAgainstDocker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	engine, err := NewEngineClient("")
	if err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	if err := engine.Ping(ctx); err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	adapter := realOneOffTestAdapter(t, engine)
	const image = "alpine@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	adapter.SetSignatureVerifier(StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
	token := time.Now().UTC().Format("20060102150405.000000000")
	sum := sha256.Sum256([]byte("stop" + token))
	projectID, environmentID := "prj-stop-"+token, "env-stop-"+token
	request := runtime.OneOffRequest{
		WorkloadKind: WorkloadKindCron,
		ScheduleRequest: runtime.ScheduleRequest{
			DeploymentID: "dep-stop-" + token, InstanceID: "run-stop-" + token,
			ProjectID: projectID, EnvironmentID: environmentID, ServiceID: "svc-stop", Image: image,
		},
		Command:    "trap 'exit 7' TERM; while :; do sleep 0.1; done",
		SpecSHA256: hex.EncodeToString(sum[:]),
		Timeout:    50 * time.Second,
		Deadline:   time.Now().UTC().Add(50 * time.Second),
	}
	name := oneOffContainerName(request)
	t.Cleanup(func() {
		_ = engine.ContainerRemove(context.Background(), name, true)
		network := midnightnetwork.ProjectNetwork{ProjectID: projectID, EnvironmentID: environmentID}.Name()
		networks, _ := engine.NetworkList(context.Background(), map[string]string{
			midnightnetwork.LabelManagedBy: midnightnetwork.LabelManagedByV,
		})
		for _, item := range networks {
			if item.Name == network {
				_ = engine.NetworkRemove(context.Background(), item.ID)
			}
		}
	})
	// A stop between create and start leaves nothing that could be started.
	request.ConfirmStart = func(context.Context) error {
		stop, err := adapter.StopOneOff(ctx, request, time.Second)
		if err != nil || stop != (runtime.OneOffStop{}) {
			t.Errorf("stop of a created container = %+v, %v", stop, err)
		}
		return nil
	}
	if _, err := adapter.RunOneOff(ctx, request); err == nil {
		t.Fatal("a container was started after its stop")
	}
	if _, err := engine.ContainerInspect(ctx, name); !isNotFound(err) {
		t.Fatalf("inspect after the stop = %v, want no container", err)
	}
	request.ConfirmStart = nil

	observed, loseObserver := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = adapter.RunOneOff(observed, request)
	}()
	for {
		inspect, err := engine.ContainerInspect(ctx, name)
		if err == nil && inspect.State != nil && inspect.State.Running {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("the container never ran: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Give the shell time to install its trap.
	time.Sleep(500 * time.Millisecond)
	loseObserver()
	<-done
	inspect, err := engine.ContainerInspect(ctx, name)
	if err != nil || inspect.State == nil || !inspect.State.Running {
		t.Fatalf("losing the observer ended the container: %+v, %v", inspect.State, err)
	}

	stop, err := adapter.StopOneOff(ctx, request, 10*time.Second)
	if err != nil || !stop.Interrupted || stop.ExitCode == nil || *stop.ExitCode != 7 {
		t.Fatalf("stop = %+v, %v; want an interrupted run with exit code 7", stop, err)
	}
	inspect, err = engine.ContainerInspect(ctx, name)
	if err != nil || inspect.State == nil || inspect.State.Running {
		t.Fatalf("container after the stop: %+v, %v", inspect.State, err)
	}
}
