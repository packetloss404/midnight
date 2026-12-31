// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/midnight/midnight/internal/api"
	"github.com/midnight/midnight/internal/automationtoken"
	"github.com/midnight/midnight/internal/bootstrap"
	"github.com/midnight/midnight/internal/cliconfig"
	"github.com/midnight/midnight/internal/idempotency"
	"github.com/midnight/midnight/internal/identity"
	"github.com/midnight/midnight/internal/secrets"
)

// The tests in this file run CLI commands against the router that the server
// uses, so a command that leaves out something its route requires fails here.
// Fake servers in the other tests accept whatever the CLI sends.

const (
	routerTestVersion       = 3 // current version of every resource
	routerTestOperatorToken = "operator-recovery-token"
)

// routerBackend stands in for the PostgreSQL coordinators behind the router.
// It holds one resource, whichever the command addresses, and like them it
// refuses a change that names another version, or a key that was used for a
// different request.
type routerBackend struct {
	api.TenantVariableCoordinator
	api.TenantGeneratedDomainCoordinator
	api.TenantCustomDomainCoordinator
	api.IdentityInvitationMutationCoordinator
	api.AutomationTokenMutationCoordinator

	version   int64
	revokedAt *time.Time
	changes   int
	keys      map[idempotency.Key]string
}

func (b *routerBackend) change(expected int64, result any) (api.TenantMutationResult, error) {
	if expected != b.version {
		return api.TenantMutationResult{Response: idempotency.StoredResponse{StatusCode: http.StatusPreconditionFailed}}, nil
	}
	b.changes++
	b.version++
	if result == nil {
		return api.TenantMutationResult{Response: idempotency.StoredResponse{StatusCode: http.StatusNoContent}}, nil
	}
	body, err := json.Marshal(result)
	return api.TenantMutationResult{Response: idempotency.StoredResponse{StatusCode: http.StatusOK, Body: body}}, err
}

func (b *routerBackend) revoke(expected int64, key idempotency.Key, fingerprint idempotency.RequestFingerprint) (api.TenantMutationResult, error) {
	if used, ok := b.keys[key]; ok && used != fingerprint.BodySHA256 {
		return api.TenantMutationResult{}, idempotency.ErrKeyReusedDifferentBody
	}
	b.keys = map[idempotency.Key]string{key: fingerprint.BodySHA256}
	result, err := b.change(expected, nil)
	if result.Response.StatusCode == http.StatusNoContent {
		now := time.Now().UTC()
		b.revokedAt = &now
	}
	return result, err
}

func (b *routerBackend) UpdateVariable(_ context.Context, request api.TenantVariableUpdateRequest) (api.TenantMutationResult, error) {
	return b.change(int64(request.ExpectedVersion), secrets.VariableMeta{
		ID: request.VariableID, Name: "TOKEN", Scope: secrets.ScopeSecret, Workspace: "wrk_1", Project: "prj_1",
		Environment: request.EnvironmentID, Service: request.ServiceID,
		Version: request.ExpectedVersion + 1, LengthBucket: "1-16", ValueKind: request.ValueKind,
	})
}

func (b *routerBackend) DeleteVariable(_ context.Context, request api.TenantVariableDeleteRequest) (api.TenantMutationResult, error) {
	return b.change(int64(request.ExpectedVersion), nil)
}

func (b *routerBackend) UpdateEnvironment(_ context.Context, request api.TenantEnvironmentUpdateRequest) (api.TenantMutationResult, error) {
	return b.change(request.Update.ExpectedVersion, map[string]any{
		"id": request.EnvironmentID, "project_id": "prj_1", "slug": "staging", "name": *request.Update.Name,
		"tier": "staging", "resource_version": request.Update.ExpectedVersion + 1,
	})
}

func (b *routerBackend) DeleteGeneratedDomain(_ context.Context, request api.TenantGeneratedDomainDeleteRequest) (api.TenantMutationResult, error) {
	return b.change(request.ExpectedVersion, nil)
}

func (b *routerBackend) DeleteCustomDomain(_ context.Context, request api.TenantCustomDomainDeleteRequest) (api.TenantMutationResult, error) {
	return b.change(request.ExpectedVersion, nil)
}

func (b *routerBackend) RevokeAutomationToken(_ context.Context, request api.AutomationTokenRevokeMutationRequest) (api.TenantMutationResult, error) {
	return b.revoke(request.ExpectedVersion, request.Key, request.Fingerprint)
}

func (b *routerBackend) RevokeIdentityInvitation(_ context.Context, request api.IdentityInvitationRevokeMutationRequest) (api.TenantMutationResult, error) {
	return b.revoke(request.ExpectedVersion, request.Key, request.Fingerprint)
}

type routerTokenCatalog struct {
	api.AutomationTokenCatalog
	backend *routerBackend
}

func (c routerTokenCatalog) Get(_ context.Context, workspaceID, projectID, tokenID string) (automationtoken.Token, error) {
	return automationtoken.Token{
		ID: tokenID, WorkspaceID: workspaceID, ProjectID: projectID,
		RevokedAt: c.backend.revokedAt, ResourceVersion: c.backend.version,
	}, nil
}

type routerInvitationCatalog struct {
	api.IdentityInvitationCatalog
	backend *routerBackend
}

func (c routerInvitationCatalog) Get(_ context.Context, request identity.GetInvitationRequest) (identity.Invitation, error) {
	return identity.Invitation{
		ID: request.InvitationID, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID,
		RevokedAt: c.backend.revokedAt, ResourceVersion: c.backend.version,
	}, nil
}

// routerIdentity is a signed-in workspace administrator.
type routerIdentity struct {
	sessions *identity.Manager
	access   *identity.MemoryAccessStore
	token    string
}

func newRouterIdentity(t *testing.T) routerIdentity {
	t.Helper()
	const password = "correct horse battery staple"
	hash, err := bootstrap.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	store, access := identity.NewMemoryAuthority(identity.UserRecord{
		ID: "usr_1", Email: "admin@example.com", PasswordHash: hash, SessionGeneration: 1,
	})
	accepted := time.Now().UTC()
	access.SeedWorkspace(identity.Workspace{ID: "wrk_1"}, identity.WorkspaceMember{
		WorkspaceID: "wrk_1", User: identity.User{ID: "usr_1"}, Role: identity.WorkspaceRoleAdmin, AcceptedAt: &accepted,
	})
	access.SeedProject("prj_1", "wrk_1")
	access.SeedEnvironment("env_1", "prj_1", false)
	sessions, err := identity.NewManager(identity.ManagerConfig{
		Store: store, MACKey: []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		t.Fatal(err)
	}
	login, err := sessions.Login(t.Context(), identity.LoginRequest{Email: "admin@example.com", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	return routerIdentity{sessions: sessions, access: access, token: login.AccessToken}
}

type routerFixture struct {
	backend      *routerBackend
	environments *api.MemoryEnvironmentStore
	variables    *secrets.Vault
	variableID   string
	// afterRead runs once a GET has been answered, to model a concurrent edit.
	afterRead func()
	// answer replaces the router, to model a server with other answers.
	answer http.HandlerFunc
}

// startRouter serves the real router and signs the CLI in to it, as the user
// or with the operator recovery token.
func startRouter(t *testing.T, user routerIdentity, operator bool) *routerFixture {
	t.Helper()
	provider, err := secrets.NewMemoryKeyProvider([]byte("0123456789abcdef0123456789abcdef"), 1)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &routerFixture{
		backend:      &routerBackend{version: routerTestVersion},
		environments: api.NewMemoryEnvironmentStore(nil),
		variables:    secrets.NewVault(provider, nil),
	}
	resources := api.NewMemoryResourceStore()
	if _, err := resources.CreateProject(t.Context(), api.Project{ID: "prj_1", WorkspaceID: "wrk_1", Slug: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.environments.CreateEnvironment(t.Context(), api.Environment{
		ID: "env_1", ProjectID: "prj_1", Slug: "staging", Name: "Staging", Tier: "staging",
	}); err != nil {
		t.Fatal(err)
	}
	input := secrets.VariableInput{
		Name: "TOKEN", Workspace: "wrk_1", Project: "prj_1", Environment: "env_1", Service: "svc_1",
		Scope: secrets.ScopeSecret, Plaintext: []byte("first"), ValueKind: "literal",
	}
	variable, err := fixture.variables.Create(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	fixture.variableID = string(variable.Meta().ID)
	for version := 1; version < routerTestVersion; version++ {
		fixture.editEnvironment(t)
		if _, err := fixture.variables.Update(t.Context(), variable.Meta().ID, version, input); err != nil {
			t.Fatal(err)
		}
	}

	router := api.NewRouterWithDataStack(api.DataStack{
		ProjectStore: resources, ServiceStore: resources, EnvironmentStore: fixture.environments,
		VariableStore: fixture.variables, APIBearerToken: routerTestOperatorToken, ProductionAuthRequired: true,
		IdentitySessions: user.sessions, IdentityAccess: user.access,
		TenantVariables: fixture.backend, TenantEnvironmentUpdates: fixture.backend,
		TenantGeneratedDomains: fixture.backend, TenantCustomDomains: fixture.backend,
		AutomationTokenCatalog: routerTokenCatalog{backend: fixture.backend}, AutomationTokenMutations: fixture.backend,
		IdentityInvitationCatalog: routerInvitationCatalog{backend: fixture.backend}, IdentityInvitationMutations: fixture.backend,
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fixture.answer != nil {
			fixture.answer(w, r)
			return
		}
		router.ServeHTTP(w, r)
		if r.Method == http.MethodGet && fixture.afterRead != nil {
			fixture.afterRead()
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("MIDNIGHT_CONFIG_HOME", t.TempDir())
	t.Setenv(mutationJournalDirEnv, t.TempDir())
	for _, name := range []string{cliconfig.EnvAPIBase, cliconfig.EnvBaseURL, cliconfig.EnvBearerToken, cliconfig.EnvAPIToken} {
		t.Setenv(name, "")
	}
	workdir := t.TempDir()
	t.Chdir(workdir)
	if err := cliconfig.SaveProjectLink(workdir, cliconfig.ProjectLink{
		APIBase: server.URL, ProjectID: "prj_1", EnvironmentID: "env_1", ServiceID: "svc_1",
	}); err != nil {
		t.Fatal(err)
	}
	if operator {
		err = cliconfig.SetToken(server.URL, routerTestOperatorToken)
	} else {
		err = cliconfig.SetHumanSession(server.URL, cliconfig.HumanSessionCredential{Token: user.token})
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(cliconfig.EnvAPIBase, server.URL)
	return fixture
}

func (f *routerFixture) editEnvironment(t *testing.T) {
	t.Helper()
	environment, err := f.environments.GetEnvironment(context.Background(), "env_1")
	if err == nil {
		_, err = f.environments.UpdateEnvironment(context.Background(), environment)
	}
	if err != nil {
		t.Error(err)
	}
}

func (f *routerFixture) backendChanged(*testing.T) bool { return f.backend.changes > 0 }

func (f *routerFixture) environmentDeleted(t *testing.T) bool {
	t.Helper()
	_, err := f.environments.GetEnvironment(t.Context(), "env_1")
	if err != nil && !errors.Is(err, api.ErrResourceNotFound) {
		t.Fatal(err)
	}
	return err != nil
}

func (f *routerFixture) variableChanged(t *testing.T) bool {
	t.Helper()
	variable, err := f.variables.Get(t.Context(), secrets.VariableID(f.variableID))
	if errors.Is(err, secrets.ErrVariableNotFound) {
		return true
	}
	if err != nil {
		t.Fatal(err)
	}
	return variable.Meta().Version != routerTestVersion
}

func TestConditionalCommandsMeetTheRouterContract(t *testing.T) {
	user := newRouterIdentity(t)
	const operatorScope = " --workspace-id wrk_1 --project-id prj_1 --environment-id env_1 --service-id svc_1 "
	for _, tt := range []struct {
		name     string
		operator bool
		// command contains VARIABLE for the variable's ID. VERSION marks a
		// command that takes the version from the user; the others read it.
		command string
		changed func(*routerFixture, *testing.T) bool
		edit    func(*routerFixture, *testing.T)
		stale   string
	}{
		{
			name:    "variable update",
			command: "variable update --service-id svc_1 --environment-id env_1 --expected-version VERSION --value rotated VARIABLE",
			changed: (*routerFixture).backendChanged,
			stale:   "the variable is not at version 2, so nothing was updated",
		},
		{
			name:    "variable delete",
			command: "variable delete --service-id svc_1 --environment-id env_1 --expected-version VERSION VARIABLE",
			changed: (*routerFixture).backendChanged,
			stale:   "the variable is not at version 2, so nothing was deleted",
		},
		{
			name: "variable update as operator", operator: true,
			command: "variable update" + operatorScope + "--scope secret --expected-version VERSION --value rotated VARIABLE",
			changed: (*routerFixture).variableChanged,
			stale:   "the variable is not at version 2, so nothing was updated",
		},
		{
			name: "variable delete as operator", operator: true,
			command: "variable delete" + operatorScope + "--expected-version VERSION VARIABLE",
			changed: (*routerFixture).variableChanged,
			stale:   "the variable is not at version 2, so nothing was deleted",
		},
		{
			name:    "environment update",
			command: "environment update --expected-version VERSION --name Next env_1",
			changed: (*routerFixture).backendChanged,
			stale:   "the environment is not at version 2, so nothing was updated",
		},
		{
			name: "environment delete as operator", operator: true,
			command: "environment delete --yes env_1",
			changed: (*routerFixture).environmentDeleted,
			edit:    (*routerFixture).editEnvironment,
			stale:   "the environment changed after it was read, so nothing was deleted",
		},
		{
			name:    "domain delete",
			command: "domain delete --expected-version VERSION dom_1",
			changed: (*routerFixture).backendChanged,
			stale:   "the domain is not at version 2, so nothing was deleted",
		},
		{
			name:    "domain custom delete",
			command: "domain custom delete --expected-version VERSION dom_1",
			changed: (*routerFixture).backendChanged,
			stale:   "the domain is not at version 2, so nothing was deleted",
		},
		{
			name:    "token revoke",
			command: "token revoke --project-id prj_1 --token-id tok_1",
			changed: (*routerFixture).backendChanged,
			edit:    func(f *routerFixture, _ *testing.T) { f.backend.version++ },
			stale:   "the token changed after it was read, so nothing was revoked",
		},
		{
			name:    "invitation revoke",
			command: "invitation revoke --workspace-id wrk_1 --project-id prj_1 --idempotency-key revoke-1 inv_1",
			changed: (*routerFixture).backendChanged,
			edit:    func(f *routerFixture, _ *testing.T) { f.backend.version++ },
			stale:   "the invitation changed after it was read, so nothing was revoked",
		},
	} {
		run := func(t *testing.T, fixture *routerFixture, version int) (int, string) {
			t.Helper()
			command := strings.NewReplacer("VERSION", strconv.Itoa(version), "VARIABLE", fixture.variableID).Replace(tt.command)
			code, _, stderr := executeCLITest(t, strings.Fields(command)...)
			return code, stderr
		}
		t.Run(tt.name, func(t *testing.T) {
			fixture := startRouter(t, user, tt.operator)
			if code, stderr := run(t, fixture, routerTestVersion); code != 0 {
				t.Fatalf("exit code = %d, stderr = %q", code, stderr)
			}
			if !tt.changed(fixture, t) {
				t.Fatal("the command reported success, but nothing changed")
			}
		})
		t.Run(tt.name+" at a stale version", func(t *testing.T) {
			fixture := startRouter(t, user, tt.operator)
			if edit := tt.edit; edit != nil {
				fixture.afterRead = func() {
					fixture.afterRead = nil
					edit(fixture, t)
				}
			}
			code, stderr := run(t, fixture, routerTestVersion-1)
			if code != 1 || !strings.Contains(stderr, tt.stale) || !strings.Contains(stderr, "412") {
				t.Fatalf("exit code = %d, stderr = %q, want %q", code, stderr, tt.stale)
			}
			if strings.Contains(stderr, "rotated") {
				t.Fatalf("stderr shows the submitted value: %q", stderr)
			}
			if tt.edit == nil && tt.changed(fixture, t) || tt.edit != nil && fixture.backend.changes > 0 {
				t.Fatal("a stale version changed the resource")
			}
		})
	}
}

// A revoked token or invitation has a newer version than the one the first
// request named. Sending that version with the first key would be refused as a
// different request.
func TestRevokeCanBeRepeatedWithTheSameKey(t *testing.T) {
	user := newRouterIdentity(t)
	for name, command := range map[string]string{
		"token":      "token revoke --project-id prj_1 --idempotency-key revoke-1 --token-id tok_1",
		"invitation": "invitation revoke --workspace-id wrk_1 --idempotency-key revoke-1 inv_1",
	} {
		t.Run(name, func(t *testing.T) {
			fixture := startRouter(t, user, false)
			for range 2 {
				code, stdout, stderr := executeCLITest(t, strings.Fields(command)...)
				if code != 0 || !strings.Contains(stdout, "Revoked") {
					t.Fatalf("exit code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
				}
			}
			if fixture.backend.changes != 1 {
				t.Fatalf("changes = %d, want 1", fixture.backend.changes)
			}
		})
	}
}
