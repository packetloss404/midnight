// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/midnight/midnight/internal/cliconfig"
)

const upFailureToken = "midn_user_failure-session"

// upFailureServer accepts the upload, streams events, and serves the
// operation document. events is the SSE body; operation is the GET
// /operations/op_1 response (status, body).
func upFailureServer(t *testing.T, events string, operationStatus int, operation string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1alpha/services/svc_1/up":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"operation_id":"op_1","deployment_id":"dpl_1","operation":{"id":"op_1","state":"PENDING"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1alpha/operations/op_1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(events))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1alpha/operations/op_1":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(operationStatus)
			_, _ = w.Write([]byte(operation))
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	workdir := t.TempDir()
	t.Chdir(workdir)
	if err := os.WriteFile(filepath.Join(workdir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cliconfig.SaveProjectLink(workdir, cliconfig.ProjectLink{
		APIBase: server.URL, ProjectID: "prj_1", EnvironmentID: "env_prod", ServiceID: "svc_1",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
	t.Setenv(cliconfig.EnvAPIBase, server.URL)
	t.Setenv(cliconfig.EnvBearerToken, upFailureToken)
	return server.URL
}

const failedEvent = "data: {\"seq\":1,\"state\":\"RUNNING\",\"message\":\"building\"}\n\n" +
	"data: {\"seq\":2,\"state\":\"FAILED\",\"message\":\"build failed\"}\n\n"

func assertNextSteps(t *testing.T, stderr string) {
	t.Helper()
	for _, want := range []string{
		"midnight up: deploy failed (operation op_1)",
		"`midnight deploy status --operation-id op_1`",
		"`midnight deploy logs --operation-id op_1`",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

// The reported reason is what the server recorded, with the caller's own
// credential removed and terminal control sequences neutralized.
func TestRunUpFailureReportsRedactedReasonAndNextSteps(t *testing.T) {
	upFailureServer(t, failedEvent, http.StatusOK,
		`{"id":"op_1","kind":"deploy","state":"FAILED","code":"DEPLOY_CANDIDATE_EXITED",`+
			`"reason":"container exited with status 1 using `+upFailureToken+` \u001b]52;c;aGk=\u0007done"}`)

	var stdout, stderr bytes.Buffer
	if code := runUp(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit=%d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	assertNextSteps(t, stderr.String())
	if !strings.Contains(stderr.String(), "midnight up: reason: DEPLOY_CANDIDATE_EXITED: container exited with status 1 using [REDACTED]") {
		t.Errorf("stderr lacks the redacted reason:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), upFailureToken) || strings.Contains(stderr.String(), "\x1b") {
		t.Errorf("stderr leaks the credential or a terminal escape:\n%q", stderr.String())
	}
	if strings.Contains(stdout.String(), "failed (operation") {
		t.Errorf("the failure report belongs on stderr, stdout=%q", stdout.String())
	}
}

// Following events may be allowed where reading the operation is not; the
// failure is still reported with its id and the commands to run.
func TestRunUpFailureWithDeniedOperationRead(t *testing.T) {
	upFailureServer(t, failedEvent, http.StatusForbidden,
		`{"error":{"code":"FORBIDDEN","message":"operation read denied"}}`)

	var stdout, stderr bytes.Buffer
	if code := runUp(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit=%d, want 1; stderr=%q", code, stderr.String())
	}
	assertNextSteps(t, stderr.String())
	if !strings.Contains(stderr.String(), "could not read the failure reason") {
		t.Errorf("stderr does not explain the unreadable reason:\n%s", stderr.String())
	}
}

// A stream that closes with no events (no logs at all) still ends in a
// confirmed failure report, and a missing reason is said out loud.
func TestRunUpFailureWithNoEventsAndNoReason(t *testing.T) {
	upFailureServer(t, "", http.StatusOK, `{"id":"op_1","kind":"deploy","state":"FAILED"}`)

	var stdout, stderr bytes.Buffer
	if code := runUp(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit=%d, want 1; stderr=%q", code, stderr.String())
	}
	assertNextSteps(t, stderr.String())
	if !strings.Contains(stderr.String(), "no failure reason was recorded") {
		t.Errorf("stderr does not say the reason is missing:\n%s", stderr.String())
	}
}

// Under a machine format stdout holds exactly one result document and the
// exit code still reports the failure.
func TestRunUpMachineOutputOnFailure(t *testing.T) {
	upFailureServer(t, failedEvent, http.StatusOK,
		`{"id":"op_1","kind":"deploy","state":"FAILED","code":"DEPLOY_CANDIDATE_EXITED","reason":"container exited with status 1"}`)

	var stdout, stderr bytes.Buffer
	if code := ExecuteCLI([]string{"up", "-o", "json"}, nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit=%d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var result map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout.String())
	}
	want := map[string]any{
		"operation_id":   "op_1",
		"deployment_id":  "dpl_1",
		"state":          "FAILED",
		"failure_code":   "DEPLOY_CANDIDATE_EXITED",
		"failure_reason": "container exited with status 1",
		"status_command": "midnight deploy status --operation-id op_1",
		"logs_command":   "midnight deploy logs --operation-id op_1",
	}
	for key, value := range want {
		if result[key] != value {
			t.Errorf("%s = %v, want %v", key, result[key], value)
		}
	}
	for _, progress := range []string{"packaging", "uploading", "building", "queued operation"} {
		if !strings.Contains(stderr.String(), progress) {
			t.Errorf("progress %q should move to stderr under -o json; stderr=%s", progress, stderr.String())
		}
	}
	assertNextSteps(t, stderr.String())
}

func TestRunUpMachineOutputFormats(t *testing.T) {
	success := "data: {\"seq\":1,\"state\":\"SUCCEEDED\",\"message\":\"done\"}\n\n"
	upFailureServer(t, success, http.StatusOK, `{"id":"op_1","kind":"deploy","state":"SUCCEEDED"}`)

	var stdout, stderr bytes.Buffer
	if code := ExecuteCLI([]string{"up", "-o", "name"}, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != "op_1\n" {
		t.Errorf("-o name stdout = %q, want the operation id", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := ExecuteCLI([]string{"up", "-o", "jsonl"}, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, stderr.String())
	}
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	var result map[string]any
	if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &result) != nil || result["state"] != "SUCCEEDED" {
		t.Errorf("-o jsonl stdout = %q, want one SUCCEEDED line", stdout.String())
	}
	if _, present := result["failure_code"]; present {
		t.Errorf("a successful deploy carries no failure fields: %v", result)
	}
}

// --detach reports the queued operation without following it.
func TestRunUpDetachMachineOutput(t *testing.T) {
	upFailureServer(t, "", http.StatusOK, `{}`)

	var stdout, stderr bytes.Buffer
	if code := ExecuteCLI([]string{"up", "--detach", "-o", "jsonl"}, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, stderr.String())
	}
	var result map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil || result["state"] != "QUEUED" || result["operation_id"] != "op_1" {
		t.Errorf("--detach -o jsonl stdout = %q, want a QUEUED document for op_1", stdout.String())
	}
}
