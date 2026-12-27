BINARY_NAME=$(if $(NO_WEB),rzm-cli,rzm)
WEB_DIR=web
WEB_DIST=pkg/app/web/assets/dist
WEB_STAMP=$(WEB_DIST)/.web-build
DEV_BINARY=bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)
BUILD_LDFLAGS ?=
DEV_GO_LDFLAGS ?= $(if $(GO_DEBUG),,-w)
EFFECTIVE_BUILD_LDFLAGS = $(strip $(DEV_GO_LDFLAGS) $(BUILD_LDFLAGS))

# Prefer Go's shared user caches when writable so worktrees reuse compiled CGO
# and module caches; fall back to repo-local caches in restricted sandboxes.
define resolve-go-cache
$(if $($(1)),$($(1)),$(shell d=$$(go env $(1) 2>/dev/null || true); \
	if [ -n "$$d" ] && mkdir -p "$$d" 2>/dev/null && p=$$(mktemp "$$d/.rzm-write-probe.XXXXXX" 2>/dev/null); then \
		rm -f "$$p" 2>/dev/null; printf '%s' "$$d"; \
	else mkdir -p "$(2)" 2>/dev/null || true; printf '%s' "$(2)"; fi))
endef

define resolve-go-tmpdir
$(if $(GOTMPDIR),$(GOTMPDIR),$(shell d="$${TMPDIR:-/tmp}"; \
	if [ -n "$$d" ] && mkdir -p "$$d" 2>/dev/null && p=$$(mktemp "$$d/.rzm-write-probe.XXXXXX" 2>/dev/null); then \
		rm -f "$$p" 2>/dev/null; \
	else mkdir -p "$(1)" 2>/dev/null || true; printf '%s' "$(1)"; fi))
endef

RESOLVED_GOCACHE = $(eval RESOLVED_GOCACHE := $(call resolve-go-cache,GOCACHE,$(PWD)/.gocache))$(RESOLVED_GOCACHE)
RESOLVED_GOMODCACHE = $(eval RESOLVED_GOMODCACHE := $(call resolve-go-cache,GOMODCACHE,$(PWD)/.gomodcache))$(RESOLVED_GOMODCACHE)
RESOLVED_GOTMPDIR = $(eval RESOLVED_GOTMPDIR := $(call resolve-go-tmpdir,$(PWD)/.gotmp))$(RESOLVED_GOTMPDIR)
# Keep repo-local .gomodcache writable so worktree removal does not fail with
# EACCES on Go's default 0555/0444 module cache entries. Export GOFLAGS so
# Make overrides reach the shell safely without shell-interpolating quotes, and
# preserve saved `go env -w GOFLAGS` when unset.
export GOFLAGS
GO_LOCAL_MODCACHE_FLAG = $(if $(or $(subst $(PWD)/.gomodcache,,$(RESOLVED_GOMODCACHE)),$(subst $(RESOLVED_GOMODCACHE),,$(PWD)/.gomodcache)),,-modcacherw)
GO_CACHE_BASE_ENV = GOCACHE="$(RESOLVED_GOCACHE)" GOMODCACHE="$(RESOLVED_GOMODCACHE)"$(if $(RESOLVED_GOTMPDIR), GOTMPDIR="$(RESOLVED_GOTMPDIR)")
GO_CACHE_ENV = $(GO_CACHE_BASE_ENV)$(if $(GO_LOCAL_MODCACHE_FLAG), GOFLAGS="$$(f=$$GOFLAGS; [ -n "$$f" ] || f=$$(go env GOFLAGS 2>/dev/null || true); case " $$f " in (*" -modcacherw "*) printf '%s' "$$f" ;; (*) printf '%s' "$${f:+$$f }-modcacherw" ;; esac)")

RELEASE_LDFLAGS=-s -w -X github.com/atomicobject/rhizome/pkg/vault/version.Channel=release
RELEASE_FLAGS=-trimpath -ldflags "$(RELEASE_LDFLAGS)" -buildvcs=false

# Enable FTS5 for mattn/go-sqlite3
CGO_TAGS=-tags "fts5"
BUILD_TAGS=-tags "fts5$(if $(NO_WEB),, webui)"

.DEFAULT_GOAL := build

GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
NPROC ?= $(shell getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)
CHECK_JOBS ?= 4
GO_TEST_PACKAGES ?= $(NPROC)
GO_TEST_PARALLEL ?= $(NPROC)
INTEGRATION_JOBS ?= 2

EXE_SUFFIX :=
ifeq ($(GOOS),windows)
EXE_SUFFIX := .exe
endif

ifneq (,$(wildcard local.mk))
include local.mk
endif

ifdef NO_WEB
# Compare whole paths even when the checkout directory contains spaces.
protected-build-outputs = [$(abspath bin/$(GOOS)/rzm$(EXE_SUFFIX))] [$(abspath bin/rzm)]
check-build-output = $(if $(findstring [$(abspath $(1))],$(protected-build-outputs)),$(error The rzm path is reserved for builds with the web UI. Use the default rzm-cli name for NO_WEB builds))
endif

build: web-build
	$(call check-build-output,bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX))
	@mkdir -p bin/$(GOOS)
ifdef SKIP_TEAM_API
	$(GO_CACHE_ENV) GOOS=$(GOOS) GOARCH=$(GOARCH) go build -mod=vendor $(BUILD_TAGS) $(if $(EFFECTIVE_BUILD_LDFLAGS),-ldflags "$(EFFECTIVE_BUILD_LDFLAGS)") -o bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)
else
	$(GO_CACHE_ENV) GOOS=$(GOOS) GOARCH=$(GOARCH) go build -mod=vendor $(BUILD_TAGS) $(if $(EFFECTIVE_BUILD_LDFLAGS),-ldflags "$(EFFECTIVE_BUILD_LDFLAGS)") -o bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX) & pid1=$$!; \
	(cd services/team-api && $(TEAM_API_ENV) go build $(if $(strip $(DEV_GO_LDFLAGS)),-ldflags "$(DEV_GO_LDFLAGS)") -o ../../$(TEAM_API_BIN) ./cmd/team-api) & pid2=$$!; \
	s1=0; s2=0; wait $$pid1 || s1=$$?; wait $$pid2 || s2=$$?; test $$s1 -eq 0 && test $$s2 -eq 0
endif

build-release: web-build
	$(call check-build-output,bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX))
	@mkdir -p bin/$(GOOS)
	$(GO_CACHE_ENV) GOOS=$(GOOS) GOARCH=$(GOARCH) python3 scripts/release/run_clean.py build -- go build -mod=vendor $(BUILD_TAGS) $(RELEASE_FLAGS) -o bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)

build-all: web-build
	$(MAKE) build GOOS=darwin GOARCH=amd64
	$(MAKE) build GOOS=linux GOARCH=amd64
	$(MAKE) build GOOS=windows GOARCH=amd64

clean:
	rm -f bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)

clean-web:
	rm -rf $(WEB_STAMP) $(WEB_DIR)/node_modules/.cache/rzm-build

clean-all:
	go clean
	$(MAKE) clean GOOS=darwin GOARCH=amd64
	$(MAKE) clean GOOS=linux GOARCH=amd64
	$(MAKE) clean GOOS=windows GOARCH=amd64
	rm -rf bin/darwin/integration-test bin/linux/integration-test bin/windows/integration-test
	rm -f bin/darwin/rzm bin/darwin/rzm-cli bin/darwin/rzm-e2e \
		bin/linux/rzm bin/linux/rzm-cli bin/linux/rzm-e2e \
		bin/windows/rzm.exe bin/windows/rzm-cli.exe bin/windows/rzm-e2e.exe \
		bin/rzm bin/rzm-cli

lint:
	@printf '\n==> lint\n'
	@if [ -n "$$(find . -name '*.go' -not -path './vendor/*' -not -path './worktrees/*' -not -path './.worktrees/*' -not -path './.claude/worktrees/*' -not -path './.delta/worktrees/*' -not -path './.rhizome/*' -not -path './.gocache/*' -not -path './.gomodcache/*' -not -path './.gotmp/*' -exec gofmt -l {} +)" ]; then \
		echo "Run 'go fmt ./...' to fix formatting"; \
		find . -name '*.go' -not -path './vendor/*' -not -path './worktrees/*' -not -path './.worktrees/*' -not -path './.claude/worktrees/*' -not -path './.delta/worktrees/*' -not -path './.rhizome/*' -not -path './.gocache/*' -not -path './.gomodcache/*' -not -path './.gotmp/*' -exec gofmt -l {} +; \
		exit 1; \
	fi
	@printf '<== lint\n'

CGO_LDFLAGS_ENV :=
ifeq ($(shell uname -s),Darwin)
ifneq ($(RZM_LD_CLASSIC),)
CGO_LDFLAGS_ENV := CGO_LDFLAGS=$${CGO_LDFLAGS:--Wl,-ld_classic}
endif
endif

INTEGRATION_PACKAGES=./tests/integration/...
MIXED_INTEGRATION_PACKAGES=./pkg/anchors ./pkg/validate
INTEGRATION_RUN=^TestIntegration
INTEGRATION_BINARY=bin/$(GOOS)/integration-test/rzm$(EXE_SUFFIX)
E2E_BINARY=bin/$(GOOS)/rzm-e2e$(EXE_SUFFIX)
BASE_REF ?= main

vet:
	@printf '\n==> vet\n'
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go vet -mod=vendor $(CGO_TAGS) ./...
	@printf '<== vet\n'

RUNTIME_FIXTURE_CANDIDATES = '$(abspath $(DEV_BINARY))'
ifeq ($(DEV_BINARY),bin/$(GOOS)/rzm$(EXE_SUFFIX))
RUNTIME_FIXTURE_CANDIDATES += '$(abspath bin/$(GOOS)/rzm-cli$(EXE_SUFFIX))'
endif
CODE_MODE_RUNTIME_FIXTURE=$$(newest=; for binary in $(RUNTIME_FIXTURE_CANDIDATES); do \
	if [ -x "$$binary" ] && { [ -z "$$newest" ] || [ "$$binary" -nt "$$newest" ]; }; then newest="$$binary"; fi; \
	done; printf '%s' "$$newest")

# Keep test fixtures outside the repository so ancestor discovery stays isolated.
test:
	@printf '\n==> test\n'
	$(CGO_LDFLAGS_ENV) RZM_CODE_MODE_RUNTIME_FIXTURE="$(CODE_MODE_RUNTIME_FIXTURE)" $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5 starter_scripts" -race -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) ./...
	@printf '<== test\n'

test-fast:
	@printf '\n==> test-fast\n'
	$(CGO_LDFLAGS_ENV) RZM_CODE_MODE_RUNTIME_FIXTURE="$(CODE_MODE_RUNTIME_FIXTURE)" $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5 starter_scripts" -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) ./...
	@printf '<== test-fast\n'

test-starter-scripts:
	@printf '\n==> test-starter-scripts\n'
	@files=$$(grep -l '^//go:build.*starter_scripts' pkg/app/cli/init/*_test.go 2>/dev/null || ls pkg/app/cli/init/starter_scripts*_test.go 2>/dev/null); \
	tests=$$(sed -nE 's/^func (Test[A-Za-z0-9_]+)\(.*/\1/p' $$files | paste -sd '|' -); \
	test -n "$$tests" || { echo "error: no starter script tests found" >&2; exit 1; }; \
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5 starter_scripts" -count=1 ./pkg/app/cli/init -run "^($$tests)\$$"
	@printf '<== test-starter-scripts\n'

test-content:
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5 repo_content" -count=1 ./tests

credential-check:
	python3 scripts/secrets/check.py
	python3 -m unittest discover -s scripts/secrets -p '*_test.py'
	python3 -m unittest discover -s scripts/teamkeys -p '*_test.py'

benchmark-test:
	@printf '\n==> benchmark-test\n'
	python3 -m unittest scripts/perf/agent_start_benchmark_test.py
	@printf '<== benchmark-test\n'

integration-binary:
	@mkdir -p $(dir $(INTEGRATION_BINARY))
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go build -mod=vendor $(CGO_TAGS) $(if $(EFFECTIVE_BUILD_LDFLAGS),-ldflags "$(EFFECTIVE_BUILD_LDFLAGS)") -o $(INTEGRATION_BINARY) .

integration: integration-binary
	RZM_TEST_BINARY="$(abspath $(INTEGRATION_BINARY))" $(MAKE) -j$(INTEGRATION_JOBS) integration-packages integration-mixed

integration-packages:
	@printf '\n==> integration-packages\n'
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5 integration" -race $(if $(RZM_TEST_BINARY),-count=1) -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) $(INTEGRATION_PACKAGES)
	@printf '<== integration-packages\n'

integration-mixed:
	@printf '\n==> integration-mixed\n'
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5 integration" -race $(if $(RZM_TEST_BINARY),-count=1) -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) -run "$(INTEGRATION_RUN)" $(MIXED_INTEGRATION_PACKAGES)
	@printf '<== integration-mixed\n'

# Four tiers. check-changed runs only affected packages and surfaces against
# BASE_REF plus the working tree; check-fast is the broad lint/typecheck loop;
# check is the pre-commit gate; check-full adds what CI also runs on every pull
# request: the race detector, state-machine models, integration tests, and
# benchmark contracts.
# go-analysis runs govet with go vet's analyzers, so vet stays a standalone target.
CHECK_FAST_TARGETS=lint go-analysis file-size-check greptile-check web-lint web-typecheck web-typecheck-node test-content

check-changed:
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) python3 scripts/ci/check_changed.py --base "$(BASE_REF)"$(if $(filter 1 true yes,$(RACE)), --race)$(if $(filter 1 true yes,$(DRY_RUN)), --dry-run)

go-analysis:
	@mkdir -p .golangci-cache
	$(GO_CACHE_ENV) GOLANGCI_LINT_CACHE="$${GOLANGCI_LINT_CACHE:-$(CURDIR)/.golangci-cache}" \
		golangci-lint run $(if $(GOLANGCI_LINT_CACHE),,--allow-parallel-runners) --config .golangci-gate.yml

file-size-check:
	python3 scripts/quality/file_size.py

check-fast:
	$(MAKE) web-generate
	$(MAKE) -j$(CHECK_JOBS) $(CHECK_FAST_TARGETS)

check:
	$(MAKE) web-generate
	$(MAKE) -j$(CHECK_JOBS) $(CHECK_FAST_TARGETS) test-fast credential-check team-api-check
	$(MAKE) web-test

# Each go test target already uses every core, so they run one after another,
# and web-test runs apart from them: its DOM timeouts fail under that load.
check-full:
	$(MAKE) web-generate
	$(MAKE) -j$(CHECK_JOBS) $(CHECK_FAST_TARGETS) test credential-check benchmark-test team-api-check
	$(MAKE) web-test
	$(MAKE) web-models
	$(MAKE) integration-binary
	RZM_TEST_BINARY="$(abspath $(INTEGRATION_BINARY))" $(MAKE) integration-packages
	RZM_TEST_BINARY="$(abspath $(INTEGRATION_BINARY))" $(MAKE) integration-mixed

verify:
	$(MAKE) build
	$(MAKE) check-full
	$(MAKE) web-e2e

check-serial:
	$(MAKE) web-generate
	$(MAKE) lint
	$(MAKE) go-analysis file-size-check
	$(MAKE) test-content
	$(MAKE) greptile-check
	$(MAKE) web-lint
	$(MAKE) test
	$(MAKE) credential-check
	$(MAKE) benchmark-test
	$(MAKE) integration-binary
	RZM_TEST_BINARY="$(abspath $(INTEGRATION_BINARY))" $(MAKE) integration-packages
	RZM_TEST_BINARY="$(abspath $(INTEGRATION_BINARY))" $(MAKE) integration-mixed
	$(MAKE) web-test
	$(MAKE) web-models
	$(MAKE) web-typecheck
	$(MAKE) web-typecheck-node

test_all:
	$(MAKE) -j$(CHECK_JOBS) test benchmark-test integration-packages integration-mixed

test_coverage:
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go test -mod=vendor -tags "fts5" -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) ./... -coverprofile=coverage.out

greptile-check:
	@printf '\n==> greptile-check\n'
	@tmp=$$(mktemp); \
		if ! scripts/subsystem-guidance-map --greptile > $$tmp; then \
			echo "error: scripts/subsystem-guidance-map --greptile failed"; \
			rm -f $$tmp; \
			exit 1; \
		fi; \
		if ! cmp -s $$tmp .greptile/config.json; then \
			echo "error: .greptile/config.json is stale"; \
			echo "hint: scripts/subsystem-guidance-map --greptile > .greptile/config.json"; \
			rm -f $$tmp; \
			exit 1; \
		fi; \
		rm -f $$tmp
	@printf '<== greptile-check\n'

setup:
	@if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then \
		echo "error: not inside a git work tree"; \
		exit 1; \
	fi
	@if ! git ls-files --error-unmatch .codex/config.toml >/dev/null 2>&1; then \
		echo "error: .codex/config.toml is not tracked by git"; \
		echo "hint: commit it first, then re-run 'make setup'"; \
		exit 1; \
	fi
	git update-index --skip-worktree .codex/config.toml
	git config core.hooksPath .githooks
	@echo "OK: local changes to .codex/config.toml will be ignored by git"
	@echo "OK: git hooks will run from .githooks"
	@echo "Undo: make setup-reset"

setup-reset:
	@if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then \
		echo "error: not inside a git work tree"; \
		exit 1; \
	fi
	@if git ls-files --error-unmatch .codex/config.toml >/dev/null 2>&1; then \
		git update-index --no-skip-worktree .codex/config.toml; \
	fi
	@if [ "$$(git config --get core.hooksPath || true)" = ".githooks" ]; then \
		git config --unset core.hooksPath; \
	fi
	@echo "OK: .codex/config.toml changes will show up in git status again"
	@echo "OK: repo git hooks disabled"

hooks-setup:
	@if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then \
		echo "error: not inside a git work tree"; \
		exit 1; \
	fi
	git config core.hooksPath .githooks
	@echo "OK: git hooks will run from .githooks"
	@echo "Undo: make hooks-reset"

hooks-reset:
	@if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then \
		echo "error: not inside a git work tree"; \
		exit 1; \
	fi
	@if [ "$$(git config --get core.hooksPath || true)" = ".githooks" ]; then \
		git config --unset core.hooksPath; \
	fi
	@echo "OK: repo git hooks disabled"

vendor-treesitter:
	./scripts/vendor/update_tree_sitter.sh

build-stripped: web-build
	$(call check-build-output,bin/$(BINARY_NAME))
	$(GO_CACHE_ENV) go build -mod=vendor $(BUILD_TAGS) $(RELEASE_FLAGS) -o bin/${BINARY_NAME}

build-small-vault: build-stripped
ifndef VAULT_BIN_DIR
	$(error VAULT_BIN_DIR is not set. Define it in local.mk or your environment)
endif
	install -d $(VAULT_BIN_DIR)
	install -m 0755 bin/${BINARY_NAME} $(VAULT_BIN_DIR)/${BINARY_NAME}
ifdef TEMPLATE_VAULT_BIN_DIR
	install -m 0755 bin/${BINARY_NAME} $(TEMPLATE_VAULT_BIN_DIR)/${BINARY_NAME}
endif

dev-build-backend: web-build
	$(call check-build-output,$(DEV_BINARY))
	@mkdir -p bin/$(GOOS)
	$(GO_CACHE_ENV) GOOS=$(GOOS) GOARCH=$(GOARCH) go build -mod=vendor $(BUILD_TAGS) $(if $(EFFECTIVE_BUILD_LDFLAGS),-ldflags "$(EFFECTIVE_BUILD_LDFLAGS)") -o $(DEV_BINARY)

dev-web-prepare:
	node scripts/build/web_build.mjs --step deps

dev: dev-build-backend $(if $(NO_WEB),dev-web-prepare)
	RZM_DEV_REPO_ROOT="$(PWD)" RZM_DEV_BINARY="$(DEV_BINARY)" RZM_DEV_WEB_DIR="$(WEB_DIR)" node scripts/dev_supervisor.mjs

dev-backend: dev-build-backend
	RZM_DEV_REPO_ROOT="$(PWD)" RZM_DEV_BINARY="$(DEV_BINARY)" RZM_DEV_WEB_DIR="$(WEB_DIR)" RZM_DEV_SKIP_VITE=1 node scripts/dev_supervisor.mjs

dev-frontend: dev-web-prepare
	cd $(WEB_DIR) && npm run dev

# Docs: [Release process](docs/RELEASING.md)
.PHONY: build build-release build-all web-build web-deps web-generate web-test web-models web-lint web-typecheck web-typecheck-node web-fix web-e2e-binary web-e2e web-e2e-smoke e2e clean clean-web clean-all lint vet test test-fast test-starter-scripts test-content credential-check benchmark-test integration-binary integration integration-packages integration-mixed check-changed check check-fast check-full verify check-serial test_all test_coverage greptile-check setup setup-reset hooks-setup hooks-reset vendor-treesitter build-stripped build-small-vault dev-build-backend dev-web-prepare dev dev-backend dev-frontend release release-plan release-dry release-build release-apply release-publish release-resume cut-release release-s3 release-s3-check release-s3-dry
release:
	@if ! git describe --tags --exact-match >/dev/null 2>&1; then \
		echo "error: HEAD is not an exact release tag"; \
		echo "hint: use 'make cut-release' to cut a new release from main"; \
		echo "hint: current commit is $$(git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD)"; \
		exit 1; \
	fi
	$(GO_CACHE_ENV) python3 scripts/release/release_publish.py

release-plan:
	python3 scripts/release/release_cli.py plan

release-dry:
	python3 scripts/release/release_cli.py dry-run

release-build:
	@test -n "$(RELEASE_HEAD)" || { echo "set RELEASE_HEAD and RELEASE_BASE (empty for the first release)" >&2; exit 1; }
	python3 scripts/release/release_cli.py build --base "$(RELEASE_BASE)" --head "$(RELEASE_HEAD)"

release-apply:
	@test -n "$(RELEASE_HEAD)" || { echo "set RELEASE_HEAD and RELEASE_BASE (empty for the first release)" >&2; exit 1; }
	python3 scripts/release/release_cli.py apply --base "$(RELEASE_BASE)" --head "$(RELEASE_HEAD)" $(if $(ACCEPT_DEGRADED_EVIDENCE),--accept-degraded-evidence,)

release-publish:
	@test -n "$(RELEASE_HEAD)" || { echo "set RELEASE_HEAD and RELEASE_BASE (empty for the first release)" >&2; exit 1; }
	python3 scripts/release/release_cli.py publish --base "$(RELEASE_BASE)" --head "$(RELEASE_HEAD)"

release-resume:
	@test -n "$(RELEASE_HEAD)" || { echo "set RELEASE_HEAD and RELEASE_BASE (empty for the first release)" >&2; exit 1; }
	python3 scripts/release/release_cli.py resume --base "$(RELEASE_BASE)" --head "$(RELEASE_HEAD)" $(if $(ACCEPT_DEGRADED_EVIDENCE),--accept-degraded-evidence,)

cut-release:
	./scripts/release/cut_release.sh

release-s3:
	@RZM_RELEASE_GATEWAY_RECEIPT="$(RZM_RELEASE_GATEWAY_RECEIPT)" ./scripts/release/publish_s3.sh

release-s3-check:
	@PREFLIGHT_ONLY=1 ./scripts/release/publish_s3.sh

release-s3-dry:
	@DRY_RUN=1 ./scripts/release/publish_s3.sh

web-build:
ifndef NO_WEB
	node scripts/build/web_build.mjs
endif

# Web gates need installed dependencies; fail with the fix instead of an npm error.
web-deps:
	@test -d $(WEB_DIR)/node_modules || { echo "$(WEB_DIR)/node_modules is missing. Run: cd $(WEB_DIR) && npm ci" >&2; exit 1; }

web-generate: web-deps
	@printf '\n==> web-generate\n'
	node scripts/build/web_build.mjs --step api
	@printf '<== web-generate\n'

web-test: web-deps
	@printf '\n==> web-test\n'
	cd $(WEB_DIR) && npm test
	node --test scripts/dev_supervisor.test.mjs
	node --test scripts/build/web_build_test.mjs
	@printf '<== web-test\n'

web-models: web-deps
	@printf '\n==> web-models\n'
	cd $(WEB_DIR) && npm run test:models
	@printf '<== web-models\n'

web-lint: web-deps
	@printf '\n==> web-lint\n'
	cd $(WEB_DIR) && npm run lint
	@printf '<== web-lint\n'

web-typecheck: web-deps
	@printf '\n==> web-typecheck\n'
	cd $(WEB_DIR) && npm run typecheck
	@printf '<== web-typecheck\n'

web-typecheck-node: web-deps
	@printf '\n==> web-typecheck-node\n'
	cd $(WEB_DIR) && npm run typecheck:node
	@printf '<== web-typecheck-node\n'

web-fix:
	cd $(WEB_DIR) && npm run lint:fix

WEB_E2E_ENV = RHIZOME_E2E_BINARY="$(abspath $(E2E_BINARY))" RHIZOME_E2E_SKIP_WEB_BUILD=1

web-e2e-binary: web-build
	@mkdir -p bin/$(GOOS)
	$(CGO_LDFLAGS_ENV) $(GO_CACHE_ENV) go build -mod=vendor -tags "fts5 e2efake webui" -ldflags "-w" -o $(E2E_BINARY) .

web-e2e: web-deps web-e2e-binary
	cd $(WEB_DIR) && $(WEB_E2E_ENV) npx playwright test --project=workspace-ro --workers=3
	cd $(WEB_DIR) && $(WEB_E2E_ENV) npx playwright test --project=workspace-mutating --project=html-notes --workers=1
	cd $(WEB_DIR) && $(WEB_E2E_ENV) npx playwright test --project=webkit --workers=1
	cd $(WEB_DIR) && $(WEB_E2E_ENV) npx playwright test -c playwright.ao-kb.config.ts --project=booking --project=product --project=legacy --workers=3
	cd $(WEB_DIR) && $(WEB_E2E_ENV) npx playwright test -c playwright.ao-kb.config.ts --project=legacy-webkit --no-deps --workers=1
	cd $(WEB_DIR) && $(WEB_E2E_ENV) npx playwright test -c playwright.agentic-engineering.config.ts --workers=2

web-e2e-smoke:
	RHIZOME_E2E_WEBKIT_MODE=smoke $(MAKE) web-e2e

e2e: web-e2e

desktop-deps:
	cd desktop && npm ci

desktop-dev:
	cd desktop && npm run tauri -- dev

desktop-build:
	cd desktop && npm run tauri -- build --bundles app

desktop-check:
	cd desktop && npm run check
	cd desktop && npm run rzm
	cd desktop/src-tauri && cargo fmt --check
	cd desktop/src-tauri && cargo test --locked
	cd desktop/src-tauri && cargo clippy --locked --all-targets -- -D warnings
	desktop/scripts/app-instances_test.sh

# Build, install, and restart "Rhizome Dev" (/Applications on macOS,
# ~/.local/share/rhizome-dev/bin on Linux). Main checkout only.
desktop-install-dev:
	desktop/scripts/install-dev.sh

.PHONY: desktop-deps desktop-dev desktop-build desktop-check desktop-install-dev

# Team API gateway (services/team-api, a nested module with no vendor tree).
# team-api-dev runs the whole local stack with fake upstreams on port 8788 and
# repository-local state; development builds of rzm start their own live
# gateway on 8787 (pkg/app/teamdev), so the two never share an origin.
TEAM_API_ENV=$(GO_CACHE_BASE_ENV) GOFLAGS="$(strip -mod=mod $(GO_LOCAL_MODCACHE_FLAG))" GOTOOLCHAIN=local
TEAM_API_BIN=bin/$(GOOS)/team-api$(EXE_SUFFIX)
TEAM_API_DEV_DIR ?= $(PWD)/.team-api-dev
TEAM_API_DEV_LISTEN ?= 127.0.0.1:8788

team-api-build:
	@mkdir -p bin/$(GOOS)
	cd services/team-api && $(TEAM_API_ENV) go build $(if $(strip $(DEV_GO_LDFLAGS)),-ldflags "$(DEV_GO_LDFLAGS)") -o ../../$(TEAM_API_BIN) ./cmd/team-api

team-api-check:
	cd services/team-api && $(TEAM_API_ENV) go vet ./... && $(TEAM_API_ENV) go test -race $(TEAM_API_TEST_FLAGS) ./...
	python3 -m unittest discover -s services/team-api/deploy -p '*_test.py'
	python3 -m unittest discover -s scripts/team-api -p '*_test.py'

team-api-dynamodb-check:
	./scripts/team-api/dynamodb-check.sh

team-api-dev: team-api-build
	$(TEAM_API_BIN) dev --listen $(TEAM_API_DEV_LISTEN) --data-dir $(TEAM_API_DEV_DIR) --upstreams fake

# Live upstreams with the development keys from 1Password; the keys reach only
# the gateway process.
team-api-dev-live: team-api-build
	./scripts/with-secrets development $(TEAM_API_BIN) dev --listen $(TEAM_API_DEV_LISTEN) --data-dir $(TEAM_API_DEV_DIR) --upstreams live

team-api-dev-reset:
	rm -rf $(TEAM_API_DEV_DIR)

.PHONY: team-api-build team-api-check team-api-dynamodb-check team-api-dev team-api-dev-live team-api-dev-reset

