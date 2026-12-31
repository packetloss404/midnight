// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package observability

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	dockerclient "github.com/moby/moby/client"

	runtimedocker "github.com/midnight/midnight/internal/runtime/docker"
)

func TestDockerCPUPercentHandlesCounterResetAndOnlineCPUs(t *testing.T) {
	stats := container.StatsResponse{}
	stats.CPUStats.CPUUsage.TotalUsage = 300
	stats.PreCPUStats.CPUUsage.TotalUsage = 100
	stats.CPUStats.SystemUsage = 1000
	stats.PreCPUStats.SystemUsage = 500
	stats.CPUStats.OnlineCPUs = 2
	if got := dockerCPUPercent(stats); got != 80 {
		t.Fatalf("cpu percent = %v, want 80", got)
	}
	stats.CPUStats.CPUUsage.TotalUsage = 50
	if got := dockerCPUPercent(stats); got != 0 {
		t.Fatalf("counter-reset cpu percent = %v, want 0", got)
	}
}

func TestDockerStatsRequestIncludesPreviousSample(t *testing.T) {
	opts := dockerStatsRequestOptions()
	if opts.Stream {
		t.Fatal("Docker stats request unexpectedly enables streaming")
	}
	if !opts.IncludePreviousSample {
		t.Fatal("Docker stats request must include a previous sample for CPU delta calculation")
	}
}

func TestScopeFromDockerLabelsRequiresCanonicalScope(t *testing.T) {
	if _, ok := scopeFromDockerLabels(map[string]string{}); ok {
		t.Fatal("empty labels unexpectedly resolved")
	}
}

type fakeTelemetryClient struct {
	DockerTelemetryClient
	items []container.Summary
	logs  map[string]string
	fail  map[string]error
	reads []string
}

func (f *fakeTelemetryClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{Items: f.items}, nil
}

func (f *fakeTelemetryClient) ContainerLogs(_ context.Context, id string, _ dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	f.reads = append(f.reads, id)
	if err := f.fail[id]; err != nil {
		return nil, err
	}
	// Docker's stream framing: stream type, three zero bytes, payload size.
	payload := f.logs[id]
	frame := make([]byte, 8, 8+len(payload))
	frame[0] = 1
	binary.BigEndian.PutUint32(frame[4:], uint32(len(payload)))
	return io.NopCloser(bytes.NewReader(append(frame, payload...))), nil
}

type fakeCollectorStore struct {
	DockerCollectorStore
	deleted map[string]bool
	logs    []LogRecord
}

func (f *fakeCollectorStore) DeletedScopeDeployments(context.Context, []string) (map[string]bool, error) {
	return f.deleted, nil
}

func (f *fakeCollectorStore) CollectorCheckpoint(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (f *fakeCollectorStore) SaveCollectorCheckpoint(context.Context, string, time.Time) error {
	return nil
}

// IngestLog refuses a deleted scope the way PostgresStore does.
func (f *fakeCollectorStore) IngestLog(_ context.Context, record LogRecord) (IngestResult, error) {
	if f.deleted[record.Scope.DeploymentID] {
		return IngestResult{}, errors.New("observability scope does not resolve to one project graph")
	}
	f.logs = append(f.logs, record)
	return IngestResult{Stored: true}, nil
}

func managedSummary(id, deploymentID string) container.Summary {
	return container.Summary{ID: id, State: "exited", Labels: map[string]string{
		runtimedocker.LabelProject: "prj", runtimedocker.LabelEnvironment: "env",
		runtimedocker.LabelService: "svc", runtimedocker.LabelDeployment: deploymentID,
		runtimedocker.LabelInstance: deploymentID + "-r0",
	}}
}

func TestCollectOnceSkipsContainersOfDeletedServices(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	line := now.Add(-time.Minute).Format(time.RFC3339Nano) + " shutting down\n"
	client := &fakeTelemetryClient{
		items: []container.Summary{managedSummary("gone", "dep-gone"), managedSummary("live", "dep-live")},
		logs:  map[string]string{"gone": line, "live": line},
	}
	store := &fakeCollectorStore{deleted: map[string]bool{"dep-gone": true}}
	collector := &DockerCollector{Client: client, Store: store, Now: func() time.Time { return now }}
	if err := collector.CollectOnce(context.Background()); err != nil {
		t.Fatalf("a leftover container of a deleted service was reported as an error: %v", err)
	}
	if len(store.logs) != 1 || store.logs[0].Scope.DeploymentID != "dep-live" {
		t.Fatalf("stored logs = %+v, want only the live service", store.logs)
	}
	if collector.LogsReadSince("gone", now.Add(-time.Hour)) {
		t.Fatal("skipped logs were recorded as read")
	}
}

// The container cleanup deletes a container once its logs were read, so a line
// must not end the reading of all lines behind it.
func TestCollectOnceStoresLongLinesAndWhatFollows(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	timestamp := now.Add(-time.Minute).Format(time.RFC3339Nano)
	// Docker splits a line into chunks of 16 KiB and repeats the timestamp in
	// front of each.
	long := strings.Repeat("x", 16<<10-10) + " chunk@boundary.example " + strings.Repeat("y", 3*MaxMessageBytes)
	var chunked strings.Builder
	for rest := long; rest != ""; {
		size := min(len(rest), 16<<10)
		chunked.WriteString(timestamp + " " + rest[:size])
		rest = rest[size:]
	}
	client := &fakeTelemetryClient{
		items: []container.Summary{managedSummary("app", "dep-live")},
		logs: map[string]string{"app": timestamp + " before\r\n" + chunked.String() + "\n" +
			timestamp + " \n" + timestamp + " after\n" + timestamp + " unfinished"},
	}
	store := &fakeCollectorStore{}
	collector := &DockerCollector{Client: client, Store: store, Now: func() time.Time { return now }}
	if err := collector.CollectOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, record := range store.logs {
		got = append(got, record.Message)
	}
	if want := []string{"before", long, "", "after", "unfinished"}; !slices.Equal(got, want) {
		t.Fatalf("stored %d lines, want %d: the long line, or those behind it, are missing or changed", len(got), len(want))
	}
	stored := NewPostgresStore(nil).sanitizeLog(store.logs[1])
	if len(stored.Message) > MaxMessageBytes || strings.Contains(stored.Message, "chunk@") {
		t.Fatalf("the long line is stored with %d bytes, address visible: %t", len(stored.Message), strings.Contains(stored.Message, "chunk@"))
	}
}

func TestLogsReadSinceNeedsACompleteReadAfterTheStop(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	client := &fakeTelemetryClient{
		items: []container.Summary{managedSummary("app", "dep-live")},
		fail:  map[string]error{"app": errors.New("log driver unavailable")},
	}
	collector := &DockerCollector{Client: client, Store: &fakeCollectorStore{}, Now: func() time.Time { return now }}
	stoppedAt := now.Add(-time.Second)
	if collector.LogsReadSince("app", stoppedAt) {
		t.Fatal("logs count as read before any pass")
	}
	if err := collector.CollectOnce(context.Background()); err == nil {
		t.Fatal("a failed log read was not reported")
	}
	if collector.LogsReadSince("app", stoppedAt) {
		t.Fatal("a failed read counts as read")
	}

	client.fail = nil
	if err := collector.CollectOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !collector.LogsReadSince("app", stoppedAt) {
		t.Fatal("a complete read after the stop does not count")
	}
	if collector.LogsReadSince("app", now.Add(time.Second)) {
		t.Fatal("a read from before the stop counts, so shutdown lines could be lost")
	}

	// A later failure does not take back what was already read.
	client.fail = map[string]error{"app": errors.New("log driver unavailable")}
	now = now.Add(time.Minute)
	_ = collector.CollectOnce(context.Background())
	if !collector.LogsReadSince("app", stoppedAt) || collector.LogsReadSince("app", now.Add(-time.Second)) {
		t.Fatal("a later failure changed when the logs were last read")
	}
}
