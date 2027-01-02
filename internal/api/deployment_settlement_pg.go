// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package api

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/failurecodes"
)

// SettleDeployments closes deploys that nothing will finish any more: the
// deployment, its operation and its template run. It returns how many it closed.
//
// A deploy records its result before its job ends. It stays open without a job
// if every attempt was lost or if it could not be queued. Until it is closed,
// whoever waits for the operation waits forever, and the service cannot be
// deleted.
func (s *PostgresDeploymentStore) SettleDeployments(ctx context.Context) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	now := s.Now()
	settled := map[string]bool{}
	err := s.Pool.WithTx(ctx, func(tx *pg.Tx) error {
		// A deployment without any trace of failed work is left alone: how it was
		// requested, and whether something still continues it, is not known here. A
		// canceled job is no such trace, its cancellation also closes the operation.
		rows, err := tx.Query(ctx, `
			UPDATE deployments d
			   SET state=CASE WHEN o.state='CANCELED' THEN 'canceled' ELSE 'failed' END,active=FALSE,
			       failure_code=CASE WHEN o.state='CANCELED' THEN d.failure_code ELSE COALESCE(NULLIF(o.code,''),$2) END,
			       failure_message=CASE WHEN o.state='CANCELED' THEN d.failure_message
			           ELSE COALESCE(NULLIF(o.reason,''),'the deploy ended without a result; deploy the service again') END,
			       build_completed_at=CASE WHEN d.state='building' AND d.build_started_at IS NOT NULL
			           THEN COALESCE(d.build_completed_at,$1) ELSE d.build_completed_at END,
			       completed_at=$1,updated_at=$1,resource_version=d.resource_version+1
			  FROM operations o
			 WHERE o.id=d.operation_id AND d.state IN ('queued','building','deploying')
			   AND (o.state IN ('FAILED','CANCELED')
			        OR EXISTS (SELECT 1 FROM jobs j WHERE (j.parent_operation_id=o.id OR j.operation_id=o.id)
			                      AND j.state IN ('failed','dead_letter'))
			        OR EXISTS (SELECT 1 FROM deploy_intake_outbox w WHERE w.operation_id=o.id AND w.state IN ('failed','delivering'))
			        OR EXISTS (SELECT 1 FROM staged_work_outbox w WHERE w.operation_id=o.id AND w.state IN ('failed','delivering')))
			   AND `+operationHasNoWork+`
			RETURNING d.operation_id`, now, string(failurecodes.InternalError))
		if err != nil {
			return fmt.Errorf("close deployments without work: %w", err)
		}
		deployments, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("close deployments without work: %w", err)
		}
		for _, operationID := range deployments {
			settled[operationID] = true
		}

		rows, err = tx.Query(ctx, `
			UPDATE operations o
			   SET state=CASE d.state WHEN 'failed' THEN 'FAILED' WHEN 'canceled' THEN 'CANCELED' ELSE 'SUCCEEDED' END,
			       code=CASE WHEN d.state='failed' THEN COALESCE(NULLIF(d.failure_code,''),$2) ELSE o.code END,
			       reason=CASE WHEN d.state='failed' THEN COALESCE(NULLIF(d.failure_message,''),o.reason) ELSE o.reason END,
			       finished_at=$1,updated_at=$1,resource_version=o.resource_version+1
			  FROM deployments d
			 WHERE d.operation_id=o.id AND o.state IN ('QUEUED','RUNNING')
			   AND d.state IN ('failed','canceled','active','superseded') AND `+operationHasNoWork+`
			RETURNING o.id,o.state,COALESCE(o.reason,'') AS reason`, now, string(failurecodes.InternalError))
		if err != nil {
			return fmt.Errorf("close operations of finished deploys: %w", err)
		}
		if err := recordClosedOperationsTx(ctx, tx, rows, "deploy", now, settled); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			UPDATE template_provision_runs r
			   SET state=d.state,failure_code=d.failure_code,failure_reason='the deployment is '||d.state,
			       started_at=COALESCE(r.started_at,$1),finished_at=$1,updated_at=$1
			  FROM deployments d
			 WHERE d.id=r.deployment_id AND r.state IN ('queued','running')
			   AND d.state IN ('failed','canceled')`, now); err != nil {
			return fmt.Errorf("close template runs of finished deploys: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(settled), nil
}
