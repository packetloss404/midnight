// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package mcp

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/xid"

	platformauth "github.com/midnight/midnight/internal/auth"
)

// session is the per-connection state the MCP server keeps. A session
// is established on the first authenticated HTTP request and is keyed
// by its xid (sortable, ULID-equivalent for our purposes — 12 bytes,
// monotonically increasing, base32 encoded).
//
// AllowMutations is set from the X-Midnight-Allow-Mutations header on
// `initialize` (or from initialize.params._meta.allow_mutations) and
// applies for the lifetime of the connection. Requests on one session
// can run concurrently, so the mutable fields are guarded by mu.
type session struct {
	ID string
	// principal is the rate-limit key of the credential that created
	// the session. Immutable after creation.
	principal string

	mu             sync.Mutex
	allowMutations bool
	// initialized flips to true after `initialize` succeeds. tools/call
	// and other surface methods refuse to run before initialize.
	initialized bool

	// lastSeen is guarded by the owning sessionStore's mutex.
	lastSeen time.Time
}

func (s *session) AllowMutations() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.allowMutations
}

func (s *session) grantMutations() {
	s.mu.Lock()
	s.allowMutations = true
	s.mu.Unlock()
}

func (s *session) Initialized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.initialized
}

func (s *session) markInitialized() {
	s.mu.Lock()
	s.initialized = true
	s.mu.Unlock()
}

// Session store bounds. Every request without an Mcp-Session-Id mints a
// session, so the store must not grow with request count.
const (
	DefaultMaxSessions    = 1024
	DefaultSessionIdleTTL = 30 * time.Minute
)

// sessionStore caches per-connection sessions. The MCP wire keys
// sessions by the Mcp-Session-Id response header (echoed by the
// client on subsequent requests); we use a fresh xid per inbound
// request that has no session id. Sessions idle longer than idleTTL
// expire, and when the store is full the least recently used session
// is evicted.
type sessionStore struct {
	mu       sync.Mutex
	sessions map[string]*session
	max      int
	idleTTL  time.Duration
	now      func() time.Time
}

func newSessionStore(now func() time.Time) *sessionStore {
	if now == nil {
		now = time.Now
	}
	return &sessionStore{
		sessions: map[string]*session{},
		max:      DefaultMaxSessions,
		idleTTL:  DefaultSessionIdleTTL,
		now:      now,
	}
}

// get returns the session for id, or nil when unknown or expired.
func (s *sessionStore) get(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[id]
	if sess == nil {
		return nil
	}
	now := s.now()
	if now.Sub(sess.lastSeen) > s.idleTTL {
		delete(s.sessions, id)
		return nil
	}
	sess.lastSeen = now
	return sess
}

// create installs a new session for principal and returns it, evicting
// expired sessions and, if still full, the least recently used one.
func (s *sessionStore) create(principal string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, sess := range s.sessions {
		if now.Sub(sess.lastSeen) > s.idleTTL {
			delete(s.sessions, id)
		}
	}
	for len(s.sessions) >= s.max {
		var oldest *session
		for _, sess := range s.sessions {
			if oldest == nil || sess.lastSeen.Before(oldest.lastSeen) {
				oldest = sess
			}
		}
		delete(s.sessions, oldest.ID)
	}
	sess := &session{ID: xid.New().String(), principal: principal, lastSeen: now}
	s.sessions[sess.ID] = sess
	return sess
}

// drop removes a session (e.g. on close).
func (s *sessionStore) drop(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *sessionStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// principalKey derives the rate-limit key for a request's credential.
// The token itself is never stored; only a digest of it.
func principalKey(token string) string {
	if token == "" {
		return "anonymous"
	}
	sum := sha256.Sum256([]byte(token))
	return "bearer:" + hex.EncodeToString(sum[:8])
}

// authResult is the parsed Authorization headers off one request.
// Token is the bearer token. ProjectAccessToken is the optional
// Project-Access-Token header forwarded straight through (the
// authorizer chain in the API layer interprets it).
type authResult struct {
	Token              string
	ProjectAccessToken string
	AllowMutations     bool
}

// extractAuth parses the bearer + project-scope headers off r. The
// caller is responsible for comparing Token against the configured
// operator token (via [authorize]).
func extractAuth(r *http.Request) authResult {
	out := authResult{}
	if values := r.Header.Values("Authorization"); len(values) == 1 {
		fields := strings.Fields(values[0])
		if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
			out.Token = strings.TrimSpace(fields[1])
		}
	}
	out.ProjectAccessToken = strings.TrimSpace(r.Header.Get("Project-Access-Token"))
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Midnight-Allow-Mutations")), "true") {
		out.AllowMutations = true
	}
	return out
}

// authorize compares the request's bearer against the configured
// operator token. An empty configured token disables auth entirely
// (the developer / test default — matches optionalBearerTokenMiddleware
// in internal/api/router.go).
func authorize(configured, received string) bool {
	configured = strings.TrimSpace(configured)
	if platformauth.ValidateOperatorRecoveryToken(configured) != nil {
		return false
	}
	if configured == "" {
		return true
	}
	if received == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(configured), []byte(received)) == 1
}
