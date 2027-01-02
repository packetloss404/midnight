// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package deploy

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/runtime"
)

type fakeCleanupHost struct {
	containers []runtime.ManagedContainer
	stoppedAt  map[string]time.Time
	failRemove map[string]error
	removed    []string
}

func (h *fakeCleanupHost) ManagedContainers(context.Context) ([]runtime.ManagedContainer, error) {
	return h.containers, nil
}

func (h *fakeCleanupHost) ContainerStoppedAt(_ context.Context, id string) (time.Time, bool, error) {
	at, ok := h.stoppedAt[id]
	return at, ok, nil
}

func (h *fakeCleanupHost) RemoveStoppedContainer(_ context.Context, id string) error {
	if err := h.failRemove[id]; err != nil {
		return err
	}
	h.removed = append(h.removed, id)
	return nil
}

type fakeCleanupStore struct {
	finished map[string]FinishedContainer
	marks    []string
}

func (s *fakeCleanupStore) FinishedContainers(_ context.Context, items []runtime.ManagedContainer) (map[string]FinishedContainer, error) {
	out := map[string]FinishedContainer{}
	for _, item := range items {
		if value, ok := s.finished[item.ContainerID]; ok {
			out[item.ContainerID] = value
		}
	}
	return out, nil
}

func (s *fakeCleanupStore) MarkInstanceRemoved(_ context.Context, deploymentID, instanceID, observed string) error {
	s.marks = append(s.marks, deploymentID+"/"+instanceID+"="+observed)
	return nil
}

type fakeLogEvidence map[string]bool

func (f fakeLogEvidence) LogsReadSince(id string, _ time.Time) bool { return f[id] }

type fakeVolumeLeases []string

func (f *fakeVolumeLeases) DetachDeployment(_ context.Context, deploymentID, instanceID string) error {
	*f = append(*f, deploymentID+"/"+instanceID)
	return nil
}

type failingVolumeLeases struct{ err error }

func (f *failingVolumeLeases) DetachDeployment(context.Context, string, string) error { return f.err }

func TestContainerCleanerRemovesOnlyWhatNothingNeeds(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	const retention = 7 * 24 * time.Hour
	host := &fakeCleanupHost{stoppedAt: map[string]time.Time{}}
	store := &fakeCleanupStore{finished: map[string]FinishedContainer{}}
	logs := fakeLogEvidence{}
	add := func(id string, stoppedFor time.Duration, kind string, finished *FinishedContainer, logsRead bool) {
		host.containers = append(host.containers, runtime.ManagedContainer{
			ContainerID: id, DeploymentID: "dep-" + id, InstanceID: "inst-" + id,
			WorkloadKind: kind, Stopped: true, CreatedAt: old,
		})
		host.stoppedAt[id] = now.Add(-stoppedFor)
		if finished != nil {
			store.finished[id] = *finished
		}
		logs[id] = logsRead
	}
	live, deleted := &FinishedContainer{}, &FinishedContainer{ScopeDeleted: true}
	add("expired", retention, "", live, true)
	add("recent", retention-time.Second, "", live, true)
	add("in-use", 2*retention, "", nil, true)
	add("logs-unread", 2*retention, "", live, false)
	add("deleted-service", retention, "", deleted, false)
	add("deleted-recent", retention-time.Second, "", deleted, false)
	add("predeploy", retention, "predeploy", live, true)
	add("cron", retention, "cron", live, true)
	add("cron-recent", retention-time.Second, "cron", live, true)
	add("cron-logs-unread", 2*retention, "cron", live, false)
	add("cron-unrecorded", 2*retention, "cron", nil, true)
	// The host reports it stopped, but by the time it is inspected it runs.
	add("started-meanwhile", retention, "", live, true)
	delete(host.stoppedAt, "started-meanwhile")
	// No deployment label: the store must not even be asked.
	add("unlabelled", retention, "", live, true)
	host.containers[len(host.containers)-1].DeploymentID = ""

	leases := &fakeVolumeLeases{}
	cleaner := &ContainerCleaner{Runtime: host, Store: store, Logs: logs, Volumes: leases, Retention: retention, Now: func() time.Time { return now }}
	result, err := cleaner.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(host.removed)
	if want := []string{"cron", "deleted-service", "expired", "predeploy"}; !reflect.DeepEqual(host.removed, want) || result.Removed != len(want) {
		t.Fatalf("removed %v (count %d), want %v", host.removed, result.Removed, want)
	}
	// One-off runs have no instance row. Instances record the intent before
	// the container goes and the outcome after it.
	if want := []string{
		"dep-expired/inst-expired=stopped", "dep-expired/inst-expired=removed",
		"dep-deleted-service/inst-deleted-service=stopped", "dep-deleted-service/inst-deleted-service=removed",
	}; !reflect.DeepEqual(store.marks, want) {
		t.Fatalf("instance marks = %v, want %v", store.marks, want)
	}
	// Only application containers mount volumes.
	if want := []string{"dep-expired/inst-expired", "dep-deleted-service/inst-deleted-service"}; !reflect.DeepEqual([]string(*leases), want) {
		t.Fatalf("released the volumes of %v, want %v", *leases, want)
	}
}

func TestContainerCleanerContinuesAfterAFailedRemoval(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	host := &fakeCleanupHost{
		containers: []runtime.ManagedContainer{
			{ContainerID: "stuck", DeploymentID: "dep-stuck", InstanceID: "r0", Stopped: true, CreatedAt: old},
			{ContainerID: "fine", DeploymentID: "dep-fine", InstanceID: "r0", Stopped: true, CreatedAt: old},
		},
		stoppedAt:  map[string]time.Time{"stuck": old, "fine": old},
		failRemove: map[string]error{"stuck": errors.New("device busy")},
	}
	store := &fakeCleanupStore{finished: map[string]FinishedContainer{"stuck": {}, "fine": {}}}
	leases := &fakeVolumeLeases{}
	cleaner := &ContainerCleaner{
		Runtime: host, Store: store, Logs: fakeLogEvidence{"stuck": true, "fine": true}, Volumes: leases,
		Retention: time.Hour, Now: func() time.Time { return now },
	}
	result, err := cleaner.RunOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "dep-stuck") || !strings.Contains(err.Error(), "device busy") {
		t.Fatalf("error = %v, want the stuck deployment and its cause", err)
	}
	if result.Removed != 1 || !reflect.DeepEqual(host.removed, []string{"fine"}) {
		t.Fatalf("removed %v, want the other container", host.removed)
	}
	for _, mark := range store.marks {
		if mark == "dep-stuck/r0=removed" {
			t.Fatal("a container that is still there was recorded as removed")
		}
	}
	if want := []string{"dep-stuck/r0", "dep-fine/r0"}; !reflect.DeepEqual([]string(*leases), want) {
		t.Fatalf("released the volumes of %v, want %v", *leases, want)
	}
}

// A removed container is not listed again, so nothing would repeat a release
// that failed after the removal.
func TestContainerCleanerReleasesVolumesBeforeTheContainerGoes(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	host := &fakeCleanupHost{
		containers: []runtime.ManagedContainer{{ContainerID: "app", DeploymentID: "dep-app", InstanceID: "r0", Stopped: true, CreatedAt: old}},
		stoppedAt:  map[string]time.Time{"app": old},
	}
	store := &fakeCleanupStore{finished: map[string]FinishedContainer{"app": {}}}
	leases := &failingVolumeLeases{err: errors.New("database is unavailable")}
	cleaner := &ContainerCleaner{
		Runtime: host, Store: store, Logs: fakeLogEvidence{"app": true}, Volumes: leases,
		Retention: time.Hour, Now: func() time.Time { return now },
	}
	result, err := cleaner.RunOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "database is unavailable") {
		t.Fatalf("error = %v, want the failed release", err)
	}
	if result.Removed != 0 || len(host.removed) != 0 {
		t.Fatalf("removed %v although its volumes are still taken", host.removed)
	}
	leases.err = nil
	if result, err = cleaner.RunOnce(context.Background()); err != nil || result.Removed != 1 {
		t.Fatalf("next pass = %+v, %v, want one removal", result, err)
	}
}

func TestContainerCleanerReportsALeftoverRunningContainerOnce(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	host := &fakeCleanupHost{containers: []runtime.ManagedContainer{
		{ContainerID: "leftover", DeploymentID: "dep-old", InstanceID: "r0", CreatedAt: now.Add(-48 * time.Hour)},
		{ContainerID: "serving", DeploymentID: "dep-live", InstanceID: "r0", CreatedAt: now.Add(-48 * time.Hour)},
	}}
	cleaner := &ContainerCleaner{
		Runtime: host, Store: &fakeCleanupStore{finished: map[string]FinishedContainer{"leftover": {}}},
		Logs: fakeLogEvidence{}, Volumes: &fakeVolumeLeases{}, Retention: time.Hour, Now: func() time.Time { return now },
	}
	reports := 0
	for i := 0; i < 5; i++ {
		result, err := cleaner.RunOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && len(result.StillRunning) != 0 {
			t.Fatal("a deployment that may still be draining was reported")
		}
		for _, item := range result.StillRunning {
			if item.ContainerID != "leftover" {
				t.Fatalf("reported %s", item.ContainerID)
			}
			reports++
		}
		now = now.Add(time.Hour)
	}
	if reports != 1 || len(host.removed) != 0 {
		t.Fatalf("reports = %d, removed = %v; want one report and no removal", reports, host.removed)
	}
}

func TestContainerCleanerRequiresARetention(t *testing.T) {
	cleaner := &ContainerCleaner{Runtime: &fakeCleanupHost{}, Store: &fakeCleanupStore{}, Logs: fakeLogEvidence{}, Volumes: &fakeVolumeLeases{}}
	if _, err := cleaner.RunOnce(context.Background()); err == nil {
		t.Fatal("a cleaner without a retention ran")
	}
}
