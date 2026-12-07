# Development and Releases

[Project overview](../README.md) | [Українська версія](DEVELOPMENT.uk.md)

Local development, integration environments, verification, CI, and release
procedures.

## HTML UI Structure

The UI is server-rendered with Go `html/template`. Both templates and assets are
embedded in the binary; there is no frontend build step.

- `internal/httpapi/templates/layout.gohtml` owns the single document shell.
  `manage-layout.gohtml` and `public-layout.gohtml` supply family navigation and
  resources; the login page uses the shell without navigation.
- Each page defines its title, content, optional heading/subtitle, stylesheet,
  and scripts. Pages are parsed into separate template sets, so their named
  blocks cannot overwrite another page's blocks.
- Navigation, notices, list filters, pagination with page-size controls,
  publication forms, and module cards are shared template components.
- `internal/httpapi/assets/base.css` contains common tokens and controls;
  `manage.css` and `public.css` contain family styles. Page stylesheets contain
  only page-specific rules or overrides. Management components use shared
  `content-panel`, `list-panel`, `compact-fields`, and `report-panel` classes;
  page styles retain their spacing and responsive differences.
- JavaScript lives in `internal/httpapi/assets/*.js`. Layouts load shared
  controllers once with `defer`; section persistence reads the storage key from
  the body rather than interpolating Go values into JavaScript.
- `page-size-persistence.js` owns preference validation and cookie/local-storage
  access and loads before `async-lists.js`. All current pagination controls use
  async lists; there is no second controller that reloads the whole page.
  `clipboard.js` shares copying and temporary button feedback across token and
  module pages.
- `/assets/` serves embedded CSS and JavaScript without authentication, supports
  `GET`/`HEAD`, and uses `Cache-Control: no-cache` for deployment revalidation.
  Script tags retain the response's CSP nonce.

Keep shared behavior in components and controllers rather than copying document
heads, styles, or scripts into a new page. Template tests cover the document and
asset contract; browser tests exercise the rendered controllers.

## Local Development

```bash
go test ./...
go run ./cmd/server
```

PostgreSQL parity tests are opt-in so ordinary `go test ./...` does not depend on local Docker/Postgres. To compare SQLite and PostgreSQL behavior, run:

```bash
make test-postgres
```

Object-storage integration tests are also opt-in. With SeaweedFS and fake-gcs-server from the local Compose stack running, execute:

```bash
make test-object-storage
```

The combined target runs the S3 and GCS storage contracts. They cover immutable create-only uploads, streamed full/range reads, listing, and idempotent deletion; the S3 contract additionally verifies concurrent same-key writes and cancellation cleanup. Use `make test-s3-storage` or `make test-gcs-storage` to run one backend, and override the corresponding `PUPPET_FORGE_TEST_*_ENDPOINT` variables for other isolated emulators.

`make coverage-check` enforces 65% total unit coverage plus package-specific floors for critical business logic. With PostgreSQL, SeaweedFS, and fake-gcs-server available, `make coverage-integration-check` runs the unit and integration suites, merges their atomic coverage profiles without duplicating statements, and requires 70% total coverage while retaining the package-specific floors. CI produces these profiles in isolated jobs and checks their merged result.

For a self-contained local run, `make coverage-integration-docker` starts disposable PostgreSQL, SeaweedFS, fake-gcs-server, and Go runner containers in an isolated Docker network. It uses the services' standard internal ports, waits for readiness, runs the same combined gate, and removes the containers, anonymous volumes, and network on success, failure, or interruption.

## Docker Compose

Start the local stack:

```bash
docker compose up --build
```

The local stack exposes:

- Puppet Forge at `http://localhost:8080`;
- Prometheus at `http://localhost:9091`;
- Grafana at `http://localhost:3001`, using `admin` / `admin` by default.

Grafana starts with the Prometheus data source and Puppet Forge dashboard already provisioned. Override its port with `GRAFANA_PORT` and the local credentials with `GRAFANA_ADMIN_USER` and `GRAFANA_ADMIN_PASSWORD`.

Compose starts:

- `app` with this service;
- `postgres`, with tables created by the service on startup;
- `fake-gcs-server` as a local GCS emulator;
- `seaweedfs` for local S3-compatible object storage;
- `r10k`, based on `puppet/r10k`, running `puppetfile install` as a one-shot container.

Local storage backend switches:

- `ARTIFACT_BACKEND=gcs` uses `fake-gcs-server` through `ARTIFACT_ENDPOINT=http://gcs:4443`;
- `ARTIFACT_BACKEND=s3` uses SeaweedFS through `ARTIFACT_ENDPOINT=http://seaweedfs:8333`.

The pinned SeaweedFS image runs `weed mini` with a separate `seaweedfs-data`
volume. It creates the `puppet-forge-artifacts` bucket and local-only credentials
`forge-local` / `forge-local-secret`; the host S3 endpoint is `http://localhost:8333`.
WebDAV, the admin UI, telemetry, automatic bucket creation on upload, and recursive
deletion of nonempty buckets are disabled. Startup waits for the S3 `/readyz` probe.
`S3_TEST_IMAGE` selects the image used by disposable integration services.

This replaces MinIO only in development and CI; Forge still uses the generic S3
adapter. Existing MinIO volumes are not reused or deleted. Before switching an
existing S3-backed instance, copy its objects through S3 APIs or use a separate
development database: existing metadata does not migrate artifacts automatically.
Production GCS deployments are unchanged. Contract tests verify create-only writes
from eight independent clients, range reads, object metadata, listing, and deletion.

Standalone r10k smoke with Compose:

1. Start the stack:

    ```bash
    docker compose up --build
    ```

2. Ensure the required modules are available locally. For upstream modules, r10k requests to `/v3/*` index metadata and cache artifacts automatically.

3. Keep upstream-only modules in `testdata/r10k/Puppetfile` for smoke testing. Local private modules must be published first; otherwise r10k should fail with "module does not exist".

4. Run the one-shot `r10k` container:

   ```bash
   docker compose up r10k
   ```

After it exits:

```bash
docker compose logs r10k
```

The default `docker-compose.yml` r10k config talks to the service at `http://app` inside the Compose network and passes the local `ADMIN_TOKEN` as `authorization_token`, so smoke tests work with `PUBLIC_MODULE_ACCESS=false`.

### Local OIDC

Compose reads OIDC settings from the environment or `.env`; it defaults to
`WEB_AUTH_MODE=none` so credentials are not stored in YAML. Start from
[`.env.example`](../.env.example). For a local Authentik instance, use a hostname the
browser can resolve, such as `forge.127.0.0.1.nip.io`, and register this exact
redirect URI:

```text
http://forge.127.0.0.1.nip.io:8080/auth/callback
```

The issuer must also be reachable from the `app` container. With Docker Desktop
and an identity provider running on the host, use `host.docker.internal` for the
issuer host while keeping the browser-facing Forge URL as the redirect URI.

## Authentication Diagnostics

The audit event `oidc_login` records success only after the callback verifies the
ID token and creates the local session. The actor is the non-blank
`preferred_username` claim from the verified ID token, falling back to name/email,
email, name, then `subject:<sub>`. Audit attributes retain `oidc_name`, `oidc_email`,
`oidc_email_verified`, `oidc_preferred_username`, and `oidc_subject`; identity details
are visible in the global and team audit's Technical context. A username is a
display value, not a unique identifier or an authorization mapping.
Starting a login is not audited
as successful authentication; old `oidc_login_start` records remain historical.
Login events retain the user's team memberships at login time in `actor_teams`.
The same event appears once in the global audit and in each matching team's
audit. Global administrator access alone does not grant membership in every team.
Older login events without this attribute are not retroactively assigned to teams.

OIDC storage failures log the operation, `request_id`, and underlying database
error. Expired, revoked, or missing sessions do not produce error logs.
Protocol failures log their stage, error type, upstream HTTP status when available,
and recognized OAuth error codes. Raw token responses, authorization codes, JWTs,
and session cookies are not included in these diagnostics.

Management forms and async mutations use the same server-error classification.
Unexpected failures are logged once at the response boundary. HTML responses show
a generic message with `request_id`, not the underlying database or storage error;
async responses return the corresponding status and request ID as JSON.
Validation messages remain visible without generating server-error logs.

Proxy and artifact-stream failures include the request ID and available resource
identity; stream logs also include the outcome and transferred bytes. Client
cancellations and successful `/healthz` and `/readyz` requests are logged at DEBUG.
Failed probes remain visible at INFO, with the underlying service error at ERROR.
Recovered handler panics include a server-side stack trace, never in the response.

## Makefile

Common commands:

```bash
make help
make check
make test-browser
make test-postgres
make test-object-storage
make coverage-check
make coverage-integration-check
make compose-up
make http-smoke
make docker-smoke
make compose-smoke
make r10k
make oidc-preflight
make helm-package
```

`make http-smoke` checks a running HTTP instance: `/healthz`, `/readyz`, the separate metrics listener, public HTML catalog, token login form, read API policy for `PUBLIC_MODULE_ACCESS`, and admin-token read/login. Override `SMOKE_BASE_URL`, `SMOKE_METRICS_URL`, `SMOKE_PUBLIC_MODULE_ACCESS`, and `SMOKE_ADMIN_TOKEN` for non-default instances.

`make docker-smoke` builds the final scratch image and verifies its actual non-root
UID/GID, temporary storage, CA bundle, embedded version, help output, and OCI version
label. Before creating temporary files, it requires `/tmp` to be a real directory
(not a symlink), owned by `0:0`, with mode `1777` including the sticky bit.
It then creates and writes files there as UID/GID `10001:10001`.
A separately built static probe is mounted only for the test: it runs without
external networking, checks the built-in healthcheck against local HTTP/HTTPS
fixtures, rejects redirects, non-200 responses, and untrusted certificates, and
accepts a mounted CA bundle. It runs both with the image's writable `/tmp` and with
a read-only root filesystem plus a `/tmp` tmpfs. The probe is not part of the image.
`make compose-smoke` starts the local Compose stack in detached mode, runs HTTP
smoke, runs r10k one-shot, and returns the r10k exit code.

`make test-browser` starts the Go rendering fixture on the host and runs the browser
suite in the pinned official Playwright Docker image. Dependencies are installed in
an ephemeral container filesystem, so no local Node.js, npm, or Chromium installation
is required and the browser and test-runner versions remain aligned locally and in CI.
Each run builds a fresh fixture binary, binds an available port, and stops that
process during cleanup; an existing server is never reused implicitly. To use an
external fixture, explicitly set both `BROWSER_FIXTURE_URL` (host access) and
`BROWSER_CONTAINER_FIXTURE_URL` (container access).

By default, the Makefile uses `go`, `gofmt`, and `golangci-lint` from `PATH`. Override tools with variables:

Go 1.27.4 or newer is required; it includes the standard-library security fixes
for GO-2026-6809 and GO-2026-6859 (the HTTP/1 `MaxBytesReader` header race).
Docker builds, integration runners, and CI use the same patch version.

```bash
GO=go GOLANGCI_LINT=golangci-lint make check
```

`GOSEC_VERSION` pins the tagged release `v2.30.0`, which uses
`golang.org/x/tools v0.52.0` and supports Go 1.27 export data.
It replaces the temporary upstream commit pin required by older releases.
Package-loading or SSA errors mean the scan failed, even when its summary
reports zero issues.

`make helm-lint` validates unreleased chart sources with the development values
matrix; those values are not intended for production deployment.

Trivy misconfiguration scanning combines `values-gcs.yaml` with `values-dev.yaml`
so the required artifact backend is set and Helm manifests are scanned rather
than skipped. These are rendering inputs only; no GCS connection is made.

## GitHub Actions

Workflow [`CI`](../.github/workflows/ci.yml) runs on pull requests and branch pushes. It delegates the release gates to the reusable [`Checks`](../.github/workflows/checks.yml) workflow. These gates cover formatting, static analysis, coverage, browser regressions, PostgreSQL parity, object-storage integration, packaging, security scans, and release smoke tests.

Workflow [`Release`](../.github/workflows/release.yml) runs only for tags matching `v*.*.*`. It calls the same reusable checks before publishing, without the local Docker Compose config check. For tag `v1.2.3`, it builds:

- GitHub Release assets with binary archives in `dist/*.tar.gz`, `dist/checksums.txt`, and a CycloneDX SBOM in `dist/sbom.cdx.json`;
- a signed multi-arch Docker image `ghcr.io/<owner>/<repo>:v1.2.3` with BuildKit SBOM/provenance attestations; `:latest` is promoted from that version only after the binary release, versioned image, and Helm chart all publish successfully;
- Helm chart `puppet-forge-1.2.3.tgz` with `appVersion: v1.2.3`;
- Helm repository index on GitHub Pages through `helm/chart-releaser-action`.

The workflow first verifies that committed Helm `version` and `appVersion` match the release tag. It then creates a draft GitHub Release, publishes and signs the immutable Docker version, and publishes the unmodified chart from the tagged commit. After every versioned component succeeds, it promotes `:latest` and makes the GitHub Release public.

All publication steps are safe to retry for the same tag: the GitHub Release is edited in place, the versioned image remains content-addressed, and chart-releaser skips an existing chart package. Do not recreate the tag or rebuild different artifacts under the same version.

Before publishing, update `deploy/puppet-forge/Chart.yaml` so `version` equals the release version without the leading `v` and `appVersion` equals the complete tag. Commit that change, then run the complete local release gate with the same canonical version. The gate starts isolated PostgreSQL, SeaweedFS, and fake-gcs-server containers for combined integration coverage and always removes them afterward:

```bash
make release-preflight VERSION=v1.2.3
```

After it succeeds, the guarded release target requires a clean `main` worktree, rejects existing local or remote tags, pushes `main`, verifies the remote commit, creates an annotated tag, and pushes it to start the Release workflow:

```bash
make push-release VERSION=v1.2.3
```

The release workflow publishes the chart index and package to the configured
`gh-pages` branch. Verify a published release with:

```bash
helm repo update puppet-forge
helm search repo puppet-forge/puppet-forge --versions
```

## Blacksmith Publication and Approval Test

`make test-blacksmith` runs the real `puppet-blacksmith` client against an
isolated authenticated Forge with a fresh SQLite database and in-memory artifact
storage. It is required by `release-preflight`, `push-release`, and the reusable
CI checks used by both CI and Release; it is not an optional or allowed-to-fail job.

The test uses the published [VoxBox image](https://github.com/voxpupuli/container-voxbox)
`voxpupuli/voxbox:10.1.4-openvox8.34.0`, pinned by its multi-platform SHA-256 digest
in `Makefile.mk` (Linux amd64 and arm64). Its standard entrypoint is
`bundle exec rake -f /opt/voxbox/Rakefile`; the only task passed to it is
`module:push`. VoxBox's bundled Blacksmith and modulebuilder build the archive
and send multipart `POST /v3/releases`. The test reads the resulting local
`pkg` archive and compares its SHA-256 with the stored release and downloaded bytes.
There is no custom Ruby image, wrapper, image build, gem installation, mock
uploader, curl replacement, external Forge, or corporate Git dependency.
Neither `release` nor `module:release` is run; no Git tags or commits are pushed.

The fixture verifies that publication creates a Pending module and release,
the client archive SHA-256 is preserved, a reader cannot download Pending content,
and a publish-only token cannot access moderation. An administrator signs in to
Manage and submits approval with CSRF protection and the reviewed SHA-256. A
separate team's read token then downloads the archive; the test checks its
SHA-256, metadata, README, Puppet source, and successful publication/moderation
audit events. Anonymous downloads remain rejected after approval.

`VOXBOX_TEST_IMAGE` selects the published VoxBox image, including its bundled
gem versions; overrides must include an explicit `@sha256:` digest. Empty or
unpinned overrides fail instead of silently skipping the gate. Ordinary Go runs
skip the Docker scenario
unless `PUPPET_FORGE_TEST_BLACKSMITH_IMAGE` is set; `make test-blacksmith` always
sets it. Docker Desktop must support `host.docker.internal`; the fixture listens
on an ephemeral host port and requires random tokens. Only the publish token is
passed to the client container, by environment variable name rather than a CLI
value. The container runs with the invoking user's UID/GID, a read-only root
filesystem, temporary `/tmp`, and a writable private module fixture mounted at
`/repo`. Its private `HOME` and generated `pkg` stay in that fixture. Containers,
listeners, temporary files, and SQL fixtures are removed afterward.

```bash
make test-blacksmith
```

This adds a client compatibility gate, not a new service operation: existing
publication, moderation, audit, and download telemetry remains unchanged; no new
metric, alert, dashboard panel, or deployment configuration is required.

## OpenVox 8 and 9 Installer Tests

`make test-openvox`, `make release-preflight`, and `make push-release` require
both the standard OpenVox 8 and OpenVox 9 installer tests. Reusable CI checks
run them as separate required matrix jobs; failure of one does not cancel the
other. Pushing a tag directly cannot bypass these release gates.
`OPENVOX_TEST_IMAGE` defaults to
`ghcr.io/openvoxproject/openvoxagent:8.31.0`, pinned by digest in `Makefile.mk`; override it with an
[official OpenVox agent image](https://github.com/OpenVoxProject/container-openvoxagent)
of major version 8, preferably pinned by digest.

The official agent container repository does not yet publish a version 9 image.
`make openvox9-image` builds a separate non-root test image from
`testdata/openvox/Dockerfile`: Debian 13 pinned by digest, a SHA-256-checked
repository bootstrap package, and OpenVox `9.5.0-1+debian13` from the official
signed APT repository. `OPENVOX9_PACKAGE_VERSION` pins the package;
`OPENVOX9_TEST_IMAGE` defaults to the corresponding local image tag. Supplying
another image skips this build, but the installer must identify itself as 9.x.
The image is used only for tests, not as the Forge runtime. Empty image overrides
fail rather than silently skipping the gate. Both tests verify the actual major
version inside the container.

The wrapper creates a private writable `HOME` before its first `puppet --version`
call, so a numeric non-root UID does not attempt to initialize `/.puppetlabs`.
That home and the installer configuration are removed on exit, including a
version mismatch; a shell regression test covers both major versions without Docker.

The test starts an ephemeral authenticated Forge and upstream JSON fixture,
then runs the unmodified installer inside Docker:

```bash
make test-openvox
make test-openvox8
make test-openvox9
```

The fixture contains valid synthetic archives for Common 1.0.0, apt 11.4.0,
and stdlib 10.1.0, including dependencies and an `openvox` requirement covering
both major versions. These are synthetic fixtures, not a declaration that these
real module versions support OpenVox 9. The upstream modules are initially
absent from SQL and their archives are absent from object storage. It rejects
anonymous V3 access and checks first-query catalog indexing, artifact download,
and warm-cache installation with fresh client
directories. Containers, listeners, and SQL fixtures are removed afterward.
This verifies protocol compatibility, not the contents of real upstream or
private modules. Ordinary Go checks skip it unless
`PUPPET_FORGE_TEST_OPENVOX_IMAGE` (8) or `PUPPET_FORGE_TEST_OPENVOX9_IMAGE` (9)
is set. Each major gets its own fresh fixture. Docker Desktop must allow container
access to `host.docker.internal`; the temporary fixture listens on an ephemeral
host port and requires a random token.

For actual modules through an already running local Forge with
`PUBLIC_MODULE_ACCESS=false`:

```bash
export OPENVOX_READ_TOKEN='<read-token>'
export OPENVOX_COMMON_MODULE='<owner-common>'
make openvox-smoke OPENVOX_TEST_IMAGE=ghcr.io/openvoxproject/openvoxagent:8.31.0
```

For version 9, first build the test image, then use its tag with
`OPENVOX_EXPECTED_MAJOR=9` in the environment. The smoke script defaults to
major 8 and rejects an image whose actual installer major differs. This checks
real module metadata as published; it never broadens compatibility requirements.

`OPENVOX_FORGE_URL` defaults to `http://host.docker.internal:8080` in the container.
Override it for another reachable Forge origin. `OPENVOX_COMMON_VERSION`
overrides 1.0.0. Omitting Common explicitly skips that private acceptance case.
The smoke uses standard `forge_authorization`, verifies installed metadata,
does not disable dependency resolution or checksums, and does not patch Ruby.
Credentials are stored only in a temporary private config.

The full project-specific sshd check and its 100% resource-coverage gate must
still run in the owning module repository. Neither fixture nor smoke establishes
that result. Investigate intermittent `503` separately using request IDs and
server logs; do not hide it with retries or claim an unverified cause.

Catalog regressions run on SQLite and, with `PUPPET_FORGE_TEST_POSTGRES_DSN`,
on isolated PostgreSQL schemas with independent connection pools for two replicas.
`make test-postgres` and PostgreSQL integration coverage include these HTTP cases
as well as store parity. They cover rollback before the completion marker,
expired/replaced leases, concurrent moderation during HTTP fetch, empty/version/
offset filters, retries, and preservation of local releases. Tests are added,
not automatically executed by documentation or this change.

## Additional Documentation

- Changelog: [CHANGELOG.md](CHANGELOG.md)

- Runtime and multi-instance schemas: [SCHEMA.md](SCHEMA.md)
- Metrics: [METRICS.md](METRICS.md)
- Architecture: [ARCHITECTURE.md](ARCHITECTURE.md)
- Backup and restore: [BACKUP_RESTORE.md](BACKUP_RESTORE.md)
- Grafana dashboard: [examples/grafana/puppet-forge-dashboard.json](../examples/grafana/puppet-forge-dashboard.json)
- Prometheus rules: [examples/prometheus/alerts/puppet-forge.yml](../examples/prometheus/alerts/puppet-forge.yml)
