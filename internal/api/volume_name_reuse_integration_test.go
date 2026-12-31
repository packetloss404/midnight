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
	"github.com/midnight/midnight/migrations"
)

// The volume routes accept only operator tokens. Signed-in users create volumes
// through environment changesets, which have their own test.
func TestVolumeRoutesReuseTheNameOfADeletedVolume(t *testing.T) {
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
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, seed := range []string{
		`INSERT INTO workspaces (id,slug,display_name,created_at,updated_at)
			VALUES ('wrk_volume','volume','Volume',$1,$1)`,
		`INSERT INTO projects (id,workspace_id,slug,display_name,created_at,updated_at)
			VALUES ('prj_volume','wrk_volume','shop','Shop',$1,$1)`,
		`INSERT INTO environments (id,project_id,slug,name,tier,created_at,updated_at)
			VALUES ('env_volume','prj_volume','production','Production','production',$1,$1)`,
		`INSERT INTO services (id,project_id,slug,display_name,created_at,updated_at)
			VALUES ('svc_volume','prj_volume','web','Web',$1,$1)`,
	} {
		if _, err := pool.Exec(ctx, seed, now); err != nil {
			t.Fatalf("seed: %v\n%s", err, seed)
		}
	}
	stack := postgresIdentityIntegrationStack(t, pool, now)
	stack.APIBearerToken = "volume-integration-operator"
	handler := NewRouterWithDataStack(stack)
	request := func(method, path, key, body string) (int, []byte) {
		t.Helper()
		response := doRouterRequest(handler, method, v1alphaPrefix+path, body, map[string]string{
			"Authorization": "Bearer " + stack.APIBearerToken, "Idempotency-Key": key,
		})
		return response.Code, response.Body.Bytes()
	}

	const body = `{"project_id":"prj_volume","environment_id":"env_volume","service_id":"svc_volume","name":"data","mount_path":"/data"}`
	seen := map[string]bool{}
	for _, round := range []string{"first", "second", "third"} {
		status, raw := request(http.MethodPost, "/volumes", round+"-create", body)
		var created VolumeView
		if err := json.Unmarshal(raw, &created); err != nil || status != http.StatusCreated {
			t.Fatalf("%s create = %d %s err=%v", round, status, raw, err)
		}
		if created.ID == "" || seen[created.ID] {
			t.Fatalf("%s create returned ID %q, want a new one", round, created.ID)
		}
		seen[created.ID] = true
		if status, raw := request(http.MethodPost, "/volumes", round+"-duplicate", body); status != http.StatusConflict {
			t.Fatalf("%s create while the name is in use = %d %s, want 409", round, status, raw)
		}
		if status, raw := request(http.MethodDelete, "/volumes/"+created.ID, round+"-delete", ""); status >= 300 {
			t.Fatalf("%s delete = %d %s", round, status, raw)
		}
	}
}
