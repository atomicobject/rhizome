# Testing policy

Consulted when choosing what to test, at which layer, and with what. Used during planning, implementation, and closure.

## Defaults

Confidence should be proportional to the change, with a regression test for any bug that could return. Work red-green: reproduce a defect first, keep the regression test with the fix. Start with the smallest test that demonstrates the intended behavior, prefer behavior-level assertions over implementation details, and avoid low-signal tests that only mirror the implementation.

Use `make check-changed` as the default branch-scoped check during iteration and before committing (pass `RACE=1` for concurrency work); step up to `make check` or `make check-full` per [quality gates](quality-gates.md). Ordinary focused Go checks may reuse Go's test cache, as `make check` and `make check-changed` already do. Report `(cached)` results as cached. Use `-count=1` for red/green evidence, reproductions, stress or flake investigations, and checks that depend on changed external inputs Go cannot track. These include freshly built executables, files read only by child processes or native code, and external network, clock, or persistent state. A cached pass is not evidence that these scenarios ran again. Repository-content and starter-script checks retain explicit `-count=1` execution in `make test-content` and `make test-starter-scripts`.

The integration suites execute a prebuilt `rzm` binary. `make integration` and `make check-full` build one binary and run both integration targets with `RZM_TEST_BINARY` and `-count=1`, matching [CI](../../.github/workflows/ci.yml); direct `go test -tags "fts5 integration"` runs still need `-count=1` after executable inputs change.

For a demonstrated performance regression, test the answer and the work required. Keep the result fixed while adding unrelated data. Bound observable work such as note bodies opened, property rows requested or refreshes per visible tab. Allow for linked records the result needs. Compare optimized paths with the general path or a fresh rebuild, including ordering, coverage and relevant invalidation cases. Use repeated timings on matched fixtures for speed claims. Keep CI assertions deterministic.

## Layers

| Change shape | Evidence |
| --- | --- |
| Go package behavior | focused package test (`GOCACHE=$PWD/.gocache go test -tags fts5 ./pkg/<path>/...`, as in [quality gates](quality-gates.md)), race-enabled in the full gate |
| Cross-package or CLI contract | `cmd` tests, and the integration suite (`go test -tags=integration ./...`) when indexing, code intel, or fixtures are involved |
| Init templates, skills, or managed docs | `pkg/app/cli/init` tests, `make test-starter-scripts` for starter Node scripts/fixtures, plus a real `rzm init` followed by `rzm init --check` exiting 0 |
| Migration or persisted state | replay, upgrade, and idempotence coverage; SQLite changes go through migrations, never compatibility shims |
| Web state machines | `make web-models` (exhaustive pane, tab, route, and search model checks) |
| Web UI | web unit tests and type checks (`make check-changed`); `make web-e2e-smoke` for fast PR-equivalent browser verification and `make web-e2e` for full WebKit coverage |
| New language support | the polyglot fixture pattern in [code-intel](../reference/subsystems/code-intel.md) |
| Bug fix | a regression test, always |

## Failure handling

A flaky or environment-dependent test is a quality signal, not a reason to delete coverage. Tests that bind loopback sockets fail inside the sandbox; run them with local socket access and record that. Review a changed observable contract before updating any snapshot or golden file.

## Team extensions

Fixture vault: `testdata/integration/python-app/vault` (register once with `rzm vault add testvault ...`). Dogfood other repositories with the built binary, never a PATH `rzm`, per the AGENTS.md dogfooding notes.
