// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// requireIfMatch refuses a request like the server does unless If-Match names
// the current version. It reports whether a fake server may go on.
func requireIfMatch(w http.ResponseWriter, r *http.Request, version int64) bool {
	status, answer := http.StatusPreconditionFailed, `{"error":{"code":"PRECONDITION_FAILED","message":"version changed"}}`
	switch r.Header.Get("If-Match") {
	case strconv.Quote(strconv.FormatInt(version, 10)):
		return true
	case "":
		status, answer = http.StatusPreconditionRequired, `{"error":{"code":"PRECONDITION_REQUIRED","message":"If-Match is required"}}`
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, answer)
	return false
}

func TestCommandsStopWithoutAReportedVersion(t *testing.T) {
	for kind, command := range map[string]string{
		"environment": "environment delete --yes env_1",
		"token":       "token revoke --project-id prj_1 --token-id tok_1",
		"invitation":  "invitation revoke --workspace-id wrk_1 --idempotency-key revoke-1 inv_1",
	} {
		t.Run(kind, func(t *testing.T) {
			fixture := startRouter(t, newRouterIdentity(t), false)
			fixture.answer = func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("sent %s without a version", r.Method)
				}
				_, _ = io.WriteString(w, `{"id":"res_1"}`)
			}
			code, _, stderr := executeCLITest(t, strings.Fields(command)...)
			if code != 1 || !strings.Contains(stderr, "did not report a "+kind+" version") {
				t.Fatalf("exit code = %d, stderr = %q", code, stderr)
			}
		})
	}
}
