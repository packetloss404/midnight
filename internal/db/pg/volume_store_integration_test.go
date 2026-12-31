//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package pg_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/volume"
)

func TestPostgresVolumeMountAndSingleWriterLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	_, dsn := startPostgres(t, ctx)
	pool := newPool(t, ctx, dsn)
	runMigrations(t, ctx, pool)
	project, service, environment := seedDeploymentScope(t, ctx, pool)

	store := volume.NewPostgresStore(pool)
	created, err := store.Create(ctx, volume.VolumeCreateInput{
		ProjectID: project, ServiceID: service, EnvironmentID: environment,
		Name: "data", SizeBytes: 1024, MountPath: "/var/lib/data",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	reloaded, err := store.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if reloaded.MountPath != "/var/lib/data" {
		t.Fatalf("MountPath = %q, want durable /var/lib/data", reloaded.MountPath)
	}

	first, err := store.RecordAttachment(ctx, volume.Attachment{
		VolumeID: created.ID, DeploymentID: "dep_volume_one", InstanceID: "inst_one",
		ProjectID: project, ServiceID: service, EnvironmentID: environment,
		MountPath: "/var/lib/data", Status: volume.AttachmentPending,
	})
	if err != nil {
		t.Fatalf("reserve first: %v", err)
	}
	_, err = store.RecordAttachment(ctx, volume.Attachment{
		VolumeID: created.ID, DeploymentID: "dep_volume_two", InstanceID: "inst_two",
		ProjectID: project, ServiceID: service, EnvironmentID: environment,
		MountPath: "/var/lib/data", Status: volume.AttachmentPending,
	})
	if !errors.Is(err, volume.ErrVolumeAttached) {
		t.Fatalf("reserve second error = %v, want ErrVolumeAttached", err)
	}
	if err := store.ActivateAttachment(ctx, first.ID); err != nil {
		t.Fatalf("activate first: %v", err)
	}
	if err := store.MarkAttachmentDetached(ctx, first.ID, store.Now()); err != nil {
		t.Fatalf("detach first: %v", err)
	}
	recovered, err := store.RecordAttachment(ctx, volume.Attachment{
		VolumeID: created.ID, DeploymentID: "dep_volume_one", InstanceID: "inst_one",
		ProjectID: project, ServiceID: service, EnvironmentID: environment,
		MountPath: "/var/lib/data", Status: volume.AttachmentPending,
	})
	if err != nil {
		t.Fatalf("recover first attachment: %v", err)
	}
	if recovered.ID != first.ID {
		t.Fatalf("recovered attachment id = %s, want stable %s", recovered.ID, first.ID)
	}
	if err := store.ActivateAttachment(ctx, recovered.ID); err != nil {
		t.Fatalf("activate recovered first: %v", err)
	}
	if err := store.MarkAttachmentDetached(ctx, recovered.ID, store.Now()); err != nil {
		t.Fatalf("detach recovered first: %v", err)
	}
	second, err := store.RecordAttachment(ctx, volume.Attachment{
		VolumeID: created.ID, DeploymentID: "dep_volume_two", InstanceID: "inst_two",
		ProjectID: project, ServiceID: service, EnvironmentID: environment,
		MountPath: "/var/lib/data", Status: volume.AttachmentPending,
	})
	if err != nil {
		t.Fatalf("reserve second after detach: %v", err)
	}
	if err := store.ActivateAttachment(ctx, second.ID); err != nil {
		t.Fatalf("activate second: %v", err)
	}
	attachments, err := store.ListAttachments(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListAttachments: %v", err)
	}
	statuses := map[string]volume.AttachmentStatus{}
	for _, attachment := range attachments {
		statuses[attachment.DeploymentID] = attachment.Status
	}
	if len(attachments) != 2 ||
		statuses["dep_volume_one"] != volume.AttachmentDetached ||
		statuses["dep_volume_two"] != volume.AttachmentActive {
		t.Fatalf("attachments = %+v, want first detached and second active", attachments)
	}
}

func TestPostgresVolumeDetachDeployment(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	_, dsn := startPostgres(t, ctx)
	pool := newPool(t, ctx, dsn)
	runMigrations(t, ctx, pool)
	project, service, environment := seedDeploymentScope(t, ctx, pool)
	store := volume.NewPostgresStore(pool)
	attach := func(name, deploymentID string, activate bool) string {
		t.Helper()
		created, err := store.Create(ctx, volume.VolumeCreateInput{
			ProjectID: project, ServiceID: service, EnvironmentID: environment,
			Name: name, SizeBytes: 1024, MountPath: "/" + name,
		})
		if err != nil {
			t.Fatal(err)
		}
		attachment, err := store.RecordAttachment(ctx, volume.Attachment{
			VolumeID: created.ID, DeploymentID: deploymentID, InstanceID: "r0",
			ProjectID: project, ServiceID: service, EnvironmentID: environment,
			MountPath: "/" + name, Status: volume.AttachmentPending,
		})
		if err != nil {
			t.Fatal(err)
		}
		if activate {
			if err := store.ActivateAttachment(ctx, attachment.ID); err != nil {
				t.Fatal(err)
			}
		}
		return created.ID
	}
	active, pending := attach("active", "dep_one", true), attach("pending", "dep_one", false)
	retired, other := attach("retired", "dep_one", true), attach("other", "dep_two", true)
	if _, err := pool.Exec(ctx, `UPDATE volumes SET status='restore_retained' WHERE id=$1`, retired); err != nil {
		t.Fatal(err)
	}
	expect := func(when string, want map[string]string) {
		t.Helper()
		for id, state := range want {
			var got string
			if err := pool.QueryRow(ctx, `SELECT v.name||' '||v.status||' '||a.status FROM volumes v
				JOIN volume_attachments a ON a.volume_id=v.id WHERE v.id=$1`, id).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != state {
				t.Fatalf("%s: %q, want %q", when, got, state)
			}
		}
	}
	held := map[string]string{
		active: "active attached active", pending: "pending provisioning pending",
		retired: "retired restore_retained active", other: "other attached active",
	}
	expect("before", held)
	if err := store.DetachDeployment(ctx, "", ""); !errors.Is(err, volume.ErrVolumeInvalid) {
		t.Fatalf("detach without a deployment: %v, want ErrVolumeInvalid", err)
	}
	if err := store.DetachDeployment(ctx, "dep_one", "r1"); err != nil {
		t.Fatal(err)
	}
	expect("another instance", held)
	for _, when := range []string{"every instance", "a repeated detach"} {
		if err := store.DetachDeployment(ctx, "dep_one", ""); err != nil {
			t.Fatal(err)
		}
		expect(when, map[string]string{
			active: "active ready detached", pending: "pending provisioning detached",
			retired: "retired restore_retained detached", other: "other attached active",
		})
	}
	if err := store.DetachDeployment(ctx, "dep_two", "r0"); err != nil {
		t.Fatal(err)
	}
	expect("one instance", map[string]string{other: "other ready detached"})
}

// A deploy or restart that takes the volume while the delete runs must win or
// lose as a whole.
func TestPostgresVolumeDeleteWaitsForAnAttachmentInProgress(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	_, dsn := startPostgres(t, ctx)
	pool := newPool(t, ctx, dsn)
	runMigrations(t, ctx, pool)
	project, service, environment := seedDeploymentScope(t, ctx, pool)
	store := volume.NewPostgresStore(pool)
	created, err := store.Create(ctx, volume.VolumeCreateInput{
		ProjectID: project, ServiceID: service, EnvironmentID: environment, Name: "data", SizeBytes: 1024, MountPath: "/data",
	})
	if err != nil {
		t.Fatal(err)
	}

	deleted := make(chan error, 1)
	if err := pool.WithTx(ctx, func(tx *pg.Tx) error {
		if _, err := store.GetInTx(ctx, tx, created.ID, true); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO volume_attachments
			(id,volume_id,deployment_id,instance_id,project_id,service_id,environment_id,mount_path,status,sequence)
			VALUES ('vat_race',$1,'dep_race','r0',$2,$3,$4,'/data','pending',0)`, created.ID, project, service, environment); err != nil {
			return err
		}
		go func() { deleted <- store.Delete(ctx, created.ID) }()
		// Commit only once the delete waits for this transaction.
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var waiting bool
			if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted)`).Scan(&waiting); err != nil {
				return err
			}
			if waiting {
				return nil
			}
			if time.Now().After(deadline) {
				return errors.New("the delete never waited for the attachment")
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; !errors.Is(err, volume.ErrVolumeAttached) {
		t.Fatalf("delete during an attachment: %v, want ErrVolumeAttached", err)
	}
}
