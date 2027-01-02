//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/midnight/midnight/internal/api"
	dbpg "github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	"github.com/midnight/midnight/internal/queue"
	"github.com/midnight/midnight/internal/runtime"
	"github.com/midnight/midnight/migrations"
	"github.com/midnight/midnight/pkg/orailtypes"
)

var errConnectionLost = errors.New("connection reset by peer")

// deployRecovery runs the deploy path of the worker against PostgreSQL. Only
// the container runtime is a fake.
type deployRecovery struct {
	t           *testing.T
	ctx         context.Context
	pool        *dbpg.Pool
	jobs        *queue.PostgresStore
	deployments *api.PostgresDeploymentStore
	runtime     *recoveryRuntime
	// loseWrite reports whether recording this operation state fails.
	loseWrite func(orailtypes.OperationState) bool
}

// recoveryRuntime blocks in the image pull until the attempt is interrupted, if
// interrupted is set, or fails it with pullErr.
type recoveryRuntime struct {
	workerTestActivationRuntime
	interrupted bool
	pulling     atomic.Bool
	pullErr     error
}

func (r *recoveryRuntime) PullVerify(ctx context.Context, image string) (runtime.PullVerifyResult, error) {
	if r.interrupted {
		r.pulling.Store(true)
		<-ctx.Done()
		return runtime.PullVerifyResult{}, ctx.Err()
	}
	if r.pullErr != nil {
		return runtime.PullVerifyResult{}, r.pullErr
	}
	return r.workerTestActivationRuntime.PullVerify(ctx, image)
}

func (r *recoveryRuntime) ResolveRoutingTarget(_ context.Context, deploymentID, instanceID string) (runtime.RoutingTarget, error) {
	return runtime.RoutingTarget{DeploymentID: deploymentID, InstanceID: instanceID, ContainerID: "ctr", ContainerIP: "127.0.0.1", Ready: true}, nil
}

// recoveryJobs loses the lease while the deploy pulls the image.
type recoveryJobs struct {
	queue.Store
	runtime *recoveryRuntime
}

func (j recoveryJobs) Heartbeat(ctx context.Context, jobID, leaseID string, until time.Time) error {
	if j.runtime.pulling.Load() {
		return errConnectionLost
	}
	return j.Store.Heartbeat(ctx, jobID, leaseID, until)
}

type recoveryOperations struct {
	workerOperationUpdater
	s *deployRecovery
}

func (o recoveryOperations) Transition(ctx context.Context, id orailtypes.ID, state orailtypes.OperationState) (orailtypes.Operation, error) {
	if o.s.loseWrite != nil && o.s.loseWrite(state) {
		return orailtypes.Operation{}, errConnectionLost
	}
	return o.workerOperationUpdater.Transition(ctx, id, state)
}

func (o recoveryOperations) Fail(ctx context.Context, id orailtypes.ID, code orailtypes.FailureCode, reason string) (orailtypes.Operation, error) {
	if o.s.loseWrite != nil && o.s.loseWrite(orailtypes.OperationFailed) {
		return orailtypes.Operation{}, errConnectionLost
	}
	return o.workerOperationUpdater.Fail(ctx, id, code, reason)
}

func newDeployRecovery(t *testing.T) *deployRecovery {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	postgres, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("midnight"),
		tcpostgres.WithUsername("midnight_test"),
		tcpostgres.WithPassword("midnight_test"),
		tc.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(2*time.Minute)),
	)
	if err != nil {
		t.Skipf("Docker/Postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = postgres.Terminate(context.Background()) })
	dsn, err := postgres.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := dbpg.Open(ctx, dbpg.PoolConfig{DSN: dsn, MaxConns: 6})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := (&dbpg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}).Up(ctx); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	s := &deployRecovery{
		t: t, ctx: ctx, pool: pool,
		jobs: queue.NewPostgresStore(pool), deployments: api.NewPostgresDeploymentStore(pool),
		runtime: &recoveryRuntime{workerTestActivationRuntime: workerTestActivationRuntime{
			calls: &[]string{}, pull: runtime.PullVerifyResult{Image: workerTestImageRef(), Verified: true, Trusted: true},
		}},
	}
	s.exec(`INSERT INTO projects (id,workspace_id,slug,display_name) VALUES ('prj_recovery','wrk_default','recovery','Recovery')`)
	s.exec(`INSERT INTO environments (id,project_id,slug,name) VALUES ('env_recovery','prj_recovery','production','Production')`)
	return s
}

func (s *deployRecovery) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.ctx, sql, args...); err != nil {
		s.t.Fatalf("%v\n%s %v", err, sql, args)
	}
}

func (s *deployRecovery) text(sql string, args ...any) string {
	s.t.Helper()
	var out string
	if err := s.pool.QueryRow(s.ctx, sql, args...).Scan(&out); err != nil {
		s.t.Fatalf("%v\n%s %v", err, sql, args)
	}
	return out
}

// deploy accepts a deploy of the service, without a job.
func (s *deployRecovery) deploy(service, name string) {
	s.t.Helper()
	s.exec(`INSERT INTO services (id,project_id,slug,display_name) VALUES ($1,'prj_recovery',$2,$2) ON CONFLICT DO NOTHING`, "svc_"+service, service)
	s.exec(`INSERT INTO operations (id,kind,state,expires_at) VALUES ($1,'deploy','QUEUED',now()+interval '1 day')`, "op_"+name)
	s.exec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state,operation_id,trigger_key)
		VALUES ($1,'prj_recovery',$2,'env_recovery','deploy_image','queued',$3,$1)`, "dep_"+name, "svc_"+service, "op_"+name)
}

func (s *deployRecovery) enqueue(name, service string, on queue.Name) {
	s.t.Helper()
	payload, err := json.Marshal(deploy.DeployJobPayload{
		SchemaVersion: deploy.DeployJobPayloadSchema, OperationID: "op_" + name,
		ServiceID: "svc_" + service, ProjectID: "prj_recovery", EnvironmentID: "env_recovery",
		Request:   deploy.DeployJobRequest{Image: workerTestImageRef()},
		Candidate: deploy.DeployJobCandidate{DeploymentID: "dep_" + name, InstanceID: "dep_" + name + "-r0"},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.jobs.Enqueue(s.ctx, queue.EnqueueRequest{
		Queue: on, PartitionKey: "prj_recovery", ParentOperationID: "op_" + name,
		AvailableAt: time.Now().Add(-time.Hour), Payload: payload,
	}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *deployRecovery) lease(name string, on queue.Name) queue.Job {
	s.t.Helper()
	job, err := s.jobs.Lease(s.ctx, queue.LeaseRequest{Queue: on, WorkerID: "test", LeaseTime: time.Minute})
	if err != nil || job.ParentOperationID != "op_"+name {
		s.t.Fatalf("leased %+v, %v, want the job of op_%s", job, err, name)
	}
	return job
}

// attempt runs the deploy job once, like the worker does.
func (s *deployRecovery) attempt(name string) error {
	s.t.Helper()
	job := s.lease(name, queue.Deploy)
	operations := recoveryOperations{s: s, workerOperationUpdater: workerOperationUpdater{
		store: api.NewPostgresOperationStore(s.pool), deployments: s.deployments,
	}}
	var store queue.Store = s.jobs
	ttl := time.Minute
	if s.runtime.interrupted {
		store, ttl = recoveryJobs{s.jobs, s.runtime}, 60*time.Millisecond
	}
	_, err := processLeasedDeployJob(s.ctx, store, job, ttl, deploy.Executor{
		Runtime: s.runtime, Promoter: deploy.NoopRoutePromoter{}, Operations: operations, Cancels: operations,
		CanonicalCommitter: workerCanonicalCommitter{store: s.deployments},
	}, s.deployments)
	return err
}

// expireLease lets the lease of the job run out and the reaper pick it up.
func (s *deployRecovery) expireLease(name string) {
	s.t.Helper()
	s.exec(`UPDATE jobs SET lease_expires_at=now()-interval '1 minute' WHERE parent_operation_id=$1 AND state='leased'`, "op_"+name)
	if _, err := s.jobs.Reclaim(s.ctx, time.Now().UTC()); err != nil {
		s.t.Fatal(err)
	}
	s.exec(`UPDATE jobs SET available_at=now()-interval '1 minute' WHERE parent_operation_id=$1`, "op_"+name)
}

func (s *deployRecovery) settle(when string, want int) {
	s.t.Helper()
	if got, err := s.deployments.SettleDeployments(s.ctx); err != nil || got != want {
		s.t.Fatalf("%s: settled %d deployments, %v, want %d", when, got, err, want)
	}
}

// expect checks the state of the deployment, its operation and its last job.
func (s *deployRecovery) expect(when, name, want string) {
	s.t.Helper()
	got := s.text(`SELECT d.state||'/'||o.state||'/'||COALESCE((SELECT j.state FROM jobs j
		WHERE j.parent_operation_id=o.id ORDER BY j.created_at DESC LIMIT 1),'-')
		FROM deployments d JOIN operations o ON o.id=d.operation_id WHERE d.id=$1`, "dep_"+name)
	if got != want {
		s.t.Fatalf("%s: %s is %s, want %s", when, name, got, want)
	}
}

// A deploy whose result could not be recorded continues with the next attempt.
// It must not count as failed while its operation stays open forever.
func TestADeployWithoutARecordedResultIsResumed(t *testing.T) {
	t.Parallel()
	s := newDeployRecovery(t)
	lose := func(lost orailtypes.OperationState) func(orailtypes.OperationState) bool {
		return func(state orailtypes.OperationState) bool { return state == lost }
	}
	broken := errors.New("manifest unknown")
	for _, test := range []struct {
		name              string
		interrupted       bool
		pullErr           error
		loseWrite         func(orailtypes.OperationState) bool
		between, finished string
	}{
		{"lease-lost", true, nil, nil, "deploying/RUNNING/leased", "active/SUCCEEDED/succeeded"},
		{"start-lost", false, nil, lose(orailtypes.OperationRunning), "deploying/QUEUED/leased", "active/SUCCEEDED/succeeded"},
		{"success-lost", false, nil, lose(orailtypes.OperationSucceeded), "active/RUNNING/leased", "active/SUCCEEDED/succeeded"},
		{"failure-lost", false, broken, lose(orailtypes.OperationFailed), "deploying/RUNNING/leased", "failed/FAILED/failed"},
	} {
		s.deploy(test.name, test.name)
		s.enqueue(test.name, test.name, queue.Deploy)
		s.runtime.interrupted, s.runtime.pullErr, s.loseWrite = test.interrupted, test.pullErr, test.loseWrite
		if err := s.attempt(test.name); err == nil {
			t.Fatalf("%s: the first attempt reported success", test.name)
		}
		s.expect("after the first attempt", test.name, test.between)
		s.settle(test.name+": while the job is leased", 0)
		s.expireLease(test.name)
		s.settle(test.name+": while the job waits", 0)

		s.runtime.interrupted, s.loseWrite = false, nil
		if err := s.attempt(test.name); (err == nil) != (test.pullErr == nil) {
			t.Fatalf("%s: next attempt: %v", test.name, err)
		}
		s.expect("after the next attempt", test.name, test.finished)
		s.settle(test.name+": after the deploy", 0)
	}
}

// A failure reason can quote the output of a container, which can hold anything.
// PostgreSQL does not store NUL characters or invalid UTF-8.
func TestADeployFailureWithUnreadableOutputIsRecorded(t *testing.T) {
	t.Parallel()
	s := newDeployRecovery(t)
	s.deploy("web", "web")
	s.enqueue("web", "web", queue.Deploy)
	s.runtime.pullErr = errors.New("last log lines: caf\xc3 \x00 done")
	if err := s.attempt("web"); err == nil {
		t.Fatal("the failed deploy reported success")
	}
	s.expect("after the failure", "web", "failed/FAILED/failed")
	for _, sql := range []string{
		`SELECT reason FROM operations WHERE id='op_web'`,
		`SELECT failure_message FROM deployments WHERE id='dep_web'`,
		`SELECT message FROM operation_events WHERE operation_id='op_web' ORDER BY seq DESC LIMIT 1`,
	} {
		if got := s.text(sql); !strings.Contains(got, "last log lines: caf") || !strings.Contains(got, "done") {
			t.Fatalf("%s = %q, want the readable part of the output", sql, got)
		}
	}
}

// Another deploy of the service can finish while an interrupted one waits for
// its next attempt. The older one must not replace it.
func TestAResumedDeployDoesNotReplaceANewerOne(t *testing.T) {
	t.Parallel()
	s := newDeployRecovery(t)
	s.deploy("web", "older")
	s.enqueue("older", "web", queue.Deploy)
	s.runtime.interrupted = true
	if err := s.attempt("older"); err == nil {
		t.Fatal("the interrupted attempt reported success")
	}
	s.runtime.interrupted = false
	s.deploy("web", "newer")
	s.enqueue("newer", "web", queue.Deploy)
	if err := s.attempt("newer"); err != nil {
		t.Fatal(err)
	}

	s.expireLease("older")
	if err := s.attempt("older"); !errors.Is(err, api.ErrPromotionConflict) {
		t.Fatalf("resumed older deploy = %v, want ErrPromotionConflict", err)
	}
	s.expect("after the older one was resumed", "older", "failed/FAILED/failed")
	s.expect("after the older one was resumed", "newer", "active/SUCCEEDED/succeeded")

	// Two deploys that run in the order they were requested are fine.
	s.deploy("api", "first")
	s.deploy("api", "second")
	for _, name := range []string{"first", "second"} {
		s.enqueue(name, "api", queue.Deploy)
		if err := s.attempt(name); err != nil {
			t.Fatal(err)
		}
	}
	s.expect("after both", "first", "superseded/SUCCEEDED/succeeded")
	s.expect("after both", "second", "active/SUCCEEDED/succeeded")
}

// If nothing will finish a deploy any more, its operation and its deployment
// must not stay open. An open deployment blocks the deletion of its service.
func TestADeployWithoutWorkIsClosed(t *testing.T) {
	t.Parallel()
	s := newDeployRecovery(t)
	outbox := func(name, state string, attempt int, lease string) {
		s.exec(`INSERT INTO deploy_intake_outbox
			(id,trigger_key,operation_id,deployment_id,queue,partition_key,priority,available_at,payload,state,attempt,max_attempts,lease_owner,lease_expires_at)
			VALUES ($1,$1,$2,$3,'deploy','prj_recovery',0,now(),'{}',$4,$5,8,
			CASE WHEN $4='delivering' THEN 'test' END,CASE WHEN $4='delivering' THEN now()+$6::interval END)`,
			"out_"+name, "op_"+name, "dep_"+name, state, attempt, lease)
	}
	running := func(name string) {
		s.exec(`UPDATE operations SET state='RUNNING' WHERE id=$1`, "op_"+name)
		s.exec(`UPDATE deployments SET state='deploying' WHERE id=$1`, "dep_"+name)
	}
	failJob := func(name string, on queue.Name) {
		job := s.lease(name, on)
		s.settle(name+": while the job is leased", 0)
		if err := s.jobs.Fail(s.ctx, job.ID, job.LeaseID, "INTERNAL_ERROR"); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		name string
		lose func(name string)
		want string
	}{
		{"every-attempt-lost", func(name string) {
			s.enqueue(name, name, queue.Deploy)
			s.settle(name+": while the job waits", 0)
			s.lease(name, queue.Deploy)
			running(name)
			s.exec(`UPDATE jobs SET attempt=max_attempts WHERE parent_operation_id=$1`, "op_"+name)
			s.expireLease(name)
		}, "failed/FAILED/failed"},
		{"operation-left-open", func(name string) {
			s.enqueue(name, name, queue.Deploy)
			running(name)
			failJob(name, queue.Deploy)
			s.exec(`UPDATE deployments SET state='failed',failure_code='RECONCILE_STEP_FAILED',failure_message='pull failed' WHERE id=$1`, "dep_"+name)
		}, "failed/FAILED/failed"},
		{"success-left-open", func(name string) {
			s.enqueue(name, name, queue.Deploy)
			running(name)
			failJob(name, queue.Deploy)
			s.exec(`UPDATE deployments SET state='active',active=TRUE WHERE id=$1`, "dep_"+name)
		}, "active/SUCCEEDED/failed"},
		{"build-lost", func(name string) {
			s.enqueue(name, name, queue.Build)
			s.exec(`UPDATE operations SET state='RUNNING' WHERE id=$1`, "op_"+name)
			s.exec(`UPDATE deployments SET state='building',build_started_at=now() WHERE id=$1`, "dep_"+name)
			failJob(name, queue.Build)
		}, "failed/FAILED/failed"},
		{"deployment-left-open", func(name string) {
			s.exec(`UPDATE operations SET state='CANCELED' WHERE id=$1`, "op_"+name)
		}, "canceled/CANCELED/-"},
		{"last-delivery-lost", func(name string) {
			outbox(name, "delivering", 8, "-1 minute")
		}, "failed/FAILED/-"},
	} {
		s.deploy(test.name, test.name)
		test.lose(test.name)
		s.settle(test.name, 1)
		s.expect("after closing it", test.name, test.want)
		s.settle(test.name+": again", 0)
		if test.want[:6] == "failed" {
			if got := s.text(`SELECT COALESCE(o.code,'')||':'||COALESCE(o.reason,'') FROM operations o WHERE o.id=$1`, "op_"+test.name); got == ":" {
				t.Fatalf("%s: the operation has no reason", test.name)
			}
			if got := s.text(`SELECT failure_code FROM deployments WHERE id=$1`, "dep_"+test.name); got == "" {
				t.Fatalf("%s: the deployment has no failure code", test.name)
			}
		}
	}
	if got := s.text(`SELECT code||':'||reason FROM operations WHERE id='op_operation-left-open'`); got != "RECONCILE_STEP_FAILED:pull failed" {
		t.Fatalf("the operation reports %q, want the reason of the deployment", got)
	}

	// Work that still goes on, or that the worker cannot judge, is left alone.
	for name, state := range map[string]func(name string){
		"waits-to-be-queued": func(name string) { outbox(name, "pending", 0, "0") },
		"is-being-queued":    func(name string) { outbox(name, "delivering", 8, "1 minute") },
		"will-be-redelivered": func(name string) {
			outbox(name, "delivering", 3, "-1 minute")
		},
		"is-handed-off": func(name string) {
			s.enqueue(name, name, queue.Build)
			s.exec(`UPDATE deployments SET state='building' WHERE id=$1`, "dep_"+name)
			s.exec(`INSERT INTO staged_work_outbox (id,dedupe_key,stage,operation_id,deployment_id,queue,partition_key,priority,available_at,payload,state,max_attempts)
				VALUES ($1,$1,'build_deploy_handoff',$2,$3,'deploy','prj_recovery',0,now(),'{}','pending',8)`, "wox_"+name, "op_"+name, "dep_"+name)
			failJob(name, queue.Build)
		},
		"is-being-canceled": func(name string) {
			s.enqueue(name, name, queue.Deploy)
			if _, err := s.jobs.CancelQueued(s.ctx, queue.CancelQueuedRequest{Queue: queue.Deploy, ParentOperationID: "op_" + name}); err != nil {
				t.Fatal(err)
			}
		},
		"has-no-job": func(string) {},
	} {
		s.deploy(name, name)
		state(name)
		s.settle(name, 0)
	}

	// The run of a template reports the result of its deployment.
	s.deploy("postgres", "postgres")
	s.exec(`INSERT INTO volumes (id,project_id,environment_id,service_id,name,size_bytes,mount_path,status)
		VALUES ('vol_postgres','prj_recovery','env_recovery','svc_postgres','data',1024,'/data','provisioning')`)
	s.exec(`INSERT INTO template_provision_runs (id,template_slug,project_id,environment_id,service_id,volume_id,operation_id,deployment_id,state)
		VALUES ('run_postgres','postgres','prj_recovery','env_recovery','svc_postgres','vol_postgres','op_postgres','dep_postgres','running')`)
	s.enqueue("postgres", "postgres", queue.Deploy)
	running("postgres")
	failJob("postgres", queue.Deploy)
	s.settle("postgres", 1)
	if got := s.text(`SELECT state FROM template_provision_runs WHERE id='run_postgres'`); got != "failed" {
		t.Fatalf("the template run is %s, want failed", got)
	}
}
