//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	githubapp "github.com/midnight/midnight/internal/integrations/github"
	"github.com/midnight/midnight/internal/queue"
	"github.com/midnight/midnight/internal/router"
	"github.com/midnight/midnight/internal/secrets"
	"github.com/midnight/midnight/internal/serviceconfig"
	"github.com/midnight/midnight/migrations"
	"github.com/midnight/midnight/pkg/orailtypes"
)

func TestGitHubPreviewLifecycleCreatesIsolatesAttachesAndCleansUp(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	container, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = container.Terminate(ctx) })
	pool := newBootPool(t, ctx, dsn)
	defer pool.Close()
	if _, err := (&pg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}).Up(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	resources := NewPostgresResourceStore(pool)
	project, err := resources.CreateProject(ctx, Project{WorkspaceID: DefaultWorkspaceID, Slug: "preview-proof", DisplayName: "Preview proof"})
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
	if _, err := pool.Exec(ctx, `INSERT INTO service_environment_configs (
		project_id,service_id,environment_id,version,builder,target_port,replicas,
		cpu_limit_millicores,memory_limit_mib
	) VALUES ($1,$2,$3,3,'railpack',8080,4,500,256)`, project.ID, service.ID, production.ID); err != nil {
		t.Fatal(err)
	}

	keyProvider, err := secrets.NewMemoryKeyProvider([]byte("0123456789abcdef0123456789abcdef"), 1)
	if err != nil {
		t.Fatal(err)
	}
	vault := secrets.NewVaultWithStore(keyProvider, secrets.DenyByDefault{}, secrets.NewPostgresEnvelopeStore(pool))
	for _, variable := range []struct {
		name  string
		scope secrets.Scope
	}{
		{"public_flag", secrets.ScopePlain}, {"api_token", secrets.ScopeSecret}, {"root_key", secrets.ScopeSealed},
	} {
		if _, err := vault.Set(ctx, secrets.VariableInput{Name: variable.name, Workspace: DefaultWorkspaceID,
			Project: string(project.ID), Environment: string(production.ID), Service: string(service.ID),
			Scope: variable.scope, Plaintext: []byte("value-" + variable.name), ValueKind: "literal"}); err != nil {
			t.Fatal(err)
		}
	}

	links := githubapp.NewSourceLinkStore(pool)
	links.Now = func() time.Time { return now }
	var installation githubapp.InstallationGrant
	var repository githubapp.RepositoryGrant
	var link githubapp.DurableServiceLink
	if err := pool.WithTx(ctx, func(tx *pg.Tx) error {
		var err error
		installation, err = links.PutInstallationGrantInTx(ctx, tx, githubapp.InstallationGrant{
			WorkspaceID: DefaultWorkspaceID, InstallationID: 77, AccountLogin: "acme",
			TargetType: "Organization", GrantedByActor: "recovery:test"})
		if err != nil {
			return err
		}
		repository, err = links.PutRepositoryGrantInTx(ctx, tx, githubapp.RepositoryGrant{
			WorkspaceID: DefaultWorkspaceID, InstallationID: 77, RepositoryID: 7700,
			Repository: "acme/web", CloneURL: "https://github.com/acme/web.git",
			DefaultBranch: "main", VerifiedAt: now, GrantedByActor: "recovery:test"})
		if err != nil {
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

	routes := router.NewPostgresDurableRouteStore(pool)
	routes.Now = func() time.Time { return now }
	actions := NewPostgresDeploymentActionStore(pool)
	actions.Now = func() time.Time { return now }
	lifecycle := NewPostgresGitHubPreviewLifecycle(pool, canonicalSourceLinkLookup{store: links}, keyProvider, routes, actions, "apps.example.test")
	lifecycle.Now = func() time.Time { return now }

	intent := previewIntegrationIntent(service, project, installation, repository, link, 42, strings.Repeat("a", 40), false)
	prepared, err := lifecycle.PreparePullRequest(ctx, intent)
	if err != nil {
		t.Fatalf("prepare trusted preview: %v", err)
	}
	assertPreviewCopiedScopes(t, ctx, pool, prepared.EnvironmentID, []string{"plain", "secret"})
	var replicas int
	if err := pool.QueryRow(ctx, `SELECT replicas FROM service_environment_configs WHERE environment_id=$1 AND service_id=$2`, prepared.EnvironmentID, service.ID).Scan(&replicas); err != nil || replicas != 4 {
		t.Fatalf("trusted preview replicas=%d err=%v", replicas, err)
	}
	var previewCPU, previewMemory int
	if err := pool.QueryRow(ctx, `SELECT cpu_limit_millicores,memory_limit_mib FROM service_environment_configs WHERE environment_id=$1 AND service_id=$2`, prepared.EnvironmentID, service.ID).Scan(&previewCPU, &previewMemory); err != nil || previewCPU != 500 || previewMemory != 256 {
		t.Fatalf("preview limits=%d/%d err=%v, want the source's 500/256", previewCPU, previewMemory, err)
	}
	if !strings.HasPrefix(prepared.URL, "https://") || !strings.HasSuffix(prepared.URL, ".apps.example.test") {
		t.Fatalf("preview URL=%q", prepared.URL)
	}

	outbox := NewPostgresStagedWorkOutbox(pool)
	outbox.Now = func() time.Time { return now }
	op := orailtypes.Operation{ID: defaultOperationID(), Kind: "build", State: orailtypes.OperationQueued}
	deployment := DeploymentRecord{ID: mintID(orailtypes.IDPrefixDeployment), ProjectID: string(project.ID),
		ServiceID: string(service.ID), EnvironmentID: prepared.EnvironmentID, Action: deploy.ActionDeploySource,
		SourceType: "git", Repo: intent.CloneURL, Ref: intent.SHA, SHA: intent.SHA,
		OperationID: string(op.ID), TriggerKey: "preview-proof:42:a"}
	commitRequest := GitHubBuildIntakeCommit{
		Operation: op, Deployment: deployment, PreviewID: prepared.PreviewID, PreviewURL: prepared.URL,
		SourceAuthority: GitHubBuildSourceAuthority{WorkspaceID: DefaultWorkspaceID,
			ProjectID: string(project.ID), ServiceID: string(service.ID), InstallationID: 77,
			InstallationGrantResourceVersion: installation.ResourceVersion, RepositoryID: 7700,
			Repository: "acme/web", CloneURL: "https://github.com/acme/web.git",
			RepositoryGrantResourceVersion: repository.ResourceVersion, Branch: "main",
			LinkResourceVersion: link.ResourceVersion},
		Enqueue: queue.EnqueueRequest{Queue: queue.Build, PartitionKey: string(project.ID),
			ParentOperationID: string(op.ID), AvailableAt: now, Payload: []byte(`{"schema_version":"midnight.dev/deploy-job/v1alpha1"}`)},
		Now: now,
	}
	result, err := outbox.CommitGitHubBuildIntake(ctx, commitRequest)
	if err != nil {
		t.Fatalf("attach preview deployment: %v", err)
	}
	var state, attached string
	if err := pool.QueryRow(ctx, `SELECT state,COALESCE(deployment_id,'') FROM github_pull_request_previews WHERE id=$1`, prepared.PreviewID).Scan(&state, &attached); err != nil || state != "deploying" || attached != result.DeploymentID {
		t.Fatalf("attached preview state=%q deployment=%q err=%v", state, attached, err)
	}
	var routeBindings, comments int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM deployment_route_intents WHERE deployment_id=$1`, result.DeploymentID).Scan(&routeBindings); err != nil || routeBindings != 1 {
		t.Fatalf("route bindings=%d err=%v", routeBindings, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM github_pull_request_preview_comments WHERE preview_id=$1`, prepared.PreviewID).Scan(&comments); err != nil || comments != 1 {
		t.Fatalf("comments=%d err=%v", comments, err)
	}

	for index, next := range []string{"building", "deploying", "active"} {
		active := next == "active"
		if _, err := pool.Exec(ctx, `UPDATE deployments SET state=$1,active=$2,
			completed_at=CASE WHEN $2 THEN $3 ELSE completed_at END,updated_at=$3 WHERE id=$4`,
			next, active, now.Add(time.Duration(index+1)*time.Minute), result.DeploymentID); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT state FROM github_pull_request_previews WHERE id=$1`, prepared.PreviewID).Scan(&state); err != nil || state != "ready" {
		t.Fatalf("ready state=%q err=%v", state, err)
	}
	replayedPreparation, err := lifecycle.PreparePullRequest(ctx, intent)
	if err != nil || replayedPreparation != prepared {
		t.Fatalf("replayed preparation=%#v err=%v", replayedPreparation, err)
	}
	replayedCommit, err := outbox.CommitGitHubBuildIntake(ctx, commitRequest)
	if err != nil || replayedCommit.Created || replayedCommit.DeploymentID != result.DeploymentID {
		t.Fatalf("replayed commit=%#v err=%v", replayedCommit, err)
	}
	if err := pool.QueryRow(ctx, `SELECT state FROM github_pull_request_previews WHERE id=$1`, prepared.PreviewID).Scan(&state); err != nil || state != "ready" {
		t.Fatalf("replayed ready state=%q err=%v", state, err)
	}
	commentStore := &githubapp.PostgresPreviewCommentStore{Pool: pool}
	claimed, err := commentStore.ClaimPreviewComments(ctx, githubapp.PreviewCommentClaimRequest{Limit: 25, Now: now.Add(4 * time.Minute), LeaseDuration: time.Minute})
	if err != nil || len(claimed) != 1 || claimed[0].State != "deploying" {
		t.Fatalf("first serialized preview comment=%#v err=%v", claimed, err)
	}
	if err := commentStore.MarkPreviewCommentPosted(ctx, claimed[0].ID, claimed[0].LeaseToken, 901, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	claimed, err = commentStore.ClaimPreviewComments(ctx, githubapp.PreviewCommentClaimRequest{Limit: 25, Now: now.Add(5 * time.Minute), LeaseDuration: time.Minute})
	if err != nil || len(claimed) != 1 || claimed[0].State != "ready" || claimed[0].CommentID != 901 {
		t.Fatalf("second serialized preview comment=%#v err=%v", claimed, err)
	}

	forkIntent := previewIntegrationIntent(service, project, installation, repository, link, 43, strings.Repeat("b", 40), true)
	forkPrepared, err := lifecycle.PreparePullRequest(ctx, forkIntent)
	if err != nil {
		t.Fatalf("prepare fork preview: %v", err)
	}
	assertPreviewCopiedScopes(t, ctx, pool, forkPrepared.EnvironmentID, []string{"plain"})
	if err := pool.QueryRow(ctx, `SELECT replicas FROM service_environment_configs WHERE environment_id=$1 AND service_id=$2`, forkPrepared.EnvironmentID, service.ID).Scan(&replicas); err != nil || replicas != 1 {
		t.Fatalf("fork replicas=%d err=%v", replicas, err)
	}

	closeIntent := intent
	closeIntent.Preview = &githubapp.PullRequestPreviewIntent{Action: previewActionDelete, DeliveryID: "delivery-close",
		Number: 42, ExistingPreviewID: prepared.PreviewID, ExistingEnvironmentID: prepared.EnvironmentID,
		BaseBranch: "main", HeadBranch: "feature", HeadSHA: intent.SHA}
	if _, err := lifecycle.ClosePullRequest(ctx, closeIntent); err != nil {
		t.Fatalf("close preview: %v", err)
	}
	var action string
	if err := pool.QueryRow(ctx, `SELECT action FROM deployment_runtime_actions WHERE deployment_id=$1`, result.DeploymentID).Scan(&action); err != nil || action != "stop" {
		t.Fatalf("cleanup action=%q err=%v", action, err)
	}

	lifecycle.Now = func() time.Time { return now.Add(8 * 24 * time.Hour) }
	if _, err := lifecycle.Reconcile(ctx, 25); err != nil {
		t.Fatalf("expire fork preview: %v", err)
	}
	var deletedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT state FROM github_pull_request_previews WHERE id=$1`, forkPrepared.PreviewID).Scan(&state); err != nil || state != "deleted" {
		t.Fatalf("expired fork state=%q err=%v", state, err)
	}
	if err := pool.QueryRow(ctx, `SELECT deleted_at FROM environments WHERE id=$1`, forkPrepared.EnvironmentID).Scan(&deletedAt); err != nil || deletedAt == nil {
		t.Fatalf("expired environment deleted_at=%v err=%v", deletedAt, err)
	}

	// The slug of the deleted preview environment is free now. Reopening the pull
	// request after another environment took it must still restore the preview.
	previewSlug := func() string {
		t.Helper()
		var slug string
		if err := pool.QueryRow(ctx, `SELECT slug FROM environments WHERE id=$1 AND deleted_at IS NULL`, forkPrepared.EnvironmentID).Scan(&slug); err != nil {
			t.Fatalf("read live preview environment: %v", err)
		}
		return slug
	}
	originalSlug := previewEnvironmentSlug(43, "web")
	other, err := resources.CreateEnvironment(ctx, Environment{ProjectID: project.ID, Slug: originalSlug})
	if err != nil {
		t.Fatalf("take the slug of the deleted preview: %v", err)
	}
	reopened, err := lifecycle.PreparePullRequest(ctx, forkIntent)
	if err != nil || reopened != forkPrepared {
		t.Fatalf("reopened preview=%#v err=%v, want %#v", reopened, err, forkPrepared)
	}
	wantSlug := replacementPreviewSlug(originalSlug, forkPrepared.EnvironmentID)
	if got := previewSlug(); got != wantSlug || !serviceSlugPattern.MatchString(got) {
		t.Fatalf("reopened preview slug=%q, want %q", got, wantSlug)
	}
	if current, err := resources.GetEnvironment(ctx, other.ID); err != nil || current.Slug != originalSlug {
		t.Fatalf("environment that took the slug=%#v err=%v", current, err)
	}
	// A refresh of the live preview keeps its slug.
	forkIntent.SHA, forkIntent.Preview.HeadSHA = strings.Repeat("d", 40), strings.Repeat("d", 40)
	if _, err := lifecycle.PreparePullRequest(ctx, forkIntent); err != nil {
		t.Fatalf("refresh reopened preview: %v", err)
	}
	if got := previewSlug(); got != wantSlug {
		t.Fatalf("refreshed preview slug=%q, want %q", got, wantSlug)
	}
}

func TestReplacementPreviewSlugStaysValid(t *testing.T) {
	for _, slug := range []string{"pr-7-web", strings.Repeat("a", 63), strings.Repeat("a", 53) + "-" + strings.Repeat("b", 9)} {
		got := replacementPreviewSlug(slug, "env_0123456789abcdef0123")
		if !serviceSlugPattern.MatchString(got) || len(got) > 63 || !strings.HasSuffix(got, "-cdef0123") {
			t.Errorf("replacementPreviewSlug(%q) = %q", slug, got)
		}
	}
}

// TestGitHubPreviewLifecycleSkipsCronAndBackgroundServices covers previews that
// used to copy a cron job or a background worker without its kind, so that
// opening a pull request ran it as an ordinary service with a public URL.
func TestGitHubPreviewLifecycleSkipsCronAndBackgroundServices(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	container, dsn := startPostgres(t, ctx)
	t.Cleanup(func() { _ = container.Terminate(ctx) })
	pool := newBootPool(t, ctx, dsn)
	defer pool.Close()
	if _, err := (&pg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}).Up(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	resources := NewPostgresResourceStore(pool)
	project, err := resources.CreateProject(ctx, Project{WorkspaceID: DefaultWorkspaceID, Slug: "preview-kinds", DisplayName: "Preview kinds"})
	if err != nil {
		t.Fatal(err)
	}
	production, err := resources.CreateEnvironment(ctx, Environment{ProjectID: project.ID, Slug: "production", Name: "Production", Tier: "production"})
	if err != nil {
		t.Fatal(err)
	}
	keyProvider, err := secrets.NewMemoryKeyProvider([]byte("0123456789abcdef0123456789abcdef"), 1)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.NewPostgresDurableRouteStore(pool)
	routes.Now = func() time.Time { return now }
	actions := NewPostgresDeploymentActionStore(pool)
	actions.Now = func() time.Time { return now }
	// Preparation reads the grants from the intent, so no source link is needed.
	lifecycle := NewPostgresGitHubPreviewLifecycle(pool, nil, keyProvider, routes, actions, "apps.example.test")
	lifecycle.Now = func() time.Time { return now }
	installation := githubapp.InstallationGrant{ResourceVersion: 1, CreatedAt: now, UpdatedAt: now}
	repository := githubapp.RepositoryGrant{ResourceVersion: 1, CreatedAt: now, UpdatedAt: now, VerifiedAt: now}
	link := githubapp.DurableServiceLink{ResourceVersion: 1, CreatedAt: now, UpdatedAt: now, LinkRepositoryAccessVerifiedAt: now}
	configs := serviceconfig.NewStore(pool)
	newService := func(slug string) Service {
		t.Helper()
		service, err := resources.CreateService(ctx, Service{ProjectID: project.ID, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatal(err)
		}
		return service
	}
	kindConfig := func(service Service, kind string) serviceconfig.Config {
		config := serviceconfig.Default(string(project.ID), string(service.ID), string(production.ID))
		config.RuntimeKind = kind
		if kind == serviceconfig.RuntimeKindCron {
			config.StartCommand = "./nightly"
			config.HealthKind = serviceconfig.HealthNone
			config.RestartPolicy = serviceconfig.RestartNo
			config.CronSchedule = "*/5 * * * *"
		}
		return config
	}
	unsupportedKinds := []string{serviceconfig.RuntimeKindCron, serviceconfig.RuntimeKindBackground}

	// These run first: they expect the project to have no preview at all.
	for _, kind := range unsupportedKinds {
		t.Run("creates nothing for a "+kind+" service", func(t *testing.T) {
			service := newService("only-" + kind)
			if _, err := configs.Put(ctx, kindConfig(service, kind), 0); err != nil {
				t.Fatal(err)
			}
			for _, fork := range []bool{false, true} {
				intent := previewIntegrationIntent(service, project, installation, repository, link, 42, strings.Repeat("a", 40), fork)
				prepared, err := lifecycle.PreparePullRequest(ctx, intent)
				if !errors.Is(err, ErrPreviewUnsupportedKind) || prepared != (PreviewPreparation{}) {
					t.Errorf("fork=%t prepared=%#v err=%v, want ErrPreviewUnsupportedKind", fork, prepared, err)
				}
			}
			var environments, previews, copies, domains, publicRoutes int
			if err := pool.QueryRow(ctx, `SELECT
				(SELECT count(*) FROM environments WHERE project_id=$1 AND tier='preview'),
				(SELECT count(*) FROM github_pull_request_previews WHERE service_id=$2),
				(SELECT count(*) FROM service_environment_configs WHERE service_id=$2 AND environment_id<>$3),
				(SELECT count(*) FROM domains WHERE service_id=$2),
				(SELECT count(*) FROM http_routes WHERE service_id=$2 AND public_enabled)`,
				project.ID, service.ID, production.ID).Scan(&environments, &previews, &copies, &domains, &publicRoutes); err != nil {
				t.Fatal(err)
			}
			if environments != 0 || previews != 0 || copies != 0 || domains != 0 || publicRoutes != 0 {
				t.Fatalf("skipped preview left environments=%d previews=%d configs=%d domains=%d public routes=%d",
					environments, previews, copies, domains, publicRoutes)
			}
		})
	}

	for i, kind := range unsupportedKinds {
		t.Run("closes a preview made before the service became "+kind, func(t *testing.T) {
			service := newService("becomes-" + kind)
			config := serviceconfig.Default(string(project.ID), string(service.ID), string(production.ID))
			saved, err := configs.Put(ctx, config, 0)
			if err != nil {
				t.Fatal(err)
			}
			intent := previewIntegrationIntent(service, project, installation, repository, link, 43+i, strings.Repeat("b", 40), false)
			prepared, err := lifecycle.PreparePullRequest(ctx, intent)
			if err != nil {
				t.Fatalf("prepare as an ordinary service: %v", err)
			}
			// A preview with a finished deployment takes the replay path for the
			// same commit, which must not bypass the kind check.
			if _, err := pool.Exec(ctx, `INSERT INTO deployments (
				id,project_id,service_id,environment_id,action,source_type,state,active,trigger_key,created_at,updated_at
			) SELECT $2,project_id,service_id,environment_id,'deploy_source','git','queued',FALSE,$2,created_at,created_at
			    FROM github_pull_request_previews WHERE id=$1`, prepared.PreviewID, "dep_preview_"+kind); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE github_pull_request_previews SET deployment_id=$2,state='deploying' WHERE id=$1`,
				prepared.PreviewID, "dep_preview_"+kind); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE deployments SET state='failed',failure_code='BUILD_FAILED',runtime_desired_state='removed',completed_at=created_at
				WHERE id=$1`, "dep_preview_"+kind); err != nil {
				t.Fatal(err)
			}
			if replayed, err := lifecycle.PreparePullRequest(ctx, intent); err != nil || replayed != prepared {
				t.Fatalf("replay as an ordinary service = %#v err=%v", replayed, err)
			}

			changed, err := configs.Put(ctx, kindConfig(service, kind), saved.Version)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := lifecycle.PreparePullRequest(ctx, intent); !errors.Is(err, ErrPreviewUnsupportedKind) {
				t.Fatalf("prepare as %s err=%v, want ErrPreviewUnsupportedKind", kind, err)
			}
			var state string
			var environmentDeleted bool
			readPreview := func() {
				t.Helper()
				if err := pool.QueryRow(ctx, `SELECT p.state,e.deleted_at IS NOT NULL
					FROM github_pull_request_previews p JOIN environments e ON e.id=p.environment_id WHERE p.id=$1`,
					prepared.PreviewID).Scan(&state, &environmentDeleted); err != nil {
					t.Fatal(err)
				}
			}
			if readPreview(); state != "deleted" || !environmentDeleted {
				t.Fatalf("preview state=%q environment deleted=%t, want it removed", state, environmentDeleted)
			}
			// A later event for the same pull request must not bring it back.
			if _, err := lifecycle.PreparePullRequest(ctx, intent); !errors.Is(err, ErrPreviewUnsupportedKind) {
				t.Fatalf("repeat prepare err=%v, want ErrPreviewUnsupportedKind", err)
			}
			if readPreview(); state != "deleted" || !environmentDeleted {
				t.Fatalf("repeat event left state=%q environment deleted=%t", state, environmentDeleted)
			}

			if _, err := configs.Put(ctx, config, changed.Version); err != nil {
				t.Fatal(err)
			}
			if restored, err := lifecycle.PreparePullRequest(ctx, intent); err != nil || restored.PreviewID != prepared.PreviewID {
				t.Fatalf("prepare as an ordinary service again = %#v err=%v", restored, err)
			}
			if readPreview(); state != "refreshing" || environmentDeleted {
				t.Fatalf("restored state=%q environment deleted=%t", state, environmentDeleted)
			}
		})
	}

	t.Run("copies every other config column", func(t *testing.T) {
		service := newService("every-column")
		if _, err := pool.Exec(ctx, `INSERT INTO service_environment_configs (
			project_id,service_id,environment_id,version,root_directory,builder,
			dockerfile_path,build_command,start_command,predeploy_command,target_port,
			health_kind,health_path,health_port,health_timeout_seconds,
			health_interval_seconds,restart_policy,restart_max_retries,replicas,
			overlap_enabled,drain_grace_seconds,cpu_limit_millicores,memory_limit_mib,
			cron_timeout_seconds,cron_max_attempts,cron_retry_delay_seconds
		) VALUES ($1,$2,$3,7,'apps/web','railpack','Dockerfile.web','make','./web','./migrate',9090,
			'http','/ready',9091,120,5,'on-failure',4,3,FALSE,15,500,256,90,3,45)`,
			project.ID, service.ID, production.ID); err != nil {
			t.Fatal(err)
		}
		prepared, err := lifecycle.PreparePullRequest(ctx, previewIntegrationIntent(service, project, installation, repository, link, 45, strings.Repeat("c", 40), false))
		if err != nil {
			t.Fatal(err)
		}
		assertServiceConfigRowCopied(t, ctx, pool, string(project.ID), string(service.ID), string(production.ID), prepared.EnvironmentID,
			// See copyPreviewServiceConfigInTx for why these two stay behind.
			"runtime_kind", "cron_schedule")
	})

	// Last, because it replaces the production environment of the project.
	t.Run("follows a production environment that was deleted and created again", func(t *testing.T) {
		service := newService("moves")
		config := serviceconfig.Default(string(project.ID), string(service.ID), string(production.ID))
		config.StartCommand = "./old"
		if _, err := configs.Put(ctx, config, 0); err != nil {
			t.Fatal(err)
		}
		prepare := func(head string) (PreviewPreparation, error) {
			return lifecycle.PreparePullRequest(ctx, previewIntegrationIntent(service, project, installation, repository, link, 46, strings.Repeat(head, 40), false))
		}
		prepared, err := prepare("d")
		if err != nil {
			t.Fatal(err)
		}
		if err := resources.DeleteEnvironment(ctx, production.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := prepare("e"); err == nil {
			t.Fatal("the preview was refreshed from a deleted production environment")
		}
		recreated, err := resources.CreateEnvironment(ctx, Environment{ProjectID: project.ID, Slug: "production", Name: "Production", Tier: "production"})
		if err != nil {
			t.Fatal(err)
		}
		config.EnvironmentID, config.StartCommand = string(recreated.ID), "./new"
		saved, err := configs.Put(ctx, config, 0)
		if err != nil {
			t.Fatal(err)
		}
		if refreshed, err := prepare("e"); err != nil || refreshed.PreviewID != prepared.PreviewID {
			t.Fatalf("refresh = %#v err=%v, want the same preview", refreshed, err)
		}
		var source, command string
		if err := pool.QueryRow(ctx, `SELECT p.source_environment_id,c.start_command
			FROM github_pull_request_previews p
			JOIN service_environment_configs c ON c.environment_id=p.environment_id AND c.service_id=p.service_id
			WHERE p.id=$1`, prepared.PreviewID).Scan(&source, &command); err != nil {
			t.Fatal(err)
		}
		if source != string(recreated.ID) || command != "./new" {
			t.Fatalf("preview copies %q from %s, want ./new from %s", command, source, recreated.ID)
		}

		// The kind check has to look at the new environment too.
		cron := kindConfig(service, serviceconfig.RuntimeKindCron)
		cron.EnvironmentID = string(recreated.ID)
		if _, err := configs.Put(ctx, cron, saved.Version); err != nil {
			t.Fatal(err)
		}
		if _, err := prepare("e"); !errors.Is(err, ErrPreviewUnsupportedKind) {
			t.Fatalf("prepare as cron err=%v, want ErrPreviewUnsupportedKind", err)
		}
	})
}

func previewIntegrationIntent(service Service, project Project, installation githubapp.InstallationGrant, repository githubapp.RepositoryGrant, link githubapp.DurableServiceLink, number int, sha string, fork bool) githubapp.DeployIntent {
	return githubapp.DeployIntent{ServiceID: string(service.ID), ProjectID: string(project.ID), WorkspaceID: project.WorkspaceID,
		Repo: "acme/web", RepositoryID: 7700, CloneURL: "https://github.com/acme/web.git", Ref: "refs/heads/main", SHA: sha,
		InstallationID: 77, InstallationGrantResourceVersion: installation.ResourceVersion,
		InstallationGrantCreatedAt: installation.CreatedAt, InstallationGrantUpdatedAt: installation.UpdatedAt,
		RepositoryGrantResourceVersion: repository.ResourceVersion, RepositoryGrantCreatedAt: repository.CreatedAt,
		RepositoryGrantUpdatedAt: repository.UpdatedAt, RepositoryAccessVerifiedAt: repository.VerifiedAt,
		LinkVersion: link.ResourceVersion, LinkCreatedAt: link.CreatedAt, LinkUpdatedAt: link.UpdatedAt,
		LinkRepositoryAccessVerifiedAt: link.LinkRepositoryAccessVerifiedAt, Untrusted: fork,
		Preview: &githubapp.PullRequestPreviewIntent{Action: previewActionUpsert, DeliveryID: "delivery-preview",
			Number: number, BaseBranch: "main", HeadRepositoryID: 7700, HeadRepository: "acme/web",
			HeadBranch: "feature", HeadSHA: sha, FromFork: fork}}
}

func assertPreviewCopiedScopes(t *testing.T, ctx context.Context, pool *pg.Pool, environmentID string, want []string) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT scope FROM service_variables WHERE environment_id=$1 AND deleted_at IS NULL ORDER BY scope`, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		got = append(got, value)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("preview scopes=%v want=%v", got, want)
	}
}
