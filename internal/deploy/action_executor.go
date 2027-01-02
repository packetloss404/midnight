// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/midnight/midnight/internal/failurecodes"
	"github.com/midnight/midnight/internal/queue"
	"github.com/midnight/midnight/internal/serviceconfig"
	"github.com/midnight/midnight/pkg/orailtypes"
)

const DeploymentActionJobPayloadSchema = "midnight.dev/deployment-action-job/v1"

type RuntimeAction string

const (
	RuntimeActionStop    RuntimeAction = "stop"
	RuntimeActionRestart RuntimeAction = "restart"
	RuntimeActionRemove  RuntimeAction = "remove"
)

func ValidRuntimeAction(action RuntimeAction) bool {
	switch action {
	case RuntimeActionStop, RuntimeActionRestart, RuntimeActionRemove:
		return true
	default:
		return false
	}
}

type DeploymentActionJobPayload struct {
	SchemaVersion string `json:"schema_version"`
	ActionID      string `json:"action_id"`
	OperationID   string `json:"operation_id"`
	DeploymentID  string `json:"deployment_id"`
	// ServiceID keeps the action from running next to a deploy of the same
	// service. Jobs queued by older versions leave it empty.
	ServiceID string        `json:"service_id,omitempty"`
	Action    RuntimeAction `json:"action"`
}

type RuntimeActionRecord struct {
	ID               string
	OperationID      string
	DeploymentID     string
	ProjectID        string
	ServiceID        string
	EnvironmentID    string
	InstanceID       string
	Action           RuntimeAction
	State            string
	Step             string
	DeploymentActive bool
	DesiredState     string
	Image            string
}

type RuntimeActionStore interface {
	BeginRuntimeAction(context.Context, string, string) (RuntimeActionRecord, error)
	RecordRuntimeActionStep(context.Context, string, string) error
	CompleteRuntimeAction(context.Context, string, string) error
	FailRuntimeAction(context.Context, string, failurecodes.Code, string) error
}

type RuntimeActionRuntime interface {
	Start(context.Context, string, string) error
	Stop(context.Context, string, string, time.Duration) error
	Remove(context.Context, string, string) error
}

type deploymentInstanceRuntime interface {
	DeploymentInstanceIDs(context.Context, string) ([]string, error)
}

type RuntimeActionRouteWithdrawer interface {
	WithdrawDeployment(context.Context, RuntimeActionRecord) error
}

type RuntimeActionRouteRestorer interface {
	RestoreDeployment(context.Context, RuntimeActionRecord) error
}

type RuntimeActionInstanceStore interface {
	SetDeploymentState(context.Context, string, string, string) error
}

// RuntimeActionCron applies runtime actions to a cron deployment. It has no
// application container: what runs is its schedule and at most one run.
type RuntimeActionCron interface {
	HasSchedule(ctx context.Context, deploymentID string) (bool, error)
	StopRuns(ctx context.Context, deploymentID string, grace time.Duration) error
	Resume(ctx context.Context, deploymentID string) error
}

// VolumeLeaseReleaser ends the volume leases of containers that are gone. An
// empty instanceID stands for every instance of the deployment.
type VolumeLeaseReleaser interface {
	DetachDeployment(ctx context.Context, deploymentID, instanceID string) error
}

// RuntimeActionVolumes keeps the volume leases of a deployment in step with
// what an action does to its containers.
type RuntimeActionVolumes interface {
	VolumeLeaseReleaser
	HoldForRestart(ctx context.Context, deploymentID string) error
}

// ErrUnrecorded means that an attempt ended without a recorded result, for
// example because the worker lost its lease. The deploy or the action is still
// running, and its job must stay open so that another attempt can finish it.
var ErrUnrecorded = errors.New("the result is not recorded")

// ErrOperationClosed is the error of an OperationUpdater whose operation already
// has a result. Every other error leaves open whether the result was recorded.
var ErrOperationClosed = errors.New("the operation already has a result")

func unrecorded(err error) error {
	if errors.Is(err, ErrOperationClosed) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnrecorded, err)
}

type ActionExecutor struct {
	Store     RuntimeActionStore
	Runtime   RuntimeActionRuntime
	Routes    RuntimeActionRouteWithdrawer
	Instances RuntimeActionInstanceStore
	// Cron is nil when the runtime cannot run cron services.
	Cron RuntimeActionCron
	// Volumes is nil only in tests without volumes.
	Volumes       RuntimeActionVolumes
	Operations    OperationUpdater
	Cancels       CancelChecker
	StopGrace     time.Duration
	Configuration serviceconfig.Resolver
	Readiness     ReadinessConfig
}

func IsDeploymentActionJob(payload []byte) bool {
	var envelope struct {
		SchemaVersion string `json:"schema_version"`
	}
	return json.Unmarshal(payload, &envelope) == nil &&
		strings.TrimSpace(envelope.SchemaVersion) == DeploymentActionJobPayloadSchema
}

func DecodeDeploymentActionJob(payload []byte) (DeploymentActionJobPayload, error) {
	var job DeploymentActionJobPayload
	if err := json.Unmarshal(payload, &job); err != nil {
		return DeploymentActionJobPayload{}, fmt.Errorf("deployment action job: decode: %w", err)
	}
	job.SchemaVersion = strings.TrimSpace(job.SchemaVersion)
	job.ActionID = strings.TrimSpace(job.ActionID)
	job.OperationID = strings.TrimSpace(job.OperationID)
	job.DeploymentID = strings.TrimSpace(job.DeploymentID)
	job.Action = RuntimeAction(strings.TrimSpace(string(job.Action)))
	if job.SchemaVersion != DeploymentActionJobPayloadSchema ||
		job.ActionID == "" || job.OperationID == "" || job.DeploymentID == "" ||
		!ValidRuntimeAction(job.Action) {
		return DeploymentActionJobPayload{}, errors.New("deployment action job: invalid identity, schema, or action")
	}
	return job, nil
}

func (e ActionExecutor) Execute(ctx context.Context, job queue.Job) (ExecutionOutcome, error) {
	payload, err := DecodeDeploymentActionJob(job.Payload)
	if err != nil {
		return ExecutionOutcome{JobID: job.ID, FailureCode: failurecodes.ResourceValidationFailed, FailureReason: err.Error()}, err
	}
	out := ExecutionOutcome{JobID: job.ID, OperationID: payload.OperationID}
	if e.Store == nil || e.Runtime == nil || e.Operations == nil {
		err := errors.New("deployment action executor is not configured")
		out.FailureCode, out.FailureReason = failurecodes.InternalError, err.Error()
		return out, err
	}
	if _, err := e.Operations.Transition(ctx, orailtypes.ID(payload.OperationID), orailtypes.OperationRunning); err != nil {
		out.FailureCode, out.FailureReason = failurecodes.OperationInvalidTransition, err.Error()
		return out, err
	}
	record, err := e.Store.BeginRuntimeAction(ctx, payload.ActionID, payload.OperationID)
	if err != nil {
		return e.fail(ctx, out, payload.ActionID, failurecodes.ResourceConflict, err)
	}
	if record.DeploymentID != payload.DeploymentID || record.Action != payload.Action {
		return e.fail(ctx, out, payload.ActionID, failurecodes.ResourceValidationFailed,
			errors.New("deployment action job does not match durable action"))
	}
	if record.State == "succeeded" {
		// An earlier attempt finished the action, but not its operation.
		return e.succeed(ctx, out)
	}

	// The only cancellation safe point is after the lease is held and the
	// durable action is marked running, but before the first external side
	// effect. Once route/runtime mutation begins the action converges forward.
	if e.Cancels != nil && record.Step == "" {
		canceled, cancelErr := e.Cancels.CancelRequested(ctx, payload.OperationID)
		if cancelErr != nil {
			return e.fail(ctx, out, payload.ActionID, failurecodes.InternalError, cancelErr)
		}
		if canceled {
			if err := e.Store.FailRuntimeAction(ctx, payload.ActionID, failurecodes.DeployCanceledBeforePromotion,
				"deployment action canceled before its first runtime side effect"); err != nil {
				return e.fail(ctx, out, payload.ActionID, failurecodes.InternalError, err)
			}
			if _, err := e.Operations.Transition(ctx, orailtypes.ID(payload.OperationID), orailtypes.OperationCanceled); err != nil {
				return e.fail(ctx, out, payload.ActionID, failurecodes.OperationInvalidTransition, err)
			}
			out.FailureCode = failurecodes.DeployCanceledBeforePromotion
			out.FailureReason = "deployment action canceled at its pre-effect safe point"
			return out, nil
		}
	}

	cron := false
	if e.Cron != nil {
		if cron, err = e.Cron.HasSchedule(ctx, record.DeploymentID); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
	}

	switch record.Action {
	case RuntimeActionStop:
		if !record.DeploymentActive {
			return e.fail(ctx, out, record.ID, failurecodes.ResourceConflict,
				errors.New("stop requires the active deployment"))
		}
		if cron {
			// There is no route to withdraw, so the stopped intent is recorded
			// only once nothing runs. If the run cannot be stopped, the schedule
			// continues and the stop can be requested again.
			if err := e.Cron.StopRuns(ctx, record.DeploymentID, e.stopGrace()); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
			}
		} else {
			record.InstanceID = "" // withdraw every durable backend for this deployment
			if err := e.withdraw(ctx, record); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.ReconcileStepFailed, err)
			}
			if err := e.forEachInstance(ctx, record, func(id string) error { return e.Runtime.Stop(ctx, record.DeploymentID, id, e.stopGrace()) }); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
			}
			// Volume leases stay: restart starts the same container again, so no
			// other writer may take the volume until the deployment is removed.
			if err := e.setInstanceState(ctx, record.DeploymentID, "stopped", "stopped"); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
			}
		}
		if err := e.Store.RecordRuntimeActionStep(ctx, record.ID, "stopped"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
		if err := e.Store.CompleteRuntimeAction(ctx, record.ID, "stopped"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
	case RuntimeActionRestart:
		if !record.DeploymentActive {
			return e.fail(ctx, out, record.ID, failurecodes.ResourceConflict,
				errors.New("restart requires the active deployment"))
		}
		if e.Volumes != nil && !cron {
			// Docker mounts the volumes of the existing container again, whoever
			// owns them by now. Check before anything is stopped. A failure later
			// on keeps the volumes, because the container may be running.
			if err := e.Volumes.HoldForRestart(ctx, record.DeploymentID); err != nil {
				return e.fail(ctx, out, record.ID, failureCodeFromError(err, failurecodes.InternalError), err)
			}
		}
		if record.Step == "" {
			if cron {
				if err := e.Cron.StopRuns(ctx, record.DeploymentID, e.stopGrace()); err != nil {
					return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
				}
			} else {
				if err := e.forEachInstance(ctx, record, func(id string) error { return e.Runtime.Stop(ctx, record.DeploymentID, id, e.stopGrace()) }); err != nil {
					return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
				}
				if err := e.setInstanceState(ctx, record.DeploymentID, "stopped", "stopped"); err != nil {
					return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
				}
			}
			if err := e.Store.RecordRuntimeActionStep(ctx, record.ID, "stopped"); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
			}
		}
		if cron {
			// Nothing to start and no readiness or route to wait for: the
			// schedule continues once the running intent is recorded.
			if err := e.Cron.Resume(ctx, record.DeploymentID); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
			}
		} else {
			if e.Volumes != nil {
				// Stopping can take long enough for another writer to appear.
				if err := e.Volumes.HoldForRestart(ctx, record.DeploymentID); err != nil {
					return e.fail(ctx, out, record.ID, failureCodeFromError(err, failurecodes.InternalError), err)
				}
			}
			if err := e.forEachInstance(ctx, record, func(id string) error { return e.Runtime.Start(ctx, record.DeploymentID, id) }); err != nil {
				// A failed start can leave a container running, so nothing may
				// keep trusting that these are stopped.
				err = errors.Join(err, e.setInstanceState(ctx, record.DeploymentID, "stopped", "unavailable"))
				return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
			}
			if err := e.setInstanceState(ctx, record.DeploymentID, "running", "starting"); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
			}
			if err := e.waitRestartReady(ctx, record); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.ReconcileStepFailed, err)
			}
		}
		if err := e.Store.RecordRuntimeActionStep(ctx, record.ID, "started"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
		if e.Routes != nil && !cron {
			restorer, ok := e.Routes.(RuntimeActionRouteRestorer)
			if !ok {
				return e.fail(ctx, out, record.ID, failurecodes.ReconcileStepFailed, errors.New("runtime action route restorer is required"))
			}
			if err := restorer.RestoreDeployment(ctx, record); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.ReconcileStepFailed, err)
			}
		}
		if err := e.Store.CompleteRuntimeAction(ctx, record.ID, "running"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
	case RuntimeActionRemove:
		if record.DeploymentActive && record.DesiredState != "stopped" {
			return e.fail(ctx, out, record.ID, failurecodes.ResourceConflict,
				errors.New("remove requires the active deployment to be stopped"))
		}
		if cron {
			// A replaced deployment can still have a run that started before it
			// was replaced. Its container stays for the container cleanup.
			if err := e.Cron.StopRuns(ctx, record.DeploymentID, e.stopGrace()); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
			}
		}
		record.InstanceID = ""
		if err := e.withdraw(ctx, record); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.ReconcileStepFailed, err)
		}
		if err := e.forEachInstance(ctx, record, func(id string) error { return e.Runtime.Remove(ctx, record.DeploymentID, id) }); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.AgentRuntimeUnavailable, err)
		}
		if err := e.setInstanceState(ctx, record.DeploymentID, "removed", "removed"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
		if e.Volumes != nil {
			// Every container of the deployment is gone, so nothing can write to
			// its volumes and nothing can start them again.
			if err := e.Volumes.DetachDeployment(ctx, record.DeploymentID, ""); err != nil {
				return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
			}
		}
		if err := e.Store.RecordRuntimeActionStep(ctx, record.ID, "removed"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
		if err := e.Store.CompleteRuntimeAction(ctx, record.ID, "removed"); err != nil {
			return e.fail(ctx, out, record.ID, failurecodes.InternalError, err)
		}
	}

	return e.succeed(ctx, out)
}

// succeed records the success of a completed action on its operation. If that
// fails, the action keeps its result and the operation is settled from it.
func (e ActionExecutor) succeed(ctx context.Context, out ExecutionOutcome) (ExecutionOutcome, error) {
	if _, err := e.Operations.Transition(ctx, orailtypes.ID(out.OperationID), orailtypes.OperationSucceeded); err != nil {
		out.FailureCode, out.FailureReason = failurecodes.OperationInvalidTransition, err.Error()
		return out, err
	}
	out.Succeeded = true
	return out, nil
}

func (e ActionExecutor) setInstanceState(ctx context.Context, deploymentID, desired, observed string) error {
	if e.Instances == nil {
		return nil
	}
	return e.Instances.SetDeploymentState(ctx, deploymentID, desired, observed)
}

func (e ActionExecutor) forEachInstance(ctx context.Context, record RuntimeActionRecord, apply func(string) error) error {
	ids := []string{record.InstanceID}
	if lister, ok := e.Runtime.(deploymentInstanceRuntime); ok {
		values, err := lister.DeploymentInstanceIDs(ctx, record.DeploymentID)
		if err != nil {
			return err
		}
		if len(values) > 0 {
			ids = values
		}
	}
	for _, id := range ids {
		if err := apply(id); err != nil {
			return err
		}
	}
	return nil
}

func (e ActionExecutor) withdraw(ctx context.Context, record RuntimeActionRecord) error {
	// Repeat this exact-deployment withdrawal after a lease/process restart:
	// startup repair may have republished old derived state before this retry.
	if e.Routes != nil {
		if err := e.Routes.WithdrawDeployment(ctx, record); err != nil {
			return fmt.Errorf("withdraw deployment routes: %w", err)
		}
	}
	return e.Store.RecordRuntimeActionStep(ctx, record.ID, "route_withdrawn")
}

func (e ActionExecutor) stopGrace() time.Duration {
	if e.StopGrace > 0 {
		return e.StopGrace
	}
	return 30 * time.Second
}

func (e ActionExecutor) fail(ctx context.Context, out ExecutionOutcome, actionID string, code failurecodes.Code, cause error) (ExecutionOutcome, error) {
	out.FailureCode, out.FailureReason = code, cause.Error()
	if err := e.Store.FailRuntimeAction(ctx, actionID, code, cause.Error()); err != nil {
		// The operation stays open as well, or the next attempt cannot run.
		return out, errors.Join(cause, fmt.Errorf("%w: %w", ErrUnrecorded, err))
	}
	_, _ = e.Operations.Fail(ctx, orailtypes.ID(out.OperationID), orailtypes.FailureCode(code), cause.Error())
	return out, cause
}
