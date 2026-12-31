// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy

import (
	"context"
	"errors"
	"fmt"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/runtime"
	"github.com/midnight/midnight/internal/volume"
)

// VolumeObserver reports which containers mount which volumes, stopped
// containers included. An empty deploymentID stands for every deployment.
type VolumeObserver interface {
	ObserveVolumeAttachments(ctx context.Context, deploymentID string) ([]runtime.ObservedVolumeAttachment, error)
}

// VolumeLeases keeps the record of who may write to a volume in step with the
// containers on the host.
type VolumeLeases struct {
	// Runtime is nil when the runtime has no volumes to observe.
	Runtime VolumeObserver
	Volumes *volume.Manager
	Pool    *pg.Pool
}

// Reconcile repairs the leases at worker start. A running container holds its
// volumes. A stopped one keeps them only while restart can start it again; the
// stopped containers of replaced, removed and deleted deployments stay on the
// host for days and must not hold on to anything.
func (l VolumeLeases) Reconcile(ctx context.Context) error {
	if l.Runtime == nil {
		return nil
	}
	mounts, err := l.Runtime.ObserveVolumeAttachments(ctx, "")
	if err != nil {
		return fmt.Errorf("observe volume attachments: %w", err)
	}
	restartable, err := l.restartable(ctx, mounts)
	if err != nil {
		return err
	}
	observed := make([]volume.ObservedAttachment, 0, len(mounts))
	for _, mount := range mounts {
		if !mount.Stopped || restartable[mount.DeploymentID] {
			observed = append(observed, observedAttachment(mount))
		}
	}
	if err := l.Volumes.ReconcileObserved(ctx, observed); err != nil {
		return fmt.Errorf("reconcile volume attachments: %w", err)
	}
	return nil
}

// HoldForRestart takes the volumes that the containers of a deployment mount,
// unless the deployment still holds them. It fails when a volume is deleted or
// held by another deployment, because starting the container would mount it
// regardless.
func (l VolumeLeases) HoldForRestart(ctx context.Context, deploymentID string) error {
	if l.Runtime == nil {
		return nil
	}
	mounts, err := l.Runtime.ObserveVolumeAttachments(ctx, deploymentID)
	if err != nil {
		return fmt.Errorf("observe volume attachments: %w", err)
	}
	observed := make([]volume.ObservedAttachment, 0, len(mounts))
	for _, mount := range mounts {
		observed = append(observed, observedAttachment(mount))
	}
	return l.Volumes.HoldForRestart(ctx, observed)
}

// DetachDeployment implements VolumeLeaseReleaser.
func (l VolumeLeases) DetachDeployment(ctx context.Context, deploymentID, instanceID string) error {
	return l.Volumes.Store.DetachDeployment(ctx, deploymentID, instanceID)
}

// restartable returns which deployments with a stopped container accept a
// restart. It is the counterpart of FinishedContainers.
func (l VolumeLeases) restartable(ctx context.Context, mounts []runtime.ObservedVolumeAttachment) (map[string]bool, error) {
	out := make(map[string]bool)
	var ids []string
	for _, mount := range mounts {
		if mount.Stopped {
			ids = append(ids, mount.DeploymentID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	if l.Pool == nil {
		return nil, errors.New("volume leases: postgres pool is required")
	}
	rows, err := l.Pool.Query(ctx, `
		SELECT d.id
		  FROM deployments d
		  JOIN services s ON s.id=d.service_id
		  JOIN environments e ON e.id=d.environment_id
		  JOIN projects p ON p.id=d.project_id
		 WHERE d.id=ANY($1) AND d.active AND d.runtime_desired_state<>'removed'
		   AND s.deleted_at IS NULL AND e.deleted_at IS NULL AND p.deleted_at IS NULL`, ids)
	if err != nil {
		return nil, fmt.Errorf("list restartable deployments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan restartable deployment: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

func observedAttachment(mount runtime.ObservedVolumeAttachment) volume.ObservedAttachment {
	return volume.ObservedAttachment{
		VolumeID: mount.VolumeID, DeploymentID: mount.DeploymentID, InstanceID: mount.InstanceID,
		ProjectID: mount.ProjectID, ServiceID: mount.ServiceID, EnvironmentID: mount.EnvironmentID,
		Source: mount.Source, MountPath: mount.MountPath, ReadOnly: mount.ReadOnly, Stopped: mount.Stopped,
	}
}
