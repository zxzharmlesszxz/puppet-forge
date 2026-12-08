# Deployment and Operations

[Project overview](../README.md) | [Українська версія](DEPLOYMENT.uk.md)

Production configuration, access control, storage, observability, and Kubernetes
deployment.

> **Operational map:** [SCHEMA.md](SCHEMA.md) documents single-instance and
> multi-instance runtime flows, shared-state boundaries, safety mechanisms, and
> point-by-point verification procedures.

## Read Authorization Diagnostics

With `LOG_LEVEL=debug`, `read authorization rejected` events identify failed
protected reads by `request_id`. `authorization_present` indicates whether the
header is nonempty; `authorization_multiple` flags repeated headers.
`authorization_scheme` is a fixed category (`none`, `bearer`, or `other`), never
the client-supplied scheme text.

The `reason` distinguishes missing authorization, unsupported schemes, empty
Bearer credentials, whitespace inside credentials (including a doubled Bearer
prefix), and `token_unknown_or_inactive_in_snapshot`. The last category cannot
distinguish an unknown token from a revoked or expired token: inactive records
are excluded from the authorization snapshot. `token_inactive_in_store` means
the snapshot matched but the live SQL check rejected the token. Configuration
and token-store failures have separate reasons and retain HTTP 503 responses.
These events never include credentials, prefixes, token lengths, or digests.

## Configuration

See [`.env.example`](../.env.example).

Runtime parameters can be passed either through environment variables or command-line flags. Environment variables are still supported, and command-line flags override environment values when both are set.

The binary prints its build version and exits with:

```bash
puppet-forge --version
```

The runtime container uses `scratch`: a static Go binary, a CA certificate bundle,
and writable `/tmp`, running as UID/GID `10001:10001`. It has no shell, package
manager, `wget`, or `id`. The image copies `/tmp` as a child of a prepared rootfs
tree, preserving owner `0:0` and mode `1777` (including the sticky bit), rather
than relying on destination permissions when copying an empty directory.
With a read-only root filesystem, mount writable `/tmp`
(the Helm chart already provides an `emptyDir`). For private certificate
authorities, mount a PEM bundle and set `SSL_CERT_FILE`, or mount a certificate
directory and set `SSL_CERT_DIR`; never disable TLS verification.

Compose uses the built-in probe instead of an external HTTP client:

```bash
puppet-forge healthcheck
puppet-forge healthcheck --url http://127.0.0.1:8080/readyz --timeout 2s
```

The default endpoint is `http://127.0.0.1:8080/healthz`, with a two-second timeout.
Only HTTP 200 succeeds; redirects are not followed. The probe connects directly,
ignoring proxy environment variables, and verifies HTTPS certificates. It does
not load application configuration, connect to the database, or initialize metrics.
Set `--url` explicitly when the HTTP listener uses a different port or address.
Kubernetes continues to use its existing HTTP liveness/readiness probes.

Flag names are the lowercase kebab-case form of the environment variable name:

```text
DATABASE_DSN -> --database-dsn
LOG_LEVEL -> --log-level
MANAGE_SESSION_SECRET -> --manage-session-secret
ACCESS_TOKEN_PEPPER -> --access-token-pepper
TRUSTED_PROXY_CIDRS -> --trusted-proxy-cidrs
TRUST_FORWARDED_HEADERS -> --trust-forwarded-headers
ALLOWED_PUBLIC_HOSTS -> --allowed-public-hosts
README_IMAGE_ALLOWED_HOSTS -> --readme-image-allowed-hosts
PUBLIC_MODULE_ACCESS -> --public-module-access
OIDC_SCOPES -> --oidc-scopes
OIDC_SIGNING_ALGORITHMS -> --oidc-signing-algorithms
UPSTREAM_PROXY_JSON_CACHE_TTL -> --upstream-proxy-json-cache-ttl
UPSTREAM_PROXY_JSON_STALE_TTL -> --upstream-proxy-json-stale-ttl
```

Example:

```bash
puppet-forge \
  --database-dsn "postgres://forge:forge@postgres:5432/forge?sslmode=disable" \
  --admin-token "replace-me-bootstrap-token" \
  --artifact-backend s3 \
  --artifact-endpoint "http://seaweedfs:8333" \
  --artifact-bucket "puppet-forge-artifacts" \
  --public-module-access=false
```

## Environment Variables

| Variable                         | Default                          | Required                       | Description                                                                                                                                                                                                                                                                                          |
| -------------------------------- | -------------------------------- | ------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `APP_ENV`                        | `dev`                            | no                             | Runtime environment name for logs and diagnostics.                                                                                                                                                                                                                                                   |
| `LOG_LEVEL`                      | `info`                           | no                             | Minimum structured log level: `debug`, `info`, `warn`, or `error`. At `debug`, the service emits request-start, authorization/session/CSRF, OIDC flow, upstream request/cache, and refresh-lease diagnostics without logging credentials or session secrets. Command-line equivalent: `--log-level`. |
| `HTTP_ADDR`                      | `:8080`                          | no                             | HTTP listen address inside the process or container.                                                                                                                                                                                                                                                 |
| `METRICS_ADDR`                   | `:9090`                          | no                             | Separate Prometheus listener. It must differ from `HTTP_ADDR` and should be network-restricted to Prometheus.                                                                                                                                                                                        |
| `READ_HEADER_TIMEOUT`            | `10s`                            | no                             | Maximum time to read request headers. Must be greater than zero.                                                                                                                                                                                                                                     |
| `READ_TIMEOUT`                   | `0s`                             | no                             | Maximum time to read an entire HTTP request. The default disables the whole-request deadline so large or slow module uploads can stream; header and body-size limits remain enforced. Set a positive Go duration only when the deployment can guarantee a sufficient upload rate.                    |
| `WRITE_TIMEOUT`                  | `0s`                             | no                             | Maximum time to write an entire HTTP response. The default disables the whole-response deadline so large or slow artifact downloads can stream; enforce client transfer limits at the ingress when needed.                                                                                           |
| `IDLE_TIMEOUT`                   | `60s`                            | no                             | Maximum keep-alive idle time between HTTP requests. Must be greater than zero.                                                                                                                                                                                                                       |
| `HTTP_MAX_HEADER_BYTES`          | `1048576`                        | no                             | Maximum request-header size in bytes; accepted range is 4096 through 16777216.                                                                                                                                                                                                                       |
| `SHUTDOWN_TIMEOUT`               | `10s`                            | no                             | Graceful shutdown timeout.                                                                                                                                                                                                                                                                           |
| `DATABASE_BACKEND`               | inferred from `DATABASE_DSN`     | no                             | Metadata backend: `postgres` or `sqlite`. Set it explicitly in Helm so topology validation does not depend on reading Secret contents.                                                                                                                                                               |
| `DATABASE_DSN`                   | empty                            | yes                            | Metadata store DSN. `postgres://...` and `postgresql://...` enable PostgreSQL; `sqlite:///path/file.db` enables SQLite.                                                                                                                                                                              |
| `DATABASE_MAX_CONNS`             | `10`                             | no                             | Maximum PostgreSQL pool connections per replica. Size this together with the HPA maximum so all replicas remain within the database connection budget.                                                                                                                                               |
| `DATABASE_MIN_CONNS`             | `0`                              | no                             | Minimum PostgreSQL pool connections kept by each replica.                                                                                                                                                                                                                                            |
| `DATABASE_MAX_CONN_LIFETIME`     | `1h`                             | no                             | Maximum lifetime of a PostgreSQL pooled connection; zero disables lifetime expiry.                                                                                                                                                                                                                   |
| `DATABASE_MAX_CONN_IDLE_TIME`    | `30m`                            | no                             | Maximum idle time of a PostgreSQL pooled connection; zero disables idle expiry.                                                                                                                                                                                                                      |
| `ADMIN_TOKEN`                    | empty                            | when DB access config is empty | Runtime bootstrap/break-glass admin token of at least 32 bytes when set. It is not stored in the database and is used to bootstrap access through `/manage/teams` and `/manage/admin/access`. Generate an independent random value; do not reuse either server-side secret.                          |
| `ACCESS_TOKEN_PEPPER`            | empty                            | yes                            | Shared secret of at least 32 bytes used for HMAC-SHA256 hashing of persisted tokens with `read` or `publish` roles. Keep it stable across all replicas and include it in backup/restore procedures; losing it invalidates stored tokens.                                                             |
| `ACCESS_TOKEN_HISTORY_TTL`       | `2160h`                          | no                             | Retention period for metadata of expired and revoked access tokens. Cleanup runs asynchronously under a cross-replica SQL lease immediately after startup and daily; `0` keeps inactive token history indefinitely. Active tokens are never removed by this cleanup.                                 |
| `DELETED_RELEASE_TTL`            | `2160h`                          | no                             | Legacy compatibility setting for historical tombstone cleanup. Schema 11 removes old deletion bans; new deletes create no tombstones and do not depend on this TTL.                                                                                                                                  |
| `MANAGE_SESSION_SECRET`          | empty                            | yes                            | Independent shared secret of at least 32 bytes for HMAC-hashing opaque server-side `/manage` session IDs. Keep it stable and identical on every replica. It must differ from `ACCESS_TOKEN_PEPPER`; rotating either secret invalidates only its own credential class.                                |
| `ARTIFACT_BACKEND`               | `gcs`                            | no                             | Artifact backend for module tarballs: `gcs` or `s3`.                                                                                                                                                                                                                                                 |
| `ARTIFACT_ENDPOINT`              | `https://storage.googleapis.com` | for `s3`; optional for `gcs`   | Object storage endpoint. For `gcs`, this may point to an emulator/custom host. For `s3`, this is the S3-compatible endpoint.                                                                                                                                                                         |
| `ARTIFACT_BUCKET`                | empty                            | yes                            | Bucket/container for module tarballs and upstream artifact cache.                                                                                                                                                                                                                                    |
| `ARTIFACT_PROJECT`               | empty                            | when GCS provisioning enabled  | GCP project used only to create a missing GCS bucket when `ARTIFACT_ENSURE_BUCKET=true`. Not used by normal object operations or `s3`.                                                                                                                                                               |
| `ARTIFACT_ENSURE_BUCKET`         | `false`                          | no                             | When `true`, checks for the configured GCS bucket at startup and creates it when absent. Keep this disabled in production so the runtime identity needs only object permissions; enable it for local emulators or an explicitly privileged provisioning identity.                                    |
| `ARTIFACT_GCS_ANONYMOUS`         | `false`                          | no                             | Disables GCS authentication. Enable only for a local emulator; custom production endpoints use normal application-default credentials unless this is explicitly set.                                                                                                                                 |
| `ARTIFACT_PREFIX`                | `modules`                        | no                             | Bucket prefix for locally published modules.                                                                                                                                                                                                                                                         |
| `ARTIFACT_REGION`                | `us-east-1`                      | no                             | Region used by the S3-compatible client.                                                                                                                                                                                                                                                             |
| `ARTIFACT_ACCESS_KEY_ID`         | empty                            | for private `s3`               | Access key for S3-compatible storage.                                                                                                                                                                                                                                                                |
| `ARTIFACT_SECRET_ACCESS_KEY`     | empty                            | for private `s3`               | Secret key for S3-compatible storage.                                                                                                                                                                                                                                                                |
| `ARTIFACT_PATH_STYLE`            | `true`                           | no                             | Enables path-style S3 URLs. Useful for SeaweedFS, GCS interoperability, and local endpoints.                                                                                                                                                                                                         |
| `PUBLIC_BASE_URL`                | empty                            | no                             | Optional fallback for building absolute URLs. If empty, the service derives URLs from the validated request host and, when explicitly trusted, forwarded host/proto.                                                                                                                                 |
| `ALLOWED_PUBLIC_HOSTS`           | empty                            | no                             | Optional comma- or space-separated allowlist of accepted public hosts, with optional ports. Disallowed hosts receive `421`; an entry without a port accepts that hostname on any port.                                                                                                               |
| `README_IMAGE_ALLOWED_HOSTS`     | See README Images and Badges     | no                             | Exact HTTPS image hosts for README badges, separated by commas or spaces. Empty disables external images; see README Images and Badges.                                                                                                                                                              |
| `TRUSTED_PROXY_CIDRS`            | empty                            | no                             | Comma- or space-separated direct ingress/reverse-proxy CIDRs. Use `*` for "trust all direct peers" (diagnostic only), or `0.0.0.0/0,::/0` as equivalent explicit form. These CIDRs may supply forwarded client identity and, only with `TRUST_FORWARDED_HEADERS=true`, forwarded host/proto.         |
| `TRUST_FORWARDED_HEADERS`        | `false`                          | no                             | Accept validated `Forwarded`/`X-Forwarded-*` values only when the direct peer belongs to `TRUSTED_PROXY_CIDRS`. Otherwise every forwarded variant is removed before routing.                                                                                                                         |
| `PUBLIC_MODULE_ACCESS`           | `false`                          | no                             | Controls anonymous read API and download access, not the public HTML catalog or module descriptions. If false, read authentication is required for APIs, archives and extracted files. Mutation and administration routes remain protected.                                                          |
| `PUBLISH_ALLOWED_CIDRS`          | empty                            | no                             | Client CIDRs allowed to publish through API and Manage; empty disables the additional IP restriction.                                                                                                                                                                                                |
| `ACTIVE_RELEASE_TTL`             | `720h`                           | no                             | How long a release is considered active/in use after an r10k or `puppet module install` request. Normal deletion protects active/latest versions; an owning team administrator or global administrator can explicitly override that protection with a reason and exact confirmation.                 |
| `RELEASE_CONSUMER_TTL`           | `4320h`                          | no                             | Retention for named access-token observations of concrete module archive downloads. Set to `0s` to retain observations without automatic cleanup.                                                                                                                                                    |
| `SECURITY_HSTS_ENABLED`          | `false`                          | no                             | Enables the `Strict-Transport-Security` response header. Keep disabled for local HTTP and enable only when the public endpoint is always HTTPS.                                                                                                                                                      |
| `WEB_AUTH_MODE`                  | `none`                           | no                             | Web auth mode: `none` or `oidc`. API token auth is independent from this setting.                                                                                                                                                                                                                    |
| `OIDC_ISSUER_URL`                | empty                            | for `WEB_AUTH_MODE=oidc`       | OIDC issuer discovery URL, for example an Authentik application provider URL.                                                                                                                                                                                                                        |
| `OIDC_CLIENT_ID`                 | empty                            | for `WEB_AUTH_MODE=oidc`       | OIDC client ID.                                                                                                                                                                                                                                                                                      |
| `OIDC_CLIENT_SECRET`             | empty                            | for `WEB_AUTH_MODE=oidc`       | OIDC client secret.                                                                                                                                                                                                                                                                                  |
| `OIDC_REDIRECT_URL`              | empty                            | no                             | Explicit callback URL. If empty, the callback URL is built from the current request base URL as `/auth/callback`; this is recommended for multi-ingress deployments.                                                                                                                                 |
| `OIDC_LOGOUT_URL`                | auto-discovery/empty             | no                             | Provider end-session URL. If unset, the service tries to read `end_session_endpoint` from OIDC discovery.                                                                                                                                                                                            |
| `OIDC_COOKIE_SECRET`             | empty                            | for `WEB_AUTH_MODE=oidc`       | Secret of at least 32 bytes used to encrypt the transient state cookie and HMAC opaque SQL-backed OIDC session IDs. Must remain stable and identical across replicas.                                                                                                                                |
| `OIDC_SCOPES`                    | `openid profile email`           | no                             | Space-separated OIDC scopes. `openid` is always included; add provider-specific scopes such as `groups` when group claims require one.                                                                                                                                                               |
| `OIDC_SIGNING_ALGORITHMS`        | `RS256`                          | no                             | Space-separated allowlist of asymmetric ID-token signing algorithms. Supported values: `RS*`, `PS*`, `ES*`, and `EdDSA`; symmetric algorithms and `none` are rejected.                                                                                                                               |
| `UPSTREAM_URL`                   | `https://forgeapi.puppet.com`    | no                             | Upstream Puppet Forge API used when a module is not available locally.                                                                                                                                                                                                                               |
| `UPSTREAM_PROXY_JSON_CACHE_TTL`  | `5m`                             | no                             | In-memory cache TTL for upstream JSON GET/HEAD responses such as `/v3/modules/...` and `/v3/releases/...`. It does not control object-storage tarball caching for `/v3/files/...`. `0s` effectively disables the JSON response cache.                                                                |
| `UPSTREAM_PROXY_JSON_STALE_TTL`  | `1h`                             | no                             | Maximum time after `UPSTREAM_PROXY_JSON_CACHE_TTL` during which stale JSON may be served if upstream Forge fails or is unavailable. `0s` disables stale fallback.                                                                                                                                    |
| `FORGE_CACHE_MAX_BODY_BYTES`     | `1048576`                        | no                             | Maximum upstream JSON response body size that may be stored in the in-memory proxy cache.                                                                                                                                                                                                            |
| `MODULE_UPLOAD_MAX_BYTES`        | `134217728`                      | no                             | Maximum Puppet module archive size in bytes. Multipart framing has a separate bounded allowance; oversized archives return `413 Request Entity Too Large` and are not fully read into memory.                                                                                                        |
| `UPSTREAM_ARTIFACT_MAX_BYTES`    | `134217728`                      | no                             | Maximum upstream tarball size accepted from `/v3/files/...`, both for object-storage cache and bypass mode. An oversized upstream response is treated as an invalid gateway response and returns `502 Bad Gateway`.                                                                                  |
| `UPSTREAM_ARTIFACT_ORPHAN_TTL`   | `24h`                            | no                             | Grace period before a lease-elected worker removes an unreferenced object under `upstream-cache/`. Referenced objects are retained. Zero disables this cleanup.                                                                                                                                      |
| `UPSTREAM_SYNC_INTERVAL`         | `0s`                             | no                             | Background refresh interval for already cached upstream modules. `0s` disables background refresh.                                                                                                                                                                                                   |
| `UPSTREAM_SYNC_LIMIT`            | `1000`                           | no                             | Maximum number of upstream modules processed by one refresh cycle.                                                                                                                                                                                                                                   |
| `UPSTREAM_SYNC_CONCURRENCY`      | `8`                              | no                             | Maximum number of upstream modules refreshed concurrently within the elected refresh replica.                                                                                                                                                                                                        |
| `METRICS_MODULE_LIMIT`           | `10000`                          | no                             | Maximum number of owner series exported by inventory metrics during one collection pass.                                                                                                                                                                                                             |
| `METRICS_RELEASE_CONSUMER_LIMIT` | `10000`                          | no                             | Maximum number of token/module/version consumer records exported in the cached metrics snapshot.                                                                                                                                                                                                     |
| `METRICS_REFRESH_INTERVAL`       | `30s`                            | no                             | Base interval for rebuilding each replica's inventory-metric snapshot from shared SQL. A small random jitter prevents replicas from querying SQL simultaneously.                                                                                                                                     |
| `RECONCILE_ARTIFACTS`            | `false`                          | no                             | Run one-shot SQL/object-storage reconciliation, emit JSON, and exit without starting listeners.                                                                                                                                                                                                      |
| `RECONCILE_REPAIR`               | `false`                          | no                             | With reconciliation enabled, delete only orphan objects; missing/corrupt release records remain untouched.                                                                                                                                                                                           |

## Login Rate-Limit Failures

If the login page reports `login rate limit service is unavailable`, the shared
database-backed limiter failed; this is not an exhausted login quota. Login is
blocked and the response is HTTP 503. The server logs `shared rate limit check failed`
with `request_id`, `scope`, and the underlying error. Use that error to diagnose
database availability, schema, or query failures. Do not disable the limiter to
work around the failure.

## README Images and Badges

The administrator controls external image sources through
`README_IMAGE_ALLOWED_HOSTS`, a comma- or space-separated list of exact
hostnames. The default is
`img.shields.io,github.com,coveralls.io,s3.amazonaws.com,www.puppetmodule.info`. Setting a custom list
replaces the default; explicitly setting it to an empty string disables external images.
Local archive images and `data:` images remain allowed.
Markdown image URLs using `http://` are upgraded to `https://` before rendering;
the same host allowlist still applies. Ordinary links are not changed.

For Helm, configure the same value in your values file:

```yaml
config:
  README_IMAGE_ALLOWED_HOSTS: "img.shields.io,github.com,coveralls.io,s3.amazonaws.com,www.puppetmodule.info,badges.example.com"
```

Only HTTPS images from these exact hosts are permitted by CSP. Subdomains must
be listed separately; wildcards, schemes, ports, paths, and CSP directives are
rejected at startup. README authors cannot change this allowlist. Add a host
only after verifying the image URL and trusting its operator.

Redirect destinations must also be allowed. Coveralls redirects its badges to
`s3.amazonaws.com`; permitting only `coveralls.io` is insufficient. The S3 host
is shared: this permission allows HTTPS images from other buckets on that host
as well, not just Coveralls. A custom allowlist can omit it to block those images.

Images are loaded directly by the browser, not proxied through Forge, so the
provider can see the reader's IP address. A blocked or failed image is replaced
with its `alt` caption, or `Image unavailable` if the caption is empty. An image
that successfully loads and itself says `404 badge not found` is displayed as
provided; fix that badge URL in the module README.

## Artifact Storage

- `ARTIFACT_BACKEND=gcs` uses Google Cloud Storage.
- `ARTIFACT_ENDPOINT` defaults to `https://storage.googleapis.com`; override it for a custom GCS host, emulator, or S3-compatible endpoint. GCS API requests and artifact URLs both use this endpoint without changing process-global emulator environment variables.
- `ARTIFACT_BUCKET` sets the bucket for artifacts.
- `ARTIFACT_PROJECT` identifies the project only when startup bucket provisioning is enabled.
- Production GCS runtime access requires object create/get/delete/list permissions on the pre-provisioned bucket (for example `roles/storage.objectAdmin` scoped to that bucket). `ARTIFACT_ENSURE_BUCKET=true` additionally requires `storage.buckets.get` and `storage.buckets.create`; keep it disabled for the workload identity unless bucket provisioning is intentional.
- `ARTIFACT_PREFIX` sets the prefix for locally published module artifacts.
- `ARTIFACT_BACKEND=s3` uses S3-compatible object storage, including GCS interoperability, SeaweedFS, or Ceph. The backend must atomically enforce `If-None-Match: *` on `PutObject`; this is required for immutable create-only artifact writes and is covered by the integration test for supported backends.
- For `s3`, set `ARTIFACT_ENDPOINT`, `ARTIFACT_BUCKET`, `ARTIFACT_ACCESS_KEY_ID`, and `ARTIFACT_SECRET_ACCESS_KEY`.
- `ARTIFACT_PATH_STYLE=true` is useful for GCS/SeaweedFS-style endpoints.

### GCS Service Account Authentication

The service uses [Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials) when `ARTIFACT_BACKEND=gcs` and `ARTIFACT_GCS_ANONYMOUS=false`. On GKE, use [Workload Identity Federation for GKE](https://cloud.google.com/kubernetes-engine/docs/how-to/workload-identity) instead of storing a long-lived service-account key in Kubernetes.

Create or select a Google service account and grant it object access only to the
artifact bucket. The bucket should normally be provisioned separately from the
application:

```bash
export PROJECT_ID="my-gcp-project"
export GSA_NAME="puppet-forge"
export GSA_EMAIL="${GSA_NAME}@${PROJECT_ID}.iam.gserviceaccount.com"
export NAMESPACE="puppet-forge"
export KSA_NAME="puppet-forge"
export BUCKET="puppet-forge-artifacts"

gcloud services enable iamcredentials.googleapis.com --project="${PROJECT_ID}"
gcloud iam service-accounts create "${GSA_NAME}" --project="${PROJECT_ID}"
gcloud storage buckets add-iam-policy-binding "gs://${BUCKET}" \
  --member="serviceAccount:${GSA_EMAIL}" \
  --role="roles/storage.objectAdmin"
gcloud iam service-accounts add-iam-policy-binding "${GSA_EMAIL}" \
  --project="${PROJECT_ID}" \
  --member="serviceAccount:${PROJECT_ID}.svc.id.goog[${NAMESPACE}/${KSA_NAME}]" \
  --role="roles/iam.workloadIdentityUser"
```

If the Google service account already exists, omit its creation command. The
principal applying the bucket binding needs permission to update the bucket IAM
policy; the Puppet Forge workload itself needs only `roles/storage.objectAdmin`
on that bucket. This role covers the object create, read, list, and delete
operations used by publication, downloads, reconciliation, and cleanup.

Configure the chart to create a Kubernetes ServiceAccount with the matching name
and GKE annotation:

```yaml
serviceAccount:
  create: true
  name: puppet-forge
  annotations:
    iam.gke.io/gcp-service-account: puppet-forge@my-gcp-project.iam.gserviceaccount.com

config:
  ARTIFACT_BACKEND: gcs
  ARTIFACT_ENDPOINT: https://storage.googleapis.com
  ARTIFACT_BUCKET: puppet-forge-artifacts
  ARTIFACT_PROJECT: my-gcp-project
  ARTIFACT_ENSURE_BUCKET: "false"
  ARTIFACT_GCS_ANONYMOUS: "false"
```

The annotation and the `roles/iam.workloadIdentityUser` binding are both
required. GKE Standard clusters must also have the GKE metadata server enabled
on every node pool that may run the Pods; GKE Autopilot enables Workload Identity
Federation automatically. The chart keeps `automountServiceAccountToken=false`
because the service does not call the Kubernetes API; GKE identity is supplied
through the metadata server.

After deployment, verify the Kubernetes ServiceAccount annotation and publish a
small module through the normal API or management UI. A successful upload and
download verifies create and read access; deletion or artifact reconciliation
also verifies list and delete access:

```bash
kubectl -n "${NAMESPACE}" get serviceaccount "${KSA_NAME}" -o yaml
kubectl -n "${NAMESPACE}" logs -l app.kubernetes.io/name=puppet-forge --tail=100
```

Outside GKE, the same client follows the normal ADC chain. A platform workload
identity is preferred. If a service-account JSON key is unavoidable, mount it as
a read-only file and set `GOOGLE_APPLICATION_CREDENTIALS` to that path through
the platform's secret injection mechanism. The Helm chart deliberately does not
create or store long-lived Google service-account keys.

## Database Backend

PostgreSQL uses independent data and advisory-lock pools so lock waiters cannot
starve SQL mutations. `DATABASE_MAX_CONNS` limits each pool: budget up to
`2 * DATABASE_MAX_CONNS` connections per replica, multiplied by the HPA maximum.
`DATABASE_MIN_CONNS` applies only to the data pool.

- `DATABASE_DSN=postgres://...` enables PostgreSQL.
- `DATABASE_DSN=sqlite:///data/puppet-forge.db` enables SQLite.
- The database backend is selected from the DSN scheme; no separate `DB_BACKEND` setting is required.
- PostgreSQL is the production-oriented backend for multi-replica deployments. SQLite is suitable for local and single-writer deployments; its refresh lease uses SQLite transaction locking rather than PostgreSQL `FOR UPDATE NOWAIT`.

## Access Control

Access configuration is stored only in SQL tables:

- `access_teams`;
- `access_tokens`;
- `access_oidc_mappings`.

`ACCESS_JSON` is no longer used.

One team owns exactly one namespace with the same name. Additional namespaces
must be separate teams, with their own administrators and tokens.
The removed JSON fields `extra_publish_spaces` and `publish_owners` are rejected.
During database upgrades, legacy namespace assignments become independent teams
without inheriting credentials or OIDC mappings. Existing teams and module
releases are preserved; the obsolete assignment table is removed.
Before writing namespace changes, migration rejects names differing only by
letter case, including conflicts between existing teams and legacy assignments.
The error names the conflict; the legacy table and access configuration remain
unchanged. Resolve the conflicting assignments explicitly and retry. Do not
blindly lowercase namespaces: module identities retain their original case.
The current schema version is 12, adding `oidc_sessions.preferred_username` with
an empty default for existing sessions. They keep the old audit-actor fallback
until the next OIDC login. Historical audit events are not rewritten.
Schema 11 introduced catalog completion and durable source provenance.
Its migration removes legacy Deleted states and tombstones, invalidates
related catalog completion, and preserves explicit Blocked states and audit events.
Source provenance is backfilled from surviving releases and catalog records;
it cannot infer the source of data completely erased before this upgrade.
Use audit history or a backup to identify such historical local modules before
allowing an identically named upstream import. Stop older replicas before the
migration and use a database backup if a rollback is required.

Important rules:

Saving Team Access changes only fields exposed by that form. Existing subject
and domain mappings and token records are retained for both team and global
administrators. Submitting an empty visible field explicitly clears that field;
hidden mapping fields cannot be changed by adding parameters to the form.

- `ADMIN_TOKEN` is a runtime-only bootstrap/break-glass admin token and is not persisted in SQL.
- Persisted access tokens are generated as opaque credentials, returned only once, and stored as HMAC-SHA256 digests with a visible prefix and lifecycle metadata. Each new token has a required operator-facing name and a `read` or `publish` role; an active name/role pair must be unique within its team. Set the same `ACCESS_TOKEN_PEPPER` on every replica. Every protected bearer request checks the token ID's active state in SQL, so revocation and expiration apply across replicas immediately after commit. The management page uses one creation form and paginates the unified active-token list and inactive history independently; each list defaults to 20 records and supports a persisted choice of 10, 20, 50, or 100. `ACCESS_TOKEN_HISTORY_TTL` removes old expired/revoked metadata.
- If the DB contains no effective access credential and `ADMIN_TOKEN` is not set, the service refuses to start.
- On a clean start, log in with `ADMIN_TOKEN`, create teams under `/manage/teams`, and configure team readers, team admins and tokens. Configure global OIDC access under `/manage/admin/access`; `/manage/admin/spaces` is a read-only namespace inventory.
- Every token value must be globally unique across teams and access roles. Reusing a token with the `read` or `publish` role, or reusing an admin token, is rejected without exposing the token in the error.
- `platform-admin` is a reserved configuration identity for global admin tokens and OIDC mappings. It cannot be created or used as a publishing team or module space.
- Team names and their namespaces use `[A-Za-z0-9]+` and are unique without regard to letter case.
- The HTML catalog (`/` and module description pages) remains public regardless of `PUBLIC_MODULE_ACCESS`. Archive downloads, extracted files and read APIs have separate read authentication.
- Read tokens allow read API, download, and `/v3/*` access.
- Tokens with the `publish` role allow read and immutable publish access only within permitted publishing spaces; they cannot replace an existing version or delete modules.
- Global administrators may replace an existing local release in any writable space. Team administrators may replace one only in their managed primary team space. Replacement uploads a new content-addressed object, atomically switches SQL metadata, and queues the superseded object for durable deletion; clients that cached the previous checksum may need to retry.
- Deleting modules and versions is allowed for global admins in any namespace and for OIDC team admins only in their primary team space.
- Official Forge imports can be deleted only by global administrators, even if their owner matches a team name. Any module containing an upstream release is protected, including mixed local/upstream modules. This applies to normal and forced deletion through both the API and Manage.
- One team owns one namespace. Create a separate team for a shared namespace and configure that team's membership.
- OIDC team-admin mappings allow editing tokens and OIDC groups only for the mapped team.
- OIDC admin mappings grant global access to `/manage/admin/*` and delete access in any namespace.
- `PUBLIC_MODULE_ACCESS=false` requires a token with read, publish, or admin privileges for install/API routes: read API, release downloads, extracted module files, and `/v3/*`.
- `PUBLIC_MODULE_ACCESS=true` opens those install/API routes without a token so r10k and `puppet module install` can fetch modules without an Authorization header.
- `PUBLIC_MODULE_ACCESS=true` does not open publish, delete, `/manage`, or `/manage/admin/*`.

## Publish Source Allowlist

`PUBLISH_ALLOWED_CIDRS` (CLI: `--publish-allowed-cidrs`) restricts archive
publication by client IP, in addition to credential and namespace checks.
It applies to `POST /api/v1/modules`, `POST /v3/releases` (PDK), and uploads or
replacements through Manage, including team forms. Global administrators do not
bypass it. Reads/downloads and upstream imports are unaffected.

The default is empty: no additional IP restriction. Use comma- or
whitespace-separated native IPv4/IPv6 CIDRs, with `/32` or `/128` for individual
addresses. Invalid entries, bare IPs, wildcard aliases (`*`, `all`), and
IPv4-mapped IPv6 CIDRs prevent startup. Use native IPv4 CIDRs for IPv4 clients.

The repository's Docker Compose file forwards `PUBLISH_ALLOWED_CIDRS` from the
host environment or `.env` into the application container. For example:

```dotenv
PUBLISH_ALLOWED_CIDRS=192.0.2.10/32,2001:db8:1234::/48
```

Recreate the application container after changing its environment. This setting
does not configure an ingress allowlist; it is enforced by Forge itself.

Helm values example (replace documentation addresses with actual CI/VPN egress
networks and direct proxy networks):

```yaml
config:
  PUBLISH_ALLOWED_CIDRS: "192.0.2.10/32,2001:db8:1234::/48"
  TRUSTED_PROXY_CIDRS: "10.20.0.0/16"
  TRUST_FORWARDED_HEADERS: "true"
```

Client IP resolution is shared with rate limiting. Behind a proxy, enable
forwarded headers and trust only the actual direct proxy CIDRs. The resolver
walks `X-Forwarded-For` from the trusted end; without trusted forwarding it uses
the direct peer address. `Forwarded` alone does not provide the client IP for
this check. Do not use `TRUSTED_PROXY_CIDRS=*`; proxies must sanitize/append
client-IP headers, and direct public pod access must be blocked. Allow client
egress addresses, not just proxy addresses. Clients behind shared NAT share the
same allowlist decision.

Disallowed or unresolvable addresses return HTTP 403 before archive processing.
The audit records `publish_module`, reason `publish_source_forbidden`, and the
source IP, without the token value. Allowed clients still need valid credentials
and permission for the archive namespace. This is not a replacement for network
access controls.

### Alternative: Enforce the Allowlist in Ingress-NGINX

The [ingress-nginx Helm values example](../deploy/puppet-forge/values-ingress-nginx.yaml)
enforces the publish allowlist at the ingress, without setting
`PUBLISH_ALLOWED_CIDRS`. Leave that Forge setting at its empty default, including
any environment or CLI overrides. This file is an overlay for the **ingress-nginx
controller chart**, not the Puppet Forge chart; the latter cannot configure
controller-wide `geo` and `map` directives through its Ingress annotations.

Replace the documentation CIDRs with actual CI/VPN egress networks, and replace
`forge[.]example[.]com` with the escaped Forge virtual-server name generated by
ingress-nginx. Cover every Forge virtual server if multiple hostnames are used.
Merge both snippets with existing controller snippets instead of replacing them.
Apply the overlay through the existing controller Helm release, preserving its
other values and installed chart version. Snippet annotations do not need to be
enabled: these are controller-admin ConfigMap settings.

The example denies only POST requests to `/api/v1/modules`, `/v3/releases`, and
`/manage/modules` from outside the allowed CIDRs. It covers uploads and release
replacement from both global and team Manage forms. GET requests and other
routes keep their existing policies; credentials and namespace permissions still
apply. Ordinary `whitelist-source-range` annotations would also restrict reads
on the affected paths and are not an equivalent method-specific policy.

`geo` uses NGINX's effective `$remote_addr`. If a Gateway/load balancer precedes
ingress-nginx, configure real-IP handling and `proxy-real-ip-cidr` for the actual
trusted upstream peers first; never trust arbitrary client-supplied forwarding
headers. Block direct access to Forge that bypasses this ingress. These 403
responses appear in ingress access logs, not the Forge audit log. Test allowed,
denied, and spoofed-X-Forwarded-For requests before relying on the rule.

References: [controller snippets](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/configmap/#http-snippet),
[NGINX geo](https://nginx.org/en/docs/http/ngx_http_geo_module.html),
[NGINX map](https://nginx.org/en/docs/http/ngx_http_map_module.html).

### Gateway API and Envoy Gateway in the Chart

Both resources are now Helm-managed; no separate manifest application is needed.

- `gatewayAPI.enabled: true` creates two HTTPRoutes through an existing or chart-managed Gateway.
- `gatewayAPI.gateway.create: true` additionally creates the Gateway in the release namespace; the default is `false`, using existing `parentRefs` instead.
- `envoyGateway.enabled: true` additionally creates a publish IP-allowlist SecurityPolicy; it requires Gateway API mode and a nonempty `envoyGateway.publishAllowedCIDRs`.
- All three switches default to `false`. Ingress and Gateway API modes are mutually exclusive.

Combine your storage profile and deployment values with
[values-gateway-api.yaml](../deploy/puppet-forge/values-gateway-api.yaml).
For Envoy Gateway, also add
[values-envoy-gateway.yaml](../deploy/puppet-forge/values-envoy-gateway.yaml).
These are overlays for the **Puppet Forge chart**. The separate
`values-ingress-nginx.yaml` still belongs to the ingress-nginx controller chart.

Equivalent deployment values:

```yaml
ingress:
  enabled: false
gatewayAPI:
  enabled: true
  parentRefs:
    - name: public-gateway
      namespace: gateway-system
      sectionName: https
  hostnames:
    - forge.example.com
envoyGateway:
  enabled: true
  publishAllowedCIDRs:
    - 192.0.2.10/32
    - 2001:db8:1234::/48
```

Replace the CIDRs, hostname, and Gateway/listener reference. The chart uses the
release namespace, generated Service name, and `service.port` automatically.
Routes are named `<chart-fullname>-publish` and `<chart-fullname>-other` (the base
is truncated to 55 characters); the policy targets only the publish route.
Gateway API CRDs and a compatible controller must already exist; the policy
additionally requires **Envoy Gateway** and its SecurityPolicy CRD. Generic
Gateway API mode alone provides routing, not a portable IP allowlist.

An external Gateway must allow routes from the release namespace via
`allowedRoutes`; configure its TLS and certificates separately. Verify both
routes have `Accepted=True` and `ResolvedRefs=True` and the policy is accepted
before exposing traffic. Missing or rejected policies can leave publication
unrestricted at the gateway. Disabling `envoyGateway.enabled` removes only the
IP policy, not the routes; disabling Gateway API mode requires disabling the
Envoy switch too.

Leave `PUBLISH_ALLOWED_CIDRS` empty for gateway-only enforcement. Block direct
Service/pod access and remove alternative ingress routes. Configure client-IP
detection for any trusted proxies in front of Envoy. Denials appear in gateway
logs, not the Forge audit. See
[Envoy Gateway IP authorization](https://gateway.envoyproxy.io/docs/tasks/security/restrict-ip-access/).

### Create a Gateway with Helm

Use [values-gateway-api-create.yaml](../deploy/puppet-forge/values-gateway-api-create.yaml)
instead of the existing-Gateway profile, together with your storage and deployment
values. Add `values-envoy-gateway.yaml` if Envoy publish authorization is needed.
The controller, Gateway API CRDs, and the selected GatewayClass must already
exist. The chart does not install them or generate TLS certificates.

```yaml
ingress:
  enabled: false
gatewayAPI:
  enabled: true
  parentRefs: []
  hostnames: [forge.example.com]
  gateway:
    create: true
    gatewayClassName: envoy
    listeners:
      - name: https
        protocol: HTTPS
        port: 443
        hostname: forge.example.com
        tls:
          mode: Terminate
          certificateRefs:
            - name: forge-tls
```

Replace `envoy` with your installed GatewayClass and provide a TLS Secret
containing `tls.crt` and `tls.key`, normally in the release namespace.
Cross-namespace references require controller support and a separately managed
ReferenceGrant. Hostnames on the listeners and HTTPRoutes must overlap.
`gatewayAPI.gateway.name` optionally overrides the generated
`<chart-fullname>-gateway` name; `annotations` configures Gateway metadata.

HTTPRoutes automatically reference each configured listener by `sectionName`.
Explicit `parentRefs` must be empty in creation mode. Only HTTP and HTTPS
listeners are supported; HTTPS requires TLS termination and certificate refs.
Each listener defaults to `allowedRoutes.namespaces.from: Same`; override its
`allowedRoutes` only when needed. An HTTP listener serves HTTP directly: adding
it does not automatically redirect clients to HTTPS.

With `create: false`, no Gateway is created or modified; set `parentRefs` to the
existing Gateway. Selection is explicit, not an automatic cluster lookup. Helm
will not silently adopt an unmanaged Gateway with a conflicting name. Deleting
the release or turning creation off removes its Helm-managed Gateway and may
remove its load balancer; plan migrations before switching modes. Check Gateway
`Accepted`/`Programmed`, listener status, route attachment, TLS, and DNS before
exposing traffic. See [Gateway API TLS](https://gateway-api.sigs.k8s.io/guides/user-guides/tls/).

## Web Auth and OIDC

Email and email-domain authorization requires the ID token claim
`email_verified: true`. Unverified email remains available for display and audit,
but grants no permissions. Subject and group mappings do not depend on this claim.
Existing sessions migrate as unverified: users relying on email mappings must
sign in again after upgrading. Configure the provider to verify email ownership
and include the boolean claim in ID tokens.

Team Access and Add Team expose **OIDC team readers (emails)**, stored as
`oidc_emails`: one individual email address per line. A verified match grants
read access and team membership, not publishing or administration. Team
administrators may edit their own team's reader emails. Group-based reader
access remains independent of email verification. Reader email changes appear
in the access audit diff.

- `WEB_AUTH_MODE=oidc` enables session login for the web UI through OIDC/Authentik.
- API access remains token-based.
- Required settings are `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, and `OIDC_COOKIE_SECRET`.
- Authorization state is single-use and expires after five minutes. The flow uses nonce binding, PKCE S256, strict issuer/audience/signature/expiry verification, and the `OIDC_SIGNING_ALGORITHMS` allowlist.
- The browser receives only an opaque OIDC session ID. Identity claims, session-bound CSRF secret, expiry, last-seen time, and revocation state are stored in SQL; logout revokes the shared session record.
- `OIDC_SCOPES` defaults to `openid profile email`; add `groups` when the provider only includes group claims for that scope.
- To show usernames in audit, configure the provider (for example, Authentik's
  profile scope mapping) to include `preferred_username` in the ID token. Forge
  reads it only after ID-token verification, not from request headers or UserInfo.
  Missing/blank claims retain the name/email/subject fallback. Reauthenticate
  existing sessions to pick up the claim; usernames never grant permissions.
- `OIDC_REDIRECT_URL` may be set explicitly, but for Kubernetes/multi-ingress deployments it is usually better to leave it empty so the service derives the callback URL from the current request host/proto and appends `/auth/callback`.
- `PUBLIC_BASE_URL` is optional and is only a fallback. The request `Host` is used by default, so multiple ingress hostnames work without a canonical URL.
- Forwarded host/proto are ignored unless `TRUST_FORWARDED_HEADERS=true` and the direct peer matches `TRUSTED_PROXY_CIDRS`. Configure both behind an ingress when HTTPS termination requires the protocol to be forwarded. Use `ALLOWED_PUBLIC_HOSTS` for a fixed host set; leave it empty only when ingress routing and the identity-provider redirect policy restrict a controlled dynamic DNS zone.
- Kubernetes ingress should forward the real host and scheme through `X-Forwarded-Host`/`X-Forwarded-Proto` or RFC `Forwarded`.
- Team web UI access maps OIDC users to teams through `oidc_reader_groups`.
- Delegated team-admin access maps OIDC users through `oidc_team_admin_emails` or `oidc_team_admin_groups`.

Configure OIDC through runtime environment variables or their command-line
equivalents:

```bash
export WEB_AUTH_MODE=oidc
export PUBLIC_MODULE_ACCESS="false"
export OIDC_ISSUER_URL="https://auth.example.com/application/o/puppet-forge/"
export OIDC_CLIENT_ID="puppet-forge"
export OIDC_CLIENT_SECRET="replace-me"
export OIDC_COOKIE_SECRET="32-byte-random-secret"
# Optional: use this when discovery does not expose end_session_endpoint.
export OIDC_LOGOUT_URL="https://auth.example.com/application/o/puppet-forge/end-session/"
export ADMIN_TOKEN="replace-with-at-least-32-random-bytes"
export ACCESS_TOKEN_PEPPER="replace-with-at-least-32-random-bytes"
export MANAGE_SESSION_SECRET="replace-with-a-different-32-byte-secret"
```

Add the exact public redirect URI in the identity provider:

```text
https://forge.example.com/auth/callback
```

For dynamic ingress hostnames, leave both URL overrides empty and trust only the direct ingress or reverse-proxy networks:

```yaml
config:
  PUBLIC_BASE_URL: ""
  OIDC_REDIRECT_URL: ""
  TRUST_FORWARDED_HEADERS: "true"
  TRUSTED_PROXY_CIDRS: "10.0.0.0/8,2001:db8:1234::/48"
  ALLOWED_PUBLIC_HOSTS: ""
```

The service then derives `https://<current-ingress-host>/auth/callback` from the validated request. In Authentik, add one Redirect URI with matching mode **Regex**, anchored to the controlled DNS zone instead of enumerating every ingress:

```regex
^https://(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+example\.com/auth/callback$
```

Do not use `.*` or another unrestricted redirect expression. Authentik documents strict and regex redirect matching in its [OAuth2 provider configuration](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/). `TRUSTED_PROXY_CIDRS="0.0.0.0/0,::/0"` can diagnose an unknown proxy network temporarily, but it lets every direct client supply forwarded identity and origin headers; replace it with the actual direct-proxy CIDRs and restrict direct pod access before production use.

Token login (`POST /manage/login`) checks the request source before authenticating
credentials or changing sessions. Cross-site requests and foreign origins are
rejected with HTTP 403. The login form includes a random CSRF secret paired with
an HttpOnly, SameSite=Strict cookie. When the browser omits origin information or
sends `Origin: null` without `Sec-Fetch-Site: same-origin` (for example, Safari),
the matching form secret and cookie are required. A matching `Origin` or
`Referer`, or the browser's same-origin signal, remains supported for clients
without a form secret. Non-browser clients can send a matching `Origin` or first
fetch the login form and submit its secret with the returned cookie.
Rejected login attempts do not replace an existing session or
set authentication cookies; diagnostics never include the submitted token.

Logout from `/manage` revokes the SQL-backed token/OIDC session and clears local cookies. If OIDC discovery exposes `end_session_endpoint`, or if `OIDC_LOGOUT_URL` is set, the service also redirects the browser to provider logout so the provider does not silently log the user back in with an old session.

Login and publishing rate limits use SQL-backed counters shared by all replicas.
Each scope has an independent counter per client IP: token login allows 20 attempts
per minute, OIDC login and callback each allow 60, and API and Manage publishing
each allow 60. If the shared limiter is unavailable, these operations fail closed
and log `shared rate limit check failed`; they do not fall back to replica-local
counters. API, async mutations, and login error responses use HTTP 503; ordinary
Manage publishing forms redirect back with an error message.

The `/v3/` read limiter remains in memory per replica and allows 1,200 requests per
client IP per minute. Its bounded state uses a priority queue to remove expired
buckets and evict the bucket nearest to reset when full. Adding replicas can
increase the aggregate read allowance; use an ingress or API gateway limiter if
a strict cluster-wide read limit is required.

Both limiters derive client IPs using `TRUSTED_PROXY_CIDRS`. Set the actual CIDRs
of the direct ingress or reverse proxy; otherwise requests are grouped by the
direct peer address. Clients sharing an egress IP share the corresponding counters.
An additional ingress or API gateway limit can protect against abuse through
rotating client addresses.

For groups, prefer OIDC groups over individual emails:

```json
{
  "team": "teamname",
  "oidc_reader_groups": ["teamname-devops"]
}
```

In Authentik, send the `groups` claim in ID tokens. Map team readers through `oidc_reader_groups` and team administrators through `oidc_team_admin_groups`. Reader mappings never grant publishing rights; CI uploads use publish tokens and await administrative approval.

To let a team manage its own tokens and OIDC groups, add `OIDC team admins`. For one or two people, emails are convenient; when the list grows, use a group:

```json
{
  "team": "teamname",
  "oidc_reader_groups": ["teamname-devops"],
  "oidc_team_admin_emails": ["owner@example.com"],
  "oidc_team_admin_groups": ["teamname-admins"]
}
```

A user mapped through `oidc_team_admin_emails` or `oidc_team_admin_groups` administers only the mapped teams. Team admins can inspect and approve Pending releases, manage team access/tokens and delete owned resources with the documented usage checks or audited override.

The same OIDC team-admin email or group can be added to multiple teams. The user will be able to edit all mapped teams under `/manage/teams`, but still cannot access unrelated teams or global admin settings.

Global OIDC admin access is configured in the `Global OIDC Admins` block:

```json
{
  "team": "platform-admin",
  "oidc_admin_groups": ["forge-admins"]
}
```

Users in `forge-admins` can open `/manage/admin/access` and delete modules/versions in any namespace. Publishing access is not automatically granted by global admin groups.

If an OIDC user belongs to a team group such as `teamname-devops` and also matches `oidc_admin_groups`, `oidc_admin_emails`, or `oidc_admin_subjects`, the service combines both mappings. Global administration therefore does not remove team publishing or team-management capabilities.

To add yourself as an admin after the first startup:

1. Log in to `/manage` with `ADMIN_TOKEN`.
2. Open `/manage/admin/access`.
3. In `Global OIDC Admins`, add your email to `OIDC admin emails` or your group to `OIDC admin groups`.
4. Save global admins and log in again through OIDC.

`ADMIN_TOKEN` should be kept for bootstrap/break-glass access, for example when OIDC is unavailable. Use OIDC admin groups or emails for daily access.

Create and edit teams through `/manage/teams`, and configure global OIDC administrators through `/manage/admin/access`. Each team owns one namespace; there is no full-config JSON replacement endpoint. See [Release Review](RELEASE_REVIEW.md) for approval and comparison.

Access tokens are intentionally absent from this JSON contract. Create, rotate, and revoke them in `/manage/teams/{team}/tokens`; a newly generated raw token is displayed exactly once.

When upgrading a database that still has the legacy plaintext `access_tokens.token` column, startup migrates each credential to the HMAC-backed schema. Configure and retain `ACCESS_TOKEN_PEPPER` before the first upgraded startup; existing raw credentials continue to authenticate, but losing or changing the pepper invalidates them.

## Module Publishing

The service accepts Puppet module `.tar.gz` archives through `POST /api/v1/modules` as `multipart/form-data`, `POST /v3/releases` as JSON/base64 or `multipart/form-data`, and the administrator's emergency upload form in Manage. All three paths apply the same local publication validation, including replacement uploads.

Minimum module requirements:

- the archive contains exactly one valid `metadata.json`;
- every archive entry is contained by one canonical `<owner>-<name>-<version>` root directory;
- `metadata.json` and exactly one non-empty README are direct children of that root directory;
- absolute paths, parent traversal, links, devices, and other special tar entries are rejected;
- both individual entry size and total expanded archive size are bounded;
- `metadata.json.name` uses the `<owner>-<name>` format, for example `teamname-apache`;
- `owner` uses ASCII letters in either case and digits; the short module `name` uses lowercase ASCII letters, digits, and underscores; hyphens are reserved as the unambiguous separator between those two parts;
- `metadata.json.version` is present;
- when the optional `space` field is supplied, the namespace in `metadata.json.name` matches it;
- the README contains at least one non-whitespace character and is at most 2 MiB. README names are matched case-insensitively (`README` or `README.*`); use `README.md` for compatibility with packaging tools and rendering on the HTML module page.

Missing, empty, whitespace-only, or nested-only README files are rejected before
artifact storage or catalog writes. API requests and asynchronous Manage uploads
return HTTP 400 with `validation_error`; ordinary Manage forms redirect with the
validation error. A request field cannot substitute for a README in the archive.
The requirement applies only to new local submissions: existing stored releases
and upstream imports or reads remain unchanged. No `manifests/init.pp` is required.

Example layout:

```text
teamname-apache-1.2.3/
  metadata.json
  README.md
  manifests/
    init.pp
```

Example `metadata.json`:

```json
{
  "name": "teamname-apache",
  "version": "1.2.3",
  "summary": "Apache module",
  "author": "Example Team"
}
```

Build the archive with Puppet:

```bash
cd /path/to/teamname-apache
puppet module build
```

Puppet usually writes the artifact to `pkg/teamname-apache-1.2.3.tar.gz`.

Publishing requires the archive and optionally accepts an explicit target space:

```bash
export FORGE_URL="https://forge.example.com"
export PUBLISH_TOKEN="replace-me"

curl -X POST "${FORGE_URL}/api/v1/modules" \
  -H "Authorization: Bearer ${PUBLISH_TOKEN}" \
  -F "space=teamname" \
  -F "file=@pkg/teamname-apache-1.2.3.tar.gz"
```

Important details:

- publishing requires `file`; `space` is optional;
- owner, module name, version, summary, description, and stored metadata are read exclusively from `metadata.json`;
- manual identity or metadata override fields are rejected;
- when `space` is supplied, the archive namespace must equal it;
- authorization checks the archive namespace from `metadata.json`; a publish token can upload only to its own team's namespace. One team owns one namespace. `/manage/admin/spaces` is a read-only overview of team and upstream namespaces, not an assignment interface. Administrators can use the emergency web upload under their existing scope.
- multipart uploads, checksum calculation, object-storage writes, and release downloads are streamed; large archives are not copied into a single in-memory buffer.

PDK 3.4 and later always publish to `/v3/releases`. Pass the Forge base URL; the service decodes the official JSON/base64 payload, derives the space from `metadata.json`, and applies the same authorization rules as the multipart endpoint:

```bash
pdk release publish \
  --forge-token "${PUBLISH_TOKEN}" \
  --forge-upload-url "${FORGE_URL}"
```

puppet-blacksmith (`rake module:push`, used by Vox Pupuli tooling and VoxBox) posts the
same endpoint as `multipart/form-data` with a single `file` field. The service accepts
that form too; the namespace still comes from `metadata.json`. V3 multipart requires
exactly one file and no additional form fields. Even an empty `space` field or a
`space` query parameter is rejected (use `POST /api/v1/modules` for an explicit space):

```bash
BLACKSMITH_FORGE_URL="${FORGE_URL}" BLACKSMITH_FORGE_TOKEN="${PUBLISH_TOKEN}" \
  bundle exec rake module:build module:push
```

The real Blacksmith build in VoxBox, Pending approval, and authenticated download path is
covered by a required [client compatibility gate](DEVELOPMENT.md#blacksmith-publication-and-approval-test)
in CI and release-preflight (`make test-blacksmith`).

Both V3 encodings use the same publish-token authorization, `PUBLISH_ALLOWED_CIDRS`,
`MODULE_UPLOAD_MAX_BYTES`, README validation, audit, and publication metrics. New
releases remain Pending until an administrator approves them. Retrying identical
archive bytes is idempotent and preserves approval; different content under the
same version returns `409 Conflict`, not an implicit replacement.

List the spaces available to a token with the `publish` role:

```bash
curl "${FORGE_URL}/api/v1/manage/publish-spaces" \
  -H "Authorization: Bearer ${PUBLISH_TOKEN}"
```

Quick verification:

```bash
curl "${FORGE_URL}/api/v1/modules/teamname/apache"
curl -I "${FORGE_URL}/api/v1/modules/teamname/apache/versions/1.2.3/download"
```

The module HTML page is available at:

```text
https://forge.example.com/modules/teamname/apache
```

The UI includes:

- live filtering on `/`;
- README Markdown rendering, including pipe tables; wide tables scroll horizontally within the README without widening the page;
- module version selector;
- ready-to-copy install snippets for Puppet and r10k.

## Forge V3 Installer Compatibility

A valid exact filter such as `GET /v3/releases?module=puppetlabs-stdlib` indexes
an unknown upstream catalog on demand after read authorization. The decision is
independent of `version`, `limit`, `offset`, or the number of readable results;
the original local query is executed after indexing. Unfiltered collections and
invalid/non-exact module filters never scan or import all of upstream.

`upstream_catalogs` records successful catalog completion separately from module
rows. Catalog versions and the marker commit in one SQL transaction. Existing
local-only modules are not imported. Legacy upstream records without a marker
receive one full catalog refresh on their first exact query; row existence alone
is not proof of a completed import. A completed empty catalog remains eligible
for background refresh. Delete invalidates its completion marker.

Across replicas, a per-module SQL lease coordinates the fetch. Waiting, fetching,
and committing have a 20-second request budget; the lease lasts one minute and
its ownership/expiry are checked inside the write transaction. No transaction
or SQL connection is held during the catalog HTTP request. The normal module
lock protects the final commit, which rechecks module state and excludes
explicitly blocked versions. Concurrent blocking wins; Delete itself is not a
ban, including deletion of the final release. The next exact collection or
module request can reindex upstream; an exact release request can restore it.

Upstream 404 returns an empty collection without a completion marker, allowing
a later retry if the module appears. Failed or malformed imports roll back and
remain retryable. Transport/data failures use the existing HTTP error mapper;
deadline or lease loss returns `503`. Catalog indexing transfers JSON only,
validates all references before writing, and accepts at most 10,000 versions.
Client read tokens and cookies are not forwarded to upstream.

OpenVox 8 uses the standard `puppet module install` client. Forge returns
origin-relative `file_uri` values such as `/v3/files/puppetlabs-apt-11.4.0.tar.gz`
and origin-relative V3 pagination links. Pagination retains filters and other
query parameters; unavailable previous/next pages remain JSON `null`.

Upstream metadata retains dependencies, requirements, checksums, and additional
fields. There is one compatibility normalization: official Forge can return a
different namespace in `metadata.name`. For example, apt `0.0.1` and `0.0.2`
return `puppet-apt`, while the release slug is `puppetlabs-apt-<version>`;
apt `10.0.0` already returns `puppetlabs-apt`.

A namespace difference is accepted only when the response explicitly supplies
the exact requested release slug, the top-level and metadata versions match the
requested version, and the module-name component is unchanged. Both namespace
components must be valid. Forge then stores and returns the canonical
`metadata.name` from that slug; no module/version exception list is required.
A different module name, mismatching version or slug, missing identity, or a
namespace discrepancy without an explicit matching slug still fails validation.
This trusts the configured upstream's release identity, not arbitrary metadata
claims. It does not verify ownership history or rewrite archive bytes, file
checksums, dependencies, or local publication metadata. The archive can therefore
retain its original metadata name even though the API exposes the canonical one.

Both collections and single-release responses use the normalized data. Records
with a file URI but missing metadata or a noncanonical name are repaired lazily
under the module lock and persisted in SQL; subsequent reads reuse the repaired
record across replicas. Explicit blocks remain in force: metadata compatibility does not bypass moderation.
Deletion itself does not create a ban; subsequent upstream requests can restore data.

Collection repair fetches JSON only for incomplete releases on the bounded
page, without downloading every module archive. Invalid or unavailable required
metadata produces a controlled `502`, not an incomplete success or raw proxy
fallback. Individual release checksum verification and archive authorization
remain in force. If a missing release's JSON returns 404, the existing restore
path may read validated `metadata.json` from that one cached archive; collection
repair does not use this fallback.

See [installer tests](DEVELOPMENT.md#openvox-8-and-9-installer-tests). Investigate
periodic `503` separately by correlating request IDs with server logs; metadata,
authorization, SQL, and upstream timeouts are not interchangeable diagnoses.

## Active Releases and Deletion

- Releases requested by r10k or `puppet module install` within `ACTIVE_RELEASE_TTL` are marked as `in use`.
- Normal deletion rejects releases with observed usage inside the active window; `latest` alone is not protected. A dedicated confirmation page lets an owning team administrator or global administrator force-delete a protected local release after supplying a reason and typing the exact `owner/name@version` identity. CI can then submit a corrected archive of the same version as Pending for approval.
- An owning team administrator or global administrator can force-delete an entire local module with a reason and exact `owner/name` confirmation. Upstream and mixed-origin modules require global administration, even when their namespace matches a team name.
- The HTTP API accepts the same explicit override through `X-Puppet-Forge-Force-Delete: true`, `X-Puppet-Forge-Delete-Reason`, and `X-Puppet-Forge-Delete-Confirmation` headers.
- Administrative team, access, token, publishing-space, module, and release mutations emit structured `security_audit` events to application logs and the SQL-backed journal at `/manage/admin/audit`. The global-admin page exposes the complete journal. `/manage/teams/{team}/audit` exposes a backend-filtered view to that team's administrators and includes actions by global admins against the team or any of its publish spaces. Both views support filtering and pagination and preserve force-delete comments with the actor, source address, target, result, and request ID. Centralized logging should retain the duplicate log stream for independent operational correlation.
- Deleting the latest release automatically promotes the highest remaining semantic version. If no releases remain, the module record is removed.
- Protected releases expose a separate force-delete confirmation action rather than ordinary deletion.
- `ACTIVE_RELEASE_TTL` defaults to `720h` / 30 days.
- Release usage rows older than the active window are pruned by a daily lease-elected worker, including one asynchronous pass after startup.
- Delete policy checks and SQL mutation use the module lock across replicas. Metadata is removed and registered object paths enter the durable `artifact_deletions` outbox. Cleanup rechecks references before deleting shared objects; upstream objects also use the artifact lease. A newly referenced object is retained. Unregistered orphan cache objects remain subject to `UPSTREAM_ARTIFACT_ORPHAN_TTL`.
- Delete means data removal, not a permanent prohibition, for both sources. Upstream data returns on the next request or refresh. Local data requires a new upload and the normal approval flow. Minimal `module_origins` records survive deletion to prevent silent substitution of a known local module with an upstream namesake and to preserve source-based administrative permissions.
- Explicit `Blocked` states survive deletion and block requests, import, and republication. Unblocking is an audited administrator decision, separate from Delete. An absent blocked resource can still be unblocked at `/manage/modules/{owner}/{name}/moderate?version={version}`; omit `version` for a module. It does not recreate local bytes.
- Schema 11 removes old Deleted states and tombstones without deleting audit history or explicit blocks. `DELETED_RELEASE_TTL` is retained for compatibility only: new deletes create no exclusion records. Back up SQL and stop older replicas before upgrading; a rollback requires the pre-migration backup.
- Global admins can use **Clear cached archives** on an upstream module card. This is not Delete: catalog completion, releases, metadata, checksums, usage, and moderation state remain unchanged. Registered `upstream-cache/` archive paths are detached and queued atomically with the audit event; the existing cleanup worker removes unreferenced objects. Storage failures remain retryable. Another reference, or a concurrent download that registers the object again before cleanup, preserves that object. The action does not clear per-replica JSON caches, unregistered orphan objects, or local archives. A later permitted download refills the archive cache; Blocked still prevents downloads.

## Observability

The service provides:

- structured HTTP logging for all requests;
- Prometheus metrics on `GET /metrics` through the separate `METRICS_ADDR` listener;
- Grafana dashboard example in [examples/grafana/puppet-forge-dashboard.json](../examples/grafana/puppet-forge-dashboard.json);
- Prometheus alert rules in [examples/prometheus/alerts/puppet-forge.yml](../examples/prometheus/alerts/puppet-forge.yml).

Inventory metrics:

- `puppet_forge_modules{owner}`
- `puppet_forge_module_releases{source}`
- `puppet_forge_module_latest_releases{source}`
- `puppet_forge_module_metrics_ready`
- `puppet_forge_module_metrics_last_success_timestamp_seconds`
- `puppet_forge_module_metrics_refresh_errors_total`
- `puppet_forge_module_metrics_owners_total`
- `puppet_forge_module_metrics_truncated`

Operational metrics:

- `puppet_forge_build_info{version,go_version}`
- `puppet_forge_publish_total{result}`
- `puppet_forge_delete_total{result,kind}`
- `puppet_forge_release_usage_mark_total{result}`
- `puppet_forge_artifact_stream_total{source,result}`
- `puppet_forge_artifact_stream_bytes_total{source}`
- `puppet_forge_upstream_sync_total{result,trigger}`
- `puppet_forge_upstream_refresh_cycles_total{result}`
- `puppet_forge_upstream_refresh_duration_seconds`
- `puppet_forge_upstream_refresh_last_duration_seconds`
- `puppet_forge_upstream_refresh_last_timestamp_seconds`
- `puppet_forge_upstream_refresh_last_success_timestamp_seconds`
- `puppet_forge_upstream_refresh_last_error_timestamp_seconds`
- `puppet_forge_upstream_refresh_modules{result}`
- `puppet_forge_upstream_cache_requests_total{kind,result}`

Metric notes:

- `puppet_forge_modules` exports module counts grouped by the bounded `owner` label.
- `puppet_forge_module_releases` exports locally available release counts grouped by `source`.
- `puppet_forge_module_latest_releases` exports latest-release counts grouped by `source`.
- Release-level inventory metrics are intentionally aggregated so `/metrics` remains fast with many module versions.

Per-module names and versions are deliberately not exported as Prometheus labels. Use the catalog API or Manage UI for release-level inventory.

See [METRICS.md](METRICS.md) for the full metrics reference.

Backup ordering, restore validation, and the one-shot artifact reconciliation/repair modes are documented in [BACKUP_RESTORE.md](BACKUP_RESTORE.md).

## Kubernetes

The released Helm chart is published at
`https://zxzharmlesszxz.github.io/puppet-forge`. Add the repository and install a
specific chart version:

```bash
helm repo add puppet-forge https://zxzharmlesszxz.github.io/puppet-forge
helm repo update puppet-forge
helm upgrade --install puppet-forge puppet-forge/puppet-forge \
  --namespace puppet-forge \
  --create-namespace \
  --version X.Y.Z \
  -f my-values.yaml \
  --set secret.existingSecret=puppet-forge-runtime
```

Replace `X.Y.Z` with a published chart version. Pinning it keeps deployments
reproducible and upgrades explicit. The chart source remains available in
[deploy/puppet-forge](../deploy/puppet-forge) for development and review, but
production installations should use the published repository.

Start `my-values.yaml` from the profile for the selected artifact backend:

- native Google Cloud Storage: [values-gcs.yaml](../deploy/puppet-forge/values-gcs.yaml);
- S3-compatible storage: [values-s3.yaml](../deploy/puppet-forge/values-s3.yaml).

Set the real bucket, endpoint, project, and addressing mode in that deployment
values file. Keep credentials in `secret.existingSecret`, not in values committed
to source control.

The chart requires exactly one secret mode: either provide `secret.existingSecret`,
or explicitly set `secret.create=true` and provide its required values. The default
chart does not create credentials. Create the referenced Secret through your secret
manager/GitOps controller with at least `DATABASE_DSN`, `ACCESS_TOKEN_PEPPER`, and an
independent `MANAGE_SESSION_SECRET`; add artifact and OIDC credentials required by
your configuration.

When an external Secret manager updates that Secret without changing the Deployment manifest, set `secret.rolloutChecksum` to the external Secret version or digest. Changing it updates the pod template and triggers a controlled rollout.

By default, the chart uses a fixed `replicaCount`. To let Kubernetes manage the
replica count, set `autoscaling.enabled: true` and configure `minReplicas` and
`maxReplicas` in `my-values.yaml`.

When `autoscaling.enabled=true`, the Deployment does not render `spec.replicas`; the `HorizontalPodAutoscaler` owns it. Do not enable autoscaling with a `sqlite://` `DATABASE_DSN`; use PostgreSQL and identical `ACCESS_TOKEN_PEPPER` and `MANAGE_SESSION_SECRET` values on every replica.

The image and chart explicitly run the container as numeric UID/GID `10001:10001`, with a read-only root filesystem, RuntimeDefault seccomp, no Linux capabilities, and an `emptyDir` mounted at `/tmp`. The numeric identity lets kubelet enforce `runAsNonRoot` without resolving the image's user database. Service-account token mounting is disabled by default. A PDB and topology spreading are enabled; `networkPolicy.enabled` remains off until ingress and egress peers are explicitly supplied through `networkPolicy.ingress` and `networkPolicy.egress`.

The chart supports Prometheus Operator resources, disabled by default:

- `serviceMonitor.enabled=true` creates a `ServiceMonitor` that selects the internal metrics-only Service;
- `prometheusRule.enabled=true` creates a `PrometheusRule` with the same recording and alert rules as [examples/prometheus/alerts/puppet-forge.yml](../examples/prometheus/alerts/puppet-forge.yml). Runtime thresholds can be tuned under `prometheusRule.thresholds`; the defaults match the standalone example.

## Related Documentation

- Runtime and multi-instance schemas: [SCHEMA.md](SCHEMA.md)
- Metrics: [METRICS.md](METRICS.md)
- Architecture: [ARCHITECTURE.md](ARCHITECTURE.md)
- Backup and restore: [BACKUP_RESTORE.md](BACKUP_RESTORE.md)
- Grafana dashboard: [examples/grafana/puppet-forge-dashboard.json](../examples/grafana/puppet-forge-dashboard.json)
- Prometheus rules: [examples/prometheus/alerts/puppet-forge.yml](../examples/prometheus/alerts/puppet-forge.yml)
