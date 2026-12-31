//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/bootstrap"
	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/failurecodes"
	"github.com/midnight/midnight/internal/identity"
	"github.com/midnight/midnight/migrations"
)

// A signed-in user can only delete a service by quoting the version a read
// gave them, so the tenant reads must publish the stored version.
func TestTenantServiceDeleteAcceptsTheVersionAHumanSessionRead(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	container, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	pool := newBootPool(t, ctx, dsn)
	defer pool.Close()
	runner := &pg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}
	if _, err := runner.Up(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	password := "service delete correct horse battery staple"
	passwordHash, err := bootstrap.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id,email,display_name,password_hash,session_generation,created_at,updated_at)
			VALUES ('usr_delete_admin','admin-delete@example.com','Admin',$1,1,$2,$2)`, []any{passwordHash, now}},
		{`INSERT INTO workspaces (id,slug,display_name,created_at,updated_at)
			VALUES ('wrk_delete','delete','Delete',$1,$1)`, []any{now}},
		{`INSERT INTO workspace_members (workspace_id,user_id,role,invited_at,accepted_at,created_at,updated_at)
			VALUES ('wrk_delete','usr_delete_admin','admin',$1,$1,$1,$1)`, []any{now}},
		{`INSERT INTO projects (id,workspace_id,slug,display_name,created_at,updated_at)
			VALUES ('prj_delete','wrk_delete','shop','Shop',$1,$1)`, []any{now}},
		// Version 4 cannot be confused with the zero value or a fresh row.
		{`INSERT INTO services (id,project_id,slug,display_name,resource_version,created_at,updated_at)
			VALUES ('svc_delete','prj_delete','web','Web',4,$1,$1)`, []any{now}},
	} {
		if _, err := pool.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatalf("seed: %v\n%s", err, seed.sql)
		}
	}

	stack := postgresIdentityIntegrationStack(t, pool, now)
	handler := NewRouterWithDataStack(stack)
	login, err := stack.IdentitySessions.Login(ctx, identity.LoginRequest{
		Email: "admin-delete@example.com", Password: password, ClientKind: "api",
		RemoteAddr: "192.0.2.40:443",
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	authorization := "Bearer " + login.AccessToken
	const servicePath = v1alphaPrefix + "/services/svc_delete"

	read := doRouterRequest(handler, http.MethodGet, servicePath, "", map[string]string{"Authorization": authorization})
	if read.Code != http.StatusOK {
		t.Fatalf("service read = %d %s", read.Code, read.Body.String())
	}
	var service Service
	if err := json.Unmarshal(read.Body.Bytes(), &service); err != nil {
		t.Fatal(err)
	}
	etag := read.Header().Get("ETag")
	if service.ResourceVersion != 4 || etag != `"4"` {
		t.Fatalf("service read published resource_version=%d ETag=%q, want the stored version 4", service.ResourceVersion, etag)
	}

	for _, path := range []string{
		v1alphaPrefix + "/services",
		v1alphaPrefix + "/services?project_id=prj_delete",
	} {
		list := doRouterRequest(handler, http.MethodGet, path, "", map[string]string{"Authorization": authorization})
		if list.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, list.Code, list.Body.String())
		}
		var services []Service
		if err := json.Unmarshal(list.Body.Bytes(), &services); err != nil {
			t.Fatalf("GET %s: %v body=%s", path, err, list.Body.String())
		}
		if len(services) != 1 || services[0].ResourceVersion != 4 {
			t.Fatalf("GET %s = %#v, want one service at version 4", path, services)
		}
	}

	remove := func(key, ifMatch string) (int, string) {
		t.Helper()
		response := doRouterRequest(handler, http.MethodDelete, servicePath, "", map[string]string{
			"Authorization": authorization, "Idempotency-Key": key, "If-Match": ifMatch,
		})
		if response.Code == http.StatusOK {
			return response.Code, ""
		}
		return response.Code, serviceDeleteProblemCode(t, response)
	}
	if status, code := remove("delete-stale", `"3"`); status != http.StatusPreconditionFailed ||
		code != string(failurecodes.PreconditionFailed) {
		t.Fatalf("stale delete = %d %s, want 412", status, code)
	}
	if status, code := remove("delete-current", etag); status != http.StatusOK {
		t.Fatalf("delete with the version just read = %d %s, want 200", status, code)
	}
	gone := doRouterRequest(handler, http.MethodGet, servicePath, "", map[string]string{"Authorization": authorization})
	if gone.Code != http.StatusNotFound {
		t.Fatalf("read after delete = %d %s, want 404", gone.Code, gone.Body.String())
	}

	// The deleted row stays in the table and must not keep its slug.
	create := func(key string) (int, Service) {
		t.Helper()
		response := doRouterRequest(handler, http.MethodPost, v1alphaPrefix+"/services",
			`{"project_id":"prj_delete","slug":"web"}`,
			map[string]string{"Authorization": authorization, "Idempotency-Key": key})
		var created Service
		if response.Code == http.StatusCreated {
			if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
				t.Fatal(err)
			}
		}
		return response.Code, created
	}
	if status, created := create("create-again"); status != http.StatusCreated ||
		created.ID == "" || created.ID == "svc_delete" {
		t.Fatalf("create after delete = %d %q, want 201 with a new id", status, created.ID)
	}
	if status, _ := create("create-duplicate"); status != http.StatusConflict {
		t.Fatalf("create while the slug is in use = %d, want 409", status)
	}
}
