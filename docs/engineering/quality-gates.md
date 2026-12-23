# Quality gates

Consulted when running verification and when deciding what is safe to run without asking. Used during implementation, quality gates, and closure.

## Commands

During editing and before committing a scoped branch, run `make check-changed` (it diffs `BASE_REF`, default `main` with `origin/main` fallback, plus uncommitted changes and runs only affected Go packages and touched surfaces). It runs every selected check even after one fails, then lists the failures. Use [testing policy](testing-policy.md) to pick focused tests, `make check-fast` for repo-wide static checks, `make check` for full non-race unit coverage, and `make check-full` for race, model, and integration coverage. The final gate requirements below still apply.

| Gate | When | Command |
| --- | --- | --- |
| Changed-surface gate | default fast iteration and pre-commit gate on a branch (add `RACE=1` for race detection or `BASE_REF=<ref>` to override base) | `make check-changed` (secrets check, Go lint/analysis/size and affected Go packages via `select_go_packages.py`, plus only touched web, model, starter-script, team-API, or content checks) |
| Fast checks | broad static verification across every surface | `make check-fast` (gofmt, `go-analysis` which runs `govet` inside `golangci-lint`, file-size ratchet, repository content, Greptile config, web lint and typechecks) |
| Focused tests | changed package or bug fix | `go test -tags fts5 ./pkg/<path>/...` or the same for `./cmd/...`; the Makefile reuses Go's shared `GOCACHE` when writable and falls back to repo-local `.gocache` in restricted sandboxes (sandboxed agents can set `GOCACHE=$PWD/.gocache` explicitly) |
| Pre-commit verification | full repo-wide non-race verification before committing cross-cutting changes | `make check` (`check-fast` plus all Go unit tests without the race detector, credential checks, team API checks, and web unit tests) |
| Full verification | CI runs the parts a pull request's files affect, and all of it on `main`; the `CI` status is the merge gate. Run it locally before a release, before effort closure without a pull request, or when a change touches concurrency, the vault runtime, or indexing | `make check-full` (adds race-enabled unit tests, `web-models`, prebuilt-binary integration tests, and benchmark contracts) |
| Starter script tests | changes to starter Node scripts or starter fixtures | `make test-starter-scripts` |
| Web state-machine models | changes to pane, tab, route, or search state machines | `make web-models` |
| Documentation validation | changed Markdown, docs, or agent guidance | `./scripts/rzm validate` (`rzm validate fix` auto-fixes safe findings); `./scripts/rzm validate frozen-scope-drift` when specs or efforts changed |
| Generated surfaces | changed init templates or skills | `make build`, then `rzm init`, then `rzm init --check`, which must exit 0 |
| Web end to end (smoke) | PR-equivalent browser check for web changes | `make web-e2e-smoke` (builds web assets and one E2E binary once, runs parallel suites with the WebKit smoke subset) |
| Web end to end (full) | full WebKit and layout coverage before release or WKWebView changes | `make web-e2e` |
| Combined verification | full code checks and browser tests in one checkout | `make verify` (builds the CLI and web assets, runs `check-full`, then `web-e2e`, stopping on failure) |
| Desktop verification | changes to `desktop/` or the desktop bridge | `make desktop-deps`, then `make desktop-check` and `make desktop-build` on macOS; exercise the packaged app with a real fixture folder |
| CI content check | pull requests | `rzm ci` runs the default validation suite read-only and is not a substitute for `make check` |
| Repository content contracts | changes to shipped guidance, recipes, or repository schemas | `make test-content` runs the explicitly tagged content suite; package unit tests use synthetic fixtures |

## Safe to run without asking

`.claude/settings.json` denies Claude the actions a mistake cannot undo: reading local credentials, forced pushes, pushes to `main`, `--admin` merges, and deleting the repository or a release. `--force-with-lease` on a branch stays allowed. The rules match common spellings, so they catch slips and are not a security boundary.

For a fresh checkout, run `mise install` for the pinned Go, Node, and credential scanner, then `cd web && npm ci && npx playwright install chromium webkit`. Return to the repository root. `make verify` establishes a full baseline when one is needed; choose an individual task's required checks from the table above. Reuse an installation only in the same checkout when its lockfile, runtime version, and installed dependencies are known unchanged since the successful install; otherwise reinstall. Enable commit checks with `make hooks-setup` before committing. `make verify` builds the CLI used by runtime fixtures and orders the gates, while preserving parallel checks inside `check-full`. Do not run another build or verification command in the same checkout concurrently: E2E rebuilds the assets that Go embeds.

Every command above is local, uses disposable fixtures, and touches no production system. Run them, fix failures caused by the requested change, and rerun the affected gate without asking at each step. `make cut-release`, anything that pushes, and anything that publishes to GitHub, S3, or Homebrew are not on this list.

## Reusing verification

`check-changed` covers only affected packages and touched surfaces against `BASE_REF` plus the working tree. `check` includes `check-fast`. `check-full` supplies the unit-test coverage with the race detector and includes the fast checks, web tests, `web-models`, credential checks, team API checks, and prebuilt-binary integration suites. `verify` adds the build and full `web-e2e` suites to `check-full`; `web-e2e-smoke` covers the PR WebKit subset only. A successful containing gate satisfies its included checks; do not chain these gates on unchanged inputs. Separate documentation validation, init checks, desktop checks, and the CI merge gate still apply when required. A focused race run covers only its selected tests.

Reuse a completed result that exited zero only when its checks ran after the last edit or generation of their inputs, with no concurrent edits. Source, generated output, generator inputs, dependencies, toolchain, and relevant environment must remain unchanged afterward. Confirm that the command's build tags, flags, and test selection cover the required check; otherwise rerun it. Report Go results marked `(cached)` as cached; the [testing policy](testing-policy.md) identifies when fresh execution is required.

## Evidence

Record the exact command and result in the effort. A failed or unavailable gate is evidence, not a pass: record the failure, why it matters, and who or what resolves it. Validation findings are treated like failing tests: apply safe fixes, then classify what remains as `needs decision`, `historical/frozen`, `unrelated/pre-existing`, or `out of scope`. Never rewrite `complete` or `archived` effort history to silence validation; historical repair uses `--allow-historical` and is recorded in the owning effort, and CI never uses it.

## Team extensions

`rzm ci` exits 0 when clean, 1 for findings, and 2 for configuration or prerequisite failure; its findings carry stable issue codes and the exact `rzm validate fix` command. Pull-request workflows run for child PRs targeting an integration branch, not only PRs whose base is `main`.
