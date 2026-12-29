//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	logrecords "github.com/midnight/midnight/internal/logs"
	"github.com/midnight/midnight/internal/observability"
	"github.com/midnight/midnight/migrations"
	"github.com/midnight/midnight/pkg/orailtypes"
)

// Stop, restart and remove run under their own operation, linked to the
// deployment through deployment_runtime_actions. Reading that operation's logs
// must resolve the deployment's scope without borrowing the records of the
// operation that created the deployment.
func TestPostgresRuntimeActionOperationLogScope(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	container, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	pool := newBootPool(t, ctx, dsn)
	defer pool.Close()
	if _, err := (&pg.MigrationRunner{
		Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml",
	}).Up(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Now().UTC().Add(-time.Minute)
	for _, seed := range []struct{ name, statement string }{
		{"workspace", `
			INSERT INTO workspaces (id, slug, display_name, created_at, updated_at)
			VALUES ('wrk_logs','logs','Logs',$1,$1)`},
		{"projects", `
			INSERT INTO projects (
				id, workspace_id, slug, display_name, created_at, updated_at
			) VALUES
				('prj_logs','wrk_logs','app','App',$1,$1),
				('prj_logs_other','wrk_logs','other','Other',$1,$1)`},
		{"environments", `
			INSERT INTO environments (
				id, project_id, slug, name, tier, created_at, updated_at
			) VALUES
				('env_logs','prj_logs','production','Production','production',$1,$1),
				('env_logs_staging','prj_logs','staging','Staging','staging',$1,$1),
				('env_logs_other','prj_logs_other','production','Production','production',$1,$1)`},
		{"services", `
			INSERT INTO services (
				id, project_id, slug, display_name, created_at, updated_at
			) VALUES
				('svc_logs','prj_logs','api','API',$1,$1),
				('svc_logs_worker','prj_logs','worker','Worker',$1,$1),
				('svc_logs_other','prj_logs_other','api','API',$1,$1)`},
	} {
		if _, err := pool.Exec(ctx, seed.statement, now); err != nil {
			t.Fatalf("seed %s: %v", seed.name, err)
		}
	}
	operations := NewPostgresOperationStore(pool)
	deployments := NewPostgresDeploymentStore(pool)
	target := observability.Scope{
		ProjectID: "prj_logs", EnvironmentID: "env_logs", ServiceID: "svc_logs",
		DeploymentID: "dep_logs", OperationID: "op_logs_deploy",
	}
	staging := observability.Scope{
		ProjectID: "prj_logs", EnvironmentID: "env_logs_staging", ServiceID: "svc_logs",
		DeploymentID: "dep_logs_staging", OperationID: "op_logs_staging",
	}
	worker := observability.Scope{
		ProjectID: "prj_logs", EnvironmentID: "env_logs", ServiceID: "svc_logs_worker",
		DeploymentID: "dep_logs_worker", OperationID: "op_logs_worker",
	}
	other := observability.Scope{
		ProjectID: "prj_logs_other", EnvironmentID: "env_logs_other", ServiceID: "svc_logs_other",
		DeploymentID: "dep_logs_other", OperationID: "op_logs_other",
	}
	store := observability.NewPostgresStore(pool)
	ingest := func(scope observability.Scope, message string) error {
		_, err := store.IngestLog(ctx, observability.LogRecord{
			ObservedAt: now, Scope: scope, Surface: "platform", Level: "info",
			Component: "midnight-worker", Message: message,
			SourceKey: "runtime-action-logs", SourceSequence: message,
		})
		return err
	}
	// The target is seeded first, so resolving to the newest deployment instead
	// of the linked one would be visible.
	for index, scope := range []observability.Scope{target, staging, worker, other} {
		seedProgressDeployment(
			t, ctx, operations, deployments,
			scope.OperationID, scope.DeploymentID, scope.ProjectID,
			scope.ServiceID, scope.EnvironmentID,
			now.Add(time.Duration(index)*time.Second),
		)
		if err := ingest(scope, "deploy "+scope.DeploymentID); err != nil {
			t.Fatalf("ingest deployment record: %v", err)
		}
	}

	const bearer = "runtime-action-logs-token"
	stack := postgresIdentityIntegrationStack(t, pool, now)
	stack.LogStore = store
	stack.APIBearerToken = bearer
	stack.ProductionAuthRequired = true
	handler := NewRouterWithDataStack(stack)
	platformSurface := func(operationID string) appLogSurface {
		t.Helper()
		response := tenantProgressRequest(
			handler, v1alphaPrefix+"/operations/"+operationID+"/logs", bearer,
		)
		assertTenantProgressStatus(t, response, http.StatusOK, operationID+" logs")
		var body operationLogsResponse
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s logs: %v", operationID, err)
		}
		if len(body.PlatformLogs) != 1 || body.PlatformLogs[0].Surface != "platform" {
			t.Fatalf("%s platform logs=%#v, want one platform surface", operationID, body.PlatformLogs)
		}
		return body.PlatformLogs[0]
	}
	assertOnlyMessages := func(operationID string, want ...string) {
		t.Helper()
		surface := platformSurface(operationID)
		if !surface.Available || surface.Count != len(want) || len(surface.Entries) != len(want) {
			t.Fatalf("%s platform surface=%#v, want available with %q", operationID, surface, want)
		}
		for index, entry := range surface.Entries {
			if entry.Message != want[index] || entry.Fields["operation_id"] != operationID {
				t.Fatalf("%s platform entry=%#v, want %q", operationID, entry, want[index])
			}
		}
	}

	actions := NewPostgresDeploymentActionStore(pool)
	for _, step := range []struct {
		action       deploy.RuntimeAction
		runtimeState string
	}{
		{deploy.RuntimeActionRestart, "running"},
		{deploy.RuntimeActionStop, "stopped"},
		{deploy.RuntimeActionRemove, "removed"},
	} {
		result, err := actions.CommitRuntimeAction(ctx, RuntimeActionRequest{
			ServiceID: target.ServiceID, TargetID: target.DeploymentID,
			Action: step.action, TriggerKey: "logs-" + string(step.action),
		})
		if err != nil {
			t.Fatalf("commit %s: %v", step.action, err)
		}
		operationID := string(result.Operation.ID)

		// The worker has written nothing for this operation yet. The surface is
		// available and empty, and does not show the deployment's own records.
		assertOnlyMessages(operationID)

		scope := target
		scope.OperationID = operationID
		if err := ingest(scope, "runtime "+string(step.action)); err != nil {
			t.Fatalf("ingest %s record: %v", step.action, err)
		}
		assertOnlyMessages(operationID, "runtime "+string(step.action))
		assertOnlyMessages(target.OperationID, "deploy "+target.DeploymentID)

		// The action's operation belongs to one deployment and to nothing else.
		for _, foreign := range []observability.Scope{staging, worker, other} {
			foreign.OperationID = operationID
			if err := store.ValidateScope(ctx, foreign); err == nil {
				t.Fatalf("%s operation validated under %#v", step.action, foreign)
			}
			if err := ingest(foreign, "foreign "+foreign.DeploymentID); err == nil {
				t.Fatalf("%s operation accepted a record for %#v", step.action, foreign)
			}
			if result, err := store.Query(logrecords.Filter{
				Deployments: []string{foreign.DeploymentID},
				Operations:  []string{operationID},
			}, logrecords.Cursor{}, 10); err == nil {
				t.Fatalf("%s operation resolved for %s: %#v", step.action, foreign.DeploymentID, result)
			}
		}

		if _, err := actions.BeginRuntimeAction(ctx, result.ActionID, operationID); err != nil {
			t.Fatalf("begin %s: %v", step.action, err)
		}
		if err := actions.CompleteRuntimeAction(ctx, result.ActionID, step.runtimeState); err != nil {
			t.Fatalf("complete %s: %v", step.action, err)
		}
	}

	// An operation that no deployment or runtime action owns has no scope,
	// whether or not the operation itself exists.
	if _, err := operations.Create(ctx, orailtypes.Operation{
		ID: "op_logs_unlinked", Kind: "deploy", State: orailtypes.OperationQueued,
	}); err != nil {
		t.Fatalf("create unlinked operation: %v", err)
	}
	for _, operationID := range []string{"op_logs_unlinked", "op_logs_missing"} {
		if result, err := store.Query(logrecords.Filter{
			Operations: []string{operationID},
		}, logrecords.Cursor{}, 10); err == nil {
			t.Fatalf("%s resolved to %#v, want an error", operationID, result)
		}
		scope := target
		scope.OperationID = operationID
		if err := store.ValidateScope(ctx, scope); err == nil {
			t.Fatalf("%s validated under %#v", operationID, scope)
		}
	}
	if surface := platformSurface("op_logs_unlinked"); surface.Available || len(surface.Entries) != 0 {
		t.Fatalf("unlinked operation platform surface=%#v, want unavailable", surface)
	}
	assertTenantProgressStatus(
		t,
		tenantProgressRequest(handler, v1alphaPrefix+"/operations/op_logs_missing/logs", bearer),
		http.StatusNotFound,
		"missing operation logs",
	)
}
