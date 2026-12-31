//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/failurecodes"
	githubapp "github.com/midnight/midnight/internal/integrations/github"
	"github.com/midnight/midnight/internal/router"
	"github.com/midnight/midnight/internal/secrets"
	"github.com/midnight/midnight/migrations"
)

// previewCleanup drives the cleanup of closed previews, and plays the worker
// that applies the actions it requests.
type previewCleanup struct {
	t         *testing.T
	ctx       context.Context
	pool      *pg.Pool
	now       time.Time
	actions   *PostgresDeploymentActionStore
	lifecycle *PostgresGitHubPreviewLifecycle
	intent    func(number int, sha string) githubapp.DeployIntent
}

func newPreviewCleanup(t *testing.T) *previewCleanup {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	container, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	pool := newBootPool(t, ctx, dsn)
	t.Cleanup(pool.Close)
	if _, err := (&pg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}).Up(ctx); err != nil {
		t.Fatal(err)
	}
	c := &previewCleanup{t: t, ctx: ctx, pool: pool, now: time.Now().UTC().Truncate(time.Second)}
	clock := func() time.Time { return c.now }

	resources := NewPostgresResourceStore(pool)
	project, err := resources.CreateProject(ctx, Project{WorkspaceID: DefaultWorkspaceID, Slug: "cleanup", DisplayName: "Cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	production, err := resources.CreateEnvironment(ctx, Environment{ProjectID: project.ID, Slug: "production", Name: "Production", Tier: "production"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := resources.CreateService(ctx, Service{ProjectID: project.ID, Slug: "web", DisplayName: "Web"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO service_environment_configs (project_id,service_id,environment_id,version,builder,target_port,replicas)
		VALUES ($1,$2,$3,1,'railpack',8080,1)`, project.ID, service.ID, production.ID); err != nil {
		t.Fatal(err)
	}
	links := githubapp.NewSourceLinkStore(pool)
	links.Now = clock
	var installation githubapp.InstallationGrant
	var repository githubapp.RepositoryGrant
	var link githubapp.DurableServiceLink
	if err := pool.WithTx(ctx, func(tx *pg.Tx) error {
		var err error
		if installation, err = links.PutInstallationGrantInTx(ctx, tx, githubapp.InstallationGrant{
			WorkspaceID: DefaultWorkspaceID, InstallationID: 77, AccountLogin: "acme",
			TargetType: "Organization", GrantedByActor: "recovery:test"}); err != nil {
			return err
		}
		if repository, err = links.PutRepositoryGrantInTx(ctx, tx, githubapp.RepositoryGrant{
			WorkspaceID: DefaultWorkspaceID, InstallationID: 77, RepositoryID: 7700,
			Repository: "acme/web", CloneURL: "https://github.com/acme/web.git",
			DefaultBranch: "main", VerifiedAt: c.now, GrantedByActor: "recovery:test"}); err != nil {
			return err
		}
		link, err = links.PutServiceLinkInTx(ctx, tx, githubapp.DurableServiceLink{
			ServiceID: string(service.ID), ProjectID: string(project.ID), WorkspaceID: DefaultWorkspaceID,
			Link: githubapp.ServiceLink{InstallationID: 77, RepositoryID: 7700, Repo: "acme/web",
				Branch: "main", CloneURL: "https://github.com/acme/web.git"}, AutoDeploy: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	keyProvider, err := secrets.NewMemoryKeyProvider([]byte("0123456789abcdef0123456789abcdef"), 1)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.NewPostgresDurableRouteStore(pool)
	routes.Now = clock
	c.actions = NewPostgresDeploymentActionStore(pool)
	c.actions.Now = clock
	c.lifecycle = NewPostgresGitHubPreviewLifecycle(pool, canonicalSourceLinkLookup{store: links}, keyProvider, routes, c.actions, "apps.example.test")
	c.lifecycle.Now = clock
	c.intent = func(number int, sha string) githubapp.DeployIntent {
		return previewIntegrationIntent(service, project, installation, repository, link, number, strings.Repeat(sha, 40), false)
	}
	return c
}

func (c *previewCleanup) exec(sql string, args ...any) {
	c.t.Helper()
	if _, err := c.pool.Exec(c.ctx, sql, args...); err != nil {
		c.t.Fatal(err)
	}
}

func (c *previewCleanup) text(sql string, args ...any) string {
	c.t.Helper()
	var out string
	if err := c.pool.QueryRow(c.ctx, sql, args...).Scan(&out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

// push prepares the preview of a pull request for a new commit and attaches a
// deployment in state building.
func (c *previewCleanup) push(number int, sha string) (PreviewPreparation, string) {
	c.t.Helper()
	c.now = c.now.Add(time.Minute)
	prepared, err := c.lifecycle.PreparePullRequest(c.ctx, c.intent(number, sha))
	if err != nil {
		c.t.Fatalf("prepare preview: %v", err)
	}
	id := fmt.Sprintf("dep_preview_%d_%s", number, sha)
	c.exec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state,created_at,updated_at)
		SELECT $1,project_id,service_id,environment_id,'deploy_source','queued',$3,$3
		  FROM github_pull_request_previews WHERE id=$2`, id, prepared.PreviewID, c.now)
	c.exec(`UPDATE github_pull_request_previews SET deployment_id=$1,state='deploying' WHERE id=$2`, id, prepared.PreviewID)
	c.exec(`UPDATE deployments SET state='building' WHERE id=$1`, id)
	return prepared, id
}

func (c *previewCleanup) activate(id string) {
	c.t.Helper()
	c.exec(`UPDATE deployments SET state='superseded',active=FALSE,runtime_desired_state='stopped',runtime_observed_state='stopped'
		WHERE active AND environment_id=(SELECT environment_id FROM deployments WHERE id=$1)`, id)
	c.exec(`UPDATE deployments SET state='deploying' WHERE id=$1`, id)
	c.exec(`UPDATE deployments SET state='active',active=TRUE,runtime_desired_state='running',runtime_observed_state='running',
		completed_at=$2 WHERE id=$1`, id, c.now)
}

func (c *previewCleanup) fail(id string) {
	c.t.Helper()
	c.exec(`UPDATE deployments SET state='failed',failure_code='BUILD_FAILED',completed_at=$2 WHERE id=$1`, id, c.now)
}

func (c *previewCleanup) close(prepared PreviewPreparation, number int) {
	c.t.Helper()
	intent := c.intent(number, "a")
	intent.Preview.DeliveryID = "delivery-close"
	if _, err := c.lifecycle.ClosePullRequest(c.ctx, previewCloseIntent(intent, prepared)); err != nil {
		c.t.Fatalf("close preview: %v", err)
	}
}

// pass runs one cleanup pass and returns the actions that wait for the worker,
// as "<action> <deployment>".
func (c *previewCleanup) pass() string {
	c.t.Helper()
	if _, err := c.lifecycle.Reconcile(c.ctx, 25); err != nil {
		c.t.Fatalf("reconcile previews: %v", err)
	}
	return c.text(`SELECT COALESCE(string_agg(action||' '||deployment_id,', ' ORDER BY deployment_id),'')
		FROM deployment_runtime_actions WHERE state='queued'`)
}

// work applies the waiting actions, or fails them.
func (c *previewCleanup) work(succeed bool) {
	c.t.Helper()
	rows, err := c.pool.Query(c.ctx, `SELECT id,operation_id,action FROM deployment_runtime_actions WHERE state='queued'`)
	if err != nil {
		c.t.Fatal(err)
	}
	var queued [][3]string
	for rows.Next() {
		var action [3]string
		if err := rows.Scan(&action[0], &action[1], &action[2]); err != nil {
			c.t.Fatal(err)
		}
		queued = append(queued, action)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		c.t.Fatal(err)
	}
	for _, action := range queued {
		if _, err := c.actions.BeginRuntimeAction(c.ctx, action[0], action[1]); err != nil {
			c.t.Fatal(err)
		}
		if succeed {
			err = c.actions.CompleteRuntimeAction(c.ctx, action[0], map[string]string{"stop": "stopped", "remove": "removed"}[action[2]])
		} else {
			err = c.actions.FailRuntimeAction(c.ctx, action[0], failurecodes.AgentRuntimeUnavailable, "host is unreachable")
		}
		if err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c *previewCleanup) expectPass(when, want string) {
	c.t.Helper()
	if got := c.pass(); got != want {
		c.t.Fatalf("%s: waiting actions = %q, want %q", when, got, want)
	}
}

func (c *previewCleanup) expectPreview(when string, prepared PreviewPreparation, want string) {
	c.t.Helper()
	got := c.text(`SELECT p.state||CASE WHEN e.deleted_at IS NULL THEN '' ELSE ' environment deleted' END
		FROM github_pull_request_previews p JOIN environments e ON e.id=p.environment_id WHERE p.id=$1`, prepared.PreviewID)
	if got != want {
		c.t.Fatalf("%s: preview = %q, want %q", when, got, want)
	}
}

func TestClosedPreviewCleanupCoversEveryDeployment(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	c := newPreviewCleanup(t)
	const deleted = "deleted environment deleted"

	t.Run("newest deployment failed", func(t *testing.T) {
		c.t = t
		_, running := c.push(1, "a")
		c.activate(running)
		prepared, failed := c.push(1, "b")
		c.fail(failed)
		c.close(prepared, 1)
		c.expectPass("after the close", "stop "+running)
		c.work(true)
		c.expectPass("after the stop", "remove "+running)
		c.expectPreview("before the remove", prepared, "deleting")
		c.work(true)
		c.expectPass("after the remove", "remove "+failed)
		c.work(true)
		c.expectPass("at the end", "")
		c.expectPreview("at the end", prepared, deleted)
	})

	t.Run("refreshed without a deployment", func(t *testing.T) {
		c.t = t
		_, running := c.push(2, "a")
		c.activate(running)
		c.now = c.now.Add(time.Minute)
		prepared, err := c.lifecycle.PreparePullRequest(c.ctx, c.intent(2, "b"))
		if err != nil {
			t.Fatal(err)
		}
		c.close(prepared, 2)
		c.expectPass("after the close", "stop "+running)
		c.work(true)
		c.expectPass("after the stop", "remove "+running)
		c.work(true)
		c.expectPass("at the end", "")
		c.expectPreview("at the end", prepared, deleted)
	})

	t.Run("deployment still in progress", func(t *testing.T) {
		c.t = t
		_, running := c.push(3, "a")
		c.activate(running)
		prepared, building := c.push(3, "b")
		c.close(prepared, 3)
		// What runs already does not wait for the build.
		c.expectPass("after the close", "stop "+running)
		c.work(true)
		c.expectPass("after the stop", "remove "+running)
		c.work(true)
		c.expectPass("while it builds", "")
		c.expectPreview("while it builds", prepared, "deleting")
		c.activate(building)
		c.expectPass("once it runs", "stop "+building)
		c.work(true)
		c.expectPass("after its stop", "remove "+building)
		c.work(true)
		c.expectPass("at the end", "")
		c.expectPreview("at the end", prepared, deleted)
	})

	t.Run("failed action", func(t *testing.T) {
		c.t = t
		prepared, running := c.push(4, "a")
		c.activate(running)
		c.close(prepared, 4)
		for attempt := 1; attempt <= 3; attempt++ {
			c.expectPass(fmt.Sprintf("attempt %d", attempt), "stop "+running)
			c.work(false)
			c.expectPass("right after a failure", "")
			c.expectPreview("right after a failure", prepared, "deleting")
			c.now = c.now.Add(time.Duration(attempt) * time.Minute)
		}
		c.expectPass("last attempt", "stop "+running)
		c.work(true)
		c.expectPass("after the stop", "remove "+running)
		c.work(false)
		c.now = c.now.Add(time.Minute)
		c.expectPass("after a failed remove", "remove "+running)
		c.work(true)
		c.expectPass("at the end", "")
		c.expectPreview("at the end", prepared, deleted)
	})

	t.Run("left running by an earlier release", func(t *testing.T) {
		c.t = t
		prepared, running := c.push(5, "a")
		c.activate(running)
		c.now = c.now.Add(time.Minute)
		c.exec(`UPDATE github_pull_request_previews SET state='deleted',closed_at=$2,updated_at=$2,delete_after=$2,deployment_id=NULL WHERE id=$1`, prepared.PreviewID, c.now)
		c.exec(`UPDATE environments SET deleted_at=$2 WHERE id=$1`, prepared.EnvironmentID, c.now)
		c.expectPass("first pass", "stop "+running)
		c.expectPreview("first pass", prepared, "deleting environment deleted")
		c.work(true)
		c.expectPass("after the stop", "remove "+running)
		c.work(true)
		c.expectPass("at the end", "")
		c.expectPreview("at the end", prepared, deleted)
	})

	t.Run("previews that wait do not hold up others", func(t *testing.T) {
		c.t = t
		waiting, _ := c.push(6, "a")
		c.close(waiting, 6)
		prepared, running := c.push(7, "a")
		c.activate(running)
		c.close(prepared, 7)
		if _, err := c.lifecycle.Reconcile(c.ctx, 1); err != nil {
			t.Fatal(err)
		}
		if got := c.text(`SELECT count(*)::text FROM deployment_runtime_actions WHERE deployment_id=$1`, running); got != "1" {
			t.Fatalf("%s actions for the second preview, want 1", got)
		}
	})
}
