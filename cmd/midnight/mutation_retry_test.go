// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeterministicMutationIdempotencyKeyTracksExactIntent(t *testing.T) {
	t.Parallel()

	body := map[string]any{"name": "orders", "size": 10}
	first, err := deterministicMutationIdempotencyKey("secret-token", "volume-create", http.MethodPost, "/volumes", body)
	if err != nil {
		t.Fatal(err)
	}
	second, err := deterministicMutationIdempotencyKey(
		"secret-token",
		"volume-create",
		http.MethodPost,
		"/volumes",
		map[string]any{"size": 10, "name": "orders"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("same intent keys differ: %q != %q", first, second)
	}
	for name, changed := range map[string]string{
		"body":  mustMutationKey(t, "secret-token", "volume-create", http.MethodPost, "/volumes", map[string]any{"name": "other", "size": 10}),
		"path":  mustMutationKey(t, "secret-token", "volume-create", http.MethodPost, "/other", body),
		"token": mustMutationKey(t, "other-token", "volume-create", http.MethodPost, "/volumes", body),
	} {
		if changed == first {
			t.Errorf("%s change reused key %q", name, changed)
		}
	}
	if strings.Contains(first, "secret-token") || strings.Contains(first, "orders") {
		t.Fatalf("key exposed intent material: %q", first)
	}
}

func TestPendingMutationAttemptReusesUnknownOutcomeAndRotatesAfterSuccess(t *testing.T) {
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	body := map[string]int{"retention_days": 14}

	first, err := beginPendingMutationAttempt("", "token", "volume-backup-create", http.MethodPost, "/volumes/1/backups", body)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Finish(io.ErrUnexpectedEOF); err != nil {
		t.Fatal(err)
	}
	retry, err := beginPendingMutationAttempt("", "token", "volume-backup-create", http.MethodPost, "/volumes/1/backups", body)
	if err != nil {
		t.Fatal(err)
	}
	if retry.Key != first.Key {
		t.Fatalf("unknown-outcome retry key = %q, want %q", retry.Key, first.Key)
	}
	if err := retry.Finish(nil); err != nil {
		t.Fatal(err)
	}
	next, err := beginPendingMutationAttempt("", "token", "volume-backup-create", http.MethodPost, "/volumes/1/backups", body)
	if err != nil {
		t.Fatal(err)
	}
	if next.Key == first.Key {
		t.Fatalf("completed repeat reused prior attempt key %q", next.Key)
	}
}

func TestPendingMutationAttemptClearsDefiniteFailure(t *testing.T) {
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	body := map[string]string{"project_id": "prj_1"}
	first, err := beginPendingMutationAttempt("", "token", "monitor-delivery-retry", http.MethodPost, "/deliveries/1/retry", body)
	if err != nil {
		t.Fatal(err)
	}
	definite := &cliAPIStatusFailure{Method: http.MethodPost, Path: "/deliveries/1/retry", Status: "409 Conflict"}
	if err := first.Finish(definite); err != nil {
		t.Fatal(err)
	}
	next, err := beginPendingMutationAttempt("", "token", "monitor-delivery-retry", http.MethodPost, "/deliveries/1/retry", body)
	if err != nil {
		t.Fatal(err)
	}
	if next.Key == first.Key {
		t.Fatalf("definite response retained attempt key %q", next.Key)
	}
}

func TestPendingMutationAttemptRetainsInProgressResponse(t *testing.T) {
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	body := map[string]string{"project_id": "prj_1"}
	first, err := beginPendingMutationAttempt("", "token", "monitor-delivery-retry", http.MethodPost, "/deliveries/1/retry", body)
	if err != nil {
		t.Fatal(err)
	}
	inProgress := &cliAPIStatusFailure{
		Method: http.MethodPost,
		Path:   "/deliveries/1/retry",
		Status: "409 Conflict",
		Code:   "IDEMPOTENCY_REQUEST_IN_PROGRESS",
	}
	if err := first.Finish(inProgress); err != nil {
		t.Fatal(err)
	}
	retry, err := beginPendingMutationAttempt("", "token", "monitor-delivery-retry", http.MethodPost, "/deliveries/1/retry", body)
	if err != nil {
		t.Fatal(err)
	}
	if retry.Key != first.Key {
		t.Fatalf("in-progress retry key = %q, want %q", retry.Key, first.Key)
	}
}

func TestWriteMutationFailureIncludesUnknownOutcomeRecoveryKey(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	writeMutationFailure(&output, "volume create", io.ErrUnexpectedEOF, "retry-key-1")
	if !strings.Contains(output.String(), "outcome is unknown") || !strings.Contains(output.String(), "--idempotency-key retry-key-1") {
		t.Fatalf("output = %q", output.String())
	}
	output.Reset()
	writeMutationFailure(&output, "volume create", &cliAPIStatusFailure{Status: "400 Bad Request"}, "retry-key-1")
	if strings.Contains(output.String(), "outcome is unknown") {
		t.Fatalf("definite failure received uncertainty guidance: %q", output.String())
	}
}

func TestResolveMutationIdempotencyKeyRejectsWhitespace(t *testing.T) {
	t.Parallel()

	_, err := resolveMutationIdempotencyKey(" key ", "token", "test", http.MethodPost, "/test", nil)
	if err == nil {
		t.Fatal("expected invalid explicit key")
	}
}

func mustMutationKey(t *testing.T, token, operation, method, path string, body any) string {
	t.Helper()
	key, err := deterministicMutationIdempotencyKey(token, operation, method, path, body)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestPendingMutationAttemptLeavesTheRecordOfAnotherAttempt(t *testing.T) {
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	begin := func() mutationAttempt {
		t.Helper()
		attempt, err := beginPendingMutationAttempt("", "token", "volume-backup-create", http.MethodPost, "/volumes/1/backups", nil)
		if err != nil {
			t.Fatal(err)
		}
		return attempt
	}
	slow, fast := begin(), begin()
	if slow.Key != fast.Key {
		t.Fatalf("keys %q and %q, want one shared attempt", slow.Key, fast.Key)
	}
	if err := fast.Finish(nil); err != nil {
		t.Fatal(err)
	}
	next := begin() // its reply gets lost
	if err := slow.Finish(nil); err != nil {
		t.Fatal(err)
	}
	if retry := begin(); retry.Key != next.Key {
		t.Fatalf("the slow process cleared the next attempt: key %q, want %q", retry.Key, next.Key)
	}
}

func TestMissingJournalNamesTheWaysOut(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"no home directory": "", "not a directory": filepath.Join(file, "journal")} {
		t.Run(name, func(t *testing.T) {
			server := startActionServer(t)
			for _, variable := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} { // not-a-failure-code
				t.Setenv(variable, "")
			}
			t.Setenv(mutationJournalDirEnv, dir)
			for action, run := range map[string]func(stdout, stderr io.Writer) int{
				"stop":     func(stdout, stderr io.Writer) int { return runRuntimeAction("stop", nil, stdout, stderr) },
				"redeploy": func(stdout, stderr io.Writer) int { return runRedeploy(nil, stdout, stderr) },
			} {
				var stdout, stderr bytes.Buffer
				code := run(&stdout, &stderr)
				if code == 0 || !strings.Contains(stderr.String(), mutationJournalDirEnv) || !strings.Contains(stderr.String(), "--idempotency-key") {
					t.Errorf("%s: exit=%d stderr=%q, want both ways out", action, code, stderr.String())
				}
			}
			if got := server.seenTargets(); got != "" {
				t.Errorf("sent %q without a retry record", got)
			}
		})
	}
}

// blockJournal puts a directory in the place of every record, which the CLI can
// neither read nor remove.
func blockJournal(t *testing.T) {
	t.Helper()
	dir := os.Getenv(mutationJournalDirEnv)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Error(err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			continue
		}
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
		if err := os.MkdirAll(filepath.Join(path, "kept"), 0o700); err != nil {
			t.Error(err)
		}
	}
}

// The change is made by the time its record is cleared, so a failure to do that
// must neither hide the result nor look like a failed command.
func TestAcceptedChangeIsReportedWhenItsRecordStays(t *testing.T) {
	warned := func(t *testing.T, code int, stdout, result, stderr string) {
		t.Helper()
		if code != 0 || !strings.Contains(stdout, result) || !strings.Contains(stderr, "warning: ") || !strings.Contains(stderr, "could not be removed") {
			t.Fatalf("exit=%d stdout=%q stderr=%q; want the result and a warning", code, stdout, stderr)
		}
	}
	act := func(action string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runRuntimeAction(action, nil, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	t.Run("action", func(t *testing.T) {
		server := startActionServer(t)
		server.change(func() { server.onAnswer = func() { blockJournal(t) } })
		code, stdout, stderr := act("stop")
		warned(t, code, stdout, "op_1", stderr)
	})
	t.Run("record of an outdated action", func(t *testing.T) {
		server := startActionServer(t)
		server.change(func() { server.dropReply = true })
		if code, _, stderr := act("stop"); code != 1 {
			t.Fatalf("lost reply: exit=%d stderr=%q", code, stderr)
		}
		blockJournal(t)
		code, stdout, stderr := act("restart")
		warned(t, code, stdout, "op_2", stderr)
		if !strings.Contains(stderr, "earlier stop") {
			t.Fatalf("stderr=%q, want the action whose record stays", stderr)
		}
	})
	t.Run("outdated answer", func(t *testing.T) {
		server := startActionServer(t)
		server.change(func() { server.dropReply = true })
		act("stop")
		server.change(func() {
			server.setLocked("dpl_2", "running") // restarted by someone else
			server.onAnswer = func() { blockJournal(t) }
		})
		code, stdout, stderr := act("stop")
		if code != 1 || stdout != "" || !strings.Contains(stderr, "nothing was changed") {
			t.Fatalf("exit=%d stdout=%q stderr=%q; an old answer must not pass for a stop", code, stdout, stderr)
		}
	})
	t.Run("other commands", func(t *testing.T) {
		t.Setenv(mutationJournalDirEnv, t.TempDir())
		t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				writeJSONForCLITest(w, http.StatusOK, map[string]any{"id": "svc_1", "slug": "web", "resource_version": 3})
			case http.MethodDelete:
				blockJournal(t)
				writeJSONForCLITest(w, http.StatusOK, map[string]any{})
			default:
				blockJournal(t)
				writeJSONForCLITest(w, http.StatusAccepted, map[string]any{
					"run": map[string]any{"id": "vbk_1", "volume_id": "vol_1", "state": "pending"}, "job_id": "job_1",
				})
			}
		}))
		defer server.Close()
		var stdout, stderr bytes.Buffer
		code := runVolume([]string{"backup", "create", "--api-base", server.URL, "--token", "token", "vol_1"}, &stdout, &stderr)
		warned(t, code, stdout.String(), "vbk_1", stderr.String())
		code, out, errs := runCLICommandTest(t, runServiceDelete, "", CLIOptions{Yes: true}, "--api-base", server.URL, "--token", "token", "svc_1")
		warned(t, code, out, "service deleted: svc_1", errs)
	})
}
