package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/zxzharmlesszxz/puppet-forge/internal/auth"
	"github.com/zxzharmlesszxz/puppet-forge/internal/domain"
	"github.com/zxzharmlesszxz/puppet-forge/internal/service"
	"github.com/zxzharmlesszxz/puppet-forge/internal/store"
	"github.com/zxzharmlesszxz/puppet-forge/internal/testutil"
)

func TestV3ReleasePublishUsesArchiveNamespace(t *testing.T) {
	t.Parallel()

	st := newHTTPAPITestStore(t)
	authorizer := newAdminAuthorizer(t, auth.TeamConfig{
		Team:          "teamname",
		PublishTokens: []string{"publish-token"},
	})
	server := httptest.NewServer(newTestRouter(service.NewModuleService(st, testArtifactStorage{}, "modules", nil), nil, "http://example.test", authorizer, nil, "admin-token", false, defaultActiveReleaseTTL))
	t.Cleanup(server.Close)

	archive := buildV3PublishArchive(t, "teamname", "pdk", "1.2.3")
	resp := postV3Release(t, server, "publish-token", archive)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /v3/releases status = %d, want %d: %s", resp.StatusCode, http.StatusCreated, body)
	}

	var response releaseAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		t.Fatalf("Decode(response) error = %v", err)
	}
	if response.Owner != "teamname" || response.Name != "pdk" || response.Version != "1.2.3" {
		t.Fatalf("release identity = %s/%s %s, want teamname/pdk 1.2.3", response.Owner, response.Name, response.Version)
	}
	if _, err := st.GetRelease(context.Background(), "teamname", "pdk", "1.2.3"); err != nil {
		t.Fatalf("GetRelease() error = %v", err)
	}
}

func TestV3ReleasePublishRejectsForbiddenArchiveNamespace(t *testing.T) {
	t.Parallel()

	st := newHTTPAPITestStore(t)
	authorizer := newAdminAuthorizer(t, auth.TeamConfig{
		Team:          "teamname",
		PublishTokens: []string{"publish-token"},
	})
	server := httptest.NewServer(newTestRouter(service.NewModuleService(st, testArtifactStorage{}, "modules", nil), nil, "http://example.test", authorizer, nil, "admin-token", false, defaultActiveReleaseTTL))
	t.Cleanup(server.Close)

	resp := postV3Release(t, server, "publish-token", buildV3PublishArchive(t, "otherteam", "pdk", "1.2.3"))
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /v3/releases status = %d, want %d: %s", resp.StatusCode, http.StatusForbidden, body)
	}
	if _, err := st.GetModule(context.Background(), "otherteam", "pdk"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("forbidden publish changed module store: %v", err)
	}
}

func TestV3ReleasePublishRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		token      string
		body       string
		maxBytes   int64
		wantStatus int
	}{
		{name: "missing token", body: `{"file":"YQ=="}`, wantStatus: http.StatusUnauthorized},
		{name: "invalid base64", token: "publish-token", body: `{"file":"!!!"}`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", token: "publish-token", body: `{"file":"YQ==","space":"teamname"}`, wantStatus: http.StatusBadRequest},
		{name: "decoded archive too large", token: "publish-token", body: `{"file":"YWJjZA=="}`, maxBytes: 3, wantStatus: http.StatusRequestEntityTooLarge},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			st := newHTTPAPITestStore(t)
			authorizer := newAdminAuthorizer(t, auth.TeamConfig{Team: "teamname", PublishTokens: []string{"publish-token"}})
			options := []RouterOption(nil)
			if testCase.maxBytes > 0 {
				options = append(options, WithModuleUploadMaxBytes(testCase.maxBytes))
			}
			server := httptest.NewServer(newTestRouter(service.NewModuleService(st, testArtifactStorage{}, "modules", nil), nil, "http://example.test", authorizer, nil, "admin-token", false, defaultActiveReleaseTTL, options...))
			t.Cleanup(server.Close)

			req, err := http.NewRequest(http.MethodPost, server.URL+"/v3/releases", bytes.NewBufferString(testCase.body))
			if err != nil {
				t.Fatalf("NewRequest() error = %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			if testCase.token != "" {
				req.Header.Set("Authorization", "Bearer "+testCase.token)
			}
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Fatalf("POST /v3/releases error = %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != testCase.wantStatus {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("POST /v3/releases status = %d, want %d: %s", resp.StatusCode, testCase.wantStatus, body)
			}
		})
	}
}

func buildV3PublishArchive(t *testing.T, owner, name, version string) []byte {
	t.Helper()
	root := owner + "-" + name + "-" + version
	archive, err := testutil.BuildTarGz(map[string]string{
		root + "/metadata.json": `{"name":"` + owner + `-` + name + `","version":"` + version + `"}`,
		root + "/README.md":     "# Module documentation",
	})
	if err != nil {
		t.Fatalf("testutil.BuildTarGz() error = %v", err)
	}
	return archive
}

func postV3Release(t *testing.T, server *httptest.Server, token string, archive []byte) *http.Response {
	t.Helper()
	body, err := json.Marshal(struct {
		File []byte `json:"file"`
	}{File: archive})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v3/releases", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("POST /v3/releases error = %v", err)
	}
	return resp
}

func TestV3ReleasePublishAcceptsMultipartUpload(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, owner, query string
		fields             url.Values
		files              int
		maxBytes           int64
		want               int
	}{
		{name: "blacksmith upload", owner: "teamname", files: 1, want: http.StatusCreated},
		{name: "forbidden namespace", owner: "otherteam", files: 1, want: http.StatusForbidden},
		{name: "explicit space", owner: "teamname", fields: url.Values{"space": {"teamname"}}, files: 1, want: http.StatusBadRequest},
		{name: "empty space", owner: "teamname", fields: url.Values{"space": {""}}, files: 1, want: http.StatusBadRequest},
		{name: "blank space", owner: "teamname", fields: url.Values{"space": {" \t"}}, files: 1, want: http.StatusBadRequest},
		{name: "query space", owner: "teamname", query: "?space=teamname", files: 1, want: http.StatusBadRequest},
		{name: "empty query space", owner: "teamname", query: "?space=", files: 1, want: http.StatusBadRequest},
		{name: "manual metadata", owner: "teamname", fields: url.Values{"version": {"9.9.9"}}, files: 1, want: http.StatusBadRequest},
		{name: "unknown field", owner: "teamname", fields: url.Values{"replace": {"true"}}, files: 1, want: http.StatusBadRequest},
		{name: "multiple files", owner: "teamname", files: 2, want: http.StatusBadRequest},
		{name: "missing file", owner: "teamname", want: http.StatusBadRequest},
		{name: "archive too large", owner: "teamname", files: 1, maxBytes: 1, want: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := newHTTPAPITestStore(t)
			artifacts := &readmePublishStorage{}
			svc := service.NewModuleService(st, artifacts, "modules", nil)
			authorizer := newAdminAuthorizer(t, auth.TeamConfig{Team: "teamname", PublishTokens: []string{"publish-token"}})
			var options []RouterOption
			if tc.maxBytes > 0 {
				options = append(options, WithModuleUploadMaxBytes(tc.maxBytes))
			}
			handler := newTestRouter(svc, nil, "", authorizer, nil, "admin-token", false, defaultActiveReleaseTTL, options...)
			req := newV3MultipartRequest(t, "/v3/releases"+tc.query, buildV3PublishArchive(t, tc.owner, "pdk", "1.2.3"), tc.fields, tc.files)
			req.Header.Set("Authorization", "Bearer publish-token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want != http.StatusCreated {
				if artifacts.uploads.Load() != 0 {
					t.Fatal("rejected publication wrote an artifact")
				}
				if _, err := st.GetModule(t.Context(), tc.owner, "pdk"); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("rejected publication changed catalog: %v", err)
				}
				return
			}
			var response releaseAPIResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Owner != tc.owner || response.Name != "pdk" || response.Version != "1.2.3" || response.Status.State != domain.StatePending {
				t.Fatalf("unexpected publication response: %#v", response)
			}
			if artifacts.uploads.Load() != 1 {
				t.Fatal("publication did not write exactly one artifact")
			}
			events, total, err := st.ListAuditEvents(t.Context(), nil, "publish_module", 10, 0)
			if err != nil {
				t.Fatal(err)
			}
			if total != 1 || len(events) != 1 {
				t.Fatalf("publication audit: total=%d events=%v", total, events)
			}
			if events[0].Result != "success" || events[0].Attributes["module"] != tc.owner+"/pdk" || events[0].Attributes["release"] != "1.2.3" {
				t.Fatalf("publication audit lacks release identity: %#v", events[0])
			}
			for _, version := range []string{"", "1.2.3"} {
				status, err := svc.ResourceStatus(t.Context(), tc.owner, "pdk", version)
				if err != nil {
					t.Fatal(err)
				}
				if status.State != domain.StatePending {
					t.Fatalf("resource %q state=%s want=pending", version, status.State)
				}
			}
			if err := svc.RequireAvailable(t.Context(), tc.owner, "pdk", "1.2.3"); !errors.Is(err, service.ErrUnavailable) {
				t.Fatalf("unapproved release became available: %v", err)
			}
		})
	}
}

func TestV3MultipartPublishRequiresPublishToken(t *testing.T) {
	t.Parallel()
	for _, public := range []bool{false, true} {
		for _, token := range []string{"", "invalid-token", "read-token"} {
			t.Run(fmt.Sprintf("public=%t/token=%s", public, token), func(t *testing.T) {
				t.Parallel()
				st := newHTTPAPITestStore(t)
				authorizer := newAdminAuthorizer(t, auth.TeamConfig{Team: "teamname", ReadTokens: []string{"read-token"}})
				handler := newTestRouter(service.NewModuleService(st, testArtifactStorage{}, "modules", nil), nil, "", authorizer, nil, "admin-token", public, defaultActiveReleaseTTL)
				req := httptest.NewRequest(http.MethodPost, "/v3/releases", unreadPublishBody{t})
				req.Header.Set("Content-Type", "multipart/form-data; boundary=not-read")
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
				}
			})
		}
	}
}

func TestV3MultipartPublishPreservesExistingVersion(t *testing.T) {
	t.Parallel()
	st := newHTTPAPITestStore(t)
	artifacts := &installerArchiveStorage{objects: make(map[string][]byte)}
	svc := service.NewModuleService(st, artifacts, "modules", nil)
	authorizer := newAdminAuthorizer(t, auth.TeamConfig{Team: "teamname", PublishTokens: []string{"publish-token"}})
	server := httptest.NewServer(newTestRouter(svc, nil, "", authorizer, nil, "admin-token", false, defaultActiveReleaseTTL))
	t.Cleanup(server.Close)
	archive := buildV3PublishArchive(t, "teamname", "pdk", "1.2.3")
	first := postV3Release(t, server, "publish-token", archive)
	_ = first.Body.Close()
	if first.StatusCode != http.StatusCreated {
		t.Fatalf("JSON publication status=%d", first.StatusCode)
	}
	before, err := st.GetRelease(t.Context(), "teamname", "pdk", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Moderate(t.Context(), auth.Principal{CanAdmin: true}, "teamname", "pdk", "1.2.3", "approve", "reviewed", "", before.SHA256); err != nil {
		t.Fatal(err)
	}
	changed, err := testutil.BuildTarGz(map[string]string{
		"teamname-pdk-1.2.3/metadata.json": `{"name":"teamname-pdk","version":"1.2.3"}`,
		"teamname-pdk-1.2.3/README.md":     "# Changed documentation",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		archive []byte
		want    int
	}{
		{"identical retry", archive, http.StatusCreated},
		{"different content", changed, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := newV3MultipartRequest(t, server.URL+"/v3/releases", tc.archive, nil, 1)
			req.Header.Set("Authorization", "Bearer publish-token")
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != tc.want {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status=%d want=%d body=%s", resp.StatusCode, tc.want, body)
			}
			after, err := st.GetRelease(t.Context(), "teamname", "pdk", "1.2.3")
			if err != nil {
				t.Fatal(err)
			}
			if after.SHA256 != before.SHA256 || after.Readme != before.Readme {
				t.Fatal("retry or conflict changed the existing release")
			}
			if err := svc.RequireAvailable(t.Context(), "teamname", "pdk", "1.2.3"); err != nil {
				t.Fatalf("retry reset release approval: %v", err)
			}
			object, err := artifacts.Open(t.Context(), before.StoragePath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = object.Body.Close() }()
			stored, err := io.ReadAll(object.Body)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(stored, archive) {
				t.Fatal("existing artifact content changed")
			}
		})
	}
}

func TestV3MultipartReaderCleansTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	archive := bytes.Repeat([]byte("x"), 2<<20)
	for _, tc := range []struct {
		name   string
		fields url.Values
		valid  bool
	}{
		{name: "accepted", valid: true},
		{name: "rejected extra field", fields: url.Values{"extra": {"value"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := newV3MultipartRequest(t, "/v3/releases", archive, tc.fields, 1)
			_, cleanup, err := readV3ReleaseInput(httptest.NewRecorder(), req, int64(len(archive)))
			if cleanup != nil {
				defer cleanup()
			}
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				files, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				if len(files) == 0 || cleanup == nil {
					t.Fatal("large upload did not exercise temporary-file cleanup")
				}
				cleanup()
			} else if err == nil {
				t.Fatal("extra field was accepted")
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 0 {
				t.Fatalf("multipart temporary files were retained: %v", files)
			}
		})
	}
}

func newV3MultipartRequest(t *testing.T, target string, archive []byte, fields url.Values, fileCount int) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, values := range fields {
		for _, value := range values {
			if err := writer.WriteField(key, value); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range fileCount {
		part, err := writer.CreateFormFile("file", "module.tar.gz")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(archive); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, target, &body)
	if err != nil {
		t.Fatal(err)
	}
	if req.Host == "" {
		req.Host = "example.test"
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}
