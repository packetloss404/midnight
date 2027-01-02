// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/midnight/midnight/internal/cliconfig"
)

// actionServer keeps deployments the way the control plane does. It answers a
// key it has seen with the first result.
type actionServer struct {
	mu          sync.Mutex // guards the fields below
	deployments []cliDeployment
	operations  map[string]string // id to state
	stored      map[string]string // action and key to the first answer
	effects     int
	targets     []string // of the effects, as "action deployment"
	next        string   // state of the next operation; empty is SUCCEEDED
	dropReply   bool
	loseRequest bool   // drop the connection before the request takes effect
	hideState   bool   // refuse to report an operation
	onAnswer    func() // called before an action is answered
}

func startActionServer(t *testing.T) *actionServer {
	t.Helper()
	backend := &actionServer{
		deployments: []cliDeployment{
			{ID: "dpl_2", ServiceID: "svc_1", EnvironmentID: "env_1", Status: "ACTIVE", Active: true, RuntimeState: "running"},
			{ID: "dpl_1", ServiceID: "svc_1", EnvironmentID: "env_1", Status: "SUPERSEDED", RuntimeState: "stopped"},
		},
		operations: map[string]string{}, stored: map[string]string{},
	}
	server := httptest.NewServer(backend)
	t.Cleanup(server.Close)
	workdir := t.TempDir()
	t.Chdir(workdir)
	if err := cliconfig.SaveProjectLink(workdir, cliconfig.ProjectLink{
		APIBase: server.URL, ProjectID: "prj_1", EnvironmentID: "env_1", ServiceID: "svc_1",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(cliconfig.EnvBearerToken, "test-token")
	t.Setenv(cliconfig.EnvAPIBase, server.URL)
	t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	return backend
}

func (s *actionServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v1alpha/operations/"); ok {
			if s.hideState || s.operations[id] == "" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":{"code":"AUTHZ_DENIED","message":"denied"}}`)
				return
			}
			_ = json.NewEncoder(w).Encode(cliOperationDetail{ID: id, State: s.operations[id]})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": s.deployments})
		return
	}
	parts := strings.Split(r.URL.Path, "/") // …/deployments/{id}/actions/{action}
	target, action := parts[len(parts)-3], parts[len(parts)-1]
	key := action + " " + target + " " + r.Header.Get("Idempotency-Key")
	if s.loseRequest {
		s.loseRequest = false
		dropConnection(w)
		return
	}
	answer, seen := s.stored[key]
	if !seen {
		if expected := r.URL.Query().Get("expected_active_deployment_id"); expected != "" && expected != s.activeLocked() {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = io.WriteString(w, `{"error":{"code":"PRECONDITION_FAILED","message":"the active deployment changed"}}`)
			return
		}
		s.effects++
		s.targets = append(s.targets, action+" "+target)
		operation := fmt.Sprintf("op_%d", s.effects)
		s.operations[operation] = "SUCCEEDED"
		if s.next != "" {
			s.operations[operation], s.next = s.next, ""
		}
		if action == "redeploy" || action == "rollback" {
			target = fmt.Sprintf("dpl_new_%d", s.effects)
			if s.operations[operation] == "SUCCEEDED" {
				s.addLocked(target)
			} else {
				s.deployments = append([]cliDeployment{{
					ID: target, ServiceID: "svc_1", EnvironmentID: "env_1", Status: s.operations[operation], RuntimeState: "running",
				}}, s.deployments...)
			}
		} else if s.operations[operation] == "SUCCEEDED" {
			s.setLocked(target, map[string]string{"stop": "stopped", "restart": "running", "remove": "removed"}[action])
		}
		answer = fmt.Sprintf(`{"operation":{"id":%q,"state":"QUEUED"},"deployment":{"id":%q},"created":true}`, operation, target)
		s.stored[key] = answer
	}
	if s.onAnswer != nil {
		s.onAnswer()
	}
	if s.dropReply {
		s.dropReply = false
		dropConnection(w)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, answer)
}

func (s *actionServer) addLocked(id string) {
	for index := range s.deployments {
		if s.deployments[index].Active {
			s.deployments[index].Active, s.deployments[index].Status = false, "SUPERSEDED"
		}
	}
	s.deployments = append([]cliDeployment{{
		ID: id, ServiceID: "svc_1", EnvironmentID: "env_1", Status: "ACTIVE", Active: true, RuntimeState: "running",
	}}, s.deployments...)
}

func (s *actionServer) activeLocked() string {
	for _, deployment := range s.deployments {
		if deployment.Active {
			return deployment.ID
		}
	}
	return ""
}

func (s *actionServer) setLocked(id, state string) {
	for index := range s.deployments {
		if s.deployments[index].ID == id {
			s.deployments[index].RuntimeState = state
			if state == "removed" {
				s.deployments[index].Active, s.deployments[index].Status = false, "SUPERSEDED"
			}
		}
	}
}

// change does what another client or the worker does meanwhile.
func (s *actionServer) change(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *actionServer) seenTargets() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.targets, ", ")
}

func (s *actionServer) seenEffects() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.effects
}

type actionCommand struct {
	name   string
	run    func(extra ...string) (code int, stdout, stderr string)
	revert func(*actionServer) // undoes the command, as another client would
}

func actionCommands() []actionCommand {
	command := func(run func([]string, io.Writer, io.Writer) int, args ...string) func(...string) (int, string, string) {
		return func(extra ...string) (int, string, string) {
			var stdout, stderr bytes.Buffer
			code := run(append(append([]string{}, extra...), args...), &stdout, &stderr)
			return code, stdout.String(), stderr.String()
		}
	}
	runtimeAction := func(action string) func([]string, io.Writer, io.Writer) int {
		return func(args []string, stdout, stderr io.Writer) int {
			return runRuntimeAction(action, args, stdout, stderr)
		}
	}
	set := func(id, state string) func(*actionServer) {
		return func(s *actionServer) { s.setLocked(id, state) }
	}
	deployAgain := func(s *actionServer) { s.addLocked("dpl_later") }
	return []actionCommand{
		{"stop", command(runtimeAction("stop"), "--deployment", "dpl_2"), set("dpl_2", "running")},
		{"restart", command(runtimeAction("restart"), "--deployment", "dpl_2"), set("dpl_2", "stopped")},
		{"remove", command(runtimeAction("remove"), "--deployment", "dpl_1"), set("dpl_1", "running")},
		{"redeploy", command(runRedeploy, "--deployment", "dpl_2"), deployAgain},
		{"rollback", command(runRollback, "--to", "dpl_1"), deployAgain},
	}
}

func TestDeploymentActionAfterALostReply(t *testing.T) {
	for _, command := range actionCommands() {
		for _, test := range []struct {
			name    string
			change  func(*actionServer) // between the lost reply and the retry
			state   string              // of the first operation at the retry
			effects int
			note    string
		}{
			{name: "nothing else happened", effects: 1},
			{name: "still queued", state: "QUEUED", effects: 1},
			{name: "it failed", state: "FAILED", effects: 2},
			{name: "it was undone", change: command.revert, effects: 2},
			{name: "the state cannot be read", change: func(s *actionServer) { s.hideState = true }, effects: 1, note: "could not check"},
		} {
			t.Run(command.name+"/"+test.name, func(t *testing.T) {
				server := startActionServer(t)
				server.dropReply, server.next = true, test.state
				if code, _, stderr := command.run(); code != 1 || !strings.Contains(stderr, "outcome is unknown") {
					t.Fatalf("lost reply: exit=%d stderr=%q", code, stderr)
				}
				if test.change != nil {
					server.change(func() { test.change(server) })
				}
				code, stdout, stderr := command.run()
				if code != 0 || !strings.Contains(stderr, test.note) {
					t.Fatalf("retry: exit=%d stderr=%q", code, stderr)
				}
				if effects := server.seenEffects(); effects != test.effects {
					t.Fatalf("effects=%d, want %d", effects, test.effects)
				}
				if want := fmt.Sprintf("op_%d", test.effects); strings.Count(stdout, `"operation"`) != 1 || !strings.Contains(stdout, want) {
					t.Fatalf("stdout=%q, want only the answer with %s", stdout, want)
				}
			})
		}
	}
}

// The CLI suggests to retry with --idempotency-key. After that retry the kept
// key is settled, so the next run must be a new request.
func TestHintedRetrySettlesTheKeptKey(t *testing.T) {
	hint := regexp.MustCompile(`--idempotency-key (\S+)`)
	for _, command := range actionCommands() {
		t.Run(command.name, func(t *testing.T) {
			server := startActionServer(t)
			server.dropReply = true
			_, _, stderr := command.run()
			match := hint.FindStringSubmatch(stderr)
			if match == nil {
				t.Fatalf("stderr=%q, want a retry hint", stderr)
			}
			if code, _, stderr := command.run("--idempotency-key", match[1]); code != 0 {
				t.Fatalf("hinted retry: exit=%d stderr=%q", code, stderr)
			}
			if effects := server.seenEffects(); effects != 1 {
				t.Fatalf("the hinted retry had an effect of its own: %d", effects)
			}
			if code, _, stderr := command.run(); code != 0 {
				t.Fatalf("next run: exit=%d stderr=%q", code, stderr)
			}
			if effects := server.seenEffects(); effects != 2 {
				t.Fatalf("effects=%d, want the next run to be a new request", effects)
			}
		})
	}
}

// Without a named deployment the command picks one. A repeat must not pick
// another one because the first request took effect, and must not go back to an
// old one if the first request never arrived.
func TestPickedDeploymentAfterALostReply(t *testing.T) {
	type outcome struct {
		code    int
		targets string // of all requests that took effect
	}
	command := func(run func([]string, io.Writer, io.Writer) int, args ...string) func(...string) (int, string) {
		return func(extra ...string) (int, string) {
			var stdout, stderr bytes.Buffer
			code := run(append(append([]string{}, extra...), args...), &stdout, &stderr)
			return code, stderr.String()
		}
	}
	redeploy, rollback := command(runRedeploy), command(runRollback, "--previous")
	hint := regexp.MustCompile(`--idempotency-key (\S+)`)
	deployLater := func(s *actionServer) { s.addLocked("dpl_later") }
	hinted := func(stderr string) []string { return []string{"--idempotency-key", hint.FindStringSubmatch(stderr)[1]} }
	own := []string{"--idempotency-key", "my-own-key"}

	for _, test := range []struct {
		name               string
		lost               bool                // the request never arrived; otherwise only the reply was lost
		state              string              // of the first operation
		change             func(*actionServer) // between the two runs
		first              []string
		repeat             func(stderr string) []string
		redeploy, rollback outcome
	}{
		{name: "it went through", redeploy: outcome{0, "redeploy dpl_2"}, rollback: outcome{0, "rollback dpl_1"}},
		{name: "it is still queued", state: "QUEUED", redeploy: outcome{0, "redeploy dpl_2"}, rollback: outcome{0, "rollback dpl_1"}},
		{
			name: "it failed", state: "FAILED",
			redeploy: outcome{0, "redeploy dpl_2, redeploy dpl_2"}, rollback: outcome{0, "rollback dpl_1, rollback dpl_1"},
		},
		{name: "it never arrived", lost: true, redeploy: outcome{0, "redeploy dpl_2"}, rollback: outcome{0, "rollback dpl_1"}},
		{
			name: "it went through, then a new deployment", change: deployLater,
			redeploy: outcome{0, "redeploy dpl_2, redeploy dpl_later"}, rollback: outcome{0, "rollback dpl_1, rollback dpl_new_1"},
		},
		{
			name: "it never arrived, then a new deployment", lost: true, change: deployLater,
			redeploy: outcome{0, "redeploy dpl_later"}, rollback: outcome{0, "rollback dpl_2"},
		},
		{name: "hinted key", repeat: hinted, redeploy: outcome{0, "redeploy dpl_2"}, rollback: outcome{0, "rollback dpl_1"}},
		{name: "hinted key, it never arrived, then a new deployment", lost: true, change: deployLater, repeat: hinted, redeploy: outcome{code: 1}, rollback: outcome{code: 1}},
		{
			name: "own key", first: own, repeat: func(string) []string { return own },
			redeploy: outcome{0, "redeploy dpl_2"}, rollback: outcome{0, "rollback dpl_1"},
		},
	} {
		for _, action := range []struct {
			name string
			run  func(...string) (int, string)
			want outcome
		}{{"redeploy", redeploy, test.redeploy}, {"rollback", rollback, test.rollback}} {
			t.Run(action.name+"/"+test.name, func(t *testing.T) {
				server := startActionServer(t)
				server.dropReply, server.loseRequest, server.next = !test.lost, test.lost, test.state
				code, stderr := action.run(test.first...)
				if code != 1 || !strings.Contains(stderr, "outcome is unknown") {
					t.Fatalf("lost reply: exit=%d stderr=%q", code, stderr)
				}
				if test.change != nil {
					server.change(func() { test.change(server) })
				}
				var args []string
				if test.repeat != nil {
					args = test.repeat(stderr)
				}
				if code, stderr = action.run(args...); code != action.want.code {
					t.Fatalf("repeat: exit=%d stderr=%q", code, stderr)
				}
				if targets := server.seenTargets(); targets != action.want.targets {
					t.Fatalf("targets=%q, want %q (stderr=%q)", targets, action.want.targets, stderr)
				}
				// The repeat settled the attempt, so this is a new request that
				// picks its own target.
				before := server.seenEffects()
				if code, stderr = action.run(); code != 0 || server.seenEffects() != before+1 {
					t.Fatalf("next run: exit=%d effects=%d, want %d stderr=%q", code, server.seenEffects(), before+1, stderr)
				}
				if left := journalFiles(t); len(left) != 0 {
					t.Fatalf("files left in the journal: %q", left)
				}
			})
		}
	}

	t.Run("then the same deployment by name", func(t *testing.T) {
		server := startActionServer(t)
		server.dropReply = true
		redeploy()
		if code, stderr := redeploy("--deployment", "dpl_2"); code != 0 || server.seenTargets() != "redeploy dpl_2" {
			t.Fatalf("exit=%d targets=%q stderr=%q", code, server.seenTargets(), stderr)
		}
		// The named run settled the attempt, so the choice is outdated.
		if code, stderr := redeploy(); code != 0 || server.seenTargets() != "redeploy dpl_2, redeploy dpl_new_1" {
			t.Fatalf("exit=%d targets=%q stderr=%q", code, server.seenTargets(), stderr)
		}
	})
	t.Run("own key without a journal", func(t *testing.T) {
		server := startActionServer(t)
		for _, name := range []string{mutationJournalDirEnv, "HOME", "XDG_CACHE_HOME", "LocalAppData"} { // not-a-failure-code
			t.Setenv(name, "")
		}
		if code, stderr := rollback(own...); code != 0 || server.seenTargets() != "rollback dpl_1" {
			t.Fatalf("exit=%d targets=%q stderr=%q", code, server.seenTargets(), stderr)
		}
	})
}

func journalFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(os.Getenv(mutationJournalDirEnv))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// deleteServer holds one resource and can lose a reply.
type deleteServer struct {
	mu          sync.Mutex // guards the fields below
	deleted     bool
	deletes     int
	dropReply   bool
	loseRequest bool
}

func (s *deleteServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	drop := r.Method == http.MethodDelete && s.dropReply
	if s.deleted || !strings.HasSuffix(r.URL.Path, "s/res_1") {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"RESOURCE_NOT_FOUND","message":"not found"}}`)
		return
	}
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, `{"id":"res_1","slug":"web","resource_version":3}`)
		return
	}
	if !s.loseRequest {
		s.deletes++
		s.deleted = true
	}
	s.dropReply, s.loseRequest = false, false
	if drop {
		dropConnection(w)
		return
	}
	_, _ = io.WriteString(w, `{}`)
}

func TestDeleteAfterALostReply(t *testing.T) {
	for _, command := range []struct {
		name string
		run  func([]string, io.Writer, io.Writer) int
	}{{"service", runServiceDelete}, {"environment", runEnvironmentDelete}} {
		start := func(t *testing.T) (*deleteServer, func(args ...string) (int, string, string)) {
			t.Helper()
			backend := &deleteServer{}
			server := httptest.NewServer(backend)
			t.Cleanup(server.Close)
			t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
			t.Setenv(mutationJournalDirEnv, t.TempDir())
			t.Setenv(cliconfig.EnvAPIBase, server.URL)
			t.Setenv(cliconfig.EnvBearerToken, "dev-secret")
			t.Chdir(t.TempDir())
			return backend, func(args ...string) (int, string, string) {
				return runCLICommandTest(t, command.run, "", CLIOptions{Yes: true}, args...)
			}
		}
		want := command.name + " deleted: res_1"

		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/request lost=%t", command.name, lost), func(t *testing.T) {
				backend, run := start(t)
				backend.dropReply, backend.loseRequest = true, lost
				if code, stdout, stderr := run("res_1"); code != 1 || stdout != "" || !strings.Contains(stderr, "outcome is unknown") {
					t.Fatalf("lost reply: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
				}
				if code, stdout, stderr := run("res_1"); code != 0 || !strings.Contains(stdout, want) {
					t.Fatalf("retry: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
				}
				if backend.deletes != 1 {
					t.Fatalf("deletes=%d, want 1", backend.deletes)
				}
				// The retry settled the attempt. From now on it is just gone.
				if code, _, stderr := run("res_1"); code != 1 || !strings.Contains(stderr, "not found") {
					t.Fatalf("third run: exit=%d stderr=%q, want not found", code, stderr)
				}
			})
		}
		t.Run(command.name+"/never existed", func(t *testing.T) {
			backend, run := start(t)
			backend.dropReply = true
			run("res_1")
			if code, _, stderr := run("res_typo"); code != 1 || !strings.Contains(stderr, "not found") {
				t.Fatalf("exit=%d stderr=%q, want not found", code, stderr)
			}
		})
	}

	// Without a journal the delete still works.
	t.Run("environment/no journal directory", func(t *testing.T) {
		backend := &deleteServer{}
		server := httptest.NewServer(backend)
		t.Cleanup(server.Close)
		t.Chdir(t.TempDir())
		t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
		t.Setenv(cliconfig.EnvAPIBase, server.URL)
		t.Setenv(cliconfig.EnvBearerToken, "dev-secret")
		for _, name := range []string{mutationJournalDirEnv, "HOME", "XDG_CACHE_HOME", "LocalAppData"} { // not-a-failure-code
			t.Setenv(name, "")
		}
		if code, stdout, stderr := runCLICommandTest(t, runEnvironmentDelete, "", CLIOptions{Yes: true}, "res_1"); code != 0 {
			t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})
}

// Once a deployment is removed, nothing is active any more. The same command has
// to find it again to learn that the first one worked.
func TestRemoveAfterALostReply(t *testing.T) {
	remove := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runRuntimeAction("remove", args, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	for _, withKey := range []bool{false, true} {
		t.Run(fmt.Sprintf("suggested key=%t", withKey), func(t *testing.T) {
			server := startActionServer(t)
			server.change(func() { server.dropReply = true })
			code, _, stderr := remove()
			if code != 1 || !strings.Contains(stderr, "outcome is unknown") {
				t.Fatalf("lost reply: exit=%d stderr=%q", code, stderr)
			}
			var args []string
			if withKey {
				args = []string{"--idempotency-key", regexp.MustCompile(`--idempotency-key (\S+)`).FindStringSubmatch(stderr)[1]}
			}
			if code, stdout, stderr := remove(args...); code != 0 || !strings.Contains(stdout, "op_1") {
				t.Fatalf("retry: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			if got := server.seenTargets(); got != "remove dpl_2" {
				t.Fatalf("effects = %q, want one removal", got)
			}
			// The retry settled the attempt. There is nothing left to remove.
			if code, _, stderr := remove(); code != 1 || !strings.Contains(stderr, "no active deployment") {
				t.Fatalf("third run: exit=%d stderr=%q", code, stderr)
			}
		})
	}
	t.Run("never requested", func(t *testing.T) {
		server := startActionServer(t)
		server.change(func() { server.setLocked("dpl_2", "removed") }) // by someone else
		if code, _, stderr := remove(); code != 1 || !strings.Contains(stderr, "no active deployment") || server.seenTargets() != "" {
			t.Fatalf("exit=%d effects=%q stderr=%q", code, server.seenTargets(), stderr)
		}
	})
}
