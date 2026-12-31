//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package backup_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/backup"
	"github.com/midnight/midnight/internal/volume"
)

// The first backup that is restored is not always the right one.
func TestAnotherBackupCanBeRestoredAfterARestore(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	f := newPolicyFixture(ctx, t)
	policy := f.duePolicy(ctx, t, "a", "data", time.Now().UTC().Add(time.Hour))
	source, err := f.volumes.Get(ctx, policy.VolumeID)
	if err != nil {
		t.Fatal(err)
	}
	backupOf := func(volumeID, name string) backup.VolumeBackupRun {
		t.Helper()
		run, err := f.runs.CreateBackup(ctx, backup.CreateVolumeBackupRun{VolumeID: volumeID, ObjectKey: "volumes/" + name + ".mnbk"})
		if err != nil {
			t.Fatalf("back up %s: %v", volumeID, err)
		}
		if _, err := f.runs.StartBackup(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
		run, err = f.runs.CompleteBackup(ctx, run.ID, backup.StreamBackupResult{
			Object:       backup.Object{SHA256: strings.Repeat("b", 64), Bytes: 4096},
			SourceSHA256: strings.Repeat("c", 64), SourceBytes: 2048, Format: "midnight-backup-aes256gcm-gzip-v1",
		})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	stage := func(run backup.VolumeBackupRun) backup.VolumeRestoreRun {
		t.Helper()
		restore, err := f.runs.CreateRestore(ctx, backup.CreateVolumeRestoreRun{BackupID: run.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.runs.StartRestore(ctx, restore.ID); err != nil {
			t.Fatal(err)
		}
		from, err := f.volumes.Get(ctx, run.VolumeID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.runs.StageReplacement(ctx, restore.ID, volume.DockerVolumeName(from.ID), backup.ReplacementForRestore(from, restore.ID)); err != nil {
			t.Fatalf("stage the restore of %s: %v", run.ID, err)
		}
		restore, err = f.runs.CompleteRestore(ctx, restore.ID, backup.StreamRestoreResult{
			RestoredSHA256: strings.Repeat("c", 64), RestoredBytes: 2048, Format: "midnight-backup-aes256gcm-gzip-v1",
		})
		if err != nil {
			t.Fatal(err)
		}
		return restore
	}
	apply := func(run backup.VolumeBackupRun) string {
		t.Helper()
		restore, err := f.runs.ApplyRestore(ctx, stage(run).ID)
		if err != nil {
			t.Fatalf("apply the restore of %s: %v", run.ID, err)
		}
		return restore.ReplacementVolumeID
	}
	// expect compares every volume of the service, and which of them has an
	// enabled daily backup.
	expect := func(when string, want ...string) {
		t.Helper()
		rows, err := f.pool.Query(ctx, `
			SELECT v.name||': '||v.status||CASE WHEN p.id IS NULL THEN '' ELSE ', daily' END
			  FROM volumes v LEFT JOIN volume_backup_policies p ON p.volume_id=v.id AND p.schedule_kind='daily' AND p.enabled
			 WHERE v.service_id=$1 ORDER BY v.created_at,v.id`, source.ServiceID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			got = append(got, line)
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s:\n got %q\nwant %q", when, got, want)
		}
	}
	listed := func(volumeID string) string {
		t.Helper()
		runs, err := f.runs.ListBackups(ctx, "", "", "", volumeID)
		if err != nil {
			t.Fatal(err)
		}
		restores, err := f.runs.ListRestores(ctx, volumeID)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%d backups, %d restores", len(runs), len(restores))
	}

	monday, tuesday := backupOf(source.ID, "monday"), backupOf(source.ID, "tuesday")
	first := apply(tuesday)
	expect("after the first restore", "data: restore_retained, daily", "data restored: ready, daily")
	// The console and the CLI start from the volume in use, so the older
	// backups must be found there.
	if got := listed(first); got != "2 backups, 1 restores" {
		t.Fatalf("the volume in use lists %s, want both backups and the restore of the volume it replaced", got)
	}

	// Policies of the volume in use win over those of the first volume.
	if _, err := f.pool.Exec(ctx, `UPDATE volume_backup_policies SET enabled=FALSE WHERE volume_id=$1`, first); err != nil {
		t.Fatal(err)
	}
	second := apply(monday)
	expect("after the second restore", "data: restore_retained, daily", "data restored: restore_retained", "data restored 2: ready")

	// A backup of a restored volume does not pile up suffixes.
	apply(backupOf(second, "wednesday"))
	expect("after restoring a restored volume", "data: restore_retained, daily", "data restored: restore_retained",
		"data restored 2: restore_retained", "data restored 3: ready")

	// The volume in use may be gone. Deleted volumes are not replaced.
	if _, err := f.pool.Exec(ctx, `UPDATE volumes SET status='soft_deleted' WHERE service_id=$1 AND status='ready'`, source.ServiceID); err != nil {
		t.Fatal(err)
	}
	current := apply(monday)
	expect("after the volume in use was deleted", "data: restore_retained, daily", "data restored: restore_retained",
		"data restored 2: restore_retained", "data restored 3: soft_deleted", "data restored 3: ready, daily")
	if got := listed(current); got != "3 backups, 4 restores" {
		t.Fatalf("the volume in use lists %s, want 3 backups and 4 restores", got)
	}

	// Two volumes at the same path leave it open which one to replace.
	staged := stage(monday)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO volumes (id,project_id,environment_id,service_id,name,size_bytes,mount_path,status)
		SELECT 'vol_second_live',project_id,environment_id,service_id,'other',size_bytes,mount_path,'ready' FROM volumes WHERE id=$1`,
		current); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.ApplyRestore(ctx, staged.ID); !errors.Is(err, backup.ErrVolumeRunConflict) {
		t.Fatalf("apply with two volumes at the path = %v, want a conflict", err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM volumes WHERE id='vol_second_live'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE volumes SET status='soft_deleted' WHERE id=$1`, source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.ApplyRestore(ctx, staged.ID); !errors.Is(err, backup.ErrVolumeRunConflict) {
		t.Fatalf("apply for a deleted source = %v, want a conflict", err)
	}
}
