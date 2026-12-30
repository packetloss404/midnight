//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/midnight/midnight/internal/api"
	dbpg "github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	midnightnetwork "github.com/midnight/midnight/internal/network"
	"github.com/midnight/midnight/internal/observability"
	"github.com/midnight/midnight/internal/runtime"
	"github.com/midnight/midnight/internal/runtime/docker"
	"github.com/midnight/midnight/internal/serviceconfig"
	"github.com/midnight/midnight/internal/varrefs"
	midnightvolume "github.com/midnight/midnight/internal/volume"
	"github.com/midnight/midnight/migrations"
)

type cronWithoutVariables struct{}

func (cronWithoutVariables) Resolve(context.Context, string, string, string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (cronWithoutVariables) ResolveAtVersions(context.Context, string, string, string, []varrefs.VariableVersionRef) (map[string]string, error) {
	return map[string]string{}, nil
}

// The cleanup runs here against a real Docker engine, the real log collector
// and PostgreSQL, wired the way the worker wires them.
func TestContainerCleanupLive(t *testing.T) {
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
	activation, closeRuntime, err := buildWorkerRuntime(ctx, workerConfig{
		RuntimeBackend: "docker", DockerBaseline: "warn", AgentID: "agent-cleanup-test", HostID: "host-cleanup-test",
	}, defaultExecutorWiringDeps())
	if err != nil {
		t.Fatalf("Docker runtime: %v", err)
	}
	t.Cleanup(closeRuntime)
	adapter := activation.(*docker.Adapter)
	adapter.SetSignatureVerifier(docker.StaticSignatureVerifier{Signed: map[string]struct{}{image: {}}})
	// Schedule expects the image on the host; a deployment pulls it first.
	if _, err := adapter.PullVerify(ctx, image); err != nil {
		t.Fatalf("pull %s: %v", image, err)
	}

	token := strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	project, environment := "prj_cleanup_"+token, "env_cleanup_"+token
	serving, removed := "svc_api_"+token, "svc_removed_"+token
	mustExec(`INSERT INTO projects (id,workspace_id,slug,display_name) VALUES ($1,'wrk_default','cleanup','Cleanup')`, project)
	mustExec(`INSERT INTO environments (id,project_id,slug,name) VALUES ($1,$2,'production','Production')`, environment, project)
	mustExec(`INSERT INTO services (id,project_id,slug,display_name) VALUES ($1,$3,'api','API'),($2,$3,'removed','Removed')`, serving, removed, project)
	t.Cleanup(func() {
		name := (midnightnetwork.ProjectNetwork{ProjectID: project, EnvironmentID: environment}).Name()
		_ = exec.Command("docker", "network", "rm", name).Run()
	})

	// run starts a container that prints one line when it is told to stop, and
	// records its deployment as active.
	run := func(name, service string) (deploymentID, containerID string) {
		t.Helper()
		deploymentID = "dep_" + name + "_" + token
		mustExec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state,image_ref,image_digest)
			VALUES ($1,$2,$3,$4,'deploy_image','queued',$5,$6)`, deploymentID, project, service, environment, image, digest)
		mustExec(`INSERT INTO deployment_config_snapshots (deployment_id,project_id,service_id,environment_id,config_version,effective_config,snapshot_sha256)
			VALUES ($1,$2,$3,$4,0,'{}',repeat('a',64))`, deploymentID, project, service, environment)
		mustExec(`UPDATE deployments SET state='deploying' WHERE id=$1`, deploymentID)
		if _, err := adapter.Schedule(ctx, runtime.ScheduleRequest{
			DeploymentID: deploymentID, InstanceID: "r0", ProjectID: project, EnvironmentID: environment, ServiceID: service,
			Image: image, RestartPolicy: "no",
			StartCommand: `trap 'echo last words; exit 0' TERM; echo started; while :; do sleep 0.1; done`,
		}); err != nil {
			t.Fatalf("schedule %s: %v", name, err)
		}
		containerID = strings.TrimSpace(dockerCommand(t, "ps", "-aq", "--no-trunc", "--filter", "label="+docker.LabelDeployment+"="+deploymentID))
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", containerID).Run() })
		if err := adapter.Start(ctx, deploymentID, "r0"); err != nil {
			t.Fatalf("start %s: %v", name, err)
		}
		mustExec(`INSERT INTO deployment_instances (deployment_id,instance_id,replica_ordinal,observed_state) VALUES ($1,'r0',0,'running')`, deploymentID)
		mustExec(`UPDATE deployments SET state='active',active=TRUE WHERE id=$1`, deploymentID)
		return deploymentID, containerID
	}
	supersede := func(id string) {
		t.Helper()
		mustExec(`UPDATE deployments SET state='superseded',active=FALSE WHERE id=$1`, id)
	}
	stop := func(id string) {
		t.Helper()
		if err := adapter.Stop(ctx, id, "r0", 10*time.Second); err != nil {
			t.Fatalf("stop %s: %v", id, err)
		}
	}
	exists := func(containerID string) bool {
		return exec.Command("docker", "container", "inspect", containerID).Run() == nil
	}

	previous, previousContainer := run("previous", serving)
	supersede(previous)
	draining, drainingContainer := run("draining", serving)
	supersede(draining)
	current, currentContainer := run("current", serving)
	gone, goneContainer := run("gone", removed)
	stop(previous)
	stop(current)
	stop(gone)
	mustExec(`UPDATE deployments SET runtime_desired_state='stopped' WHERE id=$1`, current)
	mustExec(`UPDATE services SET deleted_at=CURRENT_TIMESTAMP WHERE id=$1`, removed)

	// Two live cron services run once through the real executor: one succeeds,
	// the other fails and waits for its second attempt.
	cronStore := deploy.NewPostgresCronStore(pool)
	cronNow := time.Now().UTC().Truncate(5 * time.Minute).Add(5*time.Minute + time.Second)
	cronExecutor := &deploy.CronExecutor{
		Store: cronStore, Runner: adapter, Variables: cronWithoutVariables{},
		// The clock moves with every reading, so that a retry never becomes due
		// in the pass that scheduled it.
		Now: func() time.Time { cronNow = cronNow.Add(time.Millisecond); return cronNow },
	}
	activateCron := func(name, command string) string {
		t.Helper()
		service, deploymentID := "svc_"+name+"_"+token, "dep_"+name+"_"+token
		mustExec(`INSERT INTO services (id,project_id,slug,display_name) VALUES ($1,$2,$3,$3)`, service, project, name)
		config := serviceconfig.Default(project, service, environment)
		config.RuntimeKind, config.CronSchedule, config.StartCommand = serviceconfig.RuntimeKindCron, "*/5 * * * *", command
		config.CronMaxAttempts, config.CronRetryDelay = 2, time.Second
		config.RestartPolicy, config.HealthKind = "no", "none"
		config = serviceconfig.Normalize(config)
		raw, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		sha := strings.Repeat("a", 64)
		mustExec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state,image_ref,image_digest)
			VALUES ($1,$2,$3,$4,'deploy_image','queued',$5,$6)`, deploymentID, project, service, environment, image, digest)
		mustExec(`INSERT INTO deployment_config_snapshots (deployment_id,project_id,service_id,environment_id,config_version,effective_config,snapshot_sha256)
			VALUES ($1,$2,$3,$4,0,$5::jsonb,$6)`, deploymentID, project, service, environment, string(raw), sha)
		mustExec(`UPDATE deployments SET state='deploying' WHERE id=$1`, deploymentID)
		mustExec(`UPDATE deployments SET state='active',active=TRUE WHERE id=$1`, deploymentID)
		if err := cronStore.Activate(ctx, runtime.ScheduleRequest{
			DeploymentID: deploymentID, ProjectID: project, EnvironmentID: environment, ServiceID: service, Image: image,
		}, serviceconfig.Snapshot{
			DeploymentID: deploymentID, ProjectID: project, EnvironmentID: environment, ServiceID: service, Config: config, SHA256: sha,
		}); err != nil {
			t.Fatalf("activate %s: %v", name, err)
		}
		t.Cleanup(func() {
			for _, id := range strings.Fields(dockerCommand(t, "ps", "-aq", "--filter", "label="+docker.LabelDeployment+"="+deploymentID)) {
				_ = exec.Command("docker", "rm", "-f", id).Run()
			}
		})
		return deploymentID
	}
	expectCron := func(when, deploymentID, state string, containers int) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, `SELECT string_agg(state,',') FROM cron_occurrence_runs WHERE deployment_id=$1`, deploymentID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		found := len(strings.Fields(dockerCommand(t, "ps", "-aq", "--filter", "label="+docker.LabelDeployment+"="+deploymentID)))
		if got != state || found != containers {
			t.Fatalf("%s: cron runs of %s = %s with %d containers, want %s with %d", when, deploymentID, got, found, state, containers)
		}
	}
	runCron := func() {
		t.Helper()
		if err := cronExecutor.RunDue(ctx); err != nil {
			t.Fatalf("run cron: %v", err)
		}
	}
	succeeding := activateCron("cronok", "echo cron ran")
	retrying := activateCron("cronretry", "echo cron broke; exit 3")
	runCron()
	expectCron("after the first run", succeeding, "succeeded", 1)
	expectCron("after the first run", retrying, "retry_wait", 1)

	telemetry := observability.NewPostgresStore(pool)
	collector, err := observability.NewDockerCollector("", telemetry, "cleanup-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = collector.Close() })
	now := time.Now().UTC()
	cleaner := &deploy.ContainerCleaner{
		Runtime: adapter, Store: deploy.NewPostgresContainerCleanupStore(pool), Logs: collector,
		Volumes: midnightvolume.NewPostgresStore(pool), Retention: deploy.DefaultContainerRetention, Now: func() time.Time { return now },
	}
	clean := func(want int) {
		t.Helper()
		result, err := cleaner.RunOnce(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if result.Removed != want {
			t.Fatalf("removed %d containers, want %d", result.Removed, want)
		}
	}

	// Nothing has been stopped for long enough.
	clean(0)
	// A week later, before the collector has read the final log lines, only
	// the deleted service's container may go: its logs cannot be stored.
	now = now.Add(deploy.DefaultContainerRetention + time.Minute)
	clean(1)
	if exists(goneContainer) || !exists(previousContainer) {
		t.Fatalf("deleted service container exists=%t, unread superseded container exists=%t", exists(goneContainer), exists(previousContainer))
	}
	// Containers of other Midnight installations on this host make the
	// collector report an error, so only this test's results are checked.
	if err := collector.CollectOnce(ctx); err != nil {
		t.Logf("collector: %v", err)
	}
	clean(2)
	expectCron("after the cleanup", succeeding, "succeeded", 0)
	expectCron("while waiting for a retry", retrying, "retry_wait", 1)
	if exists(previousContainer) {
		t.Fatal("the superseded container is still on the host")
	}
	if !exists(currentContainer) || !exists(drainingContainer) {
		t.Fatalf("active stopped container exists=%t, running container exists=%t; both must stay", exists(currentContainer), exists(drainingContainer))
	}
	clean(0)

	var cronLines int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM observability_log_records WHERE deployment_id=$1 AND message LIKE '%cron ran%'`, succeeding).Scan(&cronLines); err != nil {
		t.Fatal(err)
	}
	if cronLines != 1 {
		t.Fatalf("stored %d log lines of the removed cron container, want 1", cronLines)
	}
	var lastWords int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM observability_log_records WHERE deployment_id=$1 AND message LIKE '%last words%'`, previous).Scan(&lastWords); err != nil {
		t.Fatal(err)
	}
	if lastWords != 1 {
		t.Fatalf("stored %d shutdown log lines of the removed container, want 1", lastWords)
	}
	// A recorded run must not start again because its container is gone. The
	// failed one gets its second attempt, and then both containers may go.
	cronNow = cronNow.Add(2 * time.Second)
	runCron()
	expectCron("after the cron executor ran again", succeeding, "succeeded", 0)
	expectCron("after the last attempt", retrying, "failed", 2)
	if err := collector.CollectOnce(ctx); err != nil {
		t.Logf("collector: %v", err)
	}
	now = time.Now().UTC().Add(deploy.DefaultContainerRetention + time.Minute)
	clean(2)
	expectCron("after the last cleanup", retrying, "failed", 0)

	var instance string
	if err := pool.QueryRow(ctx, `SELECT desired_state||'/'||observed_state FROM deployment_instances WHERE deployment_id=$1`, previous).Scan(&instance); err != nil {
		t.Fatal(err)
	}
	if instance != "removed/removed" {
		t.Fatalf("instance state = %s", instance)
	}

	// Restart needs the stopped container of the active deployment, and
	// rollback must still accept the deployment whose container is gone.
	if err := adapter.Start(ctx, current, "r0"); err != nil {
		t.Fatalf("the active deployment cannot be started again: %v", err)
	}
	if _, err := api.NewPostgresDeploymentActionStore(pool).CommitImageReplay(ctx, api.ImageReplayRequest{
		ServiceID: serving, SourceID: previous, Action: deploy.ActionRollbackDigest, TriggerKey: "rollback-" + token,
	}); err != nil {
		t.Fatalf("rollback after the cleanup: %v", err)
	}
}
