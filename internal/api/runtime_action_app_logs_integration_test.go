//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/bootstrap"
	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	"github.com/midnight/midnight/internal/identity"
	"github.com/midnight/midnight/internal/observability"
	"github.com/midnight/midnight/migrations"
	"github.com/midnight/midnight/pkg/orailtypes"
)

// Docker runtime records name a deployment but no operation. An operator who
// reads a stop, restart or remove must therefore get the logs of the deployment
// linked through deployment_runtime_actions, exactly as a signed-in user does.
func TestPostgresRuntimeActionOperationAppLogs(t *testing.T) {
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
	password := "runtime action logs correct horse battery staple"
	passwordHash, err := bootstrap.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (
			id, email, display_name, password_hash, session_generation,
			created_at, updated_at
		) VALUES ('usr_applogs','member-applogs@example.com','Member',$1,1,$2,$2)`,
		passwordHash, now,
	); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	for _, seed := range []struct{ name, statement string }{
		{"workspace", `
			INSERT INTO workspaces (id, slug, display_name, created_at, updated_at)
			VALUES ('wrk_applogs','applogs','App logs',$1,$1)`},
		{"project", `
			INSERT INTO projects (
				id, workspace_id, slug, display_name, created_at, updated_at
			) VALUES ('prj_applogs','wrk_applogs','app','App',$1,$1)`},
		{"workspace member", `
			INSERT INTO workspace_members (
				workspace_id, user_id, role, invited_at, accepted_at,
				created_at, updated_at
			) VALUES ('wrk_applogs','usr_applogs','member',$1,$1,$1,$1)`},
		{"environment", `
			INSERT INTO environments (
				id, project_id, slug, name, tier, created_at, updated_at
			) VALUES ('env_applogs','prj_applogs','production','Production','production',$1,$1)`},
		{"services", `
			INSERT INTO services (
				id, project_id, slug, display_name, created_at, updated_at
			) VALUES
				('svc_applogs','prj_applogs','api','API',$1,$1),
				('svc_applogs_other','prj_applogs','worker','Worker',$1,$1)`},
	} {
		if _, err := pool.Exec(ctx, seed.statement, now); err != nil {
			t.Fatalf("seed %s: %v", seed.name, err)
		}
	}

	store := observability.NewPostgresStore(pool)
	const bearer = "runtime-action-app-logs-token"
	stack := postgresIdentityIntegrationStack(t, pool, now)
	stack.LogStore = store
	stack.APIBearerToken = bearer
	stack.ProductionAuthRequired = true
	operations := NewPostgresOperationStore(pool)
	deployments := NewPostgresDeploymentStore(pool)

	surfaces := []struct{ name, component string }{
		{"build", "app.build"},
		{"runtime", "app.runtime"},
		{"http", "app.http"},
	}
	// The target is seeded first, so falling back to the newest deployment
	// instead of the linked one would be visible.
	for index, seed := range []struct{ operationID, deploymentID, serviceID string }{
		{"op_applogs", "dep_applogs", "svc_applogs"},
		{"op_applogs_other", "dep_applogs_other", "svc_applogs_other"},
	} {
		seedProgressDeployment(
			t, ctx, operations, deployments,
			seed.operationID, seed.deploymentID, "prj_applogs", seed.serviceID, "env_applogs",
			now.Add(time.Duration(index)*time.Second),
		)
		for _, surface := range surfaces {
			message := surface.name + " " + seed.deploymentID
			if _, err := store.IngestLog(ctx, observability.LogRecord{
				ObservedAt: now,
				Scope: observability.Scope{
					ProjectID: "prj_applogs", EnvironmentID: "env_applogs",
					ServiceID: seed.serviceID, DeploymentID: seed.deploymentID,
				},
				Surface: surface.name, Stream: "stdout", Level: "info",
				Component: surface.component, Message: message,
				SourceKey: "runtime-action-app-logs", SourceSequence: message,
			}); err != nil {
				t.Fatalf("ingest %s: %v", message, err)
			}
		}
	}

	login, err := stack.IdentitySessions.Login(ctx, identity.LoginRequest{
		Email: "member-applogs@example.com", Password: password,
		ClientKind: "api", RemoteAddr: "192.0.2.42:443",
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	handler := NewRouterWithDataStack(stack)
	readLogs := func(operationID orailtypes.ID, token, label string) operationLogsResponse {
		t.Helper()
		response := tenantProgressRequest(
			handler, v1alphaPrefix+"/operations/"+string(operationID)+"/logs", token,
		)
		assertTenantProgressStatus(t, response, http.StatusOK, label)
		var body operationLogsResponse
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", label, err)
		}
		return body
	}
	assertTargetAppLogs := func(got []appLogSurface, label string) {
		t.Helper()
		if len(got) != len(surfaces) {
			t.Fatalf("%s app logs=%#v, want %d surfaces", label, got, len(surfaces))
		}
		for index, want := range surfaces {
			surface := got[index]
			if surface.Surface != want.name || !surface.Available ||
				surface.Count != 1 || len(surface.Entries) != 1 ||
				surface.Entries[0].Message != want.name+" dep_applogs" ||
				surface.Entries[0].Fields["deployment_id"] != "dep_applogs" {
				t.Errorf("%s %s surface=%#v, want only the dep_applogs record", label, want.name, surface)
			}
		}
	}
	assertNoPlatformEntries := func(got []appLogSurface, label string) {
		t.Helper()
		for _, surface := range got {
			if surface.Count != 0 || len(surface.Entries) != 0 {
				t.Errorf("%s platform surface=%#v, want no borrowed deployment records", label, surface)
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
			ServiceID: "svc_applogs", TargetID: "dep_applogs",
			Action: step.action, TriggerKey: "app-logs-" + string(step.action),
		})
		if err != nil {
			t.Fatalf("commit %s: %v", step.action, err)
		}
		operationID := result.Operation.ID
		compare := func(label string) {
			t.Helper()
			human := readLogs(operationID, login.AccessToken, "signed-in "+label)
			operator := readLogs(operationID, bearer, "operator "+label)
			assertTargetAppLogs(human.AppLogs, "signed-in "+label)
			assertTargetAppLogs(operator.AppLogs, "operator "+label)
			if !reflect.DeepEqual(operator.AppLogs, human.AppLogs) {
				t.Errorf("%s operator app logs=%#v, want the signed-in view %#v", label, operator.AppLogs, human.AppLogs)
			}
			assertNoPlatformEntries(human.PlatformLogs, "signed-in "+label)
			assertNoPlatformEntries(operator.PlatformLogs, "operator "+label)
		}
		compare(string(step.action))

		// The durable link decides, whatever the free-form event text claims.
		if _, err := operations.AppendEvent(ctx, OperationEvent{
			OperationID: operationID, State: orailtypes.OperationQueued,
			Message: "runtime action note deployment_id=dep_applogs_other",
		}); err != nil {
			t.Fatalf("append %s event: %v", step.action, err)
		}
		compare(string(step.action) + " with a foreign event")

		if _, err := actions.BeginRuntimeAction(ctx, result.ActionID, string(operationID)); err != nil {
			t.Fatalf("begin %s: %v", step.action, err)
		}
		if err := actions.CompleteRuntimeAction(ctx, result.ActionID, step.runtimeState); err != nil {
			t.Fatalf("complete %s: %v", step.action, err)
		}
	}

	// The operation that created the deployment keeps working as before.
	assertTargetAppLogs(readLogs("op_applogs", bearer, "operator deploy").AppLogs, "operator deploy")

	// An operation that no deployment or runtime action owns exposes nothing.
	if _, err := operations.Create(ctx, orailtypes.Operation{
		ID: "op_applogs_unlinked", Kind: "deploy", State: orailtypes.OperationQueued,
	}); err != nil {
		t.Fatalf("create unlinked operation: %v", err)
	}
	if _, err := operations.AppendEvent(ctx, OperationEvent{
		OperationID: "op_applogs_unlinked", State: orailtypes.OperationQueued,
		Message: "stop accepted for deployment dep_applogs",
	}); err != nil {
		t.Fatalf("append unlinked event: %v", err)
	}
	unlinked := readLogs("op_applogs_unlinked", bearer, "operator unlinked")
	for _, surface := range append(unlinked.AppLogs, unlinked.PlatformLogs...) {
		if surface.Count != 0 || len(surface.Entries) != 0 {
			t.Errorf("unlinked %s surface=%#v, want no deployment logs", surface.Surface, surface)
		}
	}
	assertTenantProgressStatus(
		t,
		tenantProgressRequest(handler, v1alphaPrefix+"/operations/op_applogs_unlinked/logs", login.AccessToken),
		http.StatusNotFound,
		"signed-in unlinked",
	)
}
