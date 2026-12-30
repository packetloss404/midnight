//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	midnightnetwork "github.com/midnight/midnight/internal/network"
	"github.com/midnight/midnight/internal/runtime"
)

// TestResourceLimitsAgainstDocker proves the kernel enforces the limits: it
// reads them from inside the container's own cgroup, starts a container whose
// CPU limit exceeds the host, and lets one run past its memory limit.
func TestResourceLimitsAgainstDocker(t *testing.T) {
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
	const image = "alpine@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	adapter := realOneOffTestAdapter(t, engine)
	adapter.SetSignatureVerifier(StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
	token := time.Now().UTC().Format("20060102150405.000000000")
	projectID, environmentID := "prj-limits-"+token, "env-limits-"+token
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

	for i, test := range []struct {
		name     string
		cpu      int
		memory   int64
		command  string
		wantExit int
		wantOOM  bool
	}{
		{
			name: "cgroup carries both limits", cpu: 500, memory: 64 << 20,
			command: `if [ -f /sys/fs/cgroup/cpu.max ]; then
				test "$(cat /sys/fs/cgroup/cpu.max)" = "50000 100000" && test "$(cat /sys/fs/cgroup/memory.max)" = 67108864
			else
				test "$(cat /sys/fs/cgroup/cpu/cpu.cfs_quota_us)" = 50000 && test "$(cat /sys/fs/cgroup/memory/memory.limit_in_bytes)" = 67108864
			fi`,
		},
		{name: "cpu limit above the host core count still starts", cpu: 1_024_000, command: "true"},
		{
			// The shell outlives the killed process for a moment. containerd
			// watches for OOM kills only until the container's cgroup is gone, so
			// Docker can miss one that ends the main process.
			name: "exceeding the memory limit kills the process", memory: 32 << 20,
			command:  "tail /dev/zero; code=$?; sleep 2; exit $code",
			wantExit: 137, wantOOM: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", token, i)))
			result, err := adapter.RunOneOff(ctx, runtime.OneOffRequest{
				ScheduleRequest: runtime.ScheduleRequest{
					DeploymentID: fmt.Sprintf("dep-limits-%s-%d", token, i), InstanceID: fmt.Sprintf("inst-limits-%s-%d", token, i),
					ProjectID: projectID, EnvironmentID: environmentID, ServiceID: "svc-limits", Image: image,
					CPULimitMillicores: test.cpu, MemoryLimitBytes: test.memory,
				},
				Command: test.command, SpecSHA256: hex.EncodeToString(sum[:]),
				Timeout: 30 * time.Second, Deadline: time.Now().UTC().Add(30 * time.Second),
			})
			if result.ContainerID != "" {
				t.Cleanup(func() { _ = engine.ContainerRemove(context.Background(), result.ContainerID, true) })
			}
			if err != nil {
				t.Fatalf("RunOneOff: %v", err)
			}
			if result.TimedOut || result.ExitCode != test.wantExit {
				t.Fatalf("result = %+v, want exit %d", result, test.wantExit)
			}
			inspect, err := engine.ContainerInspect(ctx, result.ContainerID)
			if err != nil || inspect.State == nil || inspect.HostConfig == nil {
				t.Fatalf("inspect: %v", err)
			}
			if inspect.State.OOMKilled != test.wantOOM {
				t.Fatalf("OOMKilled = %t, want %t", inspect.State.OOMKilled, test.wantOOM)
			}
			if inspect.HostConfig.Memory != test.memory || inspect.HostConfig.MemorySwap != test.memory {
				t.Fatalf("memory/swap = %d/%d, want both %d so swap cannot extend the limit",
					inspect.HostConfig.Memory, inspect.HostConfig.MemorySwap, test.memory)
			}
		})
	}
}
