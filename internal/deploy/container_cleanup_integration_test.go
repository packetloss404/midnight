//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy

import (
	"context"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	dbpg "github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/runtime"
	"github.com/midnight/midnight/migrations"
)

func TestFinishedContainersFollowsDurableState(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	container, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("midnight"),
		tcpostgres.WithUsername("midnight_test"),
		tcpostgres.WithPassword("midnight_test"),
		tc.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(2*time.Minute)),
	)
	if err != nil {
		t.Skipf("Docker/Postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\n%s %v", err, sql, args)
		}
	}
	exec(`INSERT INTO projects (id,workspace_id,slug,display_name) VALUES
		('prj','wrk_default','clean','Clean'),('prj_gone','wrk_default','gone','Gone')`)
	exec(`INSERT INTO environments (id,project_id,slug,name) VALUES
		('env','prj','production','Production'),('env_gone','prj','preview','Preview'),
		('env_prj_gone','prj_gone','production','Production')`)
	exec(`INSERT INTO services (id,project_id,slug,display_name) VALUES
		('svc','prj','api','API'),('svc_cron','prj','cron','Cron'),('svc_gone','prj','old','Old'),
		('svc_cron_busy','prj','cron-busy','Cron'),('svc_cron_retry','prj','cron-retry','Cron'),
		('svc_prj_gone','prj_gone','api','API')`)

	// Rows walk the enforced state machine instead of being inserted finished.
	path := map[string][]string{
		"queued":     nil,
		"active":     {"deploying", "active"},
		"superseded": {"deploying", "active", "superseded"},
		"failed":     {"failed"},
		"canceled":   {"canceled"},
	}
	deployment := func(id, project, service, environment, state string) {
		t.Helper()
		exec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state)
			VALUES ($1,$2,$3,$4,'deploy_image','queued')`, id, project, service, environment)
		for _, next := range path[state] {
			exec(`UPDATE deployments SET state=$2,active=($2='active'),
				failure_code=CASE WHEN $2='failed' THEN 'INTERNAL_ERROR' ELSE '' END WHERE id=$1`, id, next)
		}
	}
	action := func(deploymentID, state string) {
		t.Helper()
		id := "act_" + deploymentID
		exec(`INSERT INTO operations (id,kind,state,expires_at) VALUES ($1,'deploy','QUEUED',CURRENT_TIMESTAMP+interval '1 day')`, id)
		exec(`INSERT INTO deployment_runtime_actions (id,deployment_id,operation_id,action,state,trigger_key)
			VALUES ($1,$2,$1,'remove',$3,$1)`, id, deploymentID, state)
	}
	predeploy := func(deploymentID, state string) {
		t.Helper()
		exec(`INSERT INTO deployment_predeploy_runs (deployment_id,project_id,environment_id,service_id,spec_sha256,state,exit_code,completed_at)
			SELECT id,project_id,environment_id,service_id,repeat('a',64),$2,
			       CASE WHEN $2='succeeded' THEN 0 END,CASE WHEN $2='succeeded' THEN CURRENT_TIMESTAMP END
			  FROM deployments WHERE id=$1`, deploymentID, state)
	}
	cron := func(id, deploymentID, state string) {
		t.Helper()
		exec(`INSERT INTO cron_occurrence_runs (id,deployment_id,project_id,service_id,environment_id,due_at,snapshot_sha256,
				image_ref,spec_sha256,state,max_attempts,timeout_seconds,completed_at)
			SELECT $1,id,project_id,service_id,environment_id,clock_timestamp(),repeat('a',64),'app',repeat('b',64),$3,1,60,
			       CASE WHEN $3 IN ('succeeded','failed') THEN CURRENT_TIMESTAMP END
			  FROM deployments WHERE id=$2`, id, deploymentID, state)
	}

	deployment("superseded", "prj", "svc", "env", "superseded")
	deployment("failed", "prj", "svc", "env", "failed")
	deployment("canceled", "prj", "svc", "env", "canceled")
	deployment("queued", "prj", "svc", "env", "queued")
	deployment("acting", "prj", "svc", "env", "superseded")
	action("acting", "running")
	deployment("acted", "prj", "svc", "env", "superseded")
	action("acted", "failed")
	deployment("migrating", "prj", "svc", "env", "failed")
	predeploy("migrating", "running")
	deployment("migrated", "prj", "svc", "env", "superseded")
	predeploy("migrated", "succeeded")
	deployment("active", "prj", "svc", "env", "active")
	exec(`UPDATE deployments SET runtime_desired_state='stopped' WHERE id='active'`)
	deployment("cron-old", "prj", "svc_cron", "env", "superseded")
	cron("cron-old-run", "cron-old", "succeeded")
	deployment("cron-live", "prj", "svc_cron", "env", "active")
	cron("cron-live-run", "cron-live", "succeeded")
	cron("cron-live-failed", "cron-live", "failed")
	deployment("cron-busy", "prj", "svc_cron_busy", "env", "superseded")
	cron("cron-busy-run", "cron-busy", "running")
	deployment("cron-retry", "prj", "svc_cron_retry", "env", "active")
	cron("cron-retry-run", "cron-retry", "retry_wait")
	deployment("gone", "prj", "svc_gone", "env", "active")
	cron("gone-done", "gone", "succeeded")
	cron("gone-busy", "gone", "running")
	exec(`UPDATE services SET deleted_at=CURRENT_TIMESTAMP WHERE id='svc_gone'`)
	deployment("env-gone", "prj", "svc", "env_gone", "active")
	exec(`UPDATE environments SET deleted_at=CURRENT_TIMESTAMP WHERE id='env_gone'`)
	deployment("prj-gone", "prj_gone", "svc_prj_gone", "env_prj_gone", "active")
	exec(`UPDATE projects SET deleted_at=CURRENT_TIMESTAMP WHERE id='prj_gone'`)

	type want struct{ finished, scopeDeleted bool }
	cases := []struct {
		name, deployment, instance, kind string
		want                             want
	}{
		{"superseded", "superseded", "r0", "", want{finished: true}},
		{"failed", "failed", "r0", "", want{finished: true}},
		{"canceled", "canceled", "r0", "", want{finished: true}},
		{"in flight", "queued", "r0", "", want{}},
		{"stopped but active", "active", "r0", "", want{}},
		{"unknown deployment", "elsewhere", "r0", "", want{}},
		{"runtime action running", "acting", "r0", "", want{}},
		{"runtime action finished", "acted", "r0", "", want{finished: true}},
		{"pre-deploy result not recorded", "migrating", "pre", "predeploy", want{}},
		{"pre-deploy recorded", "migrated", "pre", "predeploy", want{finished: true}},
		{"cron run of a live service", "cron-live", "cron-live-run", "cron", want{finished: true}},
		{"failed cron run of a live service", "cron-live", "cron-live-failed", "cron", want{finished: true}},
		{"cron run of an old deployment of a live service", "cron-old", "cron-old-run", "cron", want{finished: true}},
		{"cron run in progress of an old deployment", "cron-busy", "cron-busy-run", "cron", want{}},
		{"cron run waiting for a retry", "cron-retry", "cron-retry-run", "cron", want{}},
		{"cron run without a record", "cron-live", "no-such-run", "cron", want{}},
		{"cron run recorded for another deployment", "cron-live", "cron-old-run", "cron", want{}},
		{"application container of an active cron deployment", "cron-live", "r0", "", want{}},
		{"deleted service", "gone", "r0", "", want{true, true}},
		{"recorded cron run of a deleted service", "gone", "gone-done", "cron", want{true, true}},
		{"cron run in progress of a deleted service", "gone", "gone-busy", "cron", want{}},
		{"deleted environment", "env-gone", "r0", "", want{true, true}},
		{"deleted project", "prj-gone", "r0", "", want{true, true}},
	}
	containers := make([]runtime.ManagedContainer, 0, len(cases))
	for _, item := range cases {
		containers = append(containers, runtime.ManagedContainer{
			ContainerID: item.name, DeploymentID: item.deployment, InstanceID: item.instance, WorkloadKind: item.kind,
		})
	}
	store := NewPostgresContainerCleanupStore(pool)
	finished, err := store.FinishedContainers(ctx, containers)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range cases {
		value, ok := finished[item.name]
		if got := (want{ok, value.ScopeDeleted}); got != item.want {
			t.Errorf("%s: finished=%t scope deleted=%t, want %+v", item.name, got.finished, got.scopeDeleted, item.want)
		}
	}

	exec(`INSERT INTO deployment_instances (deployment_id,instance_id,replica_ordinal,observed_state,container_ip,ready)
		VALUES ('superseded','r0',0,'running','192.0.2.1',TRUE),('superseded','r1',1,'running','192.0.2.2',TRUE)`)
	if err := store.MarkInstanceRemoved(ctx, "superseded", "r0", "removed"); err != nil {
		t.Fatal(err)
	}
	var r0, r1, deploymentState string
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT desired_state||'/'||observed_state||'/'||ready::text||'/'||container_ip FROM deployment_instances WHERE deployment_id='superseded' AND instance_id='r0'),
		(SELECT desired_state||'/'||observed_state||'/'||ready::text||'/'||container_ip FROM deployment_instances WHERE deployment_id='superseded' AND instance_id='r1'),
		(SELECT runtime_desired_state FROM deployments WHERE id='superseded')`).Scan(&r0, &r1, &deploymentState); err != nil {
		t.Fatal(err)
	}
	if r0 != "removed/removed/false/" || r1 != "running/running/true/192.0.2.2" {
		t.Fatalf("instances = %q, %q", r0, r1)
	}
	if deploymentState == "removed" {
		t.Fatal("the deployment was marked removed, which blocks rollback to it")
	}
}
