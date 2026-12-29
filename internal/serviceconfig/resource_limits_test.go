// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package serviceconfig

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidateResourceLimits(t *testing.T) {
	for _, test := range []struct {
		name     string
		cpu      int
		memory   int
		rejected string
	}{
		{name: "no limits"},
		{name: "smallest limits", cpu: MinCPULimitMillicores, memory: MinMemoryLimitMiB},
		{name: "largest limits", cpu: MaxCPULimitMillicores, memory: MaxMemoryLimitMiB},
		{name: "cpu only", cpu: 500},
		{name: "memory only", memory: 512},
		{name: "cpu below runtime minimum", cpu: MinCPULimitMillicores - 1, rejected: "cpu_limit_millicores"},
		{name: "cpu above maximum", cpu: MaxCPULimitMillicores + 1, rejected: "cpu_limit_millicores"},
		{name: "negative cpu", cpu: -1, rejected: "cpu_limit_millicores"},
		{name: "memory below runtime minimum", memory: MinMemoryLimitMiB - 1, rejected: "memory_limit_mib"},
		{name: "memory above maximum", memory: MaxMemoryLimitMiB + 1, rejected: "memory_limit_mib"},
		{name: "negative memory", memory: -1, rejected: "memory_limit_mib"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := Default("prj_1", "svc_1", "env_1")
			cfg.CPULimitMillicores, cfg.MemoryLimitMiB = test.cpu, test.memory
			err := Validate(cfg)
			if test.rejected == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want accepted", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), test.rejected) {
				t.Fatalf("Validate() = %v, want ErrInvalid naming %s", err, test.rejected)
			}
		})
	}
}

func TestMemoryLimitBytes(t *testing.T) {
	if got := MemoryLimitBytes(Config{}); got != 0 {
		t.Fatalf("no limit = %d bytes, want 0", got)
	}
	if got := MemoryLimitBytes(Config{MemoryLimitMiB: 512}); got != 512*1024*1024 {
		t.Fatalf("512 MiB = %d bytes", got)
	}
	if got := MemoryLimitBytes(Config{MemoryLimitMiB: MaxMemoryLimitMiB}); got != 1<<40 {
		t.Fatalf("largest limit = %d bytes, want 1 TiB", got)
	}
}

// The JSON and digest below were produced by the code that preceded resource
// limits. Snapshots are verified by hashing the decoded config again, so a
// digest that changes here would make every existing deployment unreadable.
func TestSnapshotDigestIsUnchangedForConfigsWithoutLimits(t *testing.T) {
	const (
		legacyJSON   = `{"project_id":"prj_1","service_id":"svc_1","environment_id":"env_1","version":3,"root_directory":"","builder":"auto","dockerfile_path":"Dockerfile","build_command":"","start_command":"","predeploy_command":"","target_port":8080,"health_kind":"tcp","health_path":"/","health_port":0,"health_timeout":300000000000,"health_interval":1000000000,"restart_policy":"unless-stopped","restart_retries":0,"replicas":1,"overlap_enabled":true,"drain_grace":30000000000,"runtime_kind":"service","cron_schedule":"","cron_timeout":600000000000,"cron_max_attempts":1,"cron_retry_delay":60000000000,"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}`
		legacyDigest = "384a23b47be86e21bc6bf2e37c3e5e7bb45af107d8caf48d3b6ad4750224092d"
	)
	var cfg Config
	if err := json.Unmarshal([]byte(legacyJSON), &cfg); err != nil {
		t.Fatal(err)
	}
	encoded, _, digest, err := snapshotPayload(cfg, []VariableVersionRef{})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacyJSON || digest != legacyDigest {
		t.Fatalf("legacy snapshot digest = %s, want %s\nencoded = %s", digest, legacyDigest, encoded)
	}

	cfg.CPULimitMillicores, cfg.MemoryLimitMiB = 500, 256
	limited, _, limitedDigest, err := snapshotPayload(cfg, []VariableVersionRef{})
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	if err := json.Unmarshal(limited, &decoded); err != nil {
		t.Fatal(err)
	}
	if limitedDigest == legacyDigest || decoded.CPULimitMillicores != 500 || decoded.MemoryLimitMiB != 256 {
		t.Fatalf("limits were not captured: digest=%s decoded=%+v", limitedDigest, decoded)
	}
}
