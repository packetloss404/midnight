//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/bootstrap"
	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/identity"
	"github.com/midnight/midnight/migrations"
	"github.com/midnight/midnight/pkg/orailtypes"
)

// Stop, restart and remove run under their own operation, linked to the
// deployment through deployment_runtime_actions rather than
// deployments.operation_id. The session that starts one must be able to follow
// it, and nobody outside the deployment's environment may learn it exists.
func TestTenantRuntimeActionOperationProgressAuthorization(t *testing.T) {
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

	now := time.Date(2026, 7, 28, 20, 0, 0, 0, time.UTC)
	password := "runtime action correct horse battery staple"
	passwordHash, err := bootstrap.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (
			id, email, display_name, password_hash, session_generation,
			created_at, updated_at
		) VALUES
			('usr_action_member','member-action@example.com','Member',$1,1,$2,$2),
			('usr_action_viewer','viewer-action@example.com','Viewer',$1,1,$2,$2),
			('usr_action_admin','admin-action@example.com','Admin',$1,1,$2,$2),
			('usr_action_foreign','foreign-action@example.com','Foreign',$1,1,$2,$2)`,
		passwordHash,
		now,
	); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	for _, seed := range []struct{ name, statement string }{
		{"workspaces", `
			INSERT INTO workspaces (id, slug, display_name, created_at, updated_at)
			VALUES
				('wrk_action_a','action-a','Action A',$1,$1),
				('wrk_action_b','action-b','Action B',$1,$1)`},
		{"projects", `
			INSERT INTO projects (
				id, workspace_id, slug, display_name, created_at, updated_at
			) VALUES
				('prj_action_a','wrk_action_a','app','App',$1,$1),
				('prj_action_b','wrk_action_b','foreign','Foreign',$1,$1)`},
		{"workspace members", `
			INSERT INTO workspace_members (
				workspace_id, user_id, role, invited_at, accepted_at,
				created_at, updated_at
			) VALUES
				('wrk_action_a','usr_action_member','member',$1,$1,$1,$1),
				('wrk_action_a','usr_action_viewer','viewer',$1,$1,$1,$1),
				('wrk_action_a','usr_action_admin','admin',$1,$1,$1,$1),
				('wrk_action_b','usr_action_foreign','admin',$1,$1,$1,$1)`},
		{"environments", `
			INSERT INTO environments (
				id, project_id, slug, name, tier, access_restricted,
				created_at, updated_at
			) VALUES
				('env_action_public','prj_action_a','production','Production','production',FALSE,$1,$1),
				('env_action_restricted','prj_action_a','secret','Secret','staging',TRUE,$1,$1)`},
		{"services", `
			INSERT INTO services (
				id, project_id, slug, display_name, created_at, updated_at
			) VALUES
				('svc_action_a','prj_action_a','api','API',$1,$1)`},
	} {
		if _, err := pool.Exec(ctx, seed.statement, now); err != nil {
			t.Fatalf("seed %s: %v", seed.name, err)
		}
	}

	stack := postgresIdentityIntegrationStack(t, pool, now)
	operationStore, ok := stack.OperationStore.(*PostgresOperationStore)
	if !ok {
		t.Fatalf("OperationStore=%T, want *PostgresOperationStore", stack.OperationStore)
	}
	deploymentStore, ok := stack.DeploymentStore.(*PostgresDeploymentStore)
	if !ok {
		t.Fatalf("DeploymentStore=%T, want *PostgresDeploymentStore", stack.DeploymentStore)
	}
	for _, target := range []struct{ operationID, deploymentID, environmentID string }{
		{"op_action_public", "dep_action_public", "env_action_public"},
		{"op_action_restricted", "dep_action_restricted", "env_action_restricted"},
	} {
		seedProgressDeployment(
			t,
			ctx,
			operationStore,
			deploymentStore,
			target.operationID,
			target.deploymentID,
			"prj_action_a",
			"svc_action_a",
			target.environmentID,
			now,
		)
	}

	login := func(email string) string {
		t.Helper()
		result, err := stack.IdentitySessions.Login(ctx, identity.LoginRequest{
			Email:      email,
			Password:   password,
			ClientKind: "api",
			RemoteAddr: "192.0.2.41:443",
		})
		if err != nil {
			t.Fatalf("login %s: %v", email, err)
		}
		return result.AccessToken
	}
	member := login("member-action@example.com")
	viewer := login("viewer-action@example.com")
	admin := login("admin-action@example.com")
	foreign := login("foreign-action@example.com")
	handler := NewRouterWithDataStack(stack)

	started := 0
	start := func(token, deploymentID, action string) DeploymentActionResult {
		t.Helper()
		started++
		response := doRouterRequest(
			handler,
			http.MethodPost,
			tenantDeploymentActionIdempotencyPath("svc_action_a", deploymentID, action),
			"",
			map[string]string{
				"Authorization":   "Bearer " + token,
				"Idempotency-Key": fmt.Sprintf("runtime-action-%d", started),
			},
		)
		assertTenantProgressStatus(t, response, http.StatusAccepted, "start "+action)
		var result DeploymentActionResult
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode %s result: %v", action, err)
		}
		if result.Operation.ID == "" || result.ActionID == "" {
			t.Fatalf("%s result=%#v, want an operation and a runtime action", action, result)
		}
		return result
	}
	operationPath := func(id orailtypes.ID, suffix string) string {
		return v1alphaPrefix + "/operations/" + string(id) + suffix
	}
	assertConcealed := func(id orailtypes.ID, label, token string) {
		t.Helper()
		for _, suffix := range []string{"", "/events", "/events?stream=sse", "/logs"} {
			response := tenantProgressRequest(handler, operationPath(id, suffix), token)
			assertTenantProgressStatus(t, response, http.StatusNotFound, label+suffix)
			body := response.Body.String()
			if !strings.Contains(body, `"code":"OPERATION_NOT_FOUND"`) ||
				strings.Contains(body, "prj_action_a") ||
				strings.Contains(body, "svc_action_a") ||
				strings.Contains(body, "dep_action_") {
				t.Fatalf("%s%s body=%s, want a concealed 404", label, suffix, body)
			}
		}
	}
	finish := func(result DeploymentActionResult, runtimeState string) {
		t.Helper()
		operationID := result.Operation.ID
		actions := NewPostgresDeploymentActionStore(pool)
		if _, err := actions.BeginRuntimeAction(ctx, result.ActionID, string(operationID)); err != nil {
			t.Fatalf("begin runtime action: %v", err)
		}
		if err := actions.CompleteRuntimeAction(ctx, result.ActionID, runtimeState); err != nil {
			t.Fatalf("complete runtime action: %v", err)
		}
		for _, state := range []orailtypes.OperationState{
			orailtypes.OperationRunning,
			orailtypes.OperationSucceeded,
		} {
			if _, err := operationStore.Transition(ctx, operationID, state); err != nil {
				t.Fatalf("transition operation to %s: %v", state, err)
			}
			if _, err := operationStore.AppendEvent(ctx, OperationEvent{
				OperationID: operationID,
				State:       state,
				Message:     "runtime action " + string(state),
			}); err != nil {
				t.Fatalf("append %s event: %v", state, err)
			}
		}
	}

	for _, step := range []struct{ action, runtimeState string }{
		{"stop", "stopped"},
		{"restart", "running"},
		{"stop", "stopped"},
		{"remove", "removed"},
	} {
		result := start(member, "dep_action_public", step.action)
		operationID := result.Operation.ID

		readState := func(want orailtypes.OperationState) {
			t.Helper()
			response := tenantProgressRequest(handler, operationPath(operationID, ""), member)
			assertTenantProgressStatus(t, response, http.StatusOK, "member "+step.action)
			var operation orailtypes.Operation
			if err := json.Unmarshal(response.Body.Bytes(), &operation); err != nil {
				t.Fatal(err)
			}
			if operation.ID != operationID || operation.State != want {
				t.Fatalf("%s operation=%#v, want %s %s", step.action, operation, operationID, want)
			}
		}
		readState(orailtypes.OperationQueued)
		assertConcealed(operationID, "foreign queued "+step.action, foreign)

		finish(result, step.runtimeState)
		readState(orailtypes.OperationSucceeded)
		for _, suffix := range []string{"/events", "/events?stream=sse"} {
			response := tenantProgressRequest(handler, operationPath(operationID, suffix), member)
			assertTenantProgressStatus(t, response, http.StatusOK, "member "+step.action+suffix)
			body := response.Body.String()
			if !strings.Contains(body, step.action+" accepted for deployment dep_action_public") ||
				!strings.Contains(body, "runtime action SUCCEEDED") {
				t.Fatalf("%s%s body=%s, want the full event history", step.action, suffix, body)
			}
		}
		assertTenantProgressStatus(
			t,
			tenantProgressRequest(handler, operationPath(operationID, "/logs"), member),
			http.StatusOK,
			"member "+step.action+" logs",
		)
		assertTenantProgressStatus(
			t,
			tenantProgressRequest(handler, operationPath(operationID, ""), viewer),
			http.StatusOK,
			"viewer "+step.action,
		)
		assertTenantProgressStatus(
			t,
			tenantProgressRequest(handler, operationPath(operationID, "/logs"), viewer),
			http.StatusNotFound,
			"viewer "+step.action+" logs capability denial",
		)
		assertConcealed(operationID, "foreign finished "+step.action, foreign)
	}

	restricted := start(admin, "dep_action_restricted", "stop")
	assertTenantProgressStatus(
		t,
		tenantProgressRequest(handler, operationPath(restricted.Operation.ID, ""), admin),
		http.StatusOK,
		"admin restricted stop",
	)
	assertConcealed(restricted.Operation.ID, "member restricted stop", member)
	assertConcealed(restricted.Operation.ID, "foreign restricted stop", foreign)
}
