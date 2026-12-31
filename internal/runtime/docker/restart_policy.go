// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package docker

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"
)

// Docker applies restart policies again when it starts, for example after a
// reboot. "always" then also starts containers that were stopped on purpose, and
// "on-failure" those whose process ended with an error while stopping. A
// replaced container would come back next to its successor and write to the same
// volume. Only "unless-stopped" respects a stop, and only for a container that
// ran when it was stopped.
//
// So a stopped container gets a policy that keeps it stopped, and a label holds
// the policy it was created with for the next start.

// parkedPolicy returns the policy that keeps a container stopped after it was
// told to stop, and false when its current policy already does.
func parkedPolicy(c container.InspectResponse) (container.RestartPolicy, bool) {
	if c.HostConfig == nil || c.State == nil {
		return container.RestartPolicy{}, false
	}
	current := c.HostConfig.RestartPolicy
	running := c.State.Running || c.State.Restarting
	if !running && createdPolicy(c) != nil {
		parked := container.RestartPolicy{Name: container.RestartPolicyDisabled}
		return parked, !current.IsNone()
	}
	// While the container runs, "unless-stopped" still restarts it after a
	// crash, so a stop that fails leaves it protected.
	parked := container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}
	switch {
	case current.IsAlways():
		return parked, true
	case current.IsOnFailure():
		retriesLeft := current.MaximumRetryCount == 0 || c.RestartCount < current.MaximumRetryCount
		return parked, running || (c.State.ExitCode != 0 && retriesLeft)
	}
	return container.RestartPolicy{}, false
}

// parkRestartPolicy keeps a container stopped that is about to be stopped.
func (a *Adapter) parkRestartPolicy(ctx context.Context, containerID string) error {
	inspect, err := a.client.ContainerInspect(ctx, containerID)
	if err != nil {
		return fmt.Errorf("container inspect before stop: %w", err)
	}
	policy, change := parkedPolicy(inspect)
	if !change {
		return nil
	}
	if err := a.client.ContainerSetRestartPolicy(ctx, containerID, policy); err != nil {
		return fmt.Errorf("container restart policy: %w", err)
	}
	return nil
}

// restoreRestartPolicy gives a container that is about to start the policy it
// was created with. A container of an older version has no record of it and
// keeps "unless-stopped".
func (a *Adapter) restoreRestartPolicy(ctx context.Context, containerID string) error {
	inspect, err := a.client.ContainerInspect(ctx, containerID)
	if err != nil {
		return fmt.Errorf("container inspect before start: %w", err)
	}
	created := createdPolicy(inspect)
	if created == nil || inspect.HostConfig == nil || inspect.HostConfig.RestartPolicy == *created {
		return nil
	}
	if err := a.client.ContainerSetRestartPolicy(ctx, containerID, *created); err != nil {
		return fmt.Errorf("container restart policy: %w", err)
	}
	return nil
}

// parkOldContainers does for containers stopped by an older version what Stop
// does now. It is best effort: a container that Docker refuses to change must
// not keep the worker from starting.
func (a *Adapter) parkOldContainers(ctx context.Context, containers map[string]container.Summary) {
	for _, summary := range containers {
		if summary.State != container.StateExited || summary.Labels[LabelRestartPolicy] != "" {
			continue
		}
		_ = a.parkRestartPolicy(ctx, summary.ID)
	}
}

func createdPolicy(c container.InspectResponse) *container.RestartPolicy {
	if c.Config == nil {
		return nil
	}
	name, retries, _ := strings.Cut(c.Config.Labels[LabelRestartPolicy], ":")
	if name == "" {
		return nil
	}
	policy := container.RestartPolicy{Name: container.RestartPolicyMode(name)}
	policy.MaximumRetryCount, _ = strconv.Atoi(retries)
	return &policy
}

// restartPolicyLabel writes a policy the way the docker command line does.
func restartPolicyLabel(policy container.RestartPolicy) string {
	if policy.MaximumRetryCount > 0 {
		return fmt.Sprintf("%s:%d", policy.Name, policy.MaximumRetryCount)
	}
	return string(policy.Name)
}
