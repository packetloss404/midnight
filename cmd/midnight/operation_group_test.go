// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/cliconfig"
)

const testOperationGroup = `{
  "id":"opg_1","environment_id":"env/prod","configuration_revision":12,"state":"partial",
  "changeset_id":"cs_1","created_at":"2026-01-02T03:04:05Z",
  "items":[
    {"service_id":"svc_z","resource_kinds":["runtime"],"requires_deploy":true,"deployment_action":"redeploy","intake_state":"failed","failure_code":"conflict","failure_reason":"\u001b[31mno active\nimage\u001b[0m"},
    {"service_id":"svc_a","resource_kinds":["runtime"],"requires_deploy":true,"deployment_action":"rebuild","intake_state":"queued","operation_id":"op_1","operation_state":"succeeded","deployment_id":"dep_1","deployment_state":"active"}
  ],
  "future_field":9007199254740993
}`

var testApplyResponse = `{"applied_revision":12,"changeset":{"id":"cs_1","environment_id":"env/prod","revision":8,"state":"applied"},"operation_group_id":"opg_1","operation_group":` + strings.NewReplacer(`"partial"`, `"running"`, `,"operation_state":"succeeded"`, "", `,"deployment_state":"active"`, "").Replace(testOperationGroup) + `}`

func runChangesetCLI(t *testing.T, wantCode int, args ...string) string {
	t.Helper()
	var out, diag bytes.Buffer
	code := ExecuteCLI(args, nil, &out, &diag)
	if code != wantCode || (code == 0 && diag.Len() != 0) || (code != 0 && (out.Len() != 0 || diag.Len() == 0)) {
		t.Fatalf("exit %d, want %d, stdout=%q stderr=%q", code, wantCode, out.String(), diag.String())
	}
	if code != 0 {
		return diag.String()
	}
	return out.String()
}

func TestChangesetApplyAndDeployAndReadGroup(t *testing.T) {
	const prefix = "/api/v1alpha/environments/env%2Fprod/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer midn_user_service-config" || r.Header.Get("Accept") != "application/json" {
			t.Error("missing stored human session or JSON accept header")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.EscapedPath() {
		case "POST " + prefix + "changeset/apply-and-deploy":
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != `{"expected_revision":7}` || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("request body %q, err=%v", body, err)
			}
			for name, want := range map[string]string{"If-Match": `"7"`, "Idempotency-Key": "retry-key"} {
				if got := r.Header.Values(name); len(got) != 1 || got[0] != want {
					t.Errorf("%s = %v, want exactly %s", name, got, want)
				}
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintln(w, testApplyResponse)
		case "GET " + prefix + "operation-groups/opg_1":
			if r.Header.Get("If-Match") != "" || r.Header.Get("Idempotency-Key") != "" || r.ContentLength != 0 {
				t.Error("group read included mutation data")
			}
			fmt.Fprintln(w, testOperationGroup)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	setServiceConfigHumanSession(t, server.URL)
	t.Chdir(t.TempDir())
	t.Setenv(envAPIBase, "")
	if err := cliconfig.SaveProjectLink("", cliconfig.ProjectLink{APIBase: server.URL, ProjectID: "p"}); err != nil {
		t.Fatal(err)
	}
	const apply = "changeset apply-and-deploy --environment-id env/prod --revision 7 --idempotency-key retry-key"
	groupID := strings.TrimSpace(runChangesetCLI(t, 0, strings.Fields(apply+" --quiet")...))
	if groupID != "opg_1" {
		t.Fatalf("quiet group ID = %q", groupID)
	}
	read := "operation-group status --env env/prod --group-id " + groupID
	for cmd, doc := range map[string]string{apply: testApplyResponse, read: testOperationGroup} {
		for _, format := range []string{"--json", "--output jsonl", "-o name", ""} {
			got := runChangesetCLI(t, 0, strings.Fields(cmd+" "+format)...)
			switch format {
			case "-o name":
				if got != "opg_1\n" {
					t.Fatalf("name = %q", got)
				}
			case "":
				if cmd == read && (!strings.Contains(got, "partial") || !strings.Contains(got, "dep_1 active")) {
					t.Fatalf("status table = %q", got)
				}
				if cmd == apply && (!strings.Contains(got, "running") || strings.Contains(got, "succeeded")) {
					t.Fatalf("intake table = %q", got)
				}
				if strings.Index(got, "svc_a") < 0 || strings.Index(got, "svc_a") >= strings.Index(got, "svc_z") || !strings.Contains(got, "no active image") || strings.Contains(got, "\x1b") {
					t.Fatalf("table = %q", got)
				}
			default:
				var actual, expected bytes.Buffer
				if json.Compact(&actual, []byte(got)) != nil || json.Compact(&expected, []byte(doc)) != nil || actual.String() != expected.String() || strings.HasSuffix(got, "\n\n") {
					t.Fatalf("machine output lost or altered server data: %q", got)
				}
				if format == "--output jsonl" && got != expected.String()+"\n" {
					t.Fatalf("jsonl = %q", got)
				}
			}
		}
	}
}

func TestChangesetRejectsInvalidRequestsLocally(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("invalid request reached the server") }))
	defer server.Close()
	setServiceConfigHumanSession(t, server.URL)
	const apply = "changeset apply-and-deploy --env env_1"
	const valid = apply + " --revision 7 --idempotency-key retry"
	const group = "operation-group get --environment-id env_1"
	for cmd, expected := range map[string]string{
		apply:                   "--revision",
		apply + " --revision 0": "--revision",
		apply + " --revision 7": "--idempotency-key",
		apply + " --revision 7 --idempotency-key a,b": "--idempotency-key",
		valid + " extra":                      "positional",
		valid + " --token midn_admin_example": "human session",
		group:                                 "--group-id",
		group + " --group-id g --token midn_project_example": "human session",
	} {
		if got := runChangesetCLI(t, 64, strings.Fields(cmd)...); !strings.Contains(got, expected) || strings.Contains(got, "midn_") {
			t.Errorf("want %q in safe diagnostic, got %q", expected, got)
		}
	}
	t.Chdir(t.TempDir())
	t.Setenv(envAPIBase, "")
	t.Setenv(cliconfig.EnvBearerToken, "midn_user_ambient")
	if err := cliconfig.SaveProjectLink("", cliconfig.ProjectLink{APIBase: server.URL, ProjectID: "p"}); err != nil {
		t.Fatal(err)
	}
	if got := runChangesetCLI(t, 64, strings.Fields(valid)...); !strings.Contains(got, cliconfig.ErrUnsafeCredentialMix.Error()) {
		t.Fatal(got)
	}
}

func TestChangesetServerErrorsAndTimeout(t *testing.T) {
	const apply = "changeset apply-and-deploy --environment-id env_1 --revision 7 --idempotency-key retry"
	const group = "operation-group get --environment-id env_1 --group-id opg_1"
	for _, tc := range []struct {
		cmd        string
		status     int
		body, want string
	}{
		{apply, 412, `{"error":{"code":"precondition_failed"}}`, "412"},
		{apply, 202, testApplyResponse, "identity"},
		{group, 200, testOperationGroup, "identity"},
		{group, 404, `{}`, "404"},
		{group, 200, `{"id":"opg_1","environment_id":"env_1"}`, "incomplete"},
		{apply, 202, strings.ReplaceAll(strings.ReplaceAll(testApplyResponse, "env/prod", "env_1"), `"applied_revision":12`, `"applied_revision":99`), "configuration revision"},
		{apply + " --timeout 20ms", 0, "", "deadline exceeded"},
		{group + " --timeout 20ms", 0, "", "deadline exceeded"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.status == 0 {
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
				return
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		setServiceConfigHumanSession(t, server.URL)
		got := runChangesetCLI(t, 1, strings.Fields(tc.cmd)...)
		server.Close()
		if !strings.Contains(got, tc.want) || strings.Contains(got, "midn_user_") {
			t.Errorf("want %q in safe diagnostic, got %q", tc.want, got)
		}
	}
}

func TestChangesetViewNamesAndTransitionHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, match := r.Header.Get("Idempotency-Key"), r.Header.Get("If-Match")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1alpha/environments/env_1/changeset":
			if key != "" || match != "" {
				t.Error("get included write headers")
			}
		case "POST /api/v1alpha/environments/env_1/changeset/validate":
			if key != "" || match != "" {
				t.Error("validate included write headers")
			}
		case "POST /api/v1alpha/environments/env_1/changeset/discard":
			if key != "discard-7" || match != `"7"` {
				t.Error("discard missing write headers")
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != `{"expected_revision":7}` {
				t.Errorf("unexpected body %q, err=%v", body, err)
			}
		}
		fmt.Fprintln(w, `{"changeset":{"id":"cs_1","items":[{"id":"item_1"}]}}`)
	}))
	defer server.Close()
	setServiceConfigHumanSession(t, server.URL)
	for _, action := range []string{"get", "validate --revision 7", "discard --revision 7 --idempotency-key discard-7"} {
		if got := runChangesetCLI(t, 0, strings.Fields("changeset "+action+" --env env_1 --quiet")...); got != "cs_1\n" {
			t.Errorf("%s name = %q", action, got)
		}
	}
}
