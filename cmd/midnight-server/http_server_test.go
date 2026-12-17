package main

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPServerHasProductionTimeouts(t *testing.T) {
	server := newHTTPServer("127.0.0.1:0", http.NotFoundHandler())
	if server.ReadHeaderTimeout != 10*time.Second {
		t.Fatalf("ReadHeaderTimeout = %s", server.ReadHeaderTimeout)
	}
	if server.ReadTimeout != 30*time.Second {
		t.Fatalf("ReadTimeout = %s", server.ReadTimeout)
	}
	if server.IdleTimeout != 2*time.Minute {
		t.Fatalf("IdleTimeout = %s", server.IdleTimeout)
	}
	if server.MaxHeaderBytes != 1<<20 {
		t.Fatalf("MaxHeaderBytes = %d", server.MaxHeaderBytes)
	}
	// WriteTimeout intentionally remains zero because operation/log streams
	// are long-lived responses.
	if server.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout = %s, want streaming-compatible zero", server.WriteTimeout)
	}
}

func TestHTTPServerAppliesBrowserSecurityHeaders(t *testing.T) {
	server := newHTTPServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, path := range []string{"/login", "/api/v1alpha/compat"} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			server.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))

			if response.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
			}
			for name, want := range map[string]string{
				"Content-Security-Policy":   "frame-ancestors 'none'",
				"Permissions-Policy":        "camera=()",
				"Referrer-Policy":           "no-referrer",
				"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
				"X-Content-Type-Options":    "nosniff",
				"X-Frame-Options":           "DENY",
			} {
				got := response.Header().Get(name)
				if name == "Content-Security-Policy" || name == "Permissions-Policy" {
					if !strings.Contains(got, want) {
						t.Errorf("%s = %q, want to contain %q", name, got, want)
					}
					continue
				}
				if got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

func TestServiceUpReadDeadlineExtendsOnlyExactUploadRoute(t *testing.T) {
	called := 0
	handler := serviceUpReadDeadlineMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		name         string
		method       string
		path         string
		wantExtended bool
	}{
		{name: "upload", method: http.MethodPost, path: "/api/v1alpha/services/svc_123/up", wantExtended: true},
		{name: "collection", method: http.MethodPost, path: "/api/v1alpha/services/svc_123", wantExtended: false},
		{name: "nested", method: http.MethodPost, path: "/api/v1alpha/services/svc_123/up/extra", wantExtended: false},
		{name: "read", method: http.MethodGet, path: "/api/v1alpha/services/svc_123/up", wantExtended: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &readDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			started := time.Now()
			handler.ServeHTTP(
				response,
				httptest.NewRequest(tc.method, tc.path, nil),
			)
			if response.Code != http.StatusNoContent {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if tc.wantExtended != !response.readDeadline.IsZero() {
				t.Fatalf("read deadline=%s extended=%v", response.readDeadline, tc.wantExtended)
			}
			if tc.wantExtended && response.readDeadline.Before(started.Add(serverUpReadTimeout-time.Second)) {
				t.Fatalf("read deadline=%s does not provide the upload window", response.readDeadline)
			}
		})
	}
	if called != 4 {
		t.Fatalf("downstream calls=%d, want 4", called)
	}
}

type readDeadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline time.Time
}

func (r *readDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.readDeadline = deadline
	return nil
}

// An open event stream must not hold a stop until the hard timeout: Shutdown
// never cancels request contexts, so the server cancels them after the grace.
func TestShutdownEndsOpenEventStreams(t *testing.T) {
	streaming := make(chan struct{})
	server := newHTTPServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(":connected\n\n"))
		w.(http.Flusher).Flush()
		close(streaming)
		<-r.Context().Done()
	}))
	cancelStreams := bindRequestContext(server)
	defer cancelStreams()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()

	resp, err := http.Get("http://" + listener.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-streaming
	if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
		t.Fatalf("read stream preamble: %v", err)
	}

	started := time.Now()
	if err := shutdownHTTPServer(server, cancelStreams, 50*time.Millisecond, 10*time.Second); err != nil {
		t.Fatalf("shutdown with an open stream: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("shutdown took %s with one open stream", elapsed)
	}
	if err := <-served; err != http.ErrServerClosed {
		t.Fatalf("Serve returned %v, want ErrServerClosed", err)
	}
}

func TestShutdownTimeoutStillBoundsStuckRequests(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	server := newHTTPServer("127.0.0.1:0", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-release // ignores its context, like a handler that never returns
	}))
	cancelStreams := bindRequestContext(server)
	defer cancelStreams()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	go func() {
		if resp, err := http.Get("http://" + listener.Addr().String() + "/"); err == nil {
			resp.Body.Close()
		}
	}()
	<-started
	err = shutdownHTTPServer(server, cancelStreams, 10*time.Millisecond, 200*time.Millisecond)
	if err != context.DeadlineExceeded {
		t.Fatalf("shutdown = %v, want deadline exceeded", err)
	}
}
