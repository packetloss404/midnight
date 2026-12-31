// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The worker has to start while a cron run is in progress or cannot be
// observed: only a running worker can stop the service of that run.
func TestCronScheduleNeitherDelaysNorEndsTheWorkerStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release, passes, reported := make(chan struct{}), make(chan int, 8), make(chan error, 8)
	count := 0
	started := make(chan struct{})
	go func() {
		startCronSchedule(ctx, time.Millisecond, func(context.Context) error {
			count++
			passes <- count
			if count == 1 {
				<-release
				return errors.New("the image is gone")
			}
			return nil
		}, func(err error) { reported <- err })
		close(started)
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker start waits for the first pass")
	}
	if got := <-passes; got != 1 {
		t.Fatalf("first pass = %d", got)
	}
	close(release)
	if err := <-reported; err.Error() != "the image is gone" {
		t.Fatalf("reported %v", err)
	}
	if got := <-passes; got != 2 {
		t.Fatalf("pass after the failure = %d, want 2", got)
	}
}
