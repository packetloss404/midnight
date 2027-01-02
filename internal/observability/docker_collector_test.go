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
	items     []container.Summary
	logs      map[string]string
	errorLogs map[string]string
	fail      map[string]error
	reads     []string
}

func (f *fakeTelemetryClient) ContainerList(context.Context, dockerclient.ContainerListOptions) (dockerclient.ContainerListResult, error) {
	return dockerclient.ContainerListResult{Items: f.items}, nil
}

func (f *fakeTelemetryClient) ContainerLogs(_ context.Context, id string, options dockerclient.ContainerLogsOptions) (dockerclient.ContainerLogsResult, error) {
	f.reads = append(f.reads, id)
	if err := f.fail[id]; err != nil {
		return nil, err
	}
	since, err := time.Parse(time.RFC3339Nano, options.Since)
	if err != nil {
		return nil, err
	}
	// Docker's stream framing: stream type, three zero bytes, payload size.
	var out []byte
	for i, log := range []string{f.logs[id], f.errorLogs[id]} {
		var payload []byte
		for line := range strings.Lines(log) {
			at, _, _ := strings.Cut(line, " ")
			if written, err := time.Parse(time.RFC3339Nano, at); err != nil || !written.Before(since) {
				payload = append(payload, line...)
			}
		}
		out = append(out, byte(i+1), 0, 0, 0)
		out = binary.BigEndian.AppendUint32(out, uint32(len(payload)))
		out = append(out, payload...)
	}
	return io.NopCloser(bytes.NewReader(out)), nil
}

func (f *fakeTelemetryClient) ContainerStats(context.Context, string, dockerclient.ContainerStatsOptions) (dockerclient.ContainerStatsResult, error) {
	return dockerclient.ContainerStatsResult{}, errors.New("no stats")
}

type fakeCollectorStore struct {
	DockerCollectorStore
	deleted     map[string]bool
	logs        []LogRecord
	checkpoints map[string]time.Time
}

func (f *fakeCollectorStore) DeletedScopeDeployments(context.Context, []string) (map[string]bool, error) {
	return f.deleted, nil
}

func (f *fakeCollectorStore) CollectorCheckpoint(_ context.Context, key string) (time.Time, bool, error) {
	at, found := f.checkpoints[key]
	return at, found, nil
}

func (f *fakeCollectorStore) SaveCollectorCheckpoint(_ context.Context, key string, at time.Time) error {
	if f.checkpoints == nil {
		f.checkpoints = map[string]time.Time{}
	}
	f.checkpoints[key] = at
	return nil
}

// IngestLog refuses a deleted scope the way PostgresStore does.
func (f *fakeCollectorStore) IngestLog(_ context.Context, record LogRecord) (IngestResult, error) {
	if f.deleted[record.Scope.DeploymentID] {
		return IngestResult{}, errors.New("observability scope does not resolve to one project graph")
	}
	for _, stored := range f.logs {
		if stored.SourceKey == record.SourceKey && stored.SourceSequence == record.SourceSequence {
			return IngestResult{}, nil
		}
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

// A host keeps stopped containers for days. Their logs are read to the end
// once, not in every pass.
func TestCollectOnceReadsALongStoppedContainerOnlyNowAndThen(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	client := &fakeTelemetryClient{}
	collector := &DockerCollector{Client: client, Store: &fakeCollectorStore{}, Now: func() time.Time { return now }}
	pass := func(state container.ContainerState, status string) int {
		t.Helper()
		item := managedSummary("app", "dep-live")
		item.State, item.Status = state, status
		client.items, client.reads = []container.Summary{item}, nil
		_ = collector.CollectOnce(context.Background())
		now = now.Add(15 * time.Second)
		return len(client.reads)
	}
	for _, test := range []struct {
		status string
		skip   bool
	}{
		{"Exited (0) Less than a second ago", false},
		{"Exited (0) 59 seconds ago", false},
		{"Exited (0) About a minute ago", false},
		{"Exited (137) 59 minutes ago", false},
		{"Exited (0) About an hour ago", true},
		{"Exited (137) 46 hours ago", true},
		{"Exited (0) 6 days ago", true},
		{"Exited (0) 3 weeks ago", true},
		{"Created", false},
		{"", false},
	} {
		collector.logsRead = nil
		if got := pass(container.StateExited, test.status); got != 1 {
			t.Errorf("%q: the first pass read the logs %d times, want once", test.status, got)
		}
		if skipped := pass(container.StateExited, test.status) == 0; skipped != test.skip {
			t.Errorf("%q: the second pass skipped the logs: %t, want %t", test.status, skipped, test.skip)
		}
	}

	collector.logsRead = nil
	pass(container.StateExited, "Exited (0) 3 hours ago")
	stoppedAt := now.Add(-3 * time.Hour)
	pass(container.StateExited, "Exited (0) 3 hours ago")
	if !collector.LogsReadSince("app", stoppedAt) {
		t.Fatal("skipping the logs took back that they were read")
	}
	if pass(container.StateRunning, "Up 3 hours") != 1 {
		t.Fatal("the logs of a running container were skipped")
	}

	// It may have been restarted and stopped again between two passes that lie
	// further apart than usual.
	now = now.Add(settledLogsReread)
	if pass(container.StateExited, "Exited (0) About an hour ago") != 1 {
		t.Fatal("an old read still counts")
	}

	// A read that failed is repeated at once.
	collector.logsRead = nil
	client.fail = map[string]error{"app": errors.New("log driver unavailable")}
	pass(container.StateExited, "Exited (0) 3 hours ago")
	client.fail = nil
	if pass(container.StateExited, "Exited (0) 3 hours ago") != 1 {
		t.Fatal("a failed read counts as a read")
	}
}

// Docker hands out the first chunks of a long line before the application has
// ended it.
func TestCollectOnceWaitsForTheEndOfALine(t *testing.T) {
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	stamp := func(after time.Duration) string { return start.Add(after).Format(time.RFC3339Nano) + " " }
	chunk := strings.Repeat("x", dockerLogChunk)
	for _, test := range []struct {
		name  string
		state container.ContainerState // in the second pass
		wait  time.Duration            // until the second pass
		rest  string                   // of the line, by then
		want  []string
	}{
		{"ended", container.StateRunning, 15 * time.Second, stamp(time.Second) + "tail\n" + stamp(3*time.Second) + "next\n", []string{"before", "other", chunk + "tail", "next"}},
		{"still open", container.StateRunning, 15 * time.Second, "", []string{"before", "other"}},
		{"open for too long", container.StateRunning, openLogLineWait, "", []string{"before", "other", chunk}},
		{"stopped", container.StateExited, 15 * time.Second, "", []string{"before", "other", chunk}},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := start.Add(5 * time.Second)
			item := managedSummary("app", "dep-live")
			item.State = container.StateRunning
			first := stamp(0) + "before\n" + stamp(time.Second) + chunk
			client := &fakeTelemetryClient{
				items:     []container.Summary{item},
				logs:      map[string]string{"app": first},
				errorLogs: map[string]string{"app": stamp(2*time.Second) + "other\n"},
			}
			store := &fakeCollectorStore{}
			collector := &DockerCollector{Client: client, Store: store, Now: func() time.Time { return now }}
			collect := func() (messages []string) {
				t.Helper()
				if err := collector.collectLogs(context.Background(), client.items[0], Scope{DeploymentID: "dep-live"}); err != nil {
					t.Fatal(err)
				}
				for _, record := range store.logs {
					messages = append(messages, record.Message)
				}
				return messages
			}
			if got := collect(); !slices.Equal(got, []string{"before", "other"}) {
				t.Fatalf("stored %d lines while the line was open, want those around it", len(got))
			}
			now = now.Add(test.wait)
			client.items[0].State = test.state
			client.logs["app"] = first + test.rest
			if got := collect(); !slices.Equal(got, test.want) {
				t.Fatalf("stored %d lines, want %d, each in full and once", len(got), len(test.want))
			}
		})
	}
}
