// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package docker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/midnight/midnight/internal/runtime"
)

// reboot applies Docker's rules for a daemon start: running containers stop,
// and the restart policy decides which containers come back.
func (f *fakeEngine) reboot() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.containers {
		if c.state == "running" {
			c.state, c.exitCode = "exited", 137
		}
		policy, restart := c.hc.RestartPolicy, false
		switch policy.Name {
		case container.RestartPolicyAlways:
			restart = true
		case container.RestartPolicyUnlessStopped:
			restart = !c.stopped
		case container.RestartPolicyOnFailure:
			restart = c.exitCode != 0 && (policy.MaximumRetryCount == 0 || c.restartCount < policy.MaximumRetryCount)
		}
		if restart && c.state == "exited" {
			c.state = "running"
		}
	}
}

func (f *fakeEngine) only(t *testing.T) *fakeContainer {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.containers) != 1 {
		t.Fatalf("containers = %d, want 1", len(f.containers))
	}
	for _, c := range f.containers {
		return c
	}
	return nil
}

func policyRequest(policy string, retries int) runtime.ScheduleRequest {
	return runtime.ScheduleRequest{
		DeploymentID: "dep_policy", InstanceID: "inst_policy", ProjectID: "prj_policy", EnvironmentID: "env_policy",
		ServiceID: "svc_policy", IdempotencyKey: "policy", RestartPolicy: policy, RestartMaxRetries: retries, Replicas: 1,
		Image: "registry.example/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
}

func TestStoppedContainersStayStoppedAfterAReboot(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		policy  string
		retries int
		want    container.RestartPolicy
	}{
		{"", 0, container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}},
		{"unless-stopped", 0, container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}},
		{"always", 0, container.RestartPolicy{Name: container.RestartPolicyAlways}},
		{"on-failure", 0, container.RestartPolicy{Name: container.RestartPolicyOnFailure}},
		{"on-failure", 3, container.RestartPolicy{Name: container.RestartPolicyOnFailure, MaximumRetryCount: 3}},
		{"no", 0, container.RestartPolicy{Name: container.RestartPolicyDisabled}},
	} {
		for _, crashed := range []bool{false, true} {
			name := test.policy
			if crashed {
				name += " after a crash that Docker gave up on"
			}
			t.Run(name, func(t *testing.T) {
				adapter, engine := newTestAdapter(t)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				_, err := adapter.Schedule(ctx, policyRequest(test.policy, test.retries))
				must(err)
				must(adapter.Start(ctx, "dep_policy", "inst_policy"))
				live := engine.only(t)
				if live.hc.RestartPolicy != test.want {
					t.Fatalf("policy of a running container = %+v, want %+v", live.hc.RestartPolicy, test.want)
				}
				if crashed {
					live.state, live.exitCode = "exited", 1
				}
				must(adapter.Stop(ctx, "dep_policy", "inst_policy", time.Second))
				engine.reboot()
				if live.state != "exited" {
					t.Fatalf("Docker started the stopped container again under %+v", live.hc.RestartPolicy)
				}
				// A restarted service has the policy its owner chose, also when
				// another worker process stopped it.
				restarted, _, err := New(ctx, adapter.cfg)
				must(err)
				must(restarted.Reconcile(ctx))
				must(restarted.Start(ctx, "dep_policy", "inst_policy"))
				if live.state != "running" || live.hc.RestartPolicy != test.want {
					t.Fatalf("restarted container is %s with %+v, want running with %+v", live.state, live.hc.RestartPolicy, test.want)
				}
			})
		}
	}
}

// A running container must not lose its protection, and a stop that cannot keep
// the container stopped must not look like a success.
func TestStopFailsWhenTheRestartPolicyCannotChange(t *testing.T) {
	ctx := context.Background()
	adapter, engine := newTestAdapter(t)
	if _, err := adapter.Schedule(ctx, policyRequest("always", 0)); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Start(ctx, "dep_policy", "inst_policy"); err != nil {
		t.Fatal(err)
	}
	engine.failPolicy = errors.New("update refused")
	if err := adapter.Stop(ctx, "dep_policy", "inst_policy", time.Second); !errors.Is(err, engine.failPolicy) {
		t.Fatalf("stop error = %v, want the refused update", err)
	}
	if engine.only(t).state != "running" || engine.stopCalls != 0 {
		t.Fatal("the container was stopped although it would come back")
	}
	engine.failPolicy, engine.failStop = nil, errors.New("stop failed")
	if err := adapter.Stop(ctx, "dep_policy", "inst_policy", time.Second); !errors.Is(err, engine.failStop) {
		t.Fatalf("stop error = %v, want the failed stop", err)
	}
	if got := engine.only(t).hc.RestartPolicy; got.Name != container.RestartPolicyUnlessStopped {
		t.Fatalf("a container that still runs has policy %+v, want one that restarts it", got)
	}
}

// Containers that an older version stopped kept their policy.
func TestReconcileKeepsOldStoppedContainersStopped(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name     string
		policy   container.RestartPolicy
		state    string
		exitCode int
		restarts int
		want     container.RestartPolicyMode
	}{
		{"always", container.RestartPolicy{Name: "always"}, "exited", 0, 0, "unless-stopped"},
		{"on-failure", container.RestartPolicy{Name: "on-failure"}, "exited", 143, 0, "unless-stopped"},
		{"on-failure with retries left", container.RestartPolicy{Name: "on-failure", MaximumRetryCount: 3}, "exited", 143, 1, "unless-stopped"},
		// Docker leaves these alone, and does not know that they were stopped.
		{"on-failure without retries left", container.RestartPolicy{Name: "on-failure", MaximumRetryCount: 3}, "exited", 1, 3, "on-failure"},
		{"on-failure after a clean exit", container.RestartPolicy{Name: "on-failure"}, "exited", 0, 0, "on-failure"},
		{"running", container.RestartPolicy{Name: "always"}, "running", 0, 0, "always"},
		{"never started", container.RestartPolicy{Name: "always"}, "created", 0, 0, "always"},
	} {
		t.Run(test.name, func(t *testing.T) {
			adapter, engine := newTestAdapter(t)
			if _, err := adapter.Schedule(ctx, policyRequest("always", 0)); err != nil {
				t.Fatal(err)
			}
			old := engine.only(t)
			delete(old.cfg.Labels, LabelRestartPolicy)
			old.hc.RestartPolicy = test.policy
			old.state, old.exitCode, old.restartCount, old.stopped = test.state, test.exitCode, test.restarts, true
			if err := adapter.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			if got := old.hc.RestartPolicy.Name; got != test.want {
				t.Fatalf("policy = %q, want %q", got, test.want)
			}
		})
	}
}

// One container that Docker refuses to change must not keep the worker down.
func TestReconcileSurvivesARefusedPolicyChange(t *testing.T) {
	ctx := context.Background()
	adapter, engine := newTestAdapter(t)
	if _, err := adapter.Schedule(ctx, policyRequest("always", 0)); err != nil {
		t.Fatal(err)
	}
	old := engine.only(t)
	delete(old.cfg.Labels, LabelRestartPolicy)
	old.state = "exited"
	engine.failPolicy = errors.New("container is marked for removal")
	if err := adapter.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
}
