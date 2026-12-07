package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zxzharmlesszxz/puppet-forge/internal/auth"
	"github.com/zxzharmlesszxz/puppet-forge/internal/domain"
	"github.com/zxzharmlesszxz/puppet-forge/internal/httputil"
	"github.com/zxzharmlesszxz/puppet-forge/internal/metrics"
	"github.com/zxzharmlesszxz/puppet-forge/internal/service"
	"github.com/zxzharmlesszxz/puppet-forge/internal/store"
)

var errPublishSpaceForbidden = errors.New("token is not allowed to publish to this space")

func (r *Router) modulesCollection(w http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		if !r.rateLimiter.Allow(r.rateLimitKey(req, "module-search"), 600, time.Minute) {
			writeError(w, http.StatusTooManyRequests, errors.New("too many module search requests"))
			return
		}
		r.listModules(w, req)
	case http.MethodPost:
		r.publishModule(w, req)
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (r *Router) publishSpaces(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	authorizer, err := r.currentAuthorizer(req.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if authorizer == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("authorizer is not configured"))
		return
	}
	principal, ok := authorizer.RequirePublishAny(w, req)
	if !ok || !r.requireActiveAccessToken(w, req, principal) {
		return
	}
	r.recordAccessTokenUsed(req.Context(), principal)
	spaces := make([]string, 0, len(principal.PublishOwners))
	for space := range principal.PublishOwners {
		spaces = append(spaces, space)
	}
	sort.Strings(spaces)
	writeJSON(w, http.StatusOK, map[string]any{"spaces": spaces})
}

func (r *Router) moduleItem(w http.ResponseWriter, req *http.Request) {
	trimmed := strings.Trim(strings.TrimPrefix(req.URL.Path, "/api/v1/modules/"), "/")
	parts := strings.Split(trimmed, "/")

	if len(parts) == 2 && req.Method == http.MethodGet {
		r.getModule(w, req, parts[0], parts[1])
		return
	}
	if len(parts) == 2 && req.Method == http.MethodDelete {
		r.deleteModule(w, req, parts[0], parts[1])
		return
	}

	if len(parts) == 4 && parts[2] == "versions" && req.Method == http.MethodGet {
		r.getRelease(w, req, parts[0], parts[1], parts[3])
		return
	}
	if len(parts) == 4 && parts[2] == "versions" && req.Method == http.MethodDelete {
		r.deleteRelease(w, req, parts[0], parts[1], parts[3])
		return
	}

	if len(parts) == 5 && parts[2] == "versions" && parts[4] == "download" && (req.Method == http.MethodGet || req.Method == http.MethodHead) {
		if !r.rateLimiter.Allow(r.rateLimitKey(req, "module-download"), 1200, time.Minute) {
			writeError(w, http.StatusTooManyRequests, errors.New("too many module download requests"))
			return
		}
		r.serveDownload(w, req, parts[0], parts[1], parts[3])
		return
	}

	writeError(w, http.StatusNotFound, errors.New("route not found"))
}

func (r *Router) modulePage(w http.ResponseWriter, req *http.Request) {
	req = req.WithContext(store.ReadableCatalogContext(req.Context()))
	if req.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}

	trimmed := strings.Trim(strings.TrimPrefix(req.URL.Path, "/modules/"), "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) >= 6 && parts[2] == "versions" && parts[4] == "files" {
		if !r.requireReadAccess(w, req) {
			return
		}
		filePath := strings.Join(parts[5:], "/")
		if !validModuleFilePath(filePath) {
			writeError(w, http.StatusBadRequest, errors.New("invalid file path"))
			return
		}
		r.serveModuleFile(w, req, parts[0], parts[1], parts[3], filePath)
		return
	}
	if len(parts) != 2 {
		writeError(w, http.StatusNotFound, errors.New("route not found"))
		return
	}

	module, err := r.modules.GetModule(req.Context(), parts[0], parts[1])
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("module not found"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	if err := r.modules.RequireAvailable(req.Context(), module.Owner, module.Name, ""); err != nil {
		writeServiceError(w, err)
		return
	}
	versions, err := r.modules.ListReleases(req.Context(), module.Owner, module.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	selectedVersion := req.URL.Query().Get("version")
	if selectedVersion == "" {
		selectedVersion = module.LatestVersion
	}

	var release domain.Release
	if selectedVersion != "" {
		release, err = r.modules.GetRelease(req.Context(), module.Owner, module.Name, selectedVersion)
		if err != nil {
			writeServiceError(w, err)
			return
		}
	}

	navigation := r.publicNavigation(
		req,
		"/manage",
		"Manage",
		publicBreadcrumb{Label: "Modules", URL: "/"},
		publicBreadcrumb{Label: module.Owner, URL: "/?owner=" + url.QueryEscape(module.Owner)},
		publicBreadcrumb{Label: module.Name, URL: req.URL.Path},
	)
	navigation.Versions = versions
	navigation.SelectedVersion = selectedVersion

	page := modulePageData{
		Navigation:      navigation,
		Module:          module,
		Release:         release,
		ReadmeHTML:      renderMarkdown(release.Readme, readmeBaseHref(module.Owner, module.Name, release.Version)),
		DownloadPath:    downloadPath(module.Owner, module.Name, release.Version),
		IsUpstream:      release.Source == "upstream",
		PublicBaseURL:   httputil.ExternalBaseURL(req, r.publicBaseURL),
		ModuleInstallID: moduleSlug(module.Owner, module.Name),
		ReadTokenHint:   "Bearer <READ_TOKEN>", // #nosec G101 -- documentation placeholder, not a credential.
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	executeHTMLTemplate(w, modulePageTemplate, page)
}

func (r *Router) serveModuleFile(w http.ResponseWriter, req *http.Request, owner, name, version, filePath string) {
	object, err := r.modules.ReadReleaseFile(req.Context(), owner, name, version, filePath)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeServiceError(w, err)
		return
	}

	if object.ContentType != "" {
		w.Header().Set("Content-Type", object.ContentType)
	}
	// Archive files are untrusted documents, not part of the management UI.
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(object.Body)
}

func validModuleFilePath(filePath string) bool {
	trimmed := strings.TrimPrefix(filePath, "/")
	if trimmed == "" || strings.Contains(trimmed, "\x00") || strings.Contains(trimmed, "//") {
		return false
	}
	cleanPath := path.Clean(trimmed)
	return cleanPath != "." && cleanPath != ".." && !strings.HasPrefix(cleanPath, "../") && cleanPath == trimmed
}

func (r *Router) listModules(w http.ResponseWriter, req *http.Request) {
	req = req.WithContext(store.ReadableCatalogContext(req.Context()))
	if !r.requireReadAccess(w, req) {
		return
	}

	limit := 20
	if raw := req.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > store.MaxModulePageSize {
			writeError(w, http.StatusBadRequest, errors.New("invalid limit"))
			return
		}
		limit = parsed
	}
	offset := 0
	if raw := req.URL.Query().Get("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 || parsed > store.MaxModulePageOffset {
			writeError(w, http.StatusBadRequest, errors.New("invalid offset"))
			return
		}
		offset = parsed
	}

	ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
	defer cancel()
	modules, total, err := r.modules.ListModulesPage(ctx, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":  modules,
		"limit":  limit,
		"offset": offset,
		"total":  total,
	})
}

func (r *Router) getModule(w http.ResponseWriter, req *http.Request, owner, name string) {
	if !r.requireReadAccess(w, req) {
		return
	}
	module, err := r.modules.GetModule(req.Context(), owner, name)
	if err == nil {
		err = r.modules.RequireAvailable(req.Context(), owner, name, "")
	}
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, module)
}

func (r *Router) requireDeleteAccess(w http.ResponseWriter, req *http.Request, owner string) (auth.Principal, bool) {
	authorizer, err := r.currentAuthorizer(req.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return auth.Principal{}, false
	}
	if authorizer == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("authorizer is not configured"))
		return auth.Principal{}, false
	}
	principal, ok := authorizer.RequireDelete(w, req, owner)
	if ok && r.requireActiveAccessToken(w, req, principal) {
		r.recordAccessTokenUsed(req.Context(), principal)
		return principal, true
	}
	return auth.Principal{}, false
}

func writeDeleteErrorResponse(w http.ResponseWriter, entityType string, err error) {
	if errors.Is(err, service.ErrDeleteForbidden) {
		metrics.ObserveDelete(entityType, err)
		writeError(w, http.StatusForbidden, err)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		metrics.ObserveDelete(entityType, err)
		writeError(w, http.StatusNotFound, err)
		return
	}
	if errors.Is(err, service.ErrProtectedDelete) {
		metrics.ObserveDelete(entityType, err)
		writeError(w, http.StatusConflict, err)
		return
	}
	metrics.ObserveDelete(entityType, err)
	writeError(w, http.StatusInternalServerError, err)
}

func (r *Router) deleteModule(w http.ResponseWriter, req *http.Request, owner, name string) {
	principal, ok := r.requireDeleteAccess(w, req, owner)
	if !ok {
		return
	}
	force, justification, parameterErr := forceDeleteParameters(req, owner+"/"+name)
	if parameterErr != nil {
		r.audit(req, principal, "force_delete_module", "failure", auditReason(parameterErr), "space", owner, "module", owner+"/"+name)
		writeError(w, http.StatusBadRequest, parameterErr)
		return
	}
	action := r.prepareDeleteMutationAudit(req, principal, owner, name, "", justification, force)
	deleteErr := r.modules.DeleteAuthorized(req.Context(), principal, owner, name, "", force, time.Now().Add(-r.activeReleaseTTL))
	if deleteErr != nil {
		r.audit(req, principal, action, "failure", auditReason(deleteErr), "space", owner, "module", owner+"/"+name, "justification", justification)
		writeDeleteErrorResponse(w, "module", deleteErr)
		return
	}
	r.audit(req, principal, action, "success", "none", "space", owner, "module", owner+"/"+name, "justification", justification)
	metrics.ObserveDelete("module", nil)
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "deleted",
		"owner":  owner,
		"name":   name,
	})
}

func (r *Router) getRelease(w http.ResponseWriter, req *http.Request, owner, name, version string) {
	if !r.requireReadAccess(w, req) {
		return
	}
	release, err := r.modules.GetRelease(req.Context(), owner, name, version)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, newReleaseAPIResponse(release))
}

func (r *Router) deleteRelease(w http.ResponseWriter, req *http.Request, owner, name, version string) {
	principal, ok := r.requireDeleteAccess(w, req, owner)
	if !ok {
		return
	}
	force, justification, parameterErr := forceDeleteParameters(req, owner+"/"+name+"@"+version)
	if parameterErr != nil {
		r.audit(req, principal, "force_delete_release", "failure", auditReason(parameterErr), "space", owner, "module", owner+"/"+name, "release", version)
		writeError(w, http.StatusBadRequest, parameterErr)
		return
	}
	action := r.prepareDeleteMutationAudit(req, principal, owner, name, version, justification, force)
	deleteErr := r.modules.DeleteAuthorized(req.Context(), principal, owner, name, version, force, time.Now().Add(-r.activeReleaseTTL))
	if deleteErr != nil {
		r.audit(req, principal, action, "failure", auditReason(deleteErr), "space", owner, "module", owner+"/"+name, "release", version, "justification", justification)
		writeDeleteErrorResponse(w, "release", deleteErr)
		return
	}
	r.audit(req, principal, action, "success", "none", "space", owner, "module", owner+"/"+name, "release", version, "justification", justification)
	metrics.ObserveDelete("release", nil)
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "deleted",
		"owner":   owner,
		"name":    name,
		"version": version,
	})
}

func (r *Router) serveDownload(w http.ResponseWriter, req *http.Request, owner, name, version string) {
	if !r.requireReadAccess(w, req) {
		return
	}

	release, err := r.modules.GetRelease(req.Context(), owner, name, version)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	r.markReleaseUsed(req.Context(), owner, name, version)

	if release.Source == "upstream" {
		localPath := "/v3/files/" + releaseV3FileName(release)
		// #nosec G710 -- localPath is an application-relative path built from a validated release identity.
		http.Redirect(w, req, localPath, http.StatusFound)
		return
	}

	if req.Method == http.MethodGet {
		r.markReleaseConsumerUsed(req.Context(), owner, name, version)
	}
	r.writeReleaseArchive(w, req, release)
}

func (r *Router) markReleaseUsed(ctx context.Context, owner, name, version string) {
	if err := r.modules.MarkReleaseUsed(ctx, owner, name, version); err != nil {
		slog.Warn("mark release used failed", "err", err, "owner", owner, "name", name, "version", version)
	}
}

func (r *Router) markReleaseConsumerUsed(ctx context.Context, owner, name, version string) {
	principal, ok := auth.PrincipalFromContext(ctx)
	if !ok {
		return
	}
	if err := r.modules.MarkReleaseConsumerUsed(ctx, principal, owner, name, version); err != nil {
		slog.Warn("mark release consumer used failed", "err", err, "consumer_team", principal.Team, "consumer", principal.TokenName, "consumer_role", principal.TokenRole, "owner", owner, "name", name, "version", version)
	}
}

func (r *Router) publishModule(w http.ResponseWriter, req *http.Request) {
	r.publishModuleWithReader(w, req, readPublishInput)
}

func (r *Router) publishV3Release(w http.ResponseWriter, req *http.Request) {
	r.publishModuleWithReader(w, req, readV3ReleaseInput)
}

// readV3ReleaseInput accepts both upload encodings of the Puppet Forge V3
// release endpoint: the JSON/base64 body sent by PDK and the multipart
// "file" field sent by puppet-blacksmith (rake module:push) and curl -F.
func readV3ReleaseInput(w http.ResponseWriter, req *http.Request, maxBytes int64) (domain.PublishModuleInput, func(), error) {
	if !isMultipartFormRequest(req) {
		return readV3PublishInput(w, req, maxBytes)
	}
	input, cleanup, err := readPublishInput(w, req, maxBytes)
	if err != nil {
		return domain.PublishModuleInput{}, nil, err
	}
	// V3 has a file-only contract. Check field presence, not the trimmed owner:
	// an empty space, extra file, or query override must not change that contract.
	_, querySpace := req.URL.Query()["space"]
	if len(req.MultipartForm.Value) != 0 || len(req.MultipartForm.File) != 1 || len(req.MultipartForm.File["file"]) != 1 || querySpace {
		cleanup()
		return domain.PublishModuleInput{}, nil, errors.New("v3 multipart upload requires exactly one file and no additional fields; namespace comes from metadata.json")
	}
	return input, cleanup, nil
}

func isMultipartFormRequest(req *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	return err == nil && mediaType == "multipart/form-data"
}

type publishInputReader func(http.ResponseWriter, *http.Request, int64) (domain.PublishModuleInput, func(), error)

func (r *Router) publishModuleWithReader(w http.ResponseWriter, req *http.Request, readInput publishInputReader) {
	allowed, rateLimitErr := r.allowSharedRateLimit(req, "publish", 60, time.Minute)
	if rateLimitErr != nil {
		r.audit(req, auth.Principal{}, "publish_module", "failure", "rate_limit_unavailable")
		writeError(w, http.StatusServiceUnavailable, errors.New("publish rate limit service is unavailable"))
		return
	}
	if !allowed {
		r.audit(req, auth.Principal{}, "publish_module", "failure", "rate_limited")
		writeError(w, http.StatusTooManyRequests, errors.New("too many publish attempts"))
		return
	}
	authorizer, err := r.currentAuthorizer(req.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if authorizer == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("authorizer is not configured"))
		return
	}
	principal, ok := authorizer.RequirePublishAny(w, req)
	if !ok || !r.requireActiveAccessToken(w, req, principal) {
		r.audit(req, auth.Principal{}, "publish_module", "failure", "unauthorized")
		return
	}
	r.recordAccessTokenUsed(req.Context(), principal)

	if !r.requirePublishSource(w, req, principal) {
		return
	}

	input, cleanup, err := readInput(w, req, r.moduleUploadMax)
	if err != nil {
		r.audit(req, principal, "publish_module", "failure", auditReason(err))
		if isRequestTooLarge(err) {
			writeError(w, http.StatusRequestEntityTooLarge, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	defer cleanup()
	requestedSpace := input.Owner
	input.AwaitApproval = true
	r.prepareMutationAudit(req, principal, "publish_module")
	release, err := r.modules.PublishAuthorized(req.Context(), input, func(space string) error {
		requestedSpace = space
		if authorizer.Enabled() && !principal.CanPublishOwner(space) {
			return errPublishSpaceForbidden
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errPublishSpaceForbidden) {
			r.audit(req, principal, "publish_module", "failure", "forbidden", "space", requestedSpace)
			writeError(w, http.StatusForbidden, err)
			return
		}
		r.audit(req, principal, "publish_module", "failure", auditReason(err), "space", requestedSpace)
		writeServiceError(w, err)
		return
	}

	r.audit(req, principal, "publish_module", "success", "none", "space", release.Owner, "module", release.Owner+"/"+release.Name, "release", release.Version, "sha256", release.SHA256)
	writeJSON(w, http.StatusCreated, newReleaseAPIResponse(release))
}

func readV3PublishInput(w http.ResponseWriter, req *http.Request, maxBytes int64) (domain.PublishModuleInput, func(), error) {
	if maxBytes > 0 {
		req.Body = http.MaxBytesReader(w, req.Body, encodedV3UploadLimit(maxBytes))
	}

	var payload struct {
		File []byte `json:"file"`
	}
	decoder := json.NewDecoder(req.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return domain.PublishModuleInput{}, nil, fmt.Errorf("decode Forge release payload: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return domain.PublishModuleInput{}, nil, errors.New("forge release payload must contain one JSON object")
		}
		return domain.PublishModuleInput{}, nil, fmt.Errorf("decode trailing Forge release payload: %w", err)
	}
	if len(payload.File) == 0 {
		return domain.PublishModuleInput{}, nil, errors.New("artifact file is required")
	}
	if maxBytes > 0 && int64(len(payload.File)) > maxBytes {
		return domain.PublishModuleInput{}, nil, requestTooLargeError{limit: maxBytes}
	}

	return domain.PublishModuleInput{
		FileName:    "module.tar.gz",
		ContentType: "application/gzip",
		File:        bytes.NewReader(payload.File),
		SizeBytes:   int64(len(payload.File)),
	}, func() {}, nil
}

func encodedV3UploadLimit(maxBytes int64) int64 {
	const jsonOverheadLimit int64 = 1 << 20
	if maxBytes > (math.MaxInt64-jsonOverheadLimit)/4*3-2 {
		return math.MaxInt64
	}
	return ((maxBytes + 2) / 3 * 4) + jsonOverheadLimit
}

type releaseAPIResponse struct {
	Status      domain.ResourceStatus `json:"status"`
	ID          string                `json:"id"`
	ModuleID    string                `json:"module_id"`
	Owner       string                `json:"owner"`
	Name        string                `json:"name"`
	Source      string                `json:"source,omitempty"`
	Version     string                `json:"version"`
	Description string                `json:"description,omitempty"`
	Readme      string                `json:"readme,omitempty"`
	FileName    string                `json:"file_name"`
	ContentType string                `json:"content_type"`
	SizeBytes   int64                 `json:"size_bytes"`
	MD5         string                `json:"md5"`
	SHA256      string                `json:"sha256"`
	DownloadURL string                `json:"download_url"`
	Metadata    map[string]any        `json:"metadata,omitempty"`
	CreatedAt   time.Time             `json:"created_at"`
}

func newReleaseAPIResponse(release domain.Release) releaseAPIResponse {
	return releaseAPIResponse{
		Status:      release.Status,
		ID:          release.ID,
		ModuleID:    release.ModuleID,
		Owner:       release.Owner,
		Name:        release.Name,
		Source:      release.Source,
		Version:     release.Version,
		Description: release.Description,
		Readme:      release.Readme,
		FileName:    release.FileName,
		ContentType: release.ContentType,
		SizeBytes:   release.SizeBytes,
		MD5:         release.MD5,
		SHA256:      release.SHA256,
		DownloadURL: fmt.Sprintf(
			"/api/v1/modules/%s/%s/versions/%s/download",
			url.PathEscape(release.Owner),
			url.PathEscape(release.Name),
			url.PathEscape(release.Version),
		),
		Metadata:  release.Metadata,
		CreatedAt: release.CreatedAt,
	}
}

func readPublishInput(w http.ResponseWriter, req *http.Request, maxBytes int64) (domain.PublishModuleInput, func(), error) {
	if maxBytes > 0 {
		requestLimit := maxBytes
		const multipartOverheadLimit int64 = 1 << 20
		if requestLimit <= math.MaxInt64-multipartOverheadLimit {
			requestLimit += multipartOverheadLimit
		} else {
			requestLimit = math.MaxInt64
		}
		req.Body = http.MaxBytesReader(w, req.Body, requestLimit)
	}
	// #nosec G120 -- MaxBytesReader above bounds the archive plus controlled multipart overhead.
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		if req.MultipartForm != nil {
			_ = req.MultipartForm.RemoveAll()
		}
		return domain.PublishModuleInput{}, nil, fmt.Errorf("parse multipart form: %w", err)
	}
	removeForm := func() {
		_ = req.MultipartForm.RemoveAll()
	}
	for _, field := range []string{"owner", "name", "version", "summary", "description", "metadata"} {
		if _, exists := req.MultipartForm.Value[field]; exists {
			removeForm()
			return domain.PublishModuleInput{}, nil, fmt.Errorf("manual field %q is not allowed; use space and file only", field)
		}
	}
	space := strings.TrimSpace(req.FormValue("space"))

	file, header, err := req.FormFile("file")
	if err != nil {
		removeForm()
		if errors.Is(err, http.ErrMissingFile) {
			return domain.PublishModuleInput{}, nil, errors.New("artifact file is required")
		}
		return domain.PublishModuleInput{}, nil, fmt.Errorf("read file: %w", err)
	}
	if maxBytes > 0 && header.Size > maxBytes {
		_ = file.Close()
		removeForm()
		return domain.PublishModuleInput{}, nil, requestTooLargeError{limit: maxBytes}
	}
	cleanup := func() {
		_ = file.Close()
		removeForm()
	}

	input := domain.PublishModuleInput{
		Owner:       space,
		FileName:    header.Filename,
		ContentType: header.Header.Get("Content-Type"),
		File:        file,
		SizeBytes:   header.Size,
	}

	if input.ContentType == "" {
		input.ContentType = "application/gzip"
	}
	return input, cleanup, nil
}

func isRequestTooLarge(err error) bool {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return true
	}
	var uploadErr requestTooLargeError
	return errors.As(err, &uploadErr)
}
