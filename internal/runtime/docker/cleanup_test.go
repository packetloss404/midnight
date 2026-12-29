// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package docker

import (
	"context"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/runtime"
)

func TestRemoveStoppedContainerNeverRemovesARunningOne(t *testing.T) {
	ctx := context.Background()
	a, fake := newTestAdapter(t)
	req := runtime.ScheduleRequest{
		DeploymentID: "dep_01", InstanceID: "dep_01-r0", ProjectID: "prj_01",
		EnvironmentID: "env_01", ServiceID: "svc_01", Image: "example.com/app:1",
	}
	if _, err := a.Schedule(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx, req.DeploymentID, req.InstanceID); err != nil {
		t.Fatal(err)
	}
	containers, err := a.ManagedContainers(ctx)
	if err != nil || len(containers) != 1 {
		t.Fatalf("ManagedContainers = %+v, %v", containers, err)
	}
	item := containers[0]
	if item.DeploymentID != "dep_01" || item.InstanceID != "dep_01-r0" || item.WorkloadKind != "" || item.Stopped {
		t.Fatalf("running container = %+v", item)
	}
	if _, stopped, err := a.ContainerStoppedAt(ctx, item.ContainerID); err != nil || stopped {
		t.Fatalf("running container reported stopped=%t, %v", stopped, err)
	}
	if err := a.RemoveStoppedContainer(ctx, item.ContainerID); err == nil {
		t.Fatal("removing a running container succeeded")
	}
	if len(fake.containers) != 1 {
		t.Fatal("the running container is gone")
	}
	if ids, _ := a.DeploymentInstanceIDs(ctx, "dep_01"); len(ids) != 1 {
		t.Fatalf("adapter forgot the running instance: %v", ids)
	}

	if err := a.Stop(ctx, req.DeploymentID, req.InstanceID, time.Second); err != nil {
		t.Fatal(err)
	}
	stoppedAt, stopped, err := a.ContainerStoppedAt(ctx, item.ContainerID)
	if err != nil || !stopped || time.Since(stoppedAt) > time.Minute {
		t.Fatalf("ContainerStoppedAt = %s, %t, %v", stoppedAt, stopped, err)
	}
	if err := a.RemoveStoppedContainer(ctx, item.ContainerID); err != nil {
		t.Fatal(err)
	}
	if len(fake.containers) != 0 {
		t.Fatal("the stopped container is still there")
	}
	if ids, _ := a.DeploymentInstanceIDs(ctx, "dep_01"); len(ids) != 0 {
		t.Fatalf("adapter still tracks a removed instance: %v", ids)
	}
	if err := a.RemoveStoppedContainer(ctx, item.ContainerID); err != nil {
		t.Fatalf("removing an already removed container: %v", err)
	}
}

func TestContainerStoppedAtUsesCreationWhenItNeverRan(t *testing.T) {
	ctx := context.Background()
	a, fake := newTestAdapter(t)
	if _, err := a.Schedule(ctx, runtime.ScheduleRequest{
		DeploymentID: "dep_01", InstanceID: "dep_01-r0", ProjectID: "prj_01",
		EnvironmentID: "env_01", ServiceID: "svc_01", Image: "example.com/app:1",
	}); err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for _, item := range fake.containers {
		item.created = created
		item.finishedAt = "0001-01-01T00:00:00Z"
	}
	containers, err := a.ManagedContainers(ctx)
	if err != nil || len(containers) != 1 || !containers[0].Stopped || !containers[0].CreatedAt.Equal(created) {
		t.Fatalf("ManagedContainers = %+v, %v", containers, err)
	}
	at, stopped, err := a.ContainerStoppedAt(ctx, containers[0].ContainerID)
	if err != nil || !stopped || !at.Equal(created) {
		t.Fatalf("ContainerStoppedAt = %s, %t, %v", at, stopped, err)
	}
}
