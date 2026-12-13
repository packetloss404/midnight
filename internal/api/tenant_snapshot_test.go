// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/midnight/midnight/internal/identity"
)

func TestTenantSnapshotRetriesOnlyTransientPostgresErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		calls   int
	}{
		{"serialization", fmt.Errorf("session: %w", &pgconn.PgError{Code: "40001"}), 2},
		{"deadlock", &pgconn.PgError{Code: "40P01"}, 2},
		{"authorization", identity.ErrAuthorizationDenied, 1},
		{"revocation", identity.ErrSessionInvalid, 1},
		{"permanent", &pgconn.PgError{Code: "23505"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := retryTenantRead(t.Context(), func() error {
				calls++
				if calls == 1 {
					return tc.failure
				}
				return nil
			})
			if calls != tc.calls || (tc.calls == 1 && !errors.Is(err, tc.failure)) || (tc.calls == 2 && err != nil) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestTenantSnapshotStopsOnCancellationAndExhaustion(t *testing.T) {
	conflict := &pgconn.PgError{Code: "40001"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err := retryTenantRead(ctx, func() error { calls++; cancel(); return conflict })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancel: calls=%d err=%v", calls, err)
	}
	calls = 0
	err = retryTenantRead(t.Context(), func() error { calls++; return conflict })
	if !errors.Is(err, conflict) || calls != 5 {
		t.Fatalf("exhaustion: calls=%d err=%v", calls, err)
	}
}
