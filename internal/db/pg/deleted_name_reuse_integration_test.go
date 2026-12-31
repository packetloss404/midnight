//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package pg_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	dockerclient "github.com/moby/moby/client"

	"github.com/midnight/midnight/internal/volume"
)

// TestDeletedVolumeNameIsReusableWithoutItsData deploys against a real Docker
// engine, because the data of a deleted volume stays on the host.
func TestDeletedVolumeNameIsReusableWithoutItsData(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	postgres, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = postgres.Terminate(context.Background()) })
	pool := newPool(t, ctx, dsn)
	runMigrations(t, ctx, pool)
	project, service, environment := seedDeploymentScope(t, ctx, pool)

	docker, err := dockerclient.NewClientWithOpts(dockerclient.FromEnv, dockerclient.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Close()
	store := volume.NewPostgresStore(pool)
	manager := volume.NewManager(store, volume.NewDockerDriver(volume.NewSDKVolumeClient(docker)))

	create := func() (volume.Volume, error) {
		created, err := store.Create(ctx, volume.VolumeCreateInput{
			ProjectID: project, ServiceID: service, EnvironmentID: environment,
			Name: "data", MountPath: "/data",
		})
		if err == nil {
			t.Cleanup(func() {
				_, _ = docker.VolumeRemove(context.Background(), volume.DockerVolumeName(created.ID), dockerclient.VolumeRemoveOptions{Force: true})
			})
		}
		return created, err
	}
	// deploy prepares the volumes of the service as the worker does, runs command
	// with those mounts and releases them again.
	deploy := func(deploymentID, wantVolumeID, command string) string {
		t.Helper()
		prepared, err := manager.PrepareServiceDeployment(ctx, volume.DeploymentAttachments{
			DeploymentID: deploymentID, InstanceID: "r0", ProjectID: project,
			ServiceID: service, EnvironmentID: environment, Replicas: 1,
		})
		if err != nil {
			t.Fatalf("%s: prepare: %v", deploymentID, err)
		}
		if len(prepared.Mounts) != 1 || prepared.Mounts[0].VolumeID != wantVolumeID {
			t.Fatalf("%s: mounts = %+v, want only %s", deploymentID, prepared.Mounts, wantVolumeID)
		}
		output := runWithVolume(t, ctx, docker, prepared.Mounts[0].DockerVolumeName, command)
		if err := manager.ActivatePrepared(ctx, prepared); err != nil {
			t.Fatalf("%s: activate: %v", deploymentID, err)
		}
		if err := store.DetachDeployment(ctx, deploymentID, ""); err != nil {
			t.Fatalf("%s: detach: %v", deploymentID, err)
		}
		return output
	}

	first, err := create()
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := create(); !errors.Is(err, volume.ErrVolumeConflict) {
		t.Fatalf("second live volume err = %v, want ErrVolumeConflict", err)
	}
	deploy("dep_first", first.ID, "echo old-data > /data/proof")

	previous := first
	for _, deploymentID := range []string{"dep_second", "dep_third"} {
		if err := store.Delete(ctx, previous.ID); err != nil {
			t.Fatalf("delete %s: %v", previous.ID, err)
		}
		next, err := create()
		if err != nil {
			t.Fatalf("create again after delete: %v", err)
		}
		if next.ID == previous.ID {
			t.Fatalf("new volume reuses ID %s", next.ID)
		}
		if got := deploy(deploymentID, next.ID, "ls -A /data; echo new-data > /data/proof"); got != "" {
			t.Fatalf("new volume already contains %q", got)
		}
		previous = next
	}

	// The old data is still there, so the emptiness above proves isolation.
	if got := runWithVolume(t, ctx, docker, volume.DockerVolumeName(first.ID), "cat /data/proof"); got != "old-data" {
		t.Fatalf("deleted volume contains %q, want its own data", got)
	}
	live, err := store.ListByService(ctx, service)
	if err != nil || len(live) != 1 || live[0].ID != previous.ID {
		t.Fatalf("live volumes = %+v err=%v, want only %s", live, err, previous.ID)
	}

	// A volume replaced by a restore is hidden but not deleted.
	if _, err := pool.Exec(ctx, `UPDATE volumes SET status='restore_retained' WHERE id=$1`, previous.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := create(); !errors.Is(err, volume.ErrVolumeConflict) {
		t.Fatalf("name of a retained volume err = %v, want ErrVolumeConflict", err)
	}
	if err := store.Delete(ctx, previous.ID); err != nil {
		t.Fatalf("delete retained volume: %v", err)
	}
	if _, err := create(); err != nil {
		t.Fatalf("create after deleting the retained volume: %v", err)
	}
}

// runWithVolume runs command in a container that mounts source at /data and
// returns its standard output.
func runWithVolume(t *testing.T, ctx context.Context, docker *dockerclient.Client, source, command string) string {
	t.Helper()
	// startPostgres has pulled this image, and it has a shell.
	created, err := docker.ContainerCreate(ctx, dockerclient.ContainerCreateOptions{
		Config: &container.Config{Image: "postgres:16-alpine", Entrypoint: []string{"sh", "-ec", command}},
		HostConfig: &container.HostConfig{Mounts: []mount.Mount{{
			Type: mount.TypeVolume, Source: source, Target: "/data",
		}}},
	})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	defer func() {
		_, _ = docker.ContainerRemove(context.Background(), created.ID, dockerclient.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	}()
	wait := docker.ContainerWait(ctx, created.ID, dockerclient.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := docker.ContainerStart(ctx, created.ID, dockerclient.ContainerStartOptions{}); err != nil {
		t.Fatalf("start container: %v", err)
	}
	var exit int64
	select {
	case err := <-wait.Error:
		t.Fatalf("wait for container: %v", err)
	case result := <-wait.Result:
		exit = result.StatusCode
	}
	logs, err := docker.ContainerLogs(ctx, created.ID, dockerclient.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		t.Fatalf("read container output: %v", err)
	}
	defer logs.Close()
	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, logs); err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("read container output: %v", err)
	}
	if exit != 0 {
		t.Fatalf("%q exited with %d: %s", command, exit, stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}

// TestReusableDeletedNamesMigrationReversesWithDuplicates reverses 0074 when
// live and deleted rows share a name, which the older schema cannot hold.
func TestReusableDeletedNamesMigrationReversesWithDuplicates(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	postgres, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = postgres.Terminate(context.Background()) })
	pool := newPool(t, ctx, dsn)
	runner := migrationRunnerThrough(t, pool, 74)
	if _, err := runner.Up(ctx); err != nil {
		t.Fatalf("migrations up: %v", err)
	}
	project, service, environment := seedDeploymentScope(t, ctx, pool)

	insertEnvironment := func(id, slug string, deleted bool) error {
		_, err := pool.Exec(ctx, `INSERT INTO environments (id,project_id,slug,name,deleted_at)
			VALUES ($1,$2,$3,$3,CASE WHEN $4 THEN now() END)`, id, project, slug, deleted)
		return err
	}
	insertVolume := func(id, name, status string) error {
		_, err := pool.Exec(ctx, `INSERT INTO volumes (id,project_id,environment_id,service_id,name,status)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, project, environment, service, name, status)
		return err
	}
	for _, err := range []error{
		insertEnvironment("env_a_old", "staging", true),
		insertEnvironment("env_b_older", "staging", true),
		insertEnvironment("env_c_live", "staging", false),
		insertEnvironment("env_d_gone", "qa", true),
		insertEnvironment("env_e_gone", "qa", true),
		insertVolume("vol_a_old", "data", "soft_deleted"),
		insertVolume("vol_b_older", "data", "deleted"),
		insertVolume("vol_c_live", "data", "attached"),
		insertVolume("vol_d_gone", "cache", "soft_deleted"),
		insertVolume("vol_e_gone", "cache", "soft_deleted"),
		insertVolume("vol_f_retained", "files", "restore_retained"),
	} {
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	requirePostgresIntegrityError(t, insertEnvironment("env_z", "staging", false), "23505", "environments_project_slug_live_uq")
	requirePostgresIntegrityError(t, insertVolume("vol_z", "data", "provisioning"), "23505", "volumes_service_environment_name_live_uq")
	requirePostgresIntegrityError(t, insertVolume("vol_z", "files", "provisioning"), "23505", "volumes_service_environment_name_live_uq")

	down, err := runner.Down(ctx)
	if err != nil || down == nil || down.Version != 74 {
		t.Fatalf("down = %#v err=%v, want 74", down, err)
	}
	names := func(query string) string {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got, want := names(`SELECT string_agg(id||'='||slug, ' ' ORDER BY id) FROM environments WHERE id<>'env_dep_it'`),
		"env_a_old=staging-deleted-env_a_old env_b_older=staging-deleted-env_b_older env_c_live=staging "+
			"env_d_gone=qa env_e_gone=qa-deleted-env_e_gone"; got != want {
		t.Errorf("environments after down:\n got %s\nwant %s", got, want)
	}
	if got, want := names(`SELECT string_agg(id||'='||name, ' ' ORDER BY id) FROM volumes`),
		"vol_a_old=data-deleted-vol_a_old vol_b_older=data-deleted-vol_b_older vol_c_live=data "+
			"vol_d_gone=cache vol_e_gone=cache-deleted-vol_e_gone vol_f_retained=files"; got != want {
		t.Errorf("volumes after down:\n got %s\nwant %s", got, want)
	}
	requirePostgresIntegrityError(t, insertEnvironment("env_z", "qa", false), "23505", "environments_project_id_slug_key")
	requirePostgresIntegrityError(t, insertVolume("vol_z", "cache", "provisioning"), "23505", "volumes_service_id_environment_id_name_key")

	reapplied, err := runner.Up(ctx)
	if err != nil || len(reapplied) != 1 || reapplied[0].Version != 74 {
		t.Fatalf("reapply = %#v err=%v, want 74", reapplied, err)
	}
	if err := insertEnvironment("env_z", "qa", false); err != nil {
		t.Errorf("reuse environment slug after reapply: %v", err)
	}
	if err := insertVolume("vol_z", "cache", "provisioning"); err != nil {
		t.Errorf("reuse volume name after reapply: %v", err)
	}
}
