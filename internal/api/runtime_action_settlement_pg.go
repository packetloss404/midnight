// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/failurecodes"
	"github.com/midnight/midnight/pkg/orailtypes"
)

// operationHasNoWork holds for the operation "o" if its work is neither waiting
// to be queued, queued nor leased. An outbox row and its job change in one
// transaction, so there is no gap between them. $1 is the current time: a row
// whose last delivery ran out of time is never delivered.
const operationHasNoWork = `
	NOT EXISTS (SELECT 1 FROM staged_work_outbox w
	             WHERE w.operation_id=o.id AND (w.state='pending'
	                OR (w.state='delivering' AND (w.attempt<w.max_attempts OR w.lease_expires_at>=$1))))
	AND NOT EXISTS (SELECT 1 FROM deploy_intake_outbox w
	                 WHERE w.operation_id=o.id AND (w.state='pending'
	                    OR (w.state='delivering' AND (w.attempt<w.max_attempts OR w.lease_expires_at>=$1))))
	AND NOT EXISTS (SELECT 1 FROM jobs j
	                 WHERE (j.parent_operation_id=o.id OR j.operation_id=o.id) AND j.state IN ('pending','leased'))`

// SettleRuntimeActions closes stop, restart and remove actions that nothing
// will finish any more, and the operations of finished ones. It returns how many
// it closed.
//
// The executor records the result of an action before its job ends. An action
// stays open without a job if it was canceled while it was queued, if it could
// not be queued, or if every attempt was lost. Until it is closed, no other
// action can run on the deployment and its service cannot be deleted.
func (s *PostgresDeploymentActionStore) SettleRuntimeActions(ctx context.Context) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	now := s.now(time.Time{})
	settled := map[string]bool{}
	err := s.Pool.WithTx(ctx, func(tx *pg.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE deployment_runtime_actions a
			   SET state=CASE WHEN o.state='CANCELED' THEN 'canceled' ELSE 'failed' END,
			       failure_code=CASE WHEN o.state='CANCELED' THEN $2 ELSE COALESCE(NULLIF(o.code,''),$3) END,
			       failure_message=CASE WHEN o.state='CANCELED' THEN 'canceled before it started'
			           ELSE COALESCE(NULLIF(o.reason,''),'the action ended without a result; request it again') END,
			       completed_at=$1,updated_at=$1,resource_version=a.resource_version+1
			  FROM operations o
			 WHERE o.id=a.operation_id AND a.state IN ('queued','running') AND `+operationHasNoWork+`
			RETURNING a.operation_id`,
			now, string(failurecodes.DeployCanceledBeforePromotion), string(failurecodes.InternalError))
		if err != nil {
			return fmt.Errorf("close runtime actions without work: %w", err)
		}
		actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("close runtime actions without work: %w", err)
		}
		for _, id := range actions {
			settled[id] = true
		}

		rows, err = tx.Query(ctx, `
			UPDATE operations o
			   SET state=CASE a.state WHEN 'succeeded' THEN 'SUCCEEDED' WHEN 'canceled' THEN 'CANCELED' ELSE 'FAILED' END,
			       code=COALESCE(NULLIF(a.failure_code,''),o.code),
			       reason=COALESCE(NULLIF(a.failure_message,''),o.reason),
			       finished_at=$1,updated_at=$1,resource_version=o.resource_version+1
			  FROM deployment_runtime_actions a
			 WHERE a.operation_id=o.id AND o.state IN ('QUEUED','RUNNING')
			   AND a.state IN ('succeeded','failed','canceled') AND `+operationHasNoWork+`
			RETURNING o.id,o.state,COALESCE(o.reason,'') AS reason`, now)
		if err != nil {
			return fmt.Errorf("close operations of finished runtime actions: %w", err)
		}
		return recordClosedOperationsTx(ctx, tx, rows, "runtime action", now, settled)
	})
	if err != nil {
		return 0, err
	}
	return len(settled), nil
}

// recordClosedOperationsTx adds the last event of each operation in rows, which
// hold its id, state and reason, and its id to settled.
func recordClosedOperationsTx(ctx context.Context, tx *pg.Tx, rows pgx.Rows, kind string, now time.Time, settled map[string]bool) error {
	type closedOperation struct{ ID, State, Reason string }
	operations, err := pgx.CollectRows(rows, pgx.RowToStructByPos[closedOperation])
	if err != nil {
		return fmt.Errorf("close operations of finished %ss: %w", kind, err)
	}
	for _, operation := range operations {
		settled[operation.ID] = true
		message := kind + " closed: " + operation.State
		if operation.Reason != "" {
			message += ": " + operation.Reason
		}
		if err := appendOperationEventTx(ctx, tx, orailtypes.ID(operation.ID),
			orailtypes.OperationState(operation.State), message, now); err != nil {
			return err
		}
	}
	return nil
}
