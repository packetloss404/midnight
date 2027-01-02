package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/api"
	"github.com/midnight/midnight/internal/build"
	"github.com/midnight/midnight/internal/deploy"
	"github.com/midnight/midnight/internal/queue"
	"github.com/midnight/midnight/pkg/orailtypes"
)

type buildJobExecFunc func(context.Context, queue.Job) error

func (f buildJobExecFunc) Execute(ctx context.Context, job queue.Job) error {
	return f(ctx, job)
}

type buildLeaseStore struct {
	mu          sync.Mutex
	job         queue.Job
	leased      bool
	heartbeats  int
	completed   bool
	failed      bool
	completeErr error
	failErr     error
	lostLease   error
}

func (s *buildLeaseStore) Enqueue(context.Context, queue.EnqueueRequest) (queue.Job, error) {
	return queue.Job{}, errors.New("not implemented")
}

func (s *buildLeaseStore) Lease(context.Context, queue.LeaseRequest) (queue.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leased {
		return queue.Job{}, queue.ErrNoWork
	}
	s.leased = true
	return s.job, nil
}

func (s *buildLeaseStore) Heartbeat(context.Context, string, string, time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heartbeats++
	return s.lostLease
}

func (s *buildLeaseStore) Complete(context.Context, string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completeErr != nil {
		return s.completeErr
	}
	s.completed = true
	return nil
}

func (s *buildLeaseStore) Fail(context.Context, string, string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return s.failErr
	}
	s.failed = true
	return nil
}

type terminalObservingBuildExecutor struct {
	executeErr error
	store      *buildLeaseStore
	notified   int
	afterQueue bool
}

func (e *terminalObservingBuildExecutor) Execute(context.Context, queue.Job) error {
	return e.executeErr
}

func (e *terminalObservingBuildExecutor) OnBuildJobTerminalized(context.Context, queue.Job) error {
	e.notified++
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	e.afterQueue = e.store.completed || e.store.failed
	return nil
}

func TestProcessOneBuildJobHeartbeatsLongBuild(t *testing.T) {
	store := &buildLeaseStore{job: queue.Job{ID: "job-1", LeaseID: "lease-1", Queue: queue.Build}}
	executor := buildJobExecFunc(func(context.Context, queue.Job) error {
		time.Sleep(80 * time.Millisecond)
		return nil
	})

	processed, err := processOneBuildJob(context.Background(), store, "worker-1", 30*time.Millisecond, time.Second, time.Now().UTC(), executor)
	if err != nil {
		t.Fatalf("processOneBuildJob: %v", err)
	}
	if !processed {
		t.Fatal("job was not processed")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.heartbeats == 0 {
		t.Fatal("long build did not extend its queue lease")
	}
	if !store.completed || store.failed {
		t.Fatalf("queue outcome completed=%t failed=%t", store.completed, store.failed)
	}
}

func TestProcessOneBuildJobEnforcesExecutionTimeout(t *testing.T) {
	store := &buildLeaseStore{job: queue.Job{ID: "job-2", LeaseID: "lease-2", Queue: queue.Build}}
	executor := buildJobExecFunc(func(ctx context.Context, _ queue.Job) error {
		<-ctx.Done()
		return ctx.Err()
	})

	processed, err := processOneBuildJob(context.Background(), store, "worker-1", time.Second, 20*time.Millisecond, time.Now().UTC(), executor)
	if !processed {
		t.Fatal("job was not processed")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context deadline exceeded", err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if !store.failed || store.completed {
		t.Fatalf("queue outcome completed=%t failed=%t", store.completed, store.failed)
	}
}

// The build cannot record a result once its lease is lost. The job has to stay
// leased, so that another attempt builds again after the lease expired.
func TestProcessOneBuildJobLeavesALostLeaseForTheNextAttempt(t *testing.T) {
	store := &buildLeaseStore{
		job:       queue.Job{ID: "job-3", LeaseID: "lease-3", Queue: queue.Build},
		lostLease: errors.New("connection reset by peer"),
	}
	executor := buildJobExecFunc(func(ctx context.Context, _ queue.Job) error {
		<-ctx.Done()
		return ctx.Err()
	})
	_, err := processOneBuildJob(context.Background(), store, "worker-1", 30*time.Millisecond, time.Minute, time.Now().UTC(), executor)
	if !errors.Is(err, store.lostLease) {
		t.Fatalf("error = %v, want the lost lease", err)
	}
	if store.failed || store.completed {
		t.Fatalf("queue outcome completed=%t failed=%t, want the job to stay leased", store.completed, store.failed)
	}
}

// The time limit of a build also ends its context. The failure still has to be
// recorded, or the deployment stays in "building" forever.
func TestABuildThatExceedsItsTimeLimitIsRecorded(t *testing.T) {
	ctx := context.Background()
	operations, deployments := api.NewMemoryOperationStore(), api.NewMemoryDeploymentStore(nil)
	if _, err := operations.Create(ctx, orailtypes.Operation{ID: "op_slow", Kind: "deploy", State: orailtypes.OperationRunning}); err != nil {
		t.Fatal(err)
	}
	if _, err := deployments.CreateDeployment(ctx, api.DeploymentRecord{
		ID: "dep_slow", ProjectID: "prj", ServiceID: "svc", EnvironmentID: "env", Action: deploy.ActionDeploySource, OperationID: "op_slow",
	}); err != nil {
		t.Fatal(err)
	}
	if err := deployments.MarkDeploymentBuilding(ctx, "dep_slow"); err != nil {
		t.Fatal(err)
	}
	executor := &buildJobExecutor{
		cfg:            workerConfig{ExecutionTimeout: 20 * time.Millisecond},
		operationStore: operations, deploymentStore: deployments, redactor: build.NewRedactor(nil), stderr: io.Discard,
	}
	limited, cancel := context.WithTimeout(ctx, executor.cfg.ExecutionTimeout)
	defer cancel()
	<-limited.Done()
	executor.failOperation(limited, "op_slow", errors.New("signal: killed"), "image build")

	operation, err := operations.Get(ctx, "op_slow")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != orailtypes.OperationFailed || !strings.Contains(operation.Reason, "time limit of 20ms") {
		t.Fatalf("operation = %+v, want it failed because of the time limit", operation)
	}
	deployment, err := deployments.GetDeploymentByOperation(ctx, "op_slow")
	if err != nil {
		t.Fatal(err)
	}
	if deployment.State != deploy.DeploymentFailed {
		t.Fatalf("deployment state = %s, want failed", deployment.State)
	}
}

func TestProcessOneBuildJobNotifiesArtifactLifecycleOnlyAfterComplete(t *testing.T) {
	store := &buildLeaseStore{job: queue.Job{ID: "job-terminal", LeaseID: "lease-terminal", Queue: queue.Build}}
	executor := &terminalObservingBuildExecutor{store: store}
	if _, err := processOneBuildJob(context.Background(), store, "worker-1", time.Second, time.Second, time.Now().UTC(), executor); err != nil {
		t.Fatalf("processOneBuildJob: %v", err)
	}
	if executor.notified != 1 || !executor.afterQueue {
		t.Fatalf("terminal notification count=%d afterQueue=%t", executor.notified, executor.afterQueue)
	}
}

func TestProcessOneBuildJobKeepsArtifactActiveWhenQueueTerminalizationFails(t *testing.T) {
	t.Run("complete", func(t *testing.T) {
		store := &buildLeaseStore{
			job:         queue.Job{ID: "job-complete-error", LeaseID: "lease-complete-error", Queue: queue.Build},
			completeErr: errors.New("complete unavailable"),
		}
		executor := &terminalObservingBuildExecutor{store: store}
		if _, err := processOneBuildJob(context.Background(), store, "worker-1", time.Second, time.Second, time.Now().UTC(), executor); err == nil {
			t.Fatal("processOneBuildJob succeeded")
		}
		if executor.notified != 0 {
			t.Fatalf("terminal notification count = %d, want zero", executor.notified)
		}
	})
	t.Run("fail", func(t *testing.T) {
		store := &buildLeaseStore{
			job:     queue.Job{ID: "job-fail-error", LeaseID: "lease-fail-error", Queue: queue.Build},
			failErr: errors.New("fail unavailable"),
		}
		executor := &terminalObservingBuildExecutor{store: store, executeErr: errors.New("build failed")}
		if _, err := processOneBuildJob(context.Background(), store, "worker-1", time.Second, time.Second, time.Now().UTC(), executor); err == nil {
			t.Fatal("processOneBuildJob succeeded")
		}
		if executor.notified != 0 {
			t.Fatalf("terminal notification count = %d, want zero", executor.notified)
		}
	})
}

func TestProcessOneBuildJobNotifiesArtifactLifecycleAfterFail(t *testing.T) {
	store := &buildLeaseStore{job: queue.Job{ID: "job-failed", LeaseID: "lease-failed", Queue: queue.Build}}
	executor := &terminalObservingBuildExecutor{
		store:      store,
		executeErr: errors.New("build failed"),
	}
	if _, err := processOneBuildJob(context.Background(), store, "worker-1", time.Second, time.Second, time.Now().UTC(), executor); err == nil {
		t.Fatal("processOneBuildJob succeeded")
	}
	if executor.notified != 1 || !executor.afterQueue {
		t.Fatalf("terminal notification count=%d afterQueue=%t", executor.notified, executor.afterQueue)
	}
}
