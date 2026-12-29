// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package docker

import (
	"context"
	"reflect"
	"testing"

	"github.com/moby/moby/api/types/container"
	dockernetwork "github.com/moby/moby/api/types/network"

	"github.com/midnight/midnight/internal/runtime"
)

func TestScheduleAppliesCommandPortAndRestartPolicy(t *testing.T) {
	adapter, engine := newTestAdapter(t)
	req := runtime.ScheduleRequest{
		DeploymentID:      "dep_config",
		InstanceID:        "inst_config",
		ProjectID:         "prj_config",
		EnvironmentID:     "env_config",
		ServiceID:         "svc_config",
		Image:             "registry.example/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		IdempotencyKey:    "config",
		StartCommand:      "bin/server --production",
		TargetPort:        9090,
		RestartPolicy:     "on-failure",
		RestartMaxRetries: 6,
		Replicas:          1,
	}
	if _, err := adapter.Schedule(context.Background(), req); err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	var cfg *container.Config
	var hostConfig *container.HostConfig
	for _, item := range engine.containers {
		cfg, hostConfig = item.cfg, item.hc
	}
	if cfg == nil || hostConfig == nil {
		t.Fatal("container config was not recorded")
	}
	if !reflect.DeepEqual([]string(cfg.Entrypoint), []string{"/bin/sh", "-lc"}) ||
		!reflect.DeepEqual([]string(cfg.Cmd), []string{"bin/server --production"}) {
		t.Fatalf("entrypoint/cmd = %v / %v", cfg.Entrypoint, cfg.Cmd)
	}
	if !hasEnvValue(cfg.Env, "PORT=9090") {
		t.Fatalf("env = %v, want PORT=9090", cfg.Env)
	}
	if _, exists := cfg.ExposedPorts[dockernetwork.MustParsePort("9090/tcp")]; !exists {
		t.Fatalf("exposed ports = %v, want 9090/tcp", cfg.ExposedPorts)
	}
	if hostConfig.RestartPolicy.Name != container.RestartPolicyOnFailure ||
		hostConfig.RestartPolicy.MaximumRetryCount != 6 {
		t.Fatalf("restart policy = %+v", hostConfig.RestartPolicy)
	}
}

func TestScheduleAppliesResourceLimits(t *testing.T) {
	for _, test := range []struct {
		name                                 string
		cpu                                  int
		memory                               int64
		wantPeriod, wantQuota, wantMem, swap int64
	}{
		{name: "no limits leave the container uncapped"},
		{name: "half a core and 512 MiB", cpu: 500, memory: 512 << 20, wantPeriod: 100_000, wantQuota: 50_000, wantMem: 512 << 20, swap: 512 << 20},
		{name: "smallest cpu limit meets Docker's 1ms quota minimum", cpu: 10, wantPeriod: 100_000, wantQuota: 1_000},
		{name: "memory alone does not throttle cpu", memory: 64 << 20, wantMem: 64 << 20, swap: 64 << 20},
	} {
		t.Run(test.name, func(t *testing.T) {
			adapter, engine := newTestAdapter(t)
			if _, err := adapter.Schedule(context.Background(), runtime.ScheduleRequest{
				DeploymentID: "dep_limits", InstanceID: "inst_limits", ProjectID: "prj_limits",
				EnvironmentID: "env_limits", ServiceID: "svc_limits", IdempotencyKey: "limits", Replicas: 1,
				Image:              "registry.example/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				CPULimitMillicores: test.cpu, MemoryLimitBytes: test.memory,
			}); err != nil {
				t.Fatalf("Schedule: %v", err)
			}
			engine.mu.Lock()
			defer engine.mu.Unlock()
			if len(engine.containers) != 1 {
				t.Fatalf("containers = %d, want 1", len(engine.containers))
			}
			for _, item := range engine.containers {
				got := item.hc.Resources
				if got.CPUPeriod != test.wantPeriod || got.CPUQuota != test.wantQuota ||
					got.Memory != test.wantMem || got.MemorySwap != test.swap {
					t.Fatalf("period/quota/memory/swap = %d/%d/%d/%d, want %d/%d/%d/%d",
						got.CPUPeriod, got.CPUQuota, got.Memory, got.MemorySwap,
						test.wantPeriod, test.wantQuota, test.wantMem, test.swap)
				}
				if got.NanoCPUs != 0 {
					t.Fatalf("NanoCPUs = %d; Docker rejects it above the host core count", got.NanoCPUs)
				}
				if got.PidsLimit == nil || *got.PidsLimit != DefaultPidsLimit {
					t.Fatalf("pids limit = %v, want hardened default kept", got.PidsLimit)
				}
			}
		})
	}
}

func TestScheduleRejectsNegativeResourceLimits(t *testing.T) {
	for _, limits := range []runtime.ScheduleRequest{{CPULimitMillicores: -1}, {MemoryLimitBytes: -1}} {
		adapter, engine := newTestAdapter(t)
		limits.DeploymentID, limits.InstanceID, limits.ServiceID = "dep", "inst", "svc"
		limits.Image = "registry.example/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		limits.Replicas = 1
		if _, err := adapter.Schedule(context.Background(), limits); err == nil {
			t.Fatalf("Schedule(%d, %d) accepted a negative limit", limits.CPULimitMillicores, limits.MemoryLimitBytes)
		}
		if len(engine.containers) != 0 {
			t.Fatal("a rejected limit still created a container")
		}
	}
}

func hasEnvValue(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
