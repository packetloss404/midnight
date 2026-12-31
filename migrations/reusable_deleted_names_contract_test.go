// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package migrations

import (
	"strings"
	"testing"
)

func TestReusableDeletedNamesMigrationContract(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	up := read("0074_reusable_deleted_names.up.sql")
	for _, required := range []string{
		"DROP CONSTRAINT environments_project_id_slug_key",
		"CREATE UNIQUE INDEX environments_project_slug_live_uq",
		"WHERE deleted_at IS NULL",
		"DROP CONSTRAINT volumes_service_id_environment_id_name_key",
		"CREATE UNIQUE INDEX volumes_service_environment_name_live_uq",
		"WHERE status NOT IN ('soft_deleted', 'deleted')",
		"VALUES (74, 'reusable_deleted_names'",
	} {
		if !strings.Contains(up, required) {
			t.Errorf("0074 up migration missing %q", required)
		}
	}

	down := read("0074_reusable_deleted_names.down.sql")
	for _, required := range []string{
		"UPDATE environments",
		"DROP INDEX IF EXISTS environments_project_slug_live_uq",
		"ADD CONSTRAINT environments_project_id_slug_key UNIQUE (project_id, slug)",
		"UPDATE volumes",
		"DROP INDEX IF EXISTS volumes_service_environment_name_live_uq",
		"ADD CONSTRAINT volumes_service_id_environment_id_name_key",
		"version = 74",
		"name = 'reusable_deleted_names'",
	} {
		if !strings.Contains(down, required) {
			t.Errorf("0074 down migration missing %q", required)
		}
	}
	// Deleting a colliding row would cascade into deployments and backups.
	for _, forbidden := range []string{"DELETE FROM environments", "DELETE FROM volumes"} {
		if strings.Contains(down, forbidden) {
			t.Errorf("0074 down migration must not contain %q", forbidden)
		}
	}

	manifest := read("manifest.yaml")
	if !strings.Contains(manifest, "schema_version: 74") ||
		!strings.Contains(manifest, "- version: 74\n    name: reusable_deleted_names") {
		t.Fatal("manifest does not register migration 74")
	}
}
