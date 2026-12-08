GO ?= go
GOFMT ?= gofmt
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK_VERSION ?= v1.10.0
GOSEC_VERSION ?= v2.30.0
DOCKER ?= docker
OPENVOX_TEST_IMAGE ?= ghcr.io/openvoxproject/openvoxagent:8.31.0@sha256:f0120b984c86e8de2a6a005d54981332117dbe7ca41d87e44ebef3e7425c17a0
OPENVOX9_PACKAGE_VERSION ?= 9.5.0-1+debian13
OPENVOX9_LOCAL_IMAGE = puppet-forge-openvox9:$(subst +,-,$(OPENVOX9_PACKAGE_VERSION))
OPENVOX9_TEST_IMAGE ?= $(OPENVOX9_LOCAL_IMAGE)
VOXBOX_TEST_IMAGE ?= voxpupuli/voxbox:10.1.4-openvox8.34.0@sha256:b6b30bfde36405e11b8ee8da5efa469bf1aad0708e00af554f817e05fa404a9a
DOCKER_COMPOSE ?= $(DOCKER) compose
HELM ?= helm
PROMTOOL_IMAGE ?= prom/prometheus:v3.16.0@sha256:e04987641b57704f408e31f6373ba4138ecf27cb4a165d24aabb6c38fddd0f06
PLAYWRIGHT_IMAGE ?= mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5
TRIVY_IMAGE ?= aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36
TRIVY_CACHE_VOLUME ?= puppet-forge-trivy-cache
POSTGRES_TEST_IMAGE ?= postgres:18.7-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71
S3_TEST_IMAGE ?= chrislusf/seaweedfs:4.56@sha256:01e431db4f26c46be5c9a038e52931e7a067066b4d1fa3cbf08f720481f8466d
GCS_TEST_IMAGE ?= fsouza/fake-gcs-server:1.56.1@sha256:797ce226d62f947c009dc40246b30cfb456b8473d8241407f9d6f2c04e4d69ef
INTEGRATION_RUNNER_IMAGE ?= golang:1.27.4@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5
CURL ?= curl
PYTHON ?= python3

PROJECT_NAME ?= puppet-forge
MAIN_PACKAGE ?= ./cmd/server
DIST_DIR ?= dist
BUILD_OUTPUT ?= $(DIST_DIR)/$(PROJECT_NAME)
CHART_DIR ?= deploy/puppet-forge
CHART_DIST_DIR ?= $(DIST_DIR)/charts
CHART_VERSION ?=
APP_VERSION ?=
CGO_ENABLED ?= 0

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
VCS_REF ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
VERSION_LDFLAGS ?= -X main.version=$(VERSION)
LDFLAGS ?= -s -w $(VERSION_LDFLAGS)
IMAGE_TAG ?= $(VERSION)
DOCKER_IMAGE ?= $(PROJECT_NAME):$(IMAGE_TAG)
DOCKER_PLATFORMS ?= linux/amd64,linux/arm64
PLATFORMS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

COVERAGE_PROFILE ?= coverage.out
COVERAGE_REPORT ?= coverage.txt
COVERAGE_UNIT_PROFILE ?= coverage-unit.out
COVERAGE_POSTGRES_PROFILE ?= coverage-postgres.out
COVERAGE_S3_PROFILE ?= coverage-s3.out
COVERAGE_GCS_PROFILE ?= coverage-gcs.out
COVERAGE_PROFILES ?= $(COVERAGE_UNIT_PROFILE) $(COVERAGE_POSTGRES_PROFILE) $(COVERAGE_S3_PROFILE) $(COVERAGE_GCS_PROFILE)
COVERAGE_UNIT_THRESHOLD ?= 65.0
COVERAGE_THRESHOLD ?= 70.0
COVERAGE_PACKAGE_THRESHOLDS ?= internal/auth=80.0 internal/config=90.0 internal/domain=85.0 internal/httpapi=75.0 internal/httputil=90.0 internal/metrics=70.0 internal/observability=80.0 internal/proxy=70.0 internal/service=65.0 internal/throttle=90.0 internal/webauth=75.0
GO_FILES ?= $(shell find . -name '*.go' -not -path './vendor/*' -not -path './dist/*')

COMPOSE_ARGS ?= up --build
OIDC_PREFLIGHT_URL ?= http://forge.127.0.0.1.nip.io:8080
OIDC_PREFLIGHT_REDIRECT_URL ?= $(OIDC_PREFLIGHT_URL)/auth/callback
PUPPET_FORGE_TEST_POSTGRES_DSN ?= postgres://forge:forge@localhost:5432/forge?sslmode=disable
PUPPET_FORGE_TEST_S3_ENDPOINT ?= http://localhost:8333
PUPPET_FORGE_TEST_S3_ACCESS_KEY_ID ?= forge-local
PUPPET_FORGE_TEST_S3_SECRET_ACCESS_KEY ?= forge-local-secret
PUPPET_FORGE_TEST_GCS_ENDPOINT ?= http://localhost:4443
