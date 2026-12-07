package main

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	if err := checkRuntime(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("scratch runtime smoke passed")
}

func checkRuntime() error {
	if os.Getuid() != 10001 || os.Getgid() != 10001 {
		return fmt.Errorf("runtime identity is %d:%d, want 10001:10001", os.Getuid(), os.Getgid())
	}
	for _, name := range []string{"/bin/sh", "/etc/alpine-release"} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			return fmt.Errorf("unexpected runtime file %s: %v", name, err)
		}
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return fmt.Errorf("load system CA bundle: %w", err)
	}
	if roots.Equal(x509.NewCertPool()) {
		return errors.New("system CA bundle is empty")
	}
	dir, err := os.MkdirTemp("", "forge-runtime-*")
	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/failed":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/redirect":
			http.Redirect(w, req, "/healthz", http.StatusFound)
		}
	}))
	defer server.Close()
	for _, path := range []string{"/healthz", "/failed", "/redirect"} {
		if err := probe(server.URL+path, path == "/healthz", nil); err != nil {
			return err
		}
	}
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer tlsServer.Close()
	if err := probe(tlsServer.URL, false, nil); err != nil {
		return err
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw})
	certPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(certPath, cert, 0o600); err != nil {
		return fmt.Errorf("write temporary CA certificate: %w", err)
	}
	return probe(tlsServer.URL, true, []string{"SSL_CERT_FILE=" + certPath, "SSL_CERT_DIR=" + dir})
}

func probe(endpoint string, wantSuccess bool, env []string) error {
	command := exec.Command("/usr/local/bin/puppet-forge", "healthcheck", "--url", endpoint, "--timeout", "2s") // #nosec G204 -- Fixed executable without a shell; endpoint comes only from local httptest servers.
	command.Env = append(os.Environ(), env...)
	output, err := command.CombinedOutput()
	if (err == nil) != wantSuccess {
		return fmt.Errorf("healthcheck %s: success=%t, want %t; %s", endpoint, err == nil, wantSuccess, output)
	}
	return nil
}
