//go:build integration

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tc "github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/midnight/midnight/internal/api"
	"github.com/midnight/midnight/internal/db/pg"
	"github.com/midnight/midnight/internal/deploy"
	"github.com/midnight/midnight/internal/failurecodes"
	"github.com/midnight/midnight/internal/queue"
	"github.com/midnight/midnight/internal/runtime"
	"github.com/midnight/midnight/internal/serviceconfig"
	"github.com/midnight/midnight/internal/varrefs"
	"github.com/midnight/midnight/internal/volume"
	"github.com/midnight/midnight/migrations"
	"github.com/midnight/midnight/pkg/orailtypes"
)

const (
	actionProject     = "prj_actions"
	actionEnvironment = "env_actions"
	cronPeriod        = 5 * time.Minute
	actionImage       = "registry.example/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

// actionStack runs runtime actions the way the worker does, against a real
// database and a fake container host.
type actionStack struct {
	t       *testing.T
	ctx     context.Context
	pool    *pg.Pool
	host    *fakeActionHost
	cron    *deploy.CronExecutor
	volumes *volume.PostgresStore
	actions *api.PostgresDeploymentActionStore

	mu    sync.Mutex
	now   time.Time
	count int
}

func newActionStack(t *testing.T) *actionStack {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	container, err := tcpostgres.Run(ctx,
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
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pg.Open(ctx, pg.PoolConfig{DSN: dsn, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := (&pg.MigrationRunner{Pool: pool, FS: migrations.FS, ManifestPath: "manifest.yaml"}).Up(ctx); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	s := &actionStack{
		t: t, ctx: ctx, pool: pool, host: newFakeActionHost(),
		volumes: volume.NewPostgresStore(pool), actions: api.NewPostgresDeploymentActionStore(pool),
		now: time.Date(2026, 12, 29, 12, 0, 30, 0, time.UTC),
	}
	s.cron = &deploy.CronExecutor{
		Store: deploy.NewPostgresCronStore(pool), Runner: s.host, Variables: noVariables{}, Now: s.clock,
	}
	s.exec(`INSERT INTO projects (id,workspace_id,slug,display_name) VALUES ($1,'wrk_default','actions','Actions')`, actionProject)
	s.exec(`INSERT INTO environments (id,project_id,slug,name) VALUES ($1,$2,'production','Production')`, actionEnvironment, actionProject)
	return s
}

func (s *actionStack) clock() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

func (s *actionStack) advance(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = s.now.Add(d)
}

func (s *actionStack) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.ctx, sql, args...); err != nil {
		s.t.Fatalf("%v\n%s %v", err, sql, args)
	}
}

func (s *actionStack) text(sql string, args ...any) string {
	s.t.Helper()
	var out *string
	if err := s.pool.QueryRow(s.ctx, sql, args...).Scan(&out); err != nil {
		s.t.Fatalf("%v\n%s %v", err, sql, args)
	}
	if out == nil {
		return ""
	}
	return *out
}

// deployment inserts an active deployment of the service and returns its id.
func (s *actionStack) deployment(service, name string) string {
	s.t.Helper()
	id := "dep_" + name
	s.exec(`INSERT INTO services (id,project_id,slug,display_name) VALUES ($1,$2,$3,$3) ON CONFLICT DO NOTHING`,
		"svc_"+service, actionProject, service)
	s.exec(`INSERT INTO deployments (id,project_id,service_id,environment_id,action,state,image_ref,image_digest)
		VALUES ($1,$2,$3,$4,'deploy_image','queued',$5,$6)`,
		id, actionProject, "svc_"+service, actionEnvironment, actionImage, strings.SplitN(actionImage, "@", 2)[1])
	s.exec(`UPDATE deployments SET state='deploying' WHERE id=$1`, id)
	s.exec(`UPDATE deployments SET state='superseded',active=FALSE,runtime_desired_state='stopped',runtime_observed_state='stopped'
		WHERE service_id=$1 AND active`, "svc_"+service)
	s.exec(`UPDATE deployments SET state='active',active=TRUE,runtime_observed_state='running' WHERE id=$1`, id)
	return id
}

// cronDeployment activates a deployment that is due every cronPeriod.
func (s *actionStack) cronDeployment(service, name string) string {
	s.t.Helper()
	id := s.deployment(service, name)
	config := serviceconfig.Default(actionProject, "svc_"+service, actionEnvironment)
	config.RuntimeKind, config.CronSchedule, config.StartCommand = serviceconfig.RuntimeKindCron, "*/5 * * * *", "true"
	config.CronMaxAttempts, config.CronRetryDelay = 3, 10*time.Second
	config.RestartPolicy, config.HealthKind = "no", "none"
	config = serviceconfig.Normalize(config)
	raw, err := json.Marshal(config)
	if err != nil {
		s.t.Fatal(err)
	}
	sha := strings.Repeat("a", 64)
	s.exec(`INSERT INTO deployment_config_snapshots (deployment_id,project_id,service_id,environment_id,config_version,effective_config,snapshot_sha256)
		VALUES ($1,$2,$3,$4,0,$5::jsonb,$6)`, id, actionProject, "svc_"+service, actionEnvironment, string(raw), sha)
	if err := s.cron.Store.Activate(s.ctx, runtime.ScheduleRequest{
		DeploymentID: id, ProjectID: actionProject, EnvironmentID: actionEnvironment, ServiceID: "svc_" + service, Image: actionImage,
	}, serviceconfig.Snapshot{
		DeploymentID: id, ProjectID: actionProject, EnvironmentID: actionEnvironment, ServiceID: "svc_" + service, Config: config, SHA256: sha,
	}); err != nil {
		s.t.Fatalf("activate cron %s: %v", id, err)
	}
	s.exec(`UPDATE cron_schedule_cursors SET last_evaluated_at=$2 WHERE deployment_id=$1`, id, s.clock())
	return id
}

// volumeDeployment starts a deployment whose container holds a new volume.
func (s *actionStack) volumeDeployment(service, name string) (deploymentID, volumeID string) {
	s.t.Helper()
	id := s.deployment(service, name)
	created, err := s.volumes.Create(s.ctx, volume.VolumeCreateInput{
		ProjectID: actionProject, ServiceID: "svc_" + service, EnvironmentID: actionEnvironment,
		Name: "data", SizeBytes: 1024, MountPath: "/data",
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.mount(id, created)
	attachment, err := s.attach(created.ID, id)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.volumes.ActivateAttachment(s.ctx, attachment.ID); err != nil {
		s.t.Fatal(err)
	}
	return id, created.ID
}

// mount starts the container of a deployment with the volume, without
// recording an attachment.
func (s *actionStack) mount(deploymentID string, v volume.Volume) {
	s.t.Helper()
	if _, err := deploy.NewInstanceStore(s.pool).Ensure(s.ctx, deploymentID, 1); err != nil {
		s.t.Fatal(err)
	}
	s.exec(`UPDATE deployment_instances SET desired_state='running',observed_state='running' WHERE deployment_id=$1`, deploymentID)
	s.host.set(deploymentID, true)
	s.host.mu.Lock()
	defer s.host.mu.Unlock()
	s.host.mounts[deploymentID] = runtime.ObservedVolumeAttachment{
		VolumeID: v.ID, DeploymentID: deploymentID, InstanceID: deploy.ReplicaInstanceID(deploymentID, 0),
		ProjectID: v.ProjectID, ServiceID: v.ServiceID, EnvironmentID: v.EnvironmentID,
		Source: volume.DockerVolumeName(v.ID), MountPath: v.MountPath,
	}
}

func (s *actionStack) leases() deploy.VolumeLeases {
	return deploy.VolumeLeases{Runtime: s.host, Volumes: volume.NewManager(s.volumes, nil), Pool: s.pool}
}

// startWorker runs the volume check of a worker start.
func (s *actionStack) startWorker() {
	s.t.Helper()
	if err := s.leases().Reconcile(s.ctx); err != nil {
		s.t.Fatalf("the worker does not start: %v", err)
	}
}

func (s *actionStack) attach(volumeID, deploymentID string) (volume.Attachment, error) {
	record, err := s.volumes.Get(s.ctx, volumeID)
	if err != nil {
		return volume.Attachment{}, err
	}
	return s.volumes.RecordAttachment(s.ctx, volume.Attachment{
		VolumeID: record.ID, DeploymentID: deploymentID, InstanceID: deploy.ReplicaInstanceID(deploymentID, 0),
		ProjectID: record.ProjectID, ServiceID: record.ServiceID, EnvironmentID: record.EnvironmentID,
		MountPath: record.MountPath, Status: volume.AttachmentPending,
	})
}

func (s *actionStack) commit(deploymentID string, action deploy.RuntimeAction) (api.DeploymentActionResult, error) {
	s.t.Helper()
	s.count++
	return s.actions.CommitRuntimeAction(s.ctx, api.RuntimeActionRequest{
		ServiceID: s.text(`SELECT service_id FROM deployments WHERE id=$1`, deploymentID),
		TargetID:  deploymentID, Action: action, TriggerKey: fmt.Sprintf("action-%d", s.count),
	})
}

// run requests an action and lets the worker's executor apply it.
func (s *actionStack) run(deploymentID string, action deploy.RuntimeAction) error {
	s.t.Helper()
	result, err := s.commit(deploymentID, action)
	if err != nil {
		s.t.Fatalf("request %s of %s: %v", action, deploymentID, err)
	}
	return s.apply(result)
}

// apply executes the job that the request queued.
func (s *actionStack) apply(result api.DeploymentActionResult) error {
	payload := []byte(s.text(`SELECT payload::text FROM staged_work_outbox WHERE id=$1`, result.OutboxID))
	job, err := deploy.DecodeDeploymentActionJob(payload)
	if err != nil {
		return err
	}
	if want := s.text(`SELECT service_id FROM deployments WHERE id=$1`, job.DeploymentID); job.ServiceID != want {
		s.t.Fatalf("the queued %s names service %q, want %q", job.Action, job.ServiceID, want)
	}
	_, err = deploy.ActionExecutor{
		Store: s.actions, Runtime: s.host, Instances: deploy.NewInstanceStore(s.pool),
		Cron: s.cron, Volumes: s.leases(), Operations: api.NewPostgresOperationStore(s.pool), StopGrace: time.Second,
		Readiness: deploy.ReadinessConfig{Timeout: time.Second, Interval: time.Millisecond},
	}.Execute(s.ctx, queue.Job{ID: "job_" + result.ActionID, Payload: payload})
	return err
}

func (s *actionStack) deleteService(service string) error {
	s.t.Helper()
	resources := api.NewPostgresResourceStore(s.pool)
	current, err := resources.GetService(s.ctx, orailtypes.ID("svc_"+service))
	if err != nil {
		s.t.Fatal(err)
	}
	_, err = resources.DeleteServiceCAS(s.ctx, current.ID, current.ResourceVersion)
	return err
}

func (s *actionStack) must(deploymentID string, action deploy.RuntimeAction) {
	s.t.Helper()
	if err := s.run(deploymentID, action); err != nil {
		s.t.Fatalf("%s %s: %v", action, deploymentID, err)
	}
}

// startDue starts the due cron runs. The returned function waits for them and
// returns what went wrong.
func (s *actionStack) startDue(ctx context.Context) func() error {
	var mu sync.Mutex
	var errs []error
	wait := s.cron.RunDue(ctx, func(err error) {
		mu.Lock()
		defer mu.Unlock()
		errs = append(errs, err)
	})
	return func() error {
		wait()
		return errors.Join(errs...)
	}
}

func (s *actionStack) runDue() {
	s.t.Helper()
	if err := s.startDue(s.ctx)(); err != nil {
		s.t.Fatalf("run due cron occurrences: %v", err)
	}
}

func (s *actionStack) expectState(when, deploymentID, want string) {
	s.t.Helper()
	if got := s.text(`SELECT runtime_desired_state||'/'||runtime_observed_state FROM deployments WHERE id=$1`, deploymentID); got != want {
		s.t.Fatalf("%s: deployment %s is %s, want %s", when, deploymentID, got, want)
	}
}

// expectObserverLetGo waits for a cron pass that an action interrupted.
func (s *actionStack) expectObserverLetGo(due <-chan error) {
	s.t.Helper()
	select {
	case err := <-due:
		if err != nil {
			s.t.Fatalf("the interrupted observer reported %v", err)
		}
	case <-time.After(10 * time.Second):
		s.t.Fatal("the cron pass still observes a run that the action should have ended")
	}
}

// expectRuns compares the runs of a service, oldest first, as state or
// state:failure code.
func (s *actionStack) expectRuns(when, service string, want ...string) {
	s.t.Helper()
	got := s.text(`SELECT string_agg(state||CASE WHEN failure_code<>'' THEN ':'||failure_code ELSE '' END,' ' ORDER BY due_at)
		FROM cron_occurrence_runs WHERE service_id=$1`, "svc_"+service)
	if got != strings.Join(want, " ") {
		s.t.Fatalf("%s: cron runs = %q, want %q", when, got, strings.Join(want, " "))
	}
}

func (s *actionStack) expectLease(when, volumeID, want string) {
	s.t.Helper()
	got := s.text(`SELECT v.status||':'||COALESCE((SELECT string_agg(a.status,',' ORDER BY a.deployment_id)
		FROM volume_attachments a WHERE a.volume_id=v.id),'') FROM volumes v WHERE v.id=$1`, volumeID)
	if got != want {
		s.t.Fatalf("%s: volume = %q, want %q", when, got, want)
	}
}

type noVariables struct{}

func (noVariables) Resolve(context.Context, string, string, string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (noVariables) ResolveAtVersions(context.Context, string, string, string, []varrefs.VariableVersionRef) (map[string]string, error) {
	return map[string]string{}, nil
}

// fakeActionHost holds one application container per deployment and the
// containers of cron attempts.
type fakeActionHost struct {
	mu        sync.Mutex
	running   map[string]bool // deployment id; a missing key is no container
	mounts    map[string]runtime.ObservedVolumeAttachment
	stopErr   error
	startErr  error
	removeErr error
	stopping  func() // called during a stop, before the container ends

	attempts map[string]*fakeAttempt // spec digest
	started  []string
	exitCode int  // of an attempt that ends on its own
	hold     bool // attempts run until they are stopped or released
	entered  chan struct{}
}

type fakeAttempt struct {
	running  bool
	exitCode int
	ended    chan struct{}
}

func newFakeActionHost() *fakeActionHost {
	return &fakeActionHost{running: map[string]bool{}, mounts: map[string]runtime.ObservedVolumeAttachment{}, attempts: map[string]*fakeAttempt{}, entered: make(chan struct{}, 16)}
}

func (h *fakeActionHost) set(deploymentID string, running bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running[deploymentID] = running
}

func (h *fakeActionHost) fail(stop, start, remove error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopErr, h.startErr, h.removeErr = stop, start, remove
}

func (h *fakeActionHost) attemptsStarted() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.started)
}

func (h *fakeActionHost) attemptsRunning() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	count := 0
	for _, attempt := range h.attempts {
		if attempt.running {
			count++
		}
	}
	return count
}

// endAttempts lets the cron containers that still run end on their own.
func (h *fakeActionHost) endAttempts() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, attempt := range h.attempts {
		if attempt.running {
			attempt.running = false
			close(attempt.ended)
		}
	}
}

func (h *fakeActionHost) Start(_ context.Context, deploymentID, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, exists := h.running[deploymentID]; !exists {
		return errors.New("unknown instance")
	}
	h.running[deploymentID] = true
	return h.startErr
}

func (h *fakeActionHost) ResolveRoutingTarget(_ context.Context, deploymentID, instanceID string) (runtime.RoutingTarget, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return runtime.RoutingTarget{
		DeploymentID: deploymentID, InstanceID: instanceID, ProjectID: actionProject, EnvironmentID: actionEnvironment,
		ContainerID: "ctr-" + deploymentID, ContainerIP: "10.42.0.9", Ready: h.running[deploymentID],
	}, nil
}

func (h *fakeActionHost) Stop(_ context.Context, deploymentID, _ string, _ time.Duration) error {
	if h.stopping != nil {
		h.stopping()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopErr != nil {
		return h.stopErr
	}
	if _, exists := h.running[deploymentID]; exists {
		h.running[deploymentID] = false
	}
	return nil
}

func (h *fakeActionHost) Remove(_ context.Context, deploymentID, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.removeErr != nil {
		return h.removeErr
	}
	delete(h.running, deploymentID)
	return nil
}

func (h *fakeActionHost) RunOneOff(ctx context.Context, request runtime.OneOffRequest) (runtime.OneOffResult, error) {
	h.mu.Lock()
	attempt := h.attempts[request.SpecSHA256]
	if attempt == nil {
		attempt = &fakeAttempt{running: h.hold, exitCode: h.exitCode, ended: make(chan struct{})}
		if !h.hold {
			close(attempt.ended)
		}
		h.attempts[request.SpecSHA256] = attempt
		h.started = append(h.started, request.ScheduleRequest.DeploymentID)
	}
	h.mu.Unlock()
	select {
	case h.entered <- struct{}{}:
	default:
	}
	select {
	case <-attempt.ended:
		h.mu.Lock()
		defer h.mu.Unlock()
		return runtime.OneOffResult{ContainerName: "run", ContainerID: "ctr-" + request.SpecSHA256[:8], ExitCode: attempt.exitCode}, nil
	case <-ctx.Done():
		// Like Docker: losing the observer does not end the container.
		return runtime.OneOffResult{}, ctx.Err()
	}
}

func (h *fakeActionHost) StopOneOff(_ context.Context, request runtime.OneOffRequest, _ time.Duration) (runtime.OneOffStop, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	attempt := h.attempts[request.SpecSHA256]
	if attempt == nil {
		return runtime.OneOffStop{}, nil
	}
	stop := runtime.OneOffStop{ContainerName: "run", ContainerID: "ctr-" + request.SpecSHA256[:8], Interrupted: attempt.running}
	if attempt.running {
		if h.stopErr != nil {
			return stop, h.stopErr
		}
		attempt.running, attempt.exitCode = false, 143
		close(attempt.ended)
	}
	code := attempt.exitCode
	stop.ExitCode = &code
	return stop, nil
}

// The cleanup sees every container of the host as stopped long ago.
func (h *fakeActionHost) ManagedContainers(context.Context) ([]runtime.ManagedContainer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []runtime.ManagedContainer
	for id, running := range h.running {
		out = append(out, runtime.ManagedContainer{
			ContainerID: "ctr-" + id, DeploymentID: id, InstanceID: deploy.ReplicaInstanceID(id, 0), Stopped: !running,
		})
	}
	return out, nil
}

func (h *fakeActionHost) ObserveVolumeAttachments(_ context.Context, deploymentID string) ([]runtime.ObservedVolumeAttachment, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []runtime.ObservedVolumeAttachment
	for id, mount := range h.mounts {
		running, exists := h.running[id]
		if exists && (deploymentID == "" || deploymentID == id) {
			mount.Stopped = !running
			out = append(out, mount)
		}
	}
	return out, nil
}

func (h *fakeActionHost) isRunning(deploymentID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running[deploymentID]
}

func (h *fakeActionHost) ContainerStoppedAt(context.Context, string) (time.Time, bool, error) {
	return time.Now().Add(-2 * time.Hour), true, nil
}

func (h *fakeActionHost) RemoveStoppedContainer(ctx context.Context, containerID string) error {
	return h.Remove(ctx, strings.TrimPrefix(containerID, "ctr-"), "")
}

type allLogsRead struct{}

func (allLogsRead) LogsReadSince(string, time.Time) bool { return true }

func TestContainerCleanupReleasesALeftoverVolume(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	// A restore retired the volume while the old container held it, and the
	// deploy that drained that container left the lease behind.
	old, oldVolume := s.volumeDeployment("db", "db_old")
	s.exec(`UPDATE volumes SET status='restore_retained' WHERE id=$1`, oldVolume)
	current := s.deployment("db", "db_new")
	s.host.set(current, false)
	s.host.set(old, false)
	cleaner := &deploy.ContainerCleaner{
		Runtime: s.host, Store: deploy.NewPostgresContainerCleanupStore(s.pool), Logs: allLogsRead{},
		Volumes: s.volumes, Retention: time.Hour,
	}

	s.host.fail(nil, nil, errors.New("device busy"))
	if _, err := cleaner.RunOnce(s.ctx); err == nil {
		t.Fatal("the failed removal reported success")
	}
	s.expectLease("after the failed removal", oldVolume, "restore_retained:active")

	s.host.fail(nil, nil, nil)
	if result, err := cleaner.RunOnce(s.ctx); err != nil || result.Removed != 1 {
		t.Fatalf("cleanup = %+v, %v; want one removed container", result, err)
	}
	s.expectLease("after the removal", oldVolume, "restore_retained:detached")
}

// A stop that the host refused must not be the last one: the container still
// runs, and only another stop can end it without starting or removing it.
func TestAFailedStopCanBeRequestedAgain(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.deployment("web", "web")
	s.host.set(id, true)
	s.host.fail(errors.New("host is unreachable"), nil, nil)
	if err := s.run(id, deploy.RuntimeActionStop); err == nil || !strings.Contains(err.Error(), "host is unreachable") {
		t.Fatalf("stop error = %v, want the host error", err)
	}
	s.expectState("after the failed stop", id, "stopped/running")

	s.host.fail(nil, nil, nil)
	s.must(id, deploy.RuntimeActionStop)
	s.expectState("after the second stop", id, "stopped/stopped")
	if s.host.isRunning(id) {
		t.Fatal("the container still runs after the stop succeeded")
	}
	if _, err := s.commit(id, deploy.RuntimeActionStop); !errors.Is(err, api.ErrDeploymentActionConflict) {
		t.Fatalf("a third stop = %v, want a conflict", err)
	}
}

// A failed restart can leave the container running. Stop has to work then, and
// the service must not be deleted before it did.
func TestAFailedRestartOfAStoppedDeploymentCanBeStopped(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.deployment("web", "web")
	s.host.set(id, true)
	s.must(id, deploy.RuntimeActionStop)
	s.expectState("after the stop", id, "stopped/stopped")

	s.host.fail(nil, errors.New("timed out"), nil)
	if err := s.run(id, deploy.RuntimeActionRestart); err == nil {
		t.Fatal("the failed restart reported success")
	}
	s.host.fail(nil, nil, nil)
	s.host.set(id, true) // the container came up all the same
	s.expectState("after the failed restart", id, "stopped/unknown")
	if err := s.deleteService("web"); !errors.Is(err, api.ErrServiceDeleteRunning) {
		t.Fatalf("delete after a failed restart: %v, want ErrServiceDeleteRunning", err)
	}

	s.must(id, deploy.RuntimeActionStop)
	if s.host.isRunning(id) {
		t.Fatal("the container still runs after the stop succeeded")
	}
	if err := s.deleteService("web"); err != nil {
		t.Fatalf("delete after a confirmed stop: %v", err)
	}
}

func TestAServiceWhoseStopFailedCannotBeDeleted(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.deployment("web", "web")
	s.host.set(id, true)
	s.host.fail(errors.New("host is unreachable"), nil, nil)
	if err := s.run(id, deploy.RuntimeActionStop); err == nil {
		t.Fatal("the failed stop reported success")
	}
	s.host.fail(nil, nil, nil)
	if err := s.deleteService("web"); !errors.Is(err, api.ErrServiceDeleteRunning) {
		t.Fatalf("delete after a failed stop: %v, want ErrServiceDeleteRunning", err)
	}
	// Removing the deployment also settles it.
	s.must(id, deploy.RuntimeActionRemove)
	if err := s.deleteService("web"); err != nil {
		t.Fatalf("delete after a remove: %v", err)
	}
}

func TestCronRetryWaitsForItsDelay(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	s.cronDeployment("job", "job") // three attempts, ten seconds apart
	s.host.exitCode = 3
	s.advance(cronPeriod)
	s.runDue()
	s.advance(9 * time.Second)
	s.runDue()
	if got := s.host.attemptsStarted(); got != 1 {
		t.Fatalf("started %d attempts before the retry delay passed, want 1", got)
	}
	s.advance(time.Second)
	s.runDue()
	if got := s.host.attemptsStarted(); got != 2 {
		t.Fatalf("started %d attempts once the retry delay passed, want 2", got)
	}
	s.advance(10 * time.Second)
	s.runDue()
	s.expectRuns("after the last attempt", "job", "failed:"+string(failurecodes.PredeployFailed))
	if got := s.host.attemptsStarted(); got != 3 {
		t.Fatalf("started %d attempts, want 3", got)
	}
}

func TestLongCronRunDoesNotHoldUpOtherServices(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	s.cronDeployment("backup", "backup")
	s.host.hold = true
	s.advance(cronPeriod)
	// The worker makes one pass after another, so a pass must not wait.
	backup := s.startDue(s.ctx)
	<-s.host.entered
	s.host.mu.Lock()
	s.host.hold = false
	s.host.mu.Unlock()

	s.cronDeployment("mail", "mail")
	for i := 0; i < 2; i++ {
		s.advance(cronPeriod)
		s.runDue()
	}
	s.expectRuns("while the backup runs", "mail", "succeeded", "succeeded")
	s.expectRuns("while it runs itself", "backup", "running")

	s.host.endAttempts()
	if err := backup(); err != nil {
		t.Fatal(err)
	}
	// Its own times that passed meanwhile are skipped, not made up for.
	s.runDue()
	s.expectRuns("after the backup", "backup", "succeeded")
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("at the next due time", "backup", "succeeded", "succeeded")
	if got := s.host.attemptsStarted(); got != 5 {
		t.Fatalf("started %d cron containers, want 5", got)
	}
}

func TestStoppedCronDeploymentStartsNoRunUntilItIsRestarted(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.cronDeployment("job", "job")
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("before the stop", "job", "succeeded")

	s.must(id, deploy.RuntimeActionStop)
	s.expectState("after the stop", id, "stopped/stopped")
	for i := 0; i < 2; i++ {
		s.advance(cronPeriod)
		s.runDue()
	}
	s.expectRuns("while stopped", "job", "succeeded")

	// Two due times passed. A restart must not make up for them.
	s.must(id, deploy.RuntimeActionRestart)
	s.expectState("after the restart", id, "running/running")
	s.runDue()
	s.expectRuns("right after the restart", "job", "succeeded")
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("at the next due time", "job", "succeeded", "succeeded")

	s.must(id, deploy.RuntimeActionStop)
	s.must(id, deploy.RuntimeActionRemove)
	s.expectState("after the remove", id, "removed/removed")
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("after the remove", "job", "succeeded", "succeeded")
	if got := s.host.attemptsStarted(); got != 2 {
		t.Fatalf("started %d cron containers, want 2", got)
	}
}

func TestStoppingCronDeploymentEndsItsRunFirst(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.cronDeployment("job", "job")
	s.host.hold = true
	s.advance(cronPeriod)
	due := make(chan error, 1)
	go func() { due <- s.startDue(s.ctx)() }()
	<-s.host.entered
	s.expectRuns("before the stop", "job", "running")

	// The container cannot be stopped: nothing may claim that it was, and the
	// service keeps its schedule.
	s.host.fail(errors.New("host is unreachable"), nil, nil)
	if err := s.run(id, deploy.RuntimeActionStop); err == nil || !strings.Contains(err.Error(), "host is unreachable") {
		t.Fatalf("stop error = %v, want the host error", err)
	}
	s.expectObserverLetGo(due)
	s.expectState("after the failed stop", id, "running/running")
	s.expectRuns("after the failed stop", "job", "running")
	if got := s.text(`SELECT state FROM deployment_runtime_actions WHERE deployment_id=$1`, id); got != "failed" {
		t.Fatalf("action = %s, want failed", got)
	}

	// The executor observes the same container again, not a second one.
	go func() { due <- s.startDue(s.ctx)() }()
	<-s.host.entered
	s.host.fail(nil, nil, nil)
	s.must(id, deploy.RuntimeActionStop)
	s.expectObserverLetGo(due)
	if running := s.host.attemptsRunning(); running != 0 {
		t.Fatalf("%d cron containers still run after the stop succeeded", running)
	}
	s.expectState("after the stop", id, "stopped/stopped")
	s.expectRuns("after the stop", "job", "failed:"+string(failurecodes.CronRunStopped))
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("at the next due time", "job", "failed:"+string(failurecodes.CronRunStopped))
	if got := s.host.attemptsStarted(); got != 1 {
		t.Fatalf("started %d cron containers, want 1", got)
	}
}

func TestStoppingCronDeploymentCancelsItsRetry(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.cronDeployment("job", "job")
	s.host.exitCode = 3
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("before the stop", "job", "retry_wait:"+string(failurecodes.PredeployFailed))
	before := s.host.attemptsStarted()

	s.must(id, deploy.RuntimeActionStop)
	s.expectRuns("after the stop", "job", "failed:"+string(failurecodes.CronRunStopped))
	s.must(id, deploy.RuntimeActionRestart)
	s.advance(20 * time.Second)
	s.runDue()
	s.expectRuns("when the retry would have been due", "job", "failed:"+string(failurecodes.CronRunStopped))
	if got := s.host.attemptsStarted(); got != before {
		t.Fatalf("started %d more cron containers after the stop", got-before)
	}
}

// A run that ended by itself just before the stop keeps its own result.
func TestStoppingCronDeploymentKeepsAFinishedResult(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.cronDeployment("job", "job")
	s.host.hold = true
	s.advance(cronPeriod)
	ctx, loseWorker := context.WithCancel(s.ctx)
	due := make(chan error, 1)
	go func() { due <- s.startDue(ctx)() }()
	<-s.host.entered
	loseWorker()
	<-due
	s.host.endAttempts()
	s.expectRuns("before the stop", "job", "running")

	s.must(id, deploy.RuntimeActionStop)
	s.expectRuns("after the stop", "job", "succeeded")
}

// Nothing may start between the moment the executor takes a stop and the
// moment the stop is recorded.
func TestCronScheduleIsHeldWhileAnActionRuns(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id := s.cronDeployment("job", "job")
	stop, err := s.commit(id, deploy.RuntimeActionStop)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.actions.BeginRuntimeAction(s.ctx, stop.ActionID, string(stop.Operation.ID)); err != nil {
		t.Fatal(err)
	}
	s.advance(cronPeriod)
	s.runDue()
	s.expectRuns("while the stop runs", "job")
	if err := s.apply(stop); err != nil {
		t.Fatal(err)
	}
	s.runDue()
	s.expectRuns("after the stop", "job")
}

func TestRemovingDeploymentReleasesItsVolume(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id, volumeID := s.volumeDeployment("db", "db")
	s.expectLease("while running", volumeID, "attached:active")

	// A container that could not be stopped keeps the volume.
	s.host.fail(errors.New("host is unreachable"), nil, nil)
	if err := s.run(id, deploy.RuntimeActionStop); err == nil {
		t.Fatal("the failed stop reported success")
	}
	s.expectLease("after the failed stop", volumeID, "attached:active")
	if got := s.text(`SELECT desired_state||'/'||observed_state FROM deployment_instances WHERE deployment_id=$1`, id); got != "running/running" {
		t.Fatalf("instance after the failed stop = %s", got)
	}

	// A stopped container can start again, so it keeps the volume too.
	s.host.fail(nil, nil, nil)
	s.must(id, deploy.RuntimeActionRestart)
	s.must(id, deploy.RuntimeActionStop)
	s.expectLease("after the stop", volumeID, "attached:active")
	if _, err := s.attach(volumeID, "dep_second_writer"); !errors.Is(err, volume.ErrVolumeAttached) {
		t.Fatalf("second writer while a restart is possible: %v, want ErrVolumeAttached", err)
	}
	s.must(id, deploy.RuntimeActionRestart)
	s.expectLease("after the restart", volumeID, "attached:active")
	s.must(id, deploy.RuntimeActionStop)

	s.host.fail(nil, nil, errors.New("device busy"))
	if err := s.run(id, deploy.RuntimeActionRemove); err == nil {
		t.Fatal("the failed remove reported success")
	}
	s.expectLease("after the failed remove", volumeID, "attached:active")
	s.expectState("after the failed remove", id, "stopped/stopped")

	s.host.fail(nil, nil, nil)
	s.must(id, deploy.RuntimeActionRemove)
	s.expectLease("after the remove", volumeID, "ready:detached")
	s.expectState("after the remove", id, "removed/removed")
	if _, err := s.attach(volumeID, "dep_second_writer"); err != nil {
		t.Fatalf("a new writer after the remove: %v", err)
	}
}

func TestDeletingServiceWithVolumeFollowsTheConfirmedStop(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	remove := s.deleteService

	stopped, stoppedVolume := s.volumeDeployment("stopped", "stopped")
	if err := remove("stopped"); !errors.Is(err, api.ErrServiceDeleteRunning) {
		t.Fatalf("delete while running: %v, want ErrServiceDeleteRunning", err)
	}
	s.must(stopped, deploy.RuntimeActionStop)
	if err := remove("stopped"); err != nil {
		t.Fatalf("delete after a confirmed stop: %v", err)
	}
	s.expectLease("after the delete", stoppedVolume, "soft_deleted:")

	removed, _ := s.volumeDeployment("removed", "removed")
	s.must(removed, deploy.RuntimeActionStop)
	s.must(removed, deploy.RuntimeActionRemove)
	if err := remove("removed"); err != nil {
		t.Fatalf("delete after a remove: %v", err)
	}

	// The stop failed, so the container may still write to the volume.
	failed, failedVolume := s.volumeDeployment("failed", "failed")
	s.host.fail(errors.New("host is unreachable"), nil, nil)
	if err := s.run(failed, deploy.RuntimeActionStop); err == nil {
		t.Fatal("the failed stop reported success")
	}
	s.host.fail(nil, nil, nil)
	if err := remove("failed"); !errors.Is(err, api.ErrServiceDeleteRunning) {
		t.Fatalf("delete after a failed stop: %v, want ErrServiceDeleteRunning", err)
	}
	s.expectLease("after the refused delete", failedVolume, "attached:active")
	s.must(failed, deploy.RuntimeActionRemove)
	if err := remove("failed"); err != nil {
		t.Fatalf("delete after removing the deployment whose stop failed: %v", err)
	}

	// The start reported an error although the container came up.
	unsure, _ := s.volumeDeployment("unsure", "unsure")
	s.must(unsure, deploy.RuntimeActionStop)
	s.host.fail(nil, errors.New("timed out"), nil)
	if err := s.run(unsure, deploy.RuntimeActionRestart); err == nil {
		t.Fatal("the failed restart reported success")
	}
	s.host.fail(nil, nil, nil)
	if err := remove("unsure"); !errors.Is(err, api.ErrServiceDeleteRunning) {
		t.Fatalf("delete after a failed restart: %v, want ErrServiceDeleteRunning", err)
	}

	// A promotion marks the replaced deployment stopped before its container
	// is. Stopping the new one says nothing about the old container.
	_, drainingVolume := s.volumeDeployment("draining", "draining_old")
	s.must(s.deployment("draining", "draining_new"), deploy.RuntimeActionStop)
	if err := remove("draining"); !errors.Is(err, api.ErrServiceDeleteBlocked) {
		t.Fatalf("delete while the replaced container runs: %v, want ErrServiceDeleteBlocked", err)
	}
	s.expectLease("while the replaced container runs", drainingVolume, "attached:active")

	// A failed deploy records its instances as removed even when it could not
	// remove their containers. Removing that deployment settles it.
	broken, brokenVolume := s.volumeDeployment("broken", "broken")
	s.exec(`UPDATE deployment_instances SET desired_state='removed',observed_state='removed' WHERE deployment_id=$1`, broken)
	s.exec(`UPDATE deployments SET state='superseded',active=FALSE,runtime_observed_state='unknown' WHERE id=$1`, broken)
	if err := remove("broken"); !errors.Is(err, api.ErrServiceDeleteBlocked) {
		t.Fatalf("delete while a failed deploy may still run: %v, want ErrServiceDeleteBlocked", err)
	}
	s.expectLease("while a failed deploy may still run", brokenVolume, "attached:active")
	s.must(broken, deploy.RuntimeActionRemove)
	if err := remove("broken"); err != nil {
		t.Fatalf("delete after removing the failed deploy: %v", err)
	}
}

func TestWorkerStartKeepsTheVolumeOfARestartableDeployment(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	stopped, stoppedVolume := s.volumeDeployment("stopped", "stopped")
	s.must(stopped, deploy.RuntimeActionStop)
	// This container ended by itself, for example in a host reboot.
	exited, exitedVolume := s.volumeDeployment("exited", "exited")
	s.host.set(exited, false)
	removed, removedVolume := s.volumeDeployment("removed", "removed")
	s.must(removed, deploy.RuntimeActionStop)
	if err := s.host.Remove(s.ctx, removed, ""); err != nil {
		t.Fatal(err)
	}

	s.startWorker()
	s.expectLease("without a container", removedVolume, "ready:detached")
	for id, volumeID := range map[string]string{stopped: stoppedVolume, exited: exitedVolume} {
		s.expectLease("after the worker start", volumeID, "attached:active")
		if _, err := s.attach(volumeID, "dep_second_writer"); !errors.Is(err, volume.ErrVolumeAttached) {
			t.Fatalf("second writer on the volume of %s: %v, want ErrVolumeAttached", id, err)
		}
		if err := s.volumes.Delete(s.ctx, volumeID); !errors.Is(err, volume.ErrVolumeAttached) {
			t.Fatalf("deleting the volume of %s: %v, want ErrVolumeAttached", id, err)
		}
		s.must(id, deploy.RuntimeActionRestart)
		s.expectLease("after the restart", volumeID, "attached:active")
	}
	s.startWorker()
	s.expectLease("after a worker start with a running container", stoppedVolume, "attached:active")
}

// Containers that nothing can start again stay on the host for days.
func TestWorkerStartIgnoresStoppedContainersOfFinishedDeployments(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	mountOf := func(volumeID string) volume.Volume {
		v, err := s.volumes.Get(s.ctx, volumeID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	// The replaced container and the running one share a volume.
	replaced, sharedVolume := s.volumeDeployment("shared", "shared_old")
	s.host.set(replaced, false)
	if err := s.volumes.DetachDeployment(s.ctx, replaced, ""); err != nil {
		t.Fatal(err)
	}
	current := s.deployment("shared", "shared_new")
	s.mount(current, mountOf(sharedVolume))

	// The deploy that replaced this one never released its volume.
	leftover, leftoverVolume := s.volumeDeployment("leftover", "leftover_old")
	s.host.set(leftover, false)
	s.deployment("leftover", "leftover_new")

	// The remove was recorded, but a container is still there.
	removed, removedVolume := s.volumeDeployment("removed", "removed")
	s.must(removed, deploy.RuntimeActionStop)
	s.must(removed, deploy.RuntimeActionRemove)
	s.host.set(removed, false)
	if _, err := s.attach(removedVolume, removed); err != nil {
		t.Fatal(err)
	}

	// Nothing but the container is left of these two volumes.
	deleted, deletedVolume := s.volumeDeployment("deleted", "deleted")
	s.host.set(deleted, false)
	s.exec(`UPDATE services SET deleted_at=CURRENT_TIMESTAMP WHERE id='svc_deleted'`)
	gone, goneVolume := s.volumeDeployment("gone", "gone")
	s.host.set(gone, false)
	s.exec(`DELETE FROM volumes WHERE id=$1`, goneVolume)

	s.startWorker()
	if got := s.text(`SELECT deployment_id FROM volume_attachments WHERE volume_id=$1 AND status='active'`, sharedVolume); got != current {
		t.Fatalf("the shared volume is held by %q, want the running %s", got, current)
	}
	s.expectLease("of a replaced deployment", leftoverVolume, "ready:detached")
	s.expectLease("of a removed deployment", removedVolume, "ready:detached")
	s.expectLease("of a deleted service", deletedVolume, "ready:detached")
	if _, err := s.attach(leftoverVolume, "dep_leftover_new"); err != nil {
		t.Fatalf("the replaced container blocks its volume: %v", err)
	}
}

// Older workers released the volume of a stopped service when they started, and
// a deploy that fails leaves the previous deployment without its volume.
// A deploy in another worker process can take the volume while the restart
// waits for the old container to stop.
func TestRestartDoesNotStartAContainerThatLostItsVolumeMeanwhile(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	id, volumeID := s.volumeDeployment("db", "db")
	s.host.stopping = func() {
		if err := s.leases().DetachDeployment(s.ctx, id, ""); err != nil {
			t.Error(err)
		}
		if _, err := s.attach(volumeID, "dep_second_writer"); err != nil {
			t.Error(err)
		}
	}
	if err := s.run(id, deploy.RuntimeActionRestart); err == nil || !strings.Contains(err.Error(), "in use by another deployment") {
		t.Fatalf("restart error = %v, want the volume conflict", err)
	}
	if s.host.isRunning(id) {
		t.Fatal("the old container writes to a volume that another deployment holds")
	}
}

func TestRestartTakesAVolumeItNoLongerHolds(t *testing.T) {
	t.Parallel()
	s := newActionStack(t)
	lose := func(name string) (deploymentID, volumeID string) {
		t.Helper()
		id, volumeID := s.volumeDeployment(name, name)
		s.must(id, deploy.RuntimeActionStop)
		if err := s.volumes.DetachDeployment(s.ctx, id, ""); err != nil {
			t.Fatal(err)
		}
		return id, volumeID
	}
	refused := func(id string, code failurecodes.Code) {
		t.Helper()
		if err := s.run(id, deploy.RuntimeActionRestart); err == nil {
			t.Fatalf("restart of %s succeeded, want %s", id, code)
		}
		got := s.text(`SELECT failure_code FROM deployment_runtime_actions WHERE deployment_id=$1 AND action='restart'`, id)
		if got != string(code) {
			t.Fatalf("restart of %s failed with %s, want %s", id, got, code)
		}
	}

	free, freeVolume := lose("free")
	s.must(free, deploy.RuntimeActionRestart)
	s.expectLease("after the restart", freeVolume, "attached:active")

	taken, takenVolume := lose("taken")
	if _, err := s.attach(takenVolume, "dep_second_writer"); err != nil {
		t.Fatal(err)
	}
	refused(taken, failurecodes.VolumeAttached)
	s.expectState("after the refused restart", taken, "stopped/stopped")
	if got := s.text(`SELECT deployment_id FROM volume_attachments WHERE volume_id=$1 AND status<>'detached'`, takenVolume); got != "dep_second_writer" {
		t.Fatalf("the volume is held by %q, want dep_second_writer", got)
	}

	deleted, deletedVolume := lose("deleted")
	if err := s.volumes.Delete(s.ctx, deletedVolume); err != nil {
		t.Fatal(err)
	}
	refused(deleted, failurecodes.ResourceValidationFailed)
	s.expectLease("after the refused restart", deletedVolume, "soft_deleted:detached")

	for _, id := range []string{taken, deleted} {
		if s.host.isRunning(id) {
			t.Fatalf("the refused restart started %s", id)
		}
	}

	// A container that already runs on a deleted volume is not stopped for a
	// restart that cannot succeed.
	s.host.set(deleted, true)
	s.exec(`DELETE FROM deployment_runtime_actions WHERE deployment_id=$1`, deleted)
	refused(deleted, failurecodes.ResourceValidationFailed)
	if !s.host.isRunning(deleted) {
		t.Fatal("the refused restart stopped a running container")
	}

	// The volume that an applied restore retired must not count as a current
	// one again, or the next deploy mounts both.
	retired, retiredVolume := lose("retired")
	s.exec(`UPDATE volumes SET status='restore_retained' WHERE id=$1`, retiredVolume)
	s.must(retired, deploy.RuntimeActionRestart)
	s.expectLease("after restarting on a retired volume", retiredVolume, "restore_retained:active")
	s.startWorker()
	s.expectLease("after the worker start", retiredVolume, "restore_retained:active")
}
