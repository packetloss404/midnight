// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/failurecodes"
	"github.com/midnight/midnight/internal/runtime"
)

// CronRunStopper ends the container of one cron attempt. It returns only when
// the runtime confirms that the container no longer runs.
type CronRunStopper interface {
	StopOneOff(context.Context, runtime.OneOffRequest, time.Duration) (runtime.OneOffStop, error)
}

// cronGate says whether a deployment's schedule may start a run.
type cronGate int

const (
	// cronGateClosed: the deployment is stopped, removed or superseded, or its
	// service, environment or project is deleted.
	cronGateClosed cronGate = iota
	// cronGateHeld: a stop, restart or remove is being applied. Its outcome is
	// still open, so nothing may start and nothing may be given up.
	cronGateHeld
	cronGateOpen
)

// lockCronGate reads the gate and holds it until tx ends. The deployment row
// is the source of truth; cron_schedule_cursors.enabled only marks the newest
// cron definition of a service.
//
// BeginRuntimeAction locks the same rows. An action therefore either sees a
// run that was claimed before it, or keeps the run from being claimed.
func lockCronGate(ctx context.Context, tx *pg.Tx, deploymentID string) (cronGate, error) {
	// A run of a superseded deployment also yields to an action on the active
	// one, because stopping a service ends whatever run the service still has.
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM deployments
		 WHERE id=$1 OR (active AND (service_id,environment_id)=(
		       SELECT service_id,environment_id FROM deployments WHERE id=$1))
		 ORDER BY id FOR SHARE`, deploymentID); err != nil {
		return cronGateClosed, fmt.Errorf("lock cron deployment: %w", err)
	}
	// A second statement, so that it sees what was committed while the lock
	// was being waited for.
	var running, acting bool
	err := tx.QueryRow(ctx, `
		SELECT d.active AND d.runtime_desired_state='running'
		       AND svc.deleted_at IS NULL AND e.deleted_at IS NULL AND p.deleted_at IS NULL,
		       EXISTS (
		           SELECT 1 FROM deployment_runtime_actions a
		             JOIN deployments t ON t.id=a.deployment_id
		            WHERE a.state='running'
		              AND t.service_id=d.service_id AND t.environment_id=d.environment_id
		              AND (t.id=d.id OR t.active))
		  FROM deployments d
		  JOIN services svc ON svc.id=d.service_id
		  JOIN environments e ON e.id=d.environment_id
		  JOIN projects p ON p.id=d.project_id
		 WHERE d.id=$1`, deploymentID).Scan(&running, &acting)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return cronGateClosed, nil
	case err != nil:
		return cronGateClosed, fmt.Errorf("read cron deployment state: %w", err)
	case acting:
		return cronGateHeld, nil
	case running:
		return cronGateOpen, nil
	default:
		return cronGateClosed, nil
	}
}

// cronExecution is an attempt this process is observing.
type cronExecution struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// begin registers an execution before the run is claimed, so that StopRuns
// can never see a claimed run without also finding who executes it. It reports
// false when this process already executes the run.
func (e *CronExecutor) begin(ctx context.Context, runID string) (context.Context, func(), bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.executions[runID]; exists {
		return ctx, nil, false
	}
	runCtx, cancel := context.WithCancel(ctx)
	execution := &cronExecution{cancel: cancel, done: make(chan struct{})}
	if e.executions == nil {
		e.executions = make(map[string]*cronExecution)
	}
	e.executions[runID] = execution
	return runCtx, func() {
		cancel()
		e.mu.Lock()
		delete(e.executions, runID)
		e.mu.Unlock()
		close(execution.done)
	}, true
}

// interrupt makes this process let go of a run and waits until it has, so
// that nothing can still create or start the run's container afterwards.
func (e *CronExecutor) interrupt(ctx context.Context, runID string) error {
	e.mu.Lock()
	execution := e.executions[runID]
	e.mu.Unlock()
	if execution == nil {
		return nil
	}
	execution.cancel()
	select {
	case <-execution.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// HasSchedule reports whether the deployment is a cron deployment. Those have
// a schedule instead of an application container.
func (e *CronExecutor) HasSchedule(ctx context.Context, deploymentID string) (bool, error) {
	if err := e.Store.ready(); err != nil {
		return false, err
	}
	var exists bool
	if err := e.Store.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM cron_schedule_cursors WHERE deployment_id=$1)`, deploymentID,
	).Scan(&exists); err != nil {
		return false, fmt.Errorf("look up cron schedule: %w", err)
	}
	return exists, nil
}

// StopRuns ends the open run of a cron deployment and returns only when it no
// longer runs. A run that waits for a retry is canceled. The caller must have
// begun a runtime action, which keeps new runs from starting.
//
// When the container cannot be stopped the run stays 'running' and the cron
// executor observes it again once the action failed.
//
// The stop is marked on the run before the container is looked up. A worker
// that is about to start the container reads the mark after creating it, so it
// either sees the mark or the lookup sees its container.
func (e *CronExecutor) StopRuns(ctx context.Context, deploymentID string, grace time.Duration) error {
	run, err := e.Store.openRun(ctx, deploymentID)
	if err != nil || run == nil {
		return err
	}
	var stopped runtime.OneOffStop
	if run.State == CronRunRunning {
		stopper, ok := e.Runner.(CronRunStopper)
		if !ok {
			return errors.New("the runtime cannot stop a cron run")
		}
		// An earlier try of this action was cut off. It may have stopped the
		// container already, so an exit is no longer the run's own result.
		resumed := run.stopping()
		if err := e.Store.markStopping(ctx, run.ID, e.now()); err != nil {
			return err
		}
		run.FailureCode = failurecodes.CronRunStopped
		if err := e.interrupt(ctx, run.ID); err != nil {
			return fmt.Errorf("interrupt cron run %s: %w", run.ID, err)
		}
		if stopped, err = stopper.StopOneOff(ctx, cronOneOffRequest(*run), grace); err != nil {
			err = fmt.Errorf("stop cron run %s: %w", run.ID, err)
			if ctx.Err() == nil {
				err = errors.Join(err, e.Store.clearStopping(ctx, e.Store.Pool, run.ID))
			}
			return err
		}
		if resumed && stopped.ExitCode != nil {
			stopped.Interrupted = true
		}
		if stopped.ExitCode != nil && !stopped.Interrupted {
			// It ended on its own first, so it keeps its own result.
			result := runtime.OneOffResult{ContainerName: stopped.ContainerName, ContainerID: stopped.ContainerID, ExitCode: *stopped.ExitCode}
			code, message := cronResultFailure(result)
			if err := e.Store.finish(ctx, *run, result, code, message, e.now()); err != nil {
				return fmt.Errorf("record cron run %s: %w", run.ID, err)
			}
		}
	}
	return cancelCronRun(ctx, e.Store.Pool, run.ID, stopped, e.now())
}

// Resume lets the schedule continue from now. Times that passed while the
// deployment was stopped are skipped, not run late.
func (e *CronExecutor) Resume(ctx context.Context, deploymentID string) error {
	if err := e.Store.ready(); err != nil {
		return err
	}
	if _, err := e.Store.Pool.Exec(ctx, `
		UPDATE cron_schedule_cursors
		   SET last_evaluated_at=$2,updated_at=$2,resource_version=resource_version+1
		 WHERE deployment_id=$1`, deploymentID, e.now()); err != nil {
		return fmt.Errorf("resume cron schedule: %w", err)
	}
	return nil
}

// openRun returns the unfinished run an action on the deployment has to end.
// The schema allows one per service and environment. It can still belong to an
// earlier deployment, and an action on the active deployment ends that too.
func (s *PostgresCronStore) openRun(ctx context.Context, deploymentID string) (*CronOccurrence, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	run, err := scanCronOccurrence(s.Pool.QueryRow(ctx, cronRunSelect+`
		 WHERE state IN ('pending','running','retry_wait')
		   AND (deployment_id=$1 OR EXISTS (
		       SELECT 1 FROM deployments d
		        WHERE d.id=$1 AND d.active
		          AND d.project_id=cron_occurrence_runs.project_id
		          AND d.service_id=cron_occurrence_runs.service_id
		          AND d.environment_id=cron_occurrence_runs.environment_id))`, deploymentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look up open cron run: %w", err)
	}
	return &run, nil
}

// errCronRunStopping says that a runtime action took a run over.
var errCronRunStopping = errors.New("the cron run is being stopped")

// stopping reports whether a runtime action is ending the run. Until that is
// confirmed the run stays 'running' and carries the code it may end with.
func (r CronOccurrence) stopping() bool {
	return r.State == CronRunRunning && r.FailureCode == failurecodes.CronRunStopped
}

func (s *PostgresCronStore) markStopping(ctx context.Context, runID string, now time.Time) error {
	if _, err := s.Pool.Exec(ctx, `
		UPDATE cron_occurrence_runs
		   SET failure_code=$2,failure_message='is being stopped',updated_at=$3,resource_version=resource_version+1
		 WHERE id=$1 AND state='running'`, runID, string(failurecodes.CronRunStopped), now); err != nil {
		return fmt.Errorf("mark cron run %s as stopping: %w", runID, err)
	}
	return nil
}

// clearStopping takes the mark back: the run goes on.
func (s *PostgresCronStore) clearStopping(ctx context.Context, conn pg.Conn, runID string) error {
	if _, err := conn.Exec(ctx, `
		UPDATE cron_occurrence_runs SET failure_code='',failure_message='',resource_version=resource_version+1
		 WHERE id=$1 AND state='running' AND failure_code=$2`, runID, string(failurecodes.CronRunStopped)); err != nil {
		return fmt.Errorf("clear the stop mark of cron run %s: %w", runID, err)
	}
	return nil
}

// confirmStart fails when the attempt may no longer start its container.
func (s *PostgresCronStore) confirmStart(ctx context.Context, claimed CronOccurrence) error {
	current, err := scanCronOccurrence(s.Pool.QueryRow(ctx, cronRunSelect+` WHERE id=$1`, claimed.ID))
	if err != nil {
		return fmt.Errorf("confirm cron run %s: %w", claimed.ID, err)
	}
	if current.State != CronRunRunning || current.Attempt != claimed.Attempt || current.stopping() {
		return errCronRunStopping
	}
	return nil
}

// cancelCronRun closes an unfinished run without another attempt. A finished
// run keeps its result.
func cancelCronRun(ctx context.Context, conn pg.Conn, runID string, stopped runtime.OneOffStop, now time.Time) error {
	message := "canceled because its deployment was stopped, removed or replaced"
	if stopped.Interrupted {
		message = "stopped while it was running"
	}
	if _, err := conn.Exec(ctx, `
		UPDATE cron_occurrence_runs
		   SET state='failed',failure_code=$2,failure_message=$3,retry_at=NULL,
		       container_name=COALESCE(NULLIF($4,''),container_name),
		       container_id=COALESCE(NULLIF($5,''),container_id),
		       exit_code=COALESCE($6,exit_code),
		       completed_at=$7,updated_at=$7,resource_version=resource_version+1
		 WHERE id=$1 AND state IN ('pending','running','retry_wait')`,
		runID, string(failurecodes.CronRunStopped), message,
		stopped.ContainerName, stopped.ContainerID, stopped.ExitCode, now); err != nil {
		return fmt.Errorf("cancel cron run %s: %w", runID, err)
	}
	return nil
}

// cronOneOffRequest carries the identity of the run's current attempt.
func cronOneOffRequest(run CronOccurrence) runtime.OneOffRequest {
	return runtime.OneOffRequest{
		WorkloadKind: workloadKindCron,
		ScheduleRequest: runtime.ScheduleRequest{
			DeploymentID: run.DeploymentID, InstanceID: run.ID, ProjectID: run.ProjectID,
			ServiceID: run.ServiceID, EnvironmentID: run.EnvironmentID, Image: run.Image,
		},
		SpecSHA256: cronOccurrenceSpec(run, run.Attempt),
	}
}
