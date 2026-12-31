//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package docker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	midnightnetwork "github.com/midnight/midnight/internal/network"
	"github.com/midnight/midnight/internal/runtime"
)

// TestStopChangesOnlyTheRestartPolicyAgainstDocker proves that a stop parks the
// restart policy, a start restores it, and the limits stay in force meanwhile.
func TestStopChangesOnlyTheRestartPolicyAgainstDocker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	engine, err := NewEngineClient("")
	if err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	if err := engine.Ping(ctx); err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	const image = "alpine@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	adapter := realOneOffTestAdapter(t, engine)
	adapter.SetSignatureVerifier(StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
	token := time.Now().UTC().Format("20060102150405.000000000")
	projectID, environmentID := "prj-policy-"+token, "env-policy-"+token
	t.Cleanup(func() {
		name := (midnightnetwork.ProjectNetwork{ProjectID: projectID, EnvironmentID: environmentID}).Name()
		networks, _ := engine.NetworkList(context.Background(), map[string]string{
			midnightnetwork.LabelManagedBy: midnightnetwork.LabelManagedByV,
		})
		for _, item := range networks {
			if item.Name == name {
				_ = engine.NetworkRemove(context.Background(), item.ID)
			}
		}
	})

	for _, test := range []struct {
		policy  string
		retries int
	}{{"always", 0}, {"on-failure", 3}} {
		t.Run(test.policy, func(t *testing.T) {
			deploymentID, instanceID := "dep-"+test.policy+"-"+token, "inst-"+test.policy+"-"+token
			if _, err := adapter.Schedule(ctx, runtime.ScheduleRequest{
				DeploymentID: deploymentID, InstanceID: instanceID, ProjectID: projectID, EnvironmentID: environmentID,
				ServiceID: "svc-" + test.policy, IdempotencyKey: deploymentID, Image: image, Replicas: 1,
				RestartPolicy: test.policy, RestartMaxRetries: test.retries,
				CPULimitMillicores: 500, MemoryLimitBytes: 64 << 20,
				// The limits are read after the stop has changed the policy.
				StartCommand: `echo ready; trap 'cat /sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max; exit 3' TERM; while :; do sleep 0.1; done`,
			}); err != nil {
				t.Fatal(err)
			}
			containerID := adapter.records[instanceKey(deploymentID, instanceID)].containerID
			t.Cleanup(func() { _ = engine.ContainerRemove(context.Background(), containerID, true) })
			original := container.RestartPolicy{Name: container.RestartPolicyMode(test.policy), MaximumRetryCount: test.retries}
			expect := func(when string, running bool, want container.RestartPolicy) {
				t.Helper()
				got, err := engine.ContainerInspect(ctx, containerID)
				if err != nil {
					t.Fatal(err)
				}
				if got.State.Running != running || got.HostConfig.RestartPolicy != want {
					t.Fatalf("%s: running=%t policy=%+v, want %t %+v", when, got.State.Running, got.HostConfig.RestartPolicy, running, want)
				}
				if got.HostConfig.CPUQuota != 50_000 || got.HostConfig.Memory != 64<<20 {
					t.Fatalf("%s: limits = %d/%d", when, got.HostConfig.CPUQuota, got.HostConfig.Memory)
				}
			}
			logs := func() string {
				t.Helper()
				lines, err := engine.(LogEngineClient).ContainerLogTail(ctx, containerID, 10)
				if err != nil {
					t.Fatal(err)
				}
				return strings.Join(lines, "\n")
			}
			if err := adapter.Start(ctx, deploymentID, instanceID); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(20 * time.Second); !strings.Contains(logs(), "ready"); time.Sleep(100 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the container did not start")
				}
			}
			expect("after the start", true, original)
			if err := adapter.Stop(ctx, deploymentID, instanceID, 10*time.Second); err != nil {
				t.Fatal(err)
			}
			expect("after the stop", false, container.RestartPolicy{Name: container.RestartPolicyUnlessStopped})
			if got := logs(); !strings.Contains(got, "50000 100000") || !strings.Contains(got, "67108864") {
				t.Fatalf("limits inside the container during the stop:\n%s", got)
			}
			if err := adapter.Start(ctx, deploymentID, instanceID); err != nil {
				t.Fatal(err)
			}
			expect("after the restart", true, original)
		})
	}
}
