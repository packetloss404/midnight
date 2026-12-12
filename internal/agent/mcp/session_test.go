// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

func toolCallFrame(id int) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": "list_projects", "arguments": map[string]any{}},
	}
}

// TestRateLimitSurvivesFreshSessions replays the review probe: a client
// that sends [initialize, tools/call...] with no session id gets a new
// session per request. The budget must still hold across them.
func TestRateLimitSurvivesFreshSessions(t *testing.T) {
	h := newHarness(t, Options{RateLimitPerMinute: 3})
	succeeded := 0
	for i := 0; i < 10; i++ {
		batch := []any{
			map[string]any{"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": map[string]any{
				"protocolVersion": "2025-06-18", "clientInfo": map[string]string{"name": "t", "version": "0"},
			}},
			toolCallFrame(1), toolCallFrame(2), toolCallFrame(3),
		}
		var out []rpcResponse
		resp := h.post(t, "", batch, &out)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d", resp.StatusCode)
		}
		for _, r := range out {
			if r.Error == nil && r.Result != nil {
				succeeded++
			}
		}
	}
	// 10 initialize results + at most 3 tool calls.
	if succeeded != 13 {
		t.Fatalf("%d frames succeeded; want 10 initialize + 3 tool calls", succeeded)
	}
}

func TestUnknownSessionIDIs404(t *testing.T) {
	h := newHarness(t, Options{})
	resp := h.post(t, "does-not-exist", toolCallFrame(1), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestDeleteEndsSession(t *testing.T) {
	h := newHarness(t, Options{})
	sid := h.initialize(t, false)
	req, _ := http.NewRequest(http.MethodDelete, h.server.URL, nil)
	req.Header.Set("Mcp-Session-Id", sid)
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE status = %d", resp.StatusCode)
	}
	if got := h.post(t, sid, toolCallFrame(1), nil); got.StatusCode != http.StatusNotFound {
		t.Fatalf("after DELETE status = %d, want 404", got.StatusCode)
	}
}

func TestSessionStoreIsBounded(t *testing.T) {
	now := time.Unix(0, 0)
	store := newSessionStore(func() time.Time { return now })
	store.max = 3
	first := store.create("p")
	for i := 0; i < 10; i++ {
		now = now.Add(time.Second)
		store.create("p")
	}
	if n := store.len(); n != 3 {
		t.Fatalf("store holds %d sessions, want 3", n)
	}
	if store.get(first.ID) != nil {
		t.Fatal("least recently used session should have been evicted")
	}
}

func TestSessionStoreExpiresIdleSessions(t *testing.T) {
	now := time.Unix(0, 0)
	store := newSessionStore(func() time.Time { return now })
	sess := store.create("p")
	now = now.Add(DefaultSessionIdleTTL / 2)
	if store.get(sess.ID) == nil {
		t.Fatal("session expired early")
	}
	now = now.Add(DefaultSessionIdleTTL + time.Second)
	if store.get(sess.ID) != nil {
		t.Fatal("idle session did not expire")
	}
}

// TestConcurrentRequestsOnOneSession is for `go test -race`: the session
// fields used to be written per request without a lock.
func TestConcurrentRequestsOnOneSession(t *testing.T) {
	h := newHarness(t, Options{RateLimitPerMinute: 1000})
	sid := h.initialize(t, true)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := []any{
				map[string]any{"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": map[string]any{"_meta": map[string]any{"allow_mutations": true}}},
				map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"},
				toolCallFrame(2),
			}
			resp := h.postNoFatal(sid, body)
			if resp != nil {
				resp.Body.Close()
			}
		}(i)
	}
	wg.Wait()
}

func (h *harness) post(t *testing.T, sid string, body any, out any) *http.Response {
	t.Helper()
	resp := h.postNoFatal(sid, body)
	if resp == nil {
		t.Fatal("request failed")
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return resp
}

func (h *harness) postNoFatal(sid string, body any) *http.Response {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	req, _ := http.NewRequest(http.MethodPost, h.server.URL, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil
	}
	return resp
}
