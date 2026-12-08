package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHealthcheckStatus(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusNoContent, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()
			err := runHealthcheck([]string{"--url", server.URL})
			if (err == nil) != (status == http.StatusOK) {
				t.Fatalf("healthcheck status %d: %v", status, err)
			}
		})
	}
}

func TestHealthcheckDoesNotFollowRedirect(t *testing.T) {
	t.Parallel()
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/target" {
			redirected.Store(true)
			return
		}
		http.Redirect(w, req, "/target", http.StatusFound)
	}))
	defer server.Close()
	if err := runHealthcheck([]string{"--url", server.URL}); err == nil {
		t.Fatal("redirect accepted")
	}
	if redirected.Load() {
		t.Fatal("healthcheck followed redirect")
	}
}

func TestHealthcheckRejectsUntrustedTLS(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	if err := runHealthcheck([]string{"--url", server.URL}); err == nil {
		t.Fatal("untrusted TLS certificate accepted")
	}
}

func TestHealthcheckNetworkErrors(t *testing.T) {
	t.Parallel()
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			<-req.Context().Done()
		}))
		defer server.Close()
		if err := runHealthcheck([]string{"--url", server.URL, "--timeout", "10ms"}); err == nil {
			t.Fatal("timeout accepted")
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		if err := runHealthcheck([]string{"--url", server.URL}); err == nil {
			t.Fatal("closed endpoint accepted")
		}
	})
}

func TestHealthcheckInvalidArguments(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--url", "file:///etc/passwd"},
		{"--url", "/healthz"},
		{"--url", "://invalid"},
		{"--url", "http://user:secret@localhost/healthz"},
		{"--url", "http://localhost/healthz?token=secret"},
		{"--url", "http://localhost/healthz#fragment"},
		{"--timeout", "0s"},
		{"--timeout", "-1s"},
		{"--timeout", "invalid"},
		{"--unknown"},
		{"extra"},
	} {
		if err := runHealthcheck(args); err == nil {
			t.Errorf("invalid arguments accepted: %v", args)
		} else if strings.Contains(err.Error(), "secret") {
			t.Error("healthcheck error contains URL credentials")
		}
	}
	if err := runHealthcheck([]string{"--help"}); err != nil {
		t.Fatalf("help: %v", err)
	}
}

func TestRunHealthcheckWithoutApplicationConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	t.Setenv("DATABASE_DRIVER", "invalid")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	previous := os.Args
	os.Args = []string{"puppet-forge", "healthcheck", "--url", server.URL}
	t.Cleanup(func() { os.Args = previous })
	if err := run(); err != nil {
		t.Fatalf("healthcheck requires application config or uses proxy: %v", err)
	}
}
