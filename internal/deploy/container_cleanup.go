// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/runtime"
)

const (
	// DefaultContainerRetention is how long a stopped container of a finished
	// deployment or cron run stays on the host. Midnight itself needs it only
	// until its logs are read; the wait is for people who want files that were
	// written inside the container instead of to a volume.
	DefaultContainerRetention = 7 * 24 * time.Hour

	containerCleanupInterval = time.Minute
	// stillRunningReportAfter is longer than the maximum drain grace of one
	// hour, so a deployment that is still draining is not reported.
	stillRunningReportAfter = 2 * time.Hour
)

// ContainerCleanupRuntime is the host side of the cleanup.
type ContainerCleanupRuntime interface {
	ManagedContainers(context.Context) ([]runtime.ManagedContainer, error)
	ContainerStoppedAt(ctx context.Context, containerID string) (time.Time, bool, error)
	RemoveStoppedContainer(ctx context.Context, containerID string) error
}

// ContainerCleanupStore decides from durable state which containers nothing
// can use again.
type ContainerCleanupStore interface {
	// FinishedContainers returns the subset of the given containers that no
	// Midnight feature can use again, keyed by container id. A container whose
	// deployment is unknown is never in the result.
	FinishedContainers(context.Context, []runtime.ManagedContainer) (map[string]FinishedContainer, error)
	MarkInstanceRemoved(ctx context.Context, deploymentID, instanceID, observedState string) error
}

type FinishedContainer struct {
	// ScopeDeleted means the service, environment or project is deleted, so
	// the container's logs can no longer be stored.
	ScopeDeleted bool
}

// ContainerLogEvidence reports whether a container's logs were read completely
// after it stopped.
type ContainerLogEvidence interface {
	LogsReadSince(containerID string, stoppedAt time.Time) bool
}

// ContainerCleaner removes the stopped containers that finished deployments,
// finished cron runs and deleted services leave on the Docker host. It never
// stops a container.
//
// It deliberately does not go through the `remove` action: that action records
// runtime_desired_state='removed', which makes a deployment impossible to roll
// back to.
type ContainerCleaner struct {
	Runtime   ContainerCleanupRuntime
	Store     ContainerCleanupStore
	Logs      ContainerLogEvidence
	Volumes   VolumeLeaseReleaser
	Retention time.Duration
	Now       func() time.Time

	// stillRunning holds when a running container that nothing needs was first
	// seen. A zero time means it was already reported.
	stillRunning map[string]time.Time
}

type ContainerCleanupResult struct {
	Removed int
	// StillRunning lists containers that should have stopped long ago. Each is
	// reported once per worker process.
	StillRunning []runtime.ManagedContainer
}

// Run cleans up at start and every minute until ctx ends.
func (c *ContainerCleaner) Run(ctx context.Context, report func(ContainerCleanupResult, error)) {
	ticker := time.NewTicker(containerCleanupInterval)
	defer ticker.Stop()
	for {
		result, err := c.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		report(result, err)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunOnce makes one pass. A container that cannot be removed does not keep the
// others from being removed; the next pass tries it again.
func (c *ContainerCleaner) RunOnce(ctx context.Context) (ContainerCleanupResult, error) {
	var result ContainerCleanupResult
	if c == nil || c.Runtime == nil || c.Store == nil || c.Logs == nil || c.Volumes == nil || c.Retention <= 0 {
		return result, errors.New("container cleanup is not configured")
	}
	now := time.Now().UTC()
	if c.Now != nil {
		now = c.Now().UTC()
	}
	cutoff := now.Add(-c.Retention)
	containers, err := c.Runtime.ManagedContainers(ctx)
	if err != nil {
		return result, fmt.Errorf("container cleanup: %w", err)
	}
	candidates := make([]runtime.ManagedContainer, 0, len(containers))
	for _, item := range containers {
		// A container younger than the retention cannot have been stopped for
		// that long, so it needs no further look.
		if item.DeploymentID == "" || (item.Stopped && item.CreatedAt.After(cutoff)) {
			continue
		}
		candidates = append(candidates, item)
	}
	finished := map[string]FinishedContainer{}
	if len(candidates) > 0 {
		if finished, err = c.Store.FinishedContainers(ctx, candidates); err != nil {
			return result, fmt.Errorf("container cleanup: %w", err)
		}
	}

	var errs []error
	stillRunning := make(map[string]time.Time)
	for _, item := range candidates {
		state, ok := finished[item.ContainerID]
		if !ok {
			continue
		}
		if !item.Stopped {
			since, seen := c.stillRunning[item.ContainerID]
			if !seen {
				since = now
			}
			if !since.IsZero() && now.Sub(since) >= stillRunningReportAfter {
				result.StillRunning = append(result.StillRunning, item)
				since = time.Time{}
			}
			stillRunning[item.ContainerID] = since
			continue
		}
		removed, err := c.remove(ctx, item, state, cutoff)
		if err != nil {
			errs = append(errs, fmt.Errorf("container cleanup: deployment %s instance %s: %w", item.DeploymentID, item.InstanceID, err))
		}
		if removed {
			result.Removed++
		}
	}
	c.stillRunning = stillRunning
	return result, errors.Join(errs...)
}

func (c *ContainerCleaner) remove(
	ctx context.Context,
	item runtime.ManagedContainer,
	state FinishedContainer,
	cutoff time.Time,
) (bool, error) {
	stoppedAt, stopped, err := c.Runtime.ContainerStoppedAt(ctx, item.ContainerID)
	if err != nil || !stopped || stoppedAt.After(cutoff) {
		return false, err
	}
	if !state.ScopeDeleted && !c.Logs.LogsReadSince(item.ContainerID, stoppedAt) {
		return false, nil
	}
	isInstance := item.WorkloadKind == "" || item.WorkloadKind == workloadKindService
	if isInstance {
		// Record the intent first. If the worker dies after Docker removed the
		// container, the row no longer asks for a running instance.
		if err := c.Store.MarkInstanceRemoved(ctx, item.DeploymentID, item.InstanceID, "stopped"); err != nil {
			return false, err
		}
		// The deploy that replaced this one normally released the volumes. A
		// lease that was left behind would keep them blocked for good. It goes
		// before the container, because only a container that is still listed is
		// tried again when this fails.
		if err := c.Volumes.DetachDeployment(ctx, item.DeploymentID, item.InstanceID); err != nil {
			return false, fmt.Errorf("release volumes: %w", err)
		}
	}
	if err := c.Runtime.RemoveStoppedContainer(ctx, item.ContainerID); err != nil {
		return false, err
	}
	if isInstance {
		return true, c.Store.MarkInstanceRemoved(ctx, item.DeploymentID, item.InstanceID, "removed")
	}
	return true, nil
}

// Values of the midnight.workload_kind container label.
const (
	workloadKindService   = "service"
	workloadKindPredeploy = "predeploy"
	workloadKindCron      = "cron"
)

type PostgresContainerCleanupStore struct {
	Pool *pg.Pool
}

func NewPostgresContainerCleanupStore(pool *pg.Pool) *PostgresContainerCleanupStore {
	return &PostgresContainerCleanupStore{Pool: pool}
}

func (s *PostgresContainerCleanupStore) FinishedContainers(
	ctx context.Context,
	containers []runtime.ManagedContainer,
) (map[string]FinishedContainer, error) {
	if s == nil || s.Pool == nil {
		return nil, errors.New("container cleanup store: postgres pool is required")
	}
	containerIDs := make([]string, 0, len(containers))
	deploymentIDs := make([]string, 0, len(containers))
	instanceIDs := make([]string, 0, len(containers))
	kinds := make([]string, 0, len(containers))
	for _, item := range containers {
		containerIDs = append(containerIDs, item.ContainerID)
		deploymentIDs = append(deploymentIDs, item.DeploymentID)
		instanceIDs = append(instanceIDs, item.InstanceID)
		kinds = append(kinds, item.WorkloadKind)
	}
	// An active deployment keeps its container even when it is stopped,
	// because restart starts that same container. A one-off run keeps its
	// container until the result is recorded; without it a retry would run
	// the command again. A cron run ends on its own, so its container does not
	// wait for the deployment to end, but the finished run must be on record.
	rows, err := s.Pool.Query(ctx, `
		SELECT c.container_id, scope.deleted
		  FROM unnest($1::text[],$2::text[],$3::text[],$4::text[])
		       AS c(container_id,deployment_id,instance_id,workload_kind)
		  JOIN deployments d ON d.id=c.deployment_id
		  JOIN services s ON s.id=d.service_id
		  JOIN environments e ON e.id=d.environment_id
		  JOIN projects p ON p.id=d.project_id
		 CROSS JOIN LATERAL (
		       SELECT s.deleted_at IS NOT NULL
		           OR e.deleted_at IS NOT NULL
		           OR p.deleted_at IS NOT NULL AS deleted
		       ) scope
		 WHERE (scope.deleted
		        OR c.workload_kind=$6
		        OR (d.active=FALSE AND d.state IN ('superseded','failed','canceled')))
		   AND NOT EXISTS (
		       SELECT 1 FROM deployment_runtime_actions a
		        WHERE a.deployment_id=d.id AND a.state IN ('queued','running'))
		   AND NOT EXISTS (
		       SELECT 1 FROM deployment_predeploy_runs r
		        WHERE c.workload_kind=$5 AND r.deployment_id=d.id
		          AND r.state IN ('pending','running'))
		   AND (c.workload_kind<>$6 OR EXISTS (
		       SELECT 1 FROM cron_occurrence_runs r
		        WHERE r.id=c.instance_id AND r.deployment_id=d.id
		          AND r.state IN ('succeeded','failed')))`,
		containerIDs, deploymentIDs, instanceIDs, kinds,
		workloadKindPredeploy, workloadKindCron,
	)
	if err != nil {
		return nil, fmt.Errorf("list finished containers: %w", err)
	}
	defer rows.Close()
	out := make(map[string]FinishedContainer)
	for rows.Next() {
		var id string
		var value FinishedContainer
		if err := rows.Scan(&id, &value.ScopeDeleted); err != nil {
			return nil, fmt.Errorf("scan finished container: %w", err)
		}
		out[id] = value
	}
	return out, rows.Err()
}

// MarkInstanceRemoved updates only the instance row. The deployment row keeps
// its runtime state, because 'removed' there blocks rollback.
func (s *PostgresContainerCleanupStore) MarkInstanceRemoved(
	ctx context.Context,
	deploymentID, instanceID, observedState string,
) error {
	if s == nil || s.Pool == nil {
		return errors.New("container cleanup store: postgres pool is required")
	}
	if _, err := s.Pool.Exec(ctx, `
		UPDATE deployment_instances
		   SET desired_state='removed',observed_state=$3,ready=FALSE,container_ip='',
		       updated_at=CURRENT_TIMESTAMP
		 WHERE deployment_id=$1 AND instance_id=$2`,
		deploymentID, instanceID, observedState,
	); err != nil {
		return fmt.Errorf("mark instance removed: %w", err)
	}
	return nil
}
