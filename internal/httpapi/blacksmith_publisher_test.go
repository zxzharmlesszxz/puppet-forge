package httpapi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zxzharmlesszxz/puppet-forge/internal/auth"
	"github.com/zxzharmlesszxz/puppet-forge/internal/domain"
	"github.com/zxzharmlesszxz/puppet-forge/internal/service"
)

func TestCIIncludesBlacksmith(t *testing.T) {
	t.Parallel()
	if !strings.Contains(requiredClientCIJob(t, "blacksmith"), "run: make test-blacksmith") {
		t.Fatal("CI must run the real Blacksmith publication and approval gate")
	}
}

func pinnedBlacksmithImage(image string) bool {
	reference, digest, ok := strings.Cut(image, "@sha256:")
	if !ok || reference == "" || strings.ContainsAny(reference, " \t\r\n@") {
		return false
	}
	decoded, err := hex.DecodeString(digest)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(digest) == digest
}

func TestBlacksmithImageRequiresDigest(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		image string
		want  bool
	}{
		{"", false},
		{"voxpupuli/voxbox:latest", false},
		{"voxpupuli/voxbox:10.1.4-openvox8.34.0@sha256:" + strings.Repeat("a", 64), true},
		{"voxpupuli/voxbox@sha256:1234", false},
		{"voxpupuli/voxbox@sha256:" + strings.Repeat("z", 64), false},
		{"@sha256:" + strings.Repeat("a", 64), false},
	} {
		if got := pinnedBlacksmithImage(test.image); got != test.want {
			t.Errorf("pinnedBlacksmithImage(%q) = %t, want %t", test.image, got, test.want)
		}
	}
}

func TestBlacksmithPublisher(t *testing.T) {
	image := os.Getenv("PUPPET_FORGE_TEST_BLACKSMITH_IMAGE")
	if image == "" {
		t.Skip("set PUPPET_FORGE_TEST_BLACKSMITH_IMAGE to run the real Ruby publisher")
	}
	if !pinnedBlacksmithImage(image) {
		t.Fatal("PUPPET_FORGE_TEST_BLACKSMITH_IMAGE must include an explicit sha256 digest")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	publishToken, readToken, adminToken := rand.Text(), rand.Text(), rand.Text()
	st := newHTTPAPITestStore(t)
	if err := st.ReplaceTeamConfigs(ctx, []auth.TeamConfig{
		{Team: "teamname", PublishTokens: []string{publishToken}},
		{Team: "consumer", ReadTokens: []string{readToken}},
	}); err != nil {
		t.Fatal(err)
	}
	configs, err := st.LoadTeamConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := auth.NewAuthorizerWithTokenHasher(auth.AccessConfigsWithRuntimeAdmin(configs, adminToken), httpAPITestTokenHasher())
	if err != nil {
		t.Fatal(err)
	}
	artifacts := &installerArchiveStorage{objects: make(map[string][]byte)}
	svc := service.NewModuleService(st, artifacts, "modules", nil)
	router := newTestRouter(svc, nil, "", authorizer, nil, adminToken, false, defaultActiveReleaseTTL)
	var publications atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && req.URL.Path == "/v3/releases" && strings.HasPrefix(req.UserAgent(), "Blacksmith/") {
			publications.Add(1)
		}
		router.ServeHTTP(w, req)
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Listener.Close(); err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	baseURL := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 15 * time.Second}
	fileURL := baseURL + "/v3/files/teamname-blacksmith-1.0.0.tar.gz"
	blacksmithRead(t, ctx, client, fileURL, "", http.StatusUnauthorized)
	clientSHA := runBlacksmithPublisher(t, ctx, image, publishToken, port)
	if publications.Load() != 1 {
		t.Fatalf("real Blacksmith publications = %d, want 1", publications.Load())
	}
	release, err := svc.GetStoredRelease(ctx, "teamname", "blacksmith", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	module, err := svc.GetModule(ctx, "teamname", "blacksmith")
	if err != nil {
		t.Fatal(err)
	}
	if release.Status.State != domain.StatePending || module.Status.State != domain.StatePending || release.SHA256 != clientSHA {
		t.Fatalf("publication must preserve client SHA and Pending: release=%s module=%s sha=%s client=%s", release.Status.State, module.Status.State, release.SHA256, clientSHA)
	}
	blacksmithRead(t, ctx, client, fileURL, readToken, http.StatusConflict)
	moderationURL := baseURL + manageModerationURL("teamname", "blacksmith", "1.0.0")
	publisher := &http.Client{Jar: newCookieJar(t), Timeout: 15 * time.Second}
	postManageToken(t, publisher, baseURL, publishToken)
	blacksmithRead(t, ctx, publisher, moderationURL, "", http.StatusForbidden)
	denied, err := publisher.PostForm(moderationURL, manageFormValues(t, publisher, baseURL, url.Values{
		"action": {"approve"}, "reason": {"Publisher must not approve"}, "sha256": {clientSHA},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := denied.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if denied.StatusCode != http.StatusForbidden {
		t.Fatalf("publish-only approval status = %d, want 403", denied.StatusCode)
	}
	blacksmithRead(t, ctx, client, fileURL, readToken, http.StatusConflict)
	admin := &http.Client{Jar: newCookieJar(t), Timeout: 15 * time.Second}
	postManageToken(t, admin, baseURL, adminToken)
	blacksmithRead(t, ctx, admin, moderationURL, "", http.StatusOK)
	form := manageFormValues(t, admin, baseURL, url.Values{
		"action": {"approve"}, "reason": {"Blacksmith end-to-end review"}, "sha256": {clientSHA},
	})
	response, err := admin.PostForm(moderationURL, form)
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("approval status = %d", response.StatusCode)
	}
	if err := svc.RequireAvailable(ctx, "teamname", "blacksmith", "1.0.0"); err != nil {
		t.Fatalf("approved release is unavailable: %v", err)
	}
	blacksmithRead(t, ctx, client, fileURL, "", http.StatusUnauthorized)
	body := blacksmithRead(t, ctx, client, fileURL, readToken, http.StatusOK)
	if got := fmt.Sprintf("%x", sha256.Sum256(body)); got != clientSHA {
		t.Fatalf("download SHA256 = %s, client = %s", got, clientSHA)
	}
	verifyBlacksmithArchive(t, body)
	for _, action := range []string{"publish_module", "moderate_resource"} {
		events, total, err := st.ListAuditEvents(ctx, nil, action, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		if total != 1 || len(events) != 1 || events[0].Result != "success" || events[0].Attributes["module"] != "teamname/blacksmith" {
			t.Fatalf("missing successful %s audit: %#v", action, events)
		}
	}
}

func runBlacksmithPublisher(t *testing.T, ctx context.Context, image, token, port string) string {
	t.Helper()
	fixture := t.TempDir()
	for _, directory := range []string{"manifests", ".home"} {
		if err := os.Mkdir(filepath.Join(fixture, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"metadata.json":     `{"name":"teamname-blacksmith","version":"1.0.0","author":"Forge tests","license":"Apache-2.0","summary":"Blacksmith end-to-end fixture","source":"https://example.com/fixture","dependencies":[],"requirements":[]}`,
		"README.md":         "# Blacksmith fixture\n\nPublished by the real Ruby client.\n",
		"manifests/init.pp": "class blacksmith {}\n",
	} {
		if err := os.WriteFile(filepath.Join(fixture, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	docker := os.Getenv("DOCKER")
	if docker == "" {
		docker = "docker"
	}
	name := "forge-blacksmith-" + strings.ToLower(rand.Text())
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if output, err := exec.CommandContext(cleanupCtx, docker, "rm", "--force", name).CombinedOutput(); err != nil {
			t.Logf("Blacksmith container cleanup: %v: %s", err, output)
		}
	})
	command := exec.CommandContext(ctx, docker, "run", "--rm", "--init", "--name", name,
		"--read-only", "--tmpfs", "/tmp:rw,noexec,nosuid,size=64m", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"--add-host=host.docker.internal:host-gateway",
		"--mount", "type=bind,src="+fixture+",dst=/repo", "--workdir", "/repo",
		"--env", "HOME=/repo/.home", "--env", "BLACKSMITH_FORGE_API_KEY",
		"--env", "BLACKSMITH_FORGE_URL=http://host.docker.internal:"+port,
		"--env", "BLACKSMITH_FORGE_TYPE=puppet", image, "module:push")
	command.Env = append(os.Environ(), "BLACKSMITH_FORGE_API_KEY="+token)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("real Blacksmith publisher: %v\n%s", err, strings.ReplaceAll(string(output), token, "[redacted]"))
	}
	archive, err := os.ReadFile(filepath.Join(fixture, "pkg", "teamname-blacksmith-1.0.0.tar.gz"))
	if err != nil {
		t.Fatalf("VoxBox did not produce its module archive: %v", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(archive))
}

func blacksmithRead(t *testing.T, ctx context.Context, client *http.Client, target, token string, want int) []byte {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != want {
		t.Fatalf("GET %s status=%d want=%d", target, response.StatusCode, want)
	}
	return body
}

func verifyBlacksmithArchive(t *testing.T, body []byte) {
	t.Helper()
	compressed, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = compressed.Close() }()
	archive := tar.NewReader(compressed)
	files := make(map[string]string)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		content, err := io.ReadAll(io.LimitReader(archive, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = string(content)
	}
	const root = "teamname-blacksmith-1.0.0/"
	if files[root+"README.md"] != "# Blacksmith fixture\n\nPublished by the real Ruby client.\n" || files[root+"manifests/init.pp"] != "class blacksmith {}\n" {
		t.Fatal("downloaded archive lost README or Puppet content")
	}
	var metadata struct{ Name, Version string }
	if err := json.Unmarshal([]byte(files[root+"metadata.json"]), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.Name != "teamname-blacksmith" || metadata.Version != "1.0.0" {
		t.Fatalf("downloaded archive metadata = %#v", metadata)
	}
}
