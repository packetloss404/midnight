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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/midnight/midnight/internal/cliconfig"
)

// TestMain keeps pending attempts of the tests out of the user's cache.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "midnight-cli-journal-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Setenv(mutationJournalDirEnv, dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

const submittedVariableValue = "value-that-must-stay-secret"

// repeatableCommand is one command line and the API it talks to.
type repeatableCommand struct {
	name     string
	run      func(stdout, stderr io.Writer) int
	setup    func(t *testing.T, apiBase string)
	method   string
	path     string
	document func(id string) any // answer to the mutation; nil for no content
	// read answers GET requests; current is the id of the resource that
	// exists, or empty. A nil answer is a 404.
	read func(path, current string) any
	// listsFirst marks commands that look for the resource before creating it.
	listsFirst bool
	// stateless marks commands whose result nothing else can undo.
	stateless bool
}

func repeatableCommandNamed(t *testing.T, name string) repeatableCommand {
	t.Helper()
	commands := repeatableCommands()
	index := slices.IndexFunc(commands, func(command repeatableCommand) bool { return command.name == name })
	if index < 0 {
		t.Fatalf("no command named %q", name)
	}
	return commands[index]
}

func repeatableCommands() []repeatableCommand {
	const api = "/api/v1alpha"
	const customDomains = api + "/services/svc_1/environments/env_1/custom-domains"
	withID := func(id string) any { return map[string]any{"id": id} }
	listAt := func(collection string) func(path, current string) any {
		return func(path, current string) any {
			switch {
			case path != collection:
				return nil
			case current == "":
				return []any{}
			default:
				return []any{withID(current)}
			}
		}
	}
	command := func(handler func([]string, io.Writer, io.Writer) int, args ...string) func(io.Writer, io.Writer) int {
		return func(stdout, stderr io.Writer) int { return handler(args, stdout, stderr) }
	}
	initCommand := func(stdout, stderr io.Writer) int {
		execution := NewCLIExecutionContext(strings.NewReader(""), stdout, stderr)
		execution.Options.NoInput = true
		return runInit(
			[]string{"--name", "checkout", "--service-name", "web"},
			&cliOutputWriter{Writer: stdout, execution: execution}, stderr,
		)
	}
	initRead := func(created string) func(path, current string) any {
		return func(path, current string) any {
			existing := map[string]any{
				api + "/projects":     map[string]any{"id": "prj_1", "slug": "checkout"},
				api + "/environments": map[string]any{"id": "env_1", "slug": "production"},
				api + "/services":     map[string]any{"id": "svc_1", "slug": "web"},
			}
			if path != created {
				return []any{existing[path]}
			}
			if current == "" {
				return []any{}
			}
			document := existing[path].(map[string]any)
			document["id"] = current
			return []any{document}
		}
	}
	link := func(string) any {
		return map[string]any{"installation_id": 1, "repository_id": 2, "branch": "main"}
	}
	readLink := func(path, current string) any {
		if current == "" {
			return nil
		}
		return link(current)
	}
	token := func(t *testing.T, apiBase string) {
		t.Setenv(cliconfig.EnvAPIBase, apiBase)
		t.Setenv(cliconfig.EnvBearerToken, "test-token")
	}

	const variables = api + "/services/svc_1/environments/env_1/variables"
	variable := func(id string) any {
		return map[string]any{
			"id": id, "name": "API_TOKEN", "scope": "secret", "version": 1,
			"workspace_id": "wrk_1", "project_id": "prj_1", "environment_id": "env_1", "service_id": "svc_1",
			"length_bucket": "17-64", "value_kind": "literal",
		}
	}
	readVariables := func(_, current string) any {
		if current == "" {
			return []any{}
		}
		return []any{variable(current)}
	}

	return []repeatableCommand{
		{
			name: "up", setup: func(t *testing.T, apiBase string) {
				token(t, apiBase)
				if err := os.WriteFile("main.go", []byte("package main\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			run:    command(runUp, "--detach"),
			method: http.MethodPost, path: api + "/services/svc_1/up",
			document: func(id string) any {
				return map[string]any{
					"deployment_id": id, "operation_id": "op_" + id,
					"operation": map[string]any{"id": "op_" + id, "state": "QUEUED"},
				}
			},
			read: func(path, current string) any {
				if path != api+"/services/svc_1/deployments" {
					return nil
				}
				deployment := map[string]any{"id": "dpl_other", "environment_id": "env_1", "runtime_desired_state": "running"}
				if current != "" {
					deployment["id"] = current
				}
				return map[string]any{"items": []any{deployment}}
			},
		},
		{
			name: "variable set", setup: setVariableHumanSession,
			run: command(runVariableSet, "--environment-id", "env_1", "--service-id", "svc_1",
				"--value", submittedVariableValue, "API_TOKEN"),
			method: http.MethodPost, path: variables, document: variable, read: readVariables,
		},
		{
			name: "variable set with recovery credentials", setup: setVariableOperatorRecovery,
			run: command(runVariableSet, "--project-id", "prj_1", "--environment-id", "env_1", "--service-id", "svc_1",
				"--value", submittedVariableValue, "API_TOKEN"),
			method: http.MethodPost, path: api + "/variables", document: variable, read: readVariables,
		},
		{
			name: "environment create", setup: token,
			run:    command(runEnvironmentCreate, "--project-id", "prj_1", "staging"),
			method: http.MethodPost, path: api + "/environments", document: withID, read: listAt(api + "/environments"),
		},
		{
			name: "service create", setup: token,
			run:    command(runServiceCreate, "--project-id", "prj_1", "web"),
			method: http.MethodPost, path: api + "/services", document: withID, read: listAt(api + "/services"),
		},
		{
			name: "init environment", setup: token, run: initCommand, listsFirst: true,
			method: http.MethodPost, path: api + "/environments", document: withID, read: initRead(api + "/environments"),
		},
		{
			name: "init service", setup: token, run: initCommand, listsFirst: true,
			method: http.MethodPost, path: api + "/services", document: withID, read: initRead(api + "/services"),
		},
		{
			name: "volume create", setup: token,
			run: command(runVolume, "create", "--project-id", "prj_1", "--environment-id", "env_1",
				"--service-id", "svc_1", "--name", "data", "--mount-path", "/data"),
			method: http.MethodPost, path: api + "/volumes", document: withID, read: listAt(api + "/volumes"),
		},
		{
			name: "volume policy create", setup: token,
			run:    command(runVolume, "policy", "create", "vol_1"),
			method: http.MethodPost, path: api + "/volumes/vol_1/backup-policies",
			document: withID, read: listAt(api + "/volumes/vol_1/backup-policies"),
		},
		{
			name: "tcp-proxy create", setup: token,
			run: command(runTCPProxy, "create", "--project-id", "prj_1", "--environment-id", "env_1",
				"--service-id", "svc_1", "--target-port", "5432"),
			method: http.MethodPost, path: api + "/tcp-proxies", document: withID,
			read: func(path, current string) any {
				id := strings.TrimPrefix(path, api+"/tcp-proxies/")
				return map[string]any{"id": id, "desired_enabled": id == current}
			},
		},
		{
			name: "monitor create", setup: token,
			run: command(runMonitor, "create", "--project-id", "prj_1", "--environment-id", "env_1",
				"--service-id", "svc_1", "--name", "cpu"),
			method: http.MethodPost, path: api + "/monitors", document: withID, read: listAt(api + "/monitors"),
		},
		{
			name: "domain custom add", setup: setServiceConfigHumanSession,
			run:    command(runDomain, "custom", "add", "app.example.test"),
			method: http.MethodPost, path: customDomains, document: withID, read: listAt(customDomains),
		},
		{
			name: "domain custom verify", setup: setServiceConfigHumanSession, stateless: true,
			run:    command(runDomain, "custom", "verify", "--expected-version", "1", "dom_1"),
			method: http.MethodPost, path: customDomains + "/dom_1/verify", document: withID,
		},
		{
			name: "domain add with recovery credentials", setup: setVariableOperatorRecovery,
			run:    command(runDomain, "add", "app.example.test"),
			method: http.MethodPost, path: api + "/domains", document: withID, read: listAt(api + "/domains"),
		},
		{
			name: "domain delete with recovery credentials", setup: setVariableOperatorRecovery,
			run:    command(runDomain, "delete", "res_0"),
			method: http.MethodDelete, path: api + "/domains/res_0", read: listAt(api + "/domains"),
		},
		{
			name: "service github link", setup: setGitHubSourceHumanSession,
			run: command(runServiceGitHub, "link", "--installation-id", "1", "--repository-id", "2",
				"--branch", "main", "svc_1"),
			method: http.MethodPut, path: api + "/services/svc_1/github", document: link, read: readLink,
		},
		{
			name: "service github unlink", setup: setGitHubSourceHumanSession,
			run:    command(runServiceGitHub, "unlink", "svc_1"),
			method: http.MethodDelete, path: api + "/services/svc_1/github", read: readLink,
		},
	}
}

// replayingServer answers a key it has seen with the first result, as the
// control plane does for 24 hours.
type replayingServer struct {
	command repeatableCommand

	mu          sync.Mutex // guards the fields below
	stored      map[string]string
	keys        []string
	current     string
	effects     int
	respondNext func(http.ResponseWriter) // replaces the next answer
	loseRequest bool                      // the next request has no effect
}

func startReplayingServer(t *testing.T, command repeatableCommand) *replayingServer {
	t.Helper()
	backend := &replayingServer{command: command, stored: map[string]string{}}
	server := httptest.NewServer(backend)
	t.Cleanup(server.Close)
	t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	t.Chdir(t.TempDir())
	command.setup(t, server.URL)
	if !command.listsFirst {
		writeTestProjectLink(t, server.URL)
	}
	backend.changeState()
	return backend
}

func (s *replayingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		var document any
		if s.command.read != nil {
			document = s.command.read(r.URL.Path, s.current)
		}
		if document == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"RESOURCE_NOT_FOUND","message":"not found"}}`)
			return
		}
		_ = json.NewEncoder(w).Encode(document)
		return
	}
	if r.Method != s.command.method || r.URL.Path != s.command.path {
		http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusTeapot)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	s.keys = append(s.keys, key)
	respond := s.respondNext
	s.respondNext = nil
	if s.loseRequest {
		s.loseRequest = false
		respond(w)
		return
	}
	id, seen := s.stored[key]
	if !seen {
		s.effects++
		id = fmt.Sprintf("res_%d", s.effects)
		s.stored[key] = id
		s.current = id
		if r.Method == http.MethodDelete {
			s.current = ""
		}
	}
	if respond != nil {
		respond(w)
		return
	}
	if s.command.document == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	_ = json.NewEncoder(w).Encode(s.command.document(id))
}

// changeState undoes the command, as its opposite or the console would.
func (s *replayingServer) changeState() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = ""
	if s.command.method == http.MethodDelete {
		s.current = "res_0"
	}
}

// failNext replaces the next answer. The request has its effect unless lost.
func (s *replayingServer) failNext(respond func(http.ResponseWriter), lost bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.respondNext, s.loseRequest = respond, lost
}

// seen returns the keys received so far and how many requests had an effect.
func (s *replayingServer) seen() ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.keys), s.effects
}

func dropConnection(w http.ResponseWriter) {
	if connection, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = connection.Close()
	}
}

func (s *replayingServer) mustRun(t *testing.T, wantCode int) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := s.command.run(&stdout, &stderr); code != wantCode {
		t.Fatalf("exit=%d, want %d; stdout=%q stderr=%q", code, wantCode, stdout.String(), stderr.String())
	}
	return stderr.String()
}

func TestRepeatedMutationsTakeEffectAgain(t *testing.T) {
	for _, command := range repeatableCommands() {
		t.Run(command.name, func(t *testing.T) {
			server := startReplayingServer(t, command)
			server.mustRun(t, 0)
			server.changeState()
			server.mustRun(t, 0)
			if keys, effects := server.seen(); effects != 2 {
				t.Fatalf("the repeated command changed nothing; keys=%q", keys)
			}
		})
	}
}

func TestRepeatableMutationRetriesReuseTheirKey(t *testing.T) {
	for _, command := range repeatableCommands() {
		t.Run(command.name, func(t *testing.T) {
			server := startReplayingServer(t, command)
			server.failNext(dropConnection, command.listsFirst)
			if stderr := server.mustRun(t, 1); !strings.Contains(stderr, "outcome is unknown") {
				t.Fatalf("stderr=%q, want retry guidance", stderr)
			}
			server.mustRun(t, 0)
			keys, effects := server.seen()
			if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
				t.Fatalf("keys=%q, want the retry to reuse the first key", keys)
			}
			if effects != 1 {
				t.Fatalf("effects=%d, want 1", effects)
			}
		})
	}
}

// A retained key can be older than another change. The stored answer then
// describes a state that is gone, so the command has to be sent again.
func TestRetainedKeyIsNotReplayedAfterTheStateChanged(t *testing.T) {
	for _, command := range repeatableCommands() {
		if command.stateless {
			continue
		}
		t.Run(command.name, func(t *testing.T) {
			server := startReplayingServer(t, command)
			server.failNext(dropConnection, false)
			server.mustRun(t, 1)
			server.changeState()
			server.mustRun(t, 0)
			if keys, effects := server.seen(); effects != 2 {
				t.Fatalf("the command reported an outdated result; keys=%q", keys)
			}
		})
	}
}

func TestRepeatableMutationKeepsItsKeyOnlyWhileTheOutcomeIsUnknown(t *testing.T) {
	respond := func(status int, body string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	for _, test := range []struct {
		name    string
		respond func(http.ResponseWriter)
		reused  bool
	}{
		{"proxy error", respond(http.StatusBadGateway, "Bad Gateway"), true},
		{"request in progress", respond(http.StatusConflict, `{"error":{"code":"IDEMPOTENCY_REQUEST_IN_PROGRESS","message":"busy"}}`), true},
		{"refusal", respond(http.StatusConflict, `{"error":{"code":"RESOURCE_CONFLICT","message":"slug is taken"}}`), false},
		{"server error", respond(http.StatusInternalServerError, `{"error":{"code":"INTERNAL_ERROR","message":"failed"}}`), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := startReplayingServer(t, repeatableCommandNamed(t, "service create"))
			server.failNext(test.respond, true)
			server.mustRun(t, 1)
			server.mustRun(t, 0)
			keys, _ := server.seen()
			if reused := keys[0] == keys[1]; reused != test.reused {
				t.Fatalf("keys=%q, reused=%t, want %t", keys, reused, test.reused)
			}
		})
	}
}

func TestRetainedKeyResultStandsWhenItCannotBeChecked(t *testing.T) {
	for _, name := range []string{"service create", "variable set", "up"} {
		t.Run(name, func(t *testing.T) {
			command := repeatableCommandNamed(t, name)
			command.read = nil
			server := startReplayingServer(t, command)
			server.failNext(dropConnection, false)
			server.mustRun(t, 1)
			if stderr := server.mustRun(t, 0); !strings.Contains(stderr, "could not check") {
				t.Fatalf("stderr=%q, want a note about the missing check", stderr)
			}
			if _, effects := server.seen(); effects != 1 {
				t.Fatalf("effects=%d, want 1", effects)
			}
		})
	}
}

// A stopped deployment is still the newest one, so its age alone does not show
// that the kept result is outdated.
func TestRetainedUpKeyIsNotReplayedAfterTheDeploymentStopped(t *testing.T) {
	for _, state := range []string{"stopped", "removed"} {
		t.Run(state, func(t *testing.T) {
			command := repeatableCommandNamed(t, "up")
			command.read = func(_, current string) any {
				return map[string]any{"items": []any{map[string]any{
					"id": current, "environment_id": "env_1", "runtime_desired_state": state,
				}}}
			}
			server := startReplayingServer(t, command)
			server.failNext(dropConnection, false)
			server.mustRun(t, 1)
			server.mustRun(t, 0)
			if keys, effects := server.seen(); effects != 2 {
				t.Fatalf("up reported a deployment that no longer runs; keys=%q", keys)
			}
		})
	}
}

func TestVariableSetNeitherStoresNorPrintsItsValue(t *testing.T) {
	echo := func(w http.ResponseWriter) {
		http.Error(w, "upstream failed for "+submittedVariableValue, http.StatusBadGateway)
	}
	for _, name := range []string{"variable set", "variable set with recovery credentials"} {
		for failure, respond := range map[string]func(http.ResponseWriter){"lost response": dropConnection, "echoed value": echo} {
			t.Run(name+"/"+failure, func(t *testing.T) {
				server := startReplayingServer(t, repeatableCommandNamed(t, name))
				server.failNext(respond, false)
				var stdout, stderr bytes.Buffer
				if code := server.command.run(&stdout, &stderr); code != 1 {
					t.Fatalf("exit=%d stderr=%q", code, stderr.String())
				}
				if output := stdout.String() + stderr.String(); strings.Contains(output, submittedVariableValue) {
					t.Fatalf("output contains the value: %q", output)
				}
				journal := os.Getenv(mutationJournalDirEnv)
				records, err := os.ReadDir(journal)
				if err != nil || len(records) == 0 {
					t.Fatalf("records=%v err=%v, want the pending attempt", records, err)
				}
				for _, record := range records {
					content, err := os.ReadFile(filepath.Join(journal, record.Name()))
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(record.Name()+string(content), submittedVariableValue) {
						t.Fatalf("record %s contains the value", record.Name())
					}
					keys, _ := server.seen()
					if got := strings.TrimSpace(string(content)); got != keys[0] {
						t.Fatalf("record content=%q, want only the key %q", got, keys[0])
					}
				}
			})
		}
	}
}
