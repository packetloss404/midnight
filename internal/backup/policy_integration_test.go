//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package backup_test

import (
	"context"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/midnight/midnight/internal/backup"
	dbpg "github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/volume"
	migrations "github.com/midnight/midnight/migrations"
)

// policyFixture is a migrated database with two unrelated projects, "a" and
// "b", so a test can break a volume in one and watch the other.
type policyFixture struct {
	pool    *dbpg.Pool
	volumes *volume.PostgresStore
	runs    *backup.PostgresVolumeRunStore
}

func newPolicyFixture(ctx context.Context, t *testing.T) policyFixture {
	t.Helper()
	container, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("midnight"),
		tcpostgres.WithUsername("midnight_test"),
		tcpostgres.WithPassword("midnight_test"),
		tc.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(2*time.Minute),
		),
	)
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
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
	if _, err := pool.Exec(ctx, `
		INSERT INTO projects (id,workspace_id,slug,display_name) VALUES
			('prj_a','wrk_default','a','A'),('prj_b','wrk_default','b','B');
		INSERT INTO environments (id,project_id,slug,name) VALUES
			('env_a','prj_a','production','Production'),('env_b','prj_b','production','Production');
		INSERT INTO services (id,project_id,slug,display_name) VALUES
			('svc_a','prj_a','a','A'),('svc_b','prj_b','b','B')`,
	); err != nil {
		t.Fatal(err)
	}
	return policyFixture{
		pool:    pool,
		volumes: volume.NewPostgresStore(pool),
		runs:    backup.NewPostgresVolumeRunStore(pool),
	}
}

// duePolicy creates a ready volume in the given project with a daily policy
// that became due at dueAt.
func (f policyFixture) duePolicy(ctx context.Context, t *testing.T, project, name string, dueAt time.Time) backup.VolumeBackupPolicy {
	t.Helper()
	created, err := f.volumes.Create(ctx, volume.VolumeCreateInput{
		ProjectID:     "prj_" + project,
		EnvironmentID: "env_" + project,
		ServiceID:     "svc_" + project,
		Name:          name,
		SizeBytes:     1 << 20,
		MountPath:     "/data/" + name,
	})
	if err != nil {
		t.Fatalf("create volume: %v", err)
	}
	if err := f.volumes.MarkReady(ctx, created.ID); err != nil {
		t.Fatalf("mark volume ready: %v", err)
	}
	policy, err := f.runs.CreatePolicy(ctx, backup.CreateVolumeBackupPolicy{
		VolumeID: created.ID, ScheduleKind: "daily", RetentionSeconds: 24 * 60 * 60,
	})
	if err != nil {
		t.Fatalf("CreatePolicy: %v", err)
	}
	if _, err := f.pool.Exec(ctx,
		`UPDATE volume_backup_policies SET next_run_at=$1 WHERE id=$2`, dueAt, policy.ID); err != nil {
		t.Fatal(err)
	}
	return f.policy(ctx, t, policy.VolumeID)
}

func (f policyFixture) policy(ctx context.Context, t *testing.T, volumeID string) backup.VolumeBackupPolicy {
	t.Helper()
	policies, err := f.runs.ListPolicies(ctx, volumeID)
	if err != nil {
		t.Fatalf("ListPolicies: %v", err)
	}
	if len(policies) != 1 {
		t.Fatalf("policies for %s = %#v, want one", volumeID, policies)
	}
	return policies[0]
}

func (f policyFixture) runCount(ctx context.Context, t *testing.T, volumeID string) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRow(ctx,
		`SELECT count(*) FROM volume_backup_runs WHERE volume_id=$1`, volumeID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// TestEnqueueDuePoliciesSkipsVolumesThatCannotBeBackedUp covers the
// installation-wide stall: one deleted or restored-away volume used to roll
// back the batch for every other volume on every pass.
func TestEnqueueDuePoliciesSkipsVolumesThatCannotBeBackedUp(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	fixture := newPolicyFixture(ctx, t)

	setStatus := func(status volume.Status) func(*testing.T, string) {
		return func(t *testing.T, volumeID string) {
			t.Helper()
			if _, err := fixture.pool.Exec(ctx,
				`UPDATE volumes SET status=$1 WHERE id=$2`, string(status), volumeID); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, test := range []struct {
		status volume.Status
		retire func(*testing.T, string)
	}{
		{volume.StatusSoftDeleted, func(t *testing.T, volumeID string) {
			t.Helper()
			if err := fixture.volumes.Delete(ctx, volumeID); err != nil {
				t.Fatalf("delete volume: %v", err)
			}
		}},
		{volume.StatusDeleted, setStatus(volume.StatusDeleted)},
		{volume.StatusRestoreRetained, setStatus(volume.StatusRestoreRetained)},
		{volume.StatusRestoreStaged, setStatus(volume.StatusRestoreStaged)},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			now := time.Now().UTC()
			// The retired volume's policy is the older one, so it sorts first.
			retired := fixture.duePolicy(ctx, t, "a", string(test.status), now.Add(-2*time.Hour))
			live := fixture.duePolicy(ctx, t, "b", string(test.status), now.Add(-time.Hour))
			test.retire(t, retired.VolumeID)

			// A batch of one proves that the retired policy, which is never
			// advanced, does not use up a slot that the live one needs.
			works, err := fixture.runs.EnqueueDuePolicies(ctx, now, 1)
			if err != nil {
				t.Fatalf("EnqueueDuePolicies: %v", err)
			}
			if len(works) != 1 || works[0].Run.VolumeID != live.VolumeID || works[0].Run.PolicyID != live.ID {
				t.Fatalf("scheduled work = %#v, want one run for the live volume", works)
			}
			if got := fixture.runCount(ctx, t, live.VolumeID); got != 1 {
				t.Fatalf("live volume backup runs = %d, want 1", got)
			}
			if got := fixture.policy(ctx, t, live.VolumeID); !got.NextRunAt.After(now) {
				t.Fatalf("live policy next_run_at = %s, want after %s", got.NextRunAt, now)
			}
			if got := fixture.runCount(ctx, t, retired.VolumeID); got != 0 {
				t.Fatalf("retired volume backup runs = %d, want 0", got)
			}
			got := fixture.policy(ctx, t, retired.VolumeID)
			if !got.Enabled || got.LastRunAt != nil ||
				!got.NextRunAt.Equal(retired.NextRunAt) || got.ResourceVersion != retired.ResourceVersion {
				t.Fatalf("retired policy = %#v, want it unchanged from %#v", got, retired)
			}

			// The policy was only skipped: a volume that becomes usable again
			// gets one catch-up run without anyone touching its policy.
			setStatus(volume.StatusReady)(t, retired.VolumeID)
			works, err = fixture.runs.EnqueueDuePolicies(ctx, now, 1)
			if err != nil {
				t.Fatalf("EnqueueDuePolicies after recovery: %v", err)
			}
			if len(works) != 1 || works[0].Run.VolumeID != retired.VolumeID {
				t.Fatalf("scheduled work after recovery = %#v, want one run for the recovered volume", works)
			}
		})
	}
}

// TestEnqueueDuePoliciesToleratesVolumeDeletedMidBatch deletes a volume after
// its policy was selected but before its run is inserted.
func TestEnqueueDuePoliciesToleratesVolumeDeletedMidBatch(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	fixture := newPolicyFixture(ctx, t)
	now := time.Now().UTC()
	vanishing := fixture.duePolicy(ctx, t, "a", "vanishing", now.Add(-2*time.Hour))
	live := fixture.duePolicy(ctx, t, "b", "live", now.Add(-time.Hour))

	// The store asks for an ID once the batch is selected, just before each
	// insert, and the oldest policy goes first.
	newID, deleted := fixture.runs.IDFactory, false
	fixture.runs.IDFactory = func(prefix string) string {
		if !deleted {
			deleted = true
			if err := fixture.volumes.Delete(ctx, vanishing.VolumeID); err != nil {
				t.Errorf("delete volume mid-batch: %v", err)
			}
		}
		return newID(prefix)
	}
	works, err := fixture.runs.EnqueueDuePolicies(ctx, now, 25)
	if err != nil {
		t.Fatalf("EnqueueDuePolicies: %v", err)
	}
	if !deleted {
		t.Fatal("volume was not deleted mid-batch")
	}
	if len(works) != 1 || works[0].Run.VolumeID != live.VolumeID {
		t.Fatalf("scheduled work = %#v, want one run for the live volume", works)
	}
	if got := fixture.runCount(ctx, t, vanishing.VolumeID); got != 0 {
		t.Fatalf("deleted volume backup runs = %d, want 0", got)
	}
}
