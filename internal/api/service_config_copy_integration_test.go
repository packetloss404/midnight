//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/midnight/midnight/internal/db/pg"
)

// serviceConfigCopyRewrites are the only service_environment_configs columns
// that a copy into another environment may change.
var serviceConfigCopyRewrites = map[string]bool{
	"environment_id": true,
	"created_at":     true,
	"updated_at":     true,
}

// assertServiceConfigRowCopied compares two whole rows, not a list of columns,
// so it also covers columns added after it was written. It first requires the
// source to differ from the default in every column: a copy statement that
// omits a column writes the default, which only shows when the source holds
// something else. After adding a column, seed a non-default value for it.
// notCopied names further columns that the caller's statement leaves out.
func assertServiceConfigRowCopied(t *testing.T, ctx context.Context, pool *pg.Pool, projectID, serviceID, sourceEnvironmentID, targetEnvironmentID string, notCopied ...string) {
	t.Helper()
	skip := map[string]bool{}
	for _, column := range notCopied {
		skip[column] = true
	}
	source := loadServiceConfigRow(t, ctx, pool, serviceID, sourceEnvironmentID)
	target := loadServiceConfigRow(t, ctx, pool, serviceID, targetEnvironmentID)
	defaults := defaultServiceConfigRow(t, ctx, pool, projectID, serviceID, sourceEnvironmentID)
	for column, value := range source {
		if serviceConfigCopyRewrites[column] || skip[column] || column == "project_id" || column == "service_id" {
			continue
		}
		if reflect.DeepEqual(value, defaults[column]) {
			t.Errorf("source column %s holds its default %v; seed another value so a missing copy is visible", column, value)
		}
	}
	for column, value := range source {
		if serviceConfigCopyRewrites[column] || skip[column] {
			continue
		}
		if !reflect.DeepEqual(value, target[column]) {
			t.Errorf("copied column %s = %v, want the source's %v", column, target[column], value)
		}
	}
}

func loadServiceConfigRow(t *testing.T, ctx context.Context, conn pg.Conn, serviceID, environmentID string) map[string]any {
	t.Helper()
	var raw []byte
	if err := conn.QueryRow(ctx,
		`SELECT to_jsonb(c) FROM service_environment_configs c WHERE service_id=$1 AND environment_id=$2`,
		serviceID, environmentID,
	).Scan(&raw); err != nil {
		t.Fatalf("load service config row for %s: %v", environmentID, err)
	}
	row := map[string]any{}
	if err := json.Unmarshal(raw, &row); err != nil {
		t.Fatal(err)
	}
	return row
}

// defaultServiceConfigRow asks PostgreSQL for the column defaults by writing a
// bare row in a transaction that is always rolled back.
func defaultServiceConfigRow(t *testing.T, ctx context.Context, pool *pg.Pool, projectID, serviceID, environmentID string) map[string]any {
	t.Helper()
	rollback := errors.New("roll back default service config row")
	var row map[string]any
	err := pool.WithTx(ctx, func(tx *pg.Tx) error {
		if _, err := tx.Exec(ctx,
			`DELETE FROM service_environment_configs WHERE service_id=$1 AND environment_id=$2`,
			serviceID, environmentID,
		); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO service_environment_configs (project_id, service_id, environment_id) VALUES ($1,$2,$3)`,
			projectID, serviceID, environmentID,
		); err != nil {
			return err
		}
		row = loadServiceConfigRow(t, ctx, tx, serviceID, environmentID)
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("read default service config row: %v", err)
	}
	return row
}
