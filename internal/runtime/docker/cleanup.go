// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package docker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/midnight/midnight/internal/failurecodes"
	"github.com/midnight/midnight/internal/runtime"
)

// ManagedContainers lists every Midnight-owned container on the host,
// one-off workloads included. It reads Docker rather than the adapter's
// records, which only track application instances.
func (a *Adapter) ManagedContainers(ctx context.Context) ([]runtime.ManagedContainer, error) {
	if a == nil || a.client == nil {
		return nil, newError(failurecodes.AgentRuntimeUnavailable, "Docker runtime is unavailable", "")
	}
	live, err := a.client.ContainerList(ctx, map[string]string{LabelManagedBy: LabelManagedByV})
	if err != nil {
		return nil, newError(failurecodes.AgentRuntimeUnavailable, "docker container list failed", err.Error())
	}
	out := make([]runtime.ManagedContainer, 0, len(live))
	for _, item := range live {
		out = append(out, runtime.ManagedContainer{
			ContainerID:  item.ID,
			DeploymentID: strings.TrimSpace(item.Labels[LabelDeployment]),
			InstanceID:   strings.TrimSpace(item.Labels[LabelInstance]),
			WorkloadKind: strings.TrimSpace(item.Labels[LabelWorkloadKind]),
			Stopped:      isStoppedState(item.State),
			CreatedAt:    time.Unix(item.Created, 0).UTC(),
		})
	}
	return out, nil
}

// ContainerStoppedAt returns when a container stopped. The second result is
// false when it is not stopped or no longer exists. A container that was
// created but never started counts from its creation.
func (a *Adapter) ContainerStoppedAt(ctx context.Context, containerID string) (time.Time, bool, error) {
	inspect, err := a.client.ContainerInspect(ctx, containerID)
	if isNotFound(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, newError(failurecodes.AgentRuntimeUnavailable, "docker container inspect failed", err.Error())
	}
	if inspect.State == nil || inspect.State.Running || !isStoppedState(inspect.State.Status) {
		return time.Time{}, false, nil
	}
	// Docker reports year 1 as the finish time of a container that never ran.
	if at, err := time.Parse(time.RFC3339Nano, inspect.State.FinishedAt); err == nil && at.Year() > 1 {
		return at.UTC(), true, nil
	}
	at, err := time.Parse(time.RFC3339Nano, inspect.Created)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("container %s has no usable stop time", containerID)
	}
	return at.UTC(), true, nil
}

// RemoveStoppedContainer removes a container without force, so Docker itself
// refuses one that is running. Named and anonymous volumes stay on disk, as
// they do for the remove action.
func (a *Adapter) RemoveStoppedContainer(ctx context.Context, containerID string) error {
	if err := a.client.ContainerRemove(ctx, containerID, false); err != nil && !isNotFound(err) {
		return fmt.Errorf("container remove: %w", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, rec := range a.records {
		if rec.containerID == containerID {
			delete(a.records, key)
		}
	}
	return nil
}

func isStoppedState(state container.ContainerState) bool {
	switch strings.ToLower(strings.TrimSpace(string(state))) {
	case "exited", "created", "dead":
		return true
	default:
		return false
	}
}
