BINARY_NAME=$(if $(NO_WEB),rzm-cli,rzm)
WEB_DIR=web
WEB_DIST=pkg/app/web/assets/dist
WEB_STAMP=$(WEB_DIST)/.web-build
DEV_BINARY=bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)
BUILD_LDFLAGS ?=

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
	@mkdir -p .gocache .gomodcache .gotmp
	GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOTMPDIR=$${GOTMPDIR:-$(PWD)/.gotmp} GOOS=$(GOOS) GOARCH=$(GOARCH) go build -mod=vendor $(BUILD_TAGS) $(if $(strip $(BUILD_LDFLAGS)),-ldflags "$(BUILD_LDFLAGS)") -o bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)
	$(MAKE) team-api-build

build-release: web-build
	$(call check-build-output,bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX))
	@mkdir -p bin/$(GOOS)
	@mkdir -p .gocache .gomodcache .gotmp
	GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOTMPDIR=$${GOTMPDIR:-$(PWD)/.gotmp} GOOS=$(GOOS) GOARCH=$(GOARCH) python3 scripts/release/run_clean.py build -- go build -mod=vendor $(BUILD_TAGS) $(RELEASE_FLAGS) -o bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)

build-all: web-build
	$(MAKE) build GOOS=darwin GOARCH=amd64
	$(MAKE) build GOOS=linux GOARCH=amd64
	$(MAKE) build GOOS=windows GOARCH=amd64

clean:
	rm -f bin/$(GOOS)/$(BINARY_NAME)$(EXE_SUFFIX)

clean-web:
	rm -f $(WEB_STAMP)

clean-all:
	go clean
	$(MAKE) clean GOOS=darwin GOARCH=amd64
	$(MAKE) clean GOOS=linux GOARCH=amd64
	$(MAKE) clean GOOS=windows GOARCH=amd64
	rm -f bin/darwin/rzm bin/darwin/rzm-cli bin/linux/rzm bin/linux/rzm-cli \
		bin/windows/rzm.exe bin/windows/rzm-cli.exe bin/rzm bin/rzm-cli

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
MIXED_INTEGRATION_PACKAGES=./pkg/vault/cache ./pkg/anchors ./pkg/validate
INTEGRATION_RUN=^TestIntegration

vet:
	@printf '\n==> vet\n'
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOTMPDIR=$${GOTMPDIR:-$(PWD)/.gotmp} go vet -mod=vendor $(CGO_TAGS) ./...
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
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) RZM_CODE_MODE_RUNTIME_FIXTURE="$(CODE_MODE_RUNTIME_FIXTURE)" GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} go test -mod=vendor -tags "fts5" -race -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) ./...
	@printf '<== test\n'

test-fast:
	@printf '\n==> test-fast\n'
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) RZM_CODE_MODE_RUNTIME_FIXTURE="$(CODE_MODE_RUNTIME_FIXTURE)" GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} go test -mod=vendor -tags "fts5" -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) ./...
	@printf '<== test-fast\n'

test-content:
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} go test -mod=vendor -tags "fts5 repo_content" -count=1 ./tests

credential-check:
	python3 scripts/secrets/check.py
	python3 -m unittest discover -s scripts/secrets -p '*_test.py'
	python3 -m unittest discover -s scripts/teamkeys -p '*_test.py'

benchmark-test:
	@printf '\n==> benchmark-test\n'
	python3 -m unittest scripts/perf/agent_start_benchmark_test.py
	@printf '<== benchmark-test\n'

integration:
	$(MAKE) -j$(INTEGRATION_JOBS) integration-packages integration-mixed

integration-packages:
	@printf '\n==> integration-packages\n'
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} go test -mod=vendor -tags "fts5 integration" -race -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) $(INTEGRATION_PACKAGES)
	@printf '<== integration-packages\n'

integration-mixed:
	@printf '\n==> integration-mixed\n'
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} go test -mod=vendor -tags "fts5 integration" -race -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) -run "$(INTEGRATION_RUN)" $(MIXED_INTEGRATION_PACKAGES)
	@printf '<== integration-mixed\n'

# Three tiers. check-fast is the edit loop, check is the pre-commit gate, and
# check-full adds what CI also runs on every pull request: the race detector,
# integration tests, and benchmark contracts.
CHECK_FAST_TARGETS=lint go-analysis file-size-check vet greptile-check web-lint web-typecheck web-typecheck-node test-content

go-analysis:
	@mkdir -p .gocache .gomodcache .gotmp .golangci-cache
	GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOTMPDIR=$${GOTMPDIR:-$(PWD)/.gotmp} GOLANGCI_LINT_CACHE=$${GOLANGCI_LINT_CACHE:-$(PWD)/.golangci-cache} golangci-lint run --config .golangci-gate.yml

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
	$(MAKE) integration-packages
	$(MAKE) integration-mixed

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
	$(MAKE) vet
	$(MAKE) test
	$(MAKE) credential-check
	$(MAKE) benchmark-test
	$(MAKE) integration-packages
	$(MAKE) integration-mixed
	$(MAKE) web-test
	$(MAKE) web-typecheck
	$(MAKE) web-typecheck-node

test_all:
	$(MAKE) -j$(CHECK_JOBS) test benchmark-test integration-packages integration-mixed

test_coverage:
	@mkdir -p .gocache .gomodcache .gotmp
	$(CGO_LDFLAGS_ENV) GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} go test -mod=vendor -tags "fts5" -p $(GO_TEST_PACKAGES) -parallel $(GO_TEST_PARALLEL) ./... -coverprofile=coverage.out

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
	@mkdir -p .gocache .gomodcache .gotmp
	GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOTMPDIR=$${GOTMPDIR:-$(PWD)/.gotmp} go build -mod=vendor $(BUILD_TAGS) $(RELEASE_FLAGS) -o bin/${BINARY_NAME}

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
	@mkdir -p .gocache .gomodcache .gotmp
	GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOTMPDIR=$${GOTMPDIR:-$(PWD)/.gotmp} GOOS=$(GOOS) GOARCH=$(GOARCH) go build -mod=vendor $(BUILD_TAGS) -o $(DEV_BINARY)

dev-web-prepare:
	cd $(WEB_DIR) && npm install

dev: dev-build-backend $(if $(NO_WEB),dev-web-prepare)
	RZM_DEV_REPO_ROOT="$(PWD)" RZM_DEV_BINARY="$(DEV_BINARY)" RZM_DEV_WEB_DIR="$(WEB_DIR)" node scripts/dev_supervisor.mjs

dev-backend: dev-build-backend
	RZM_DEV_REPO_ROOT="$(PWD)" RZM_DEV_BINARY="$(DEV_BINARY)" RZM_DEV_WEB_DIR="$(WEB_DIR)" RZM_DEV_SKIP_VITE=1 node scripts/dev_supervisor.mjs

dev-frontend: dev-web-prepare
	cd $(WEB_DIR) && npm run dev

# Docs: [Release process](docs/RELEASING.md)
.PHONY: build build-release build-all web-build web-deps web-generate web-test web-lint web-typecheck web-typecheck-node web-fix web-e2e e2e clean clean-web clean-all lint vet test test-fast test-content credential-check benchmark-test integration integration-packages integration-mixed check check-fast check-full verify check-serial test_all test_coverage greptile-check setup setup-reset hooks-setup hooks-reset vendor-treesitter build-stripped build-small-vault dev-build-backend dev-web-prepare dev dev-backend dev-frontend release release-plan release-dry release-build release-apply release-publish release-resume cut-release release-s3 release-s3-check release-s3-dry
release:
	@if ! git describe --tags --exact-match >/dev/null 2>&1; then \
		echo "error: HEAD is not an exact release tag"; \
		echo "hint: use 'make cut-release' to cut a new release from main"; \
		echo "hint: current commit is $$(git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD)"; \
		exit 1; \
	fi
	GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} python3 scripts/release/release_publish.py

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
	@mkdir -p $(WEB_DIST)
	cd $(WEB_DIR) && npm install
	python3 scripts/licenses/generate.py --check
	cd $(WEB_DIR) && npm run generate:api
	cd $(WEB_DIR) && npm run build
	@touch $(WEB_STAMP)
endif

# Web gates need installed dependencies; fail with the fix instead of an npm error.
web-deps:
	@test -d $(WEB_DIR)/node_modules || { echo "$(WEB_DIR)/node_modules is missing. Run: cd $(WEB_DIR) && npm ci" >&2; exit 1; }

web-generate: web-deps
	@printf '\n==> web-generate\n'
	cd $(WEB_DIR) && npm run generate:api
	@printf '<== web-generate\n'

web-test: web-deps
	@printf '\n==> web-test\n'
	cd $(WEB_DIR) && npm test
	node --test scripts/dev_supervisor.test.mjs
	@printf '<== web-test\n'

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

web-e2e: web-deps
	cd $(WEB_DIR) && npm run test:e2e
	cd $(WEB_DIR) && RHIZOME_E2E_SKIP_WEB_BUILD=1 npm run test:e2e:ao-kb
	cd $(WEB_DIR) && RHIZOME_E2E_SKIP_WEB_BUILD=1 npm run test:e2e:agentic-engineering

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
TEAM_API_ENV=GOCACHE=$${GOCACHE:-$(PWD)/.gocache} GOMODCACHE=$${GOMODCACHE:-$(PWD)/.gomodcache} GOFLAGS=-mod=mod GOTOOLCHAIN=local
TEAM_API_BIN=bin/$(GOOS)/team-api$(EXE_SUFFIX)
TEAM_API_DEV_DIR ?= $(PWD)/.team-api-dev
TEAM_API_DEV_LISTEN ?= 127.0.0.1:8788

team-api-build:
	@mkdir -p bin/$(GOOS) .gocache .gomodcache .gotmp
	cd services/team-api && $(TEAM_API_ENV) go build -o ../../$(TEAM_API_BIN) ./cmd/team-api

team-api-check:
	@mkdir -p .gocache .gomodcache .gotmp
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

