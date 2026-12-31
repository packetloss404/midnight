//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	dbpg "github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	"github.com/midnight/midnight/internal/failurecodes"
	midnightnetwork "github.com/midnight/midnight/internal/network"
	"github.com/midnight/midnight/internal/runtime"
	"github.com/midnight/midnight/internal/runtime/docker"
	midnightvolume "github.com/midnight/midnight/internal/volume"
	"github.com/midnight/midnight/migrations"
)

// The volume check of a worker start runs here against a real Docker engine and
// PostgreSQL: only Docker can tell which volumes a stopped container mounts.
func TestVolumeLeasesAcrossWorkerStartsLive(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("Docker unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	postgres, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("midnight"),
		tcpostgres.WithUsername("midnight_test"),
		tcpostgres.WithPassword("midnight_test"),
		tc.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(2*time.Minute)),
	)
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	t.Cleanup(func() { _ = postgres.Terminate(context.Background()) })
	dsn, err := postgres.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := dbpg.Open(ctx, dbpg.PoolConfig{DSN: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := (&dbpg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}).Up(ctx); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\n%s %v", err, sql, args)
		}
	}

	const digest = "sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	const image = "alpine@" + digest
	// startWorker builds the runtime again, so nothing is known from memory.
	startWorker := func() (*docker.Adapter, deploy.VolumeLeases) {
		t.Helper()
		activation, closeRuntime, err := buildWorkerRuntime(ctx, workerConfig{
			RuntimeBackend: "docker", DockerBaseline: "warn", AgentID: "agent-volume-test", HostID: "host-volume-test",
		}, defaultExecutorWiringDeps())
		if err != nil {
			t.Fatalf("Docker runtime: %v", err)
		}
		t.Cleanup(closeRuntime)
		adapter := activation.(*docker.Adapter)
		adapter.SetSignatureVerifier(docker.StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
		return adapter, deploy.VolumeLeases{
			Runtime: adapter, Volumes: midnightvolume.NewManager(midnightvolume.NewPostgresStore(pool), nil), Pool: pool,
		}
	}
	adapter, leases := startWorker()
	if _, err := adapter.PullVerify(ctx, image); err != nil {
		t.Fatalf("pull %s: %v", image, err)
	}
	// Other Midnight containers on this host are not in this database, and a
	// running one with a volume would fail the check.
	foreign, err := adapter.ObserveVolumeAttachments(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range foreign {
		if !mount.Stopped {
			t.Skipf("deployment %s already runs with a volume on this host", mount.DeploymentID)
		}
	}

	token := strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	project, environment, service := "prj_lease_"+token, "env_lease_"+token, "svc_lease_"+token
	mustExec(`INSERT INTO projects (id,workspace_id,slug,display_name) VALUES ($1,'wrk_default','lease','Lease')`, project)
	mustExec(`INSERT INTO environments (id,project_id,slug,name) VALUES ($1,$2,'production','Production')`, environment, project)
	mustExec(`INSERT INTO services (id,project_id,slug,display_name) VALUES ($1,$2,'db','DB')`, service, project)
	store := midnightvolume.NewPostgresStore(pool)
	volume, err := store.Create(ctx, midnightvolume.VolumeCreateInput{
		ProjectID: project, EnvironmentID: environment, ServiceID: service, Name: "data", SizeBytes: 1024, MountPath: "/data",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "volume", "rm", midnightvolume.DockerVolumeName(volume.ID)).Run()
		name := (midnightnetwork.ProjectNetwork{ProjectID: project, EnvironmentID: environment}).Name()
		_ = exec.Command("docker", "network", "rm", name).Run()
	})

	// run starts a container with the volume and records its deployment as the
	// active one.
	run := func(name string) (deploymentID, containerID string) {
		t.Helper()
		deploymentID = "dep_" + name + "_" + token
		mustExec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state,image_ref,image_digest)
			VALUES ($1,$2,$3,$4,'deploy_image','queued',$5,$6)`, deploymentID, project, service, environment, image, digest)
		mustExec(`UPDATE deployments SET state='deploying' WHERE id=$1`, deploymentID)
		if _, err := adapter.Schedule(ctx, runtime.ScheduleRequest{
			DeploymentID: deploymentID, InstanceID: "r0", ProjectID: project, EnvironmentID: environment, ServiceID: service,
			Image: image, RestartPolicy: "no", StartCommand: `trap 'exit 0' TERM; while :; do sleep 0.1; done`,
			Mounts: []runtime.ScheduleMount{{
				VolumeID: volume.ID, Source: midnightvolume.DockerVolumeName(volume.ID), Target: "/data", IsVolume: true,
			}},
		}); err != nil {
			t.Fatalf("schedule %s: %v", name, err)
		}
		containerID = strings.TrimSpace(dockerCommand(t, "ps", "-aq", "--no-trunc", "--filter", "label="+docker.LabelDeployment+"="+deploymentID))
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", containerID).Run() })
		if err := adapter.Start(ctx, deploymentID, "r0"); err != nil {
			t.Fatalf("start %s: %v", name, err)
		}
		mustExec(`UPDATE deployments SET state='superseded',active=FALSE WHERE service_id=$1 AND active`, service)
		mustExec(`UPDATE deployments SET state='active',active=TRUE WHERE id=$1`, deploymentID)
		return deploymentID, containerID
	}
	stop := func(id string) {
		t.Helper()
		if err := adapter.Stop(ctx, id, "r0", 10*time.Second); err != nil {
			t.Fatalf("stop %s: %v", id, err)
		}
	}
	expectHolder := func(when, want string) {
		t.Helper()
		attachments, err := store.ListAttachments(ctx, volume.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, attachment := range attachments {
			if attachment.Status != midnightvolume.AttachmentDetached {
				got += attachment.DeploymentID
			}
		}
		if got != want {
			t.Fatalf("%s: the volume is held by %q, want %q", when, got, want)
		}
	}
	workerStart := func(when, holder string) {
		t.Helper()
		adapter, leases = startWorker()
		if err := leases.Reconcile(ctx); err != nil {
			t.Fatalf("%s: the worker does not start: %v", when, err)
		}
		expectHolder(when, holder)
	}

	old, _ := run("old")
	stop(old)
	current, currentContainer := run("current")
	workerStart("a running container next to a replaced one", current)
	stop(current)
	workerStart("a stopped container of the active deployment", current)
	if err := store.Delete(ctx, volume.ID); !errors.Is(err, midnightvolume.ErrVolumeAttached) {
		t.Fatalf("delete while a restart is possible: %v, want ErrVolumeAttached", err)
	}

	// The state that older workers left behind.
	if err := leases.DetachDeployment(ctx, current, ""); err != nil {
		t.Fatal(err)
	}
	if err := leases.HoldForRestart(ctx, current); err != nil {
		t.Fatalf("restart with a free volume: %v", err)
	}
	expectHolder("before the restart", current)
	if err := leases.DetachDeployment(ctx, current, ""); err != nil {
		t.Fatal(err)
	}
	other, err := store.RecordAttachment(ctx, midnightvolume.Attachment{
		VolumeID: volume.ID, DeploymentID: "dep_other", InstanceID: "r0", ProjectID: project, ServiceID: service,
		EnvironmentID: environment, MountPath: "/data", Status: midnightvolume.AttachmentPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	var refused *midnightvolume.LifecycleError
	if err := leases.HoldForRestart(ctx, current); !errors.As(err, &refused) || refused.FailureCode != failurecodes.VolumeAttached {
		t.Fatalf("restart with a taken volume: %v, want VOLUME_ATTACHED", err)
	}
	if err := store.MarkAttachmentDetached(ctx, other.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := leases.HoldForRestart(ctx, current); err != nil {
		t.Fatal(err)
	}

	dockerCommand(t, "rm", currentContainer)
	workerStart("a container that is gone", "")
}
