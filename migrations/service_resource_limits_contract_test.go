package migrations

import (
	"strings"
	"testing"
)

func TestServiceResourceLimitsMigrationContract(t *testing.T) {
	upBytes, err := FS.ReadFile("0073_service_resource_limits.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := string(upBytes)
	for _, required := range []string{
		"ALTER TABLE service_environment_configs",
		"cpu_limit_millicores INTEGER NOT NULL DEFAULT 0",
		"cpu_limit_millicores = 0 OR cpu_limit_millicores BETWEEN 10 AND 1024000",
		"memory_limit_mib INTEGER NOT NULL DEFAULT 0",
		"memory_limit_mib = 0 OR memory_limit_mib BETWEEN 16 AND 1048576",
		"VALUES (73, 'service_resource_limits'",
	} {
		if !strings.Contains(up, required) {
			t.Fatalf("0073 up migration missing %q", required)
		}
	}

	downBytes, err := FS.ReadFile("0073_service_resource_limits.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	down := string(downBytes)
	for _, required := range []string{
		"DROP COLUMN IF EXISTS memory_limit_mib",
		"DROP COLUMN IF EXISTS cpu_limit_millicores",
	} {
		if !strings.Contains(down, required) {
			t.Fatalf("0073 down migration missing %q", required)
		}
	}

	manifestBytes, err := FS.ReadFile("manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	manifest := string(manifestBytes)
	if !strings.Contains(manifest, "schema_version: 73") ||
		!strings.Contains(manifest, "- version: 73\n    name: service_resource_limits") {
		t.Fatal("manifest does not register migration 73")
	}
}
