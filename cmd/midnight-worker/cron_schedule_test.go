// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"context"
	"testing"
	"time"
)

// Only a running worker can stop a cron service, so the worker has to start
// whatever the schedules are up to.
func TestCronScheduleDoesNotDelayTheWorkerStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release, passes := make(chan struct{}), make(chan struct{}, 8)
	started := make(chan struct{})
	go func() {
		startCronSchedule(ctx, time.Millisecond, func(context.Context) {
			passes <- struct{}{}
			<-release
		})
		close(started)
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker start waits for the first pass")
	}
	<-passes
	close(release)
	<-passes // the schedule goes on
}
