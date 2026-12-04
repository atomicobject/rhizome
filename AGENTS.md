# AGENTS.md

Work style: direct and readable. Lead with the outcome, include only what the reader needs, and write complete sentences instead of shorthand.
- When explaining a design, flow, or structure to the user, use the harness's diagram or visual explanation skill if one is installed (Visualize in Codex); a short answer or an audit needs no visual
- Be concise, direct, and candid. Challenge weak assumptions and distinguish verified facts from uncertainty
- Ground research in authoritative, current sources and link important evidence
- Preserve the original goal and constraints; finish authorized work end to end and verify the actual result before claiming completion
- Ask questions only when a decision is materially ambiguous, risky, or requires approval
- Use relevant skills. Delegate independent subtasks to subagents, or ask for an independent review, when that speeds the work or adds a fresh perspective; keep working while they run, then synthesize their findings
- Keep changes focused and simple. Avoid unrelated edits, unnecessary abstractions, and low-signal tests
- Test observable behavior, review substantial changes, and validate user-facing work in the real interface when applicable
- When a test flakes, diagnose and fix the cause before merging. A passing rerun is evidence for diagnosis, not a fix; do not add retries or increase timeouts merely to hide the failure.
- When waiting for a process or review, use the available completion or watch tool and follow its handoff instructions. Use bounded polling only when no completion signal is available.
- Preserve unrelated work and never take destructive, production, or external actions beyond what the user authorized
- Report blockers, outcomes, and evidence. On long tasks, say briefly what you are about to do, and end with a recap that stands on its own

# Subagents
When delegating, assign independent ownership, use the available model appropriate to the task, and inspect the integrated changes before reporting completion.

## Protocol

- Engineering policy lives in `docs/engineering/` (testing, quality gates, documentation, review and approval, architecture, release) and outranks skill defaults. It owns the gate commands, test layers, file-size and compatibility rules, commit conventions, and release flow; do not restate them here.
- Greptile does not review PRs in this repository on its own, and `@greptile review` comments do nothing. Run `greptile review --json` from the branch instead: it reviews committed changes since the merge base with `main` and reports confidence and comments. Commit fixes and rerun it.
- Use `gh` CLI (outside sandbox) for PRs/CI. Before opening or merging a PR for effort-driven work, follow the effort-closure rule in [release policy](docs/engineering/release.md).
- Follow [credential policy](docs/engineering/secrets.md): no live credentials or encrypted bundles in Git, synthetic fixtures only, no credentials in release artifacts. Never print secrets or copy them into agent context.
- Never read `.env` files, `~/.config/rhizome/config.yml`, or credential environment variables (`env`, `printenv`, `echo $X_API_KEY`, `ATOMIC_RHIZOME_KEY`). Check whether a credential is set without showing it (`[ -n "$VOYAGE_API_KEY" ]`). Never write a key value into code, tests, docs, or commands; use synthetic fixtures. The pre-commit check (`make hooks-setup`) blocks staged files containing local credential values — do not bypass it.
- When an independent analysis or review would help, `scripts/claude-fable '<prompt>'` runs Claude Fable through Claude Code OAuth (removes `ANTHROPIC_API_KEY`, defaults to read-only plan mode). Set `CLAUDE_FABLE_PERMISSION_MODE=acceptEdits` only when edits are explicitly authorized; inspect its diff before keeping changes.
- Commits: stage only what this conversation changed (everything if asked to "commit all"). **Never** revert/clean/stash unrelated diffs or untracked files — assume they're in-progress work.

## Subsystems

- Load the owning subsystem note or `<name>-subsystem` skill when a change touches behavior, contracts, or invariants, or when ownership is unclear; a mechanical edit needs no preflight. Constraints in those notes are normative. Map: `docs/reference/subsystems/overview.md`; folder→note table: `docs/reference/subsystems/README.md`.
- If a change moves a subsystem invariant, update the note in the same change set and bump `last-verified`.
- New language support (coderefs/anchors): follow the polyglot fixture pattern — see `docs/reference/subsystems/code-intel.md`. Integration tests: `go test -tags=integration ./...`.

## Template sources of truth (never edit generated copies)

- RHIZOME.md / managed-block templates: `docs/rhizome-md-templates/*` (embedded in binary). Scope: how agents use Rhizome tools — features/config/troubleshooting docs go in vault notes; repo-specific preferences go here in AGENTS.md.
- Skill templates: `pkg/app/cli/init/templates/skills/...` (core) and `pkg/app/cli/init/templates/starters/<id>/agents/skills/...` (starter). `.agents/skills` and `.claude/skills` copies are generated by `rzm init`.
- Repository-local coding skills are not `rzm init` templates — keep them checked in under the harness directories they support. In particular, Impeccable intentionally lives in `.agents/skills/impeccable` and `.claude/skills/impeccable`; it supports work on Rhizome itself and must not be moved into `pkg/app/cli/init/templates/skills` or shipped to downstream repositories.

## Dogfood testing against other repos

- Set `RZM` to the absolute path of this checkout's `bin/<goos>/rzm`, never PATH `rzm`. Run `make build` first; `RZM_SKIP_REPO_DELEGATE=1` to bypass repo-pinned delegation. Run from the other repo's root; confirm with `"$RZM" --version`.
- Index first: `"$RZM" index` (`--rebuild` if indexer changed or matches look stale).
- Debugging: `code anchors explain <file>`, `code symbols <file>`, `search -f <file> --mode docs_for_code`.

## Environment notes

- `make build` writes `bin/<os>/rzm` with the web UI. `NO_WEB=1 make build` writes `bin/<os>/rzm-cli` for CLI tasks. Rhizome Dev can reload vaults from the `rzm` path when that binary changes. Deps vendored. SQLite embedded via CGO (FTS5 tag). No external services; embedding providers optional via env keys.
- Test fixture vault: register once with `rzm vault add testvault testdata/integration/python-app/vault`, then run commands from that dir with `--vault testvault`.
- `rzm note create` sends its content to the Obsidian app through an `obsidian://` URI and does not read stdin. In agent sessions, write the Markdown file directly instead.
- Rhizome Dev (`/Applications/Rhizome Dev.app` on macOS, `~/.local/share/rhizome-dev/bin` on Linux) is the desktop app built from `main`. After desktop or runtime changes land on `main`, run `make desktop-install-dev` from the primary checkout: it rebuilds `rzm` and the app, quits the running copy, installs it, and relaunches it. Never install from a worktree or feature branch; the script refuses so unmerged work does not replace the app Drew uses. To try unmerged desktop changes, use `make desktop-dev`, or the bundle from `make desktop-build` with `RHIZOME_DESKTOP_DATA_DIR` set to a temporary absolute directory.

<!-- BEGIN RZM INIT RHIZOME BLOCK -->
# Rhizome integration

- This repository uses Rhizome for project-aware retrieval, typed Markdown, graph-safe note mutations, and validation.
- `rzm init` manages this block in `AGENTS.md` and `CLAUDE.md`. Do not edit it in place; put repository-specific guidance outside its fences.

## Route through the Rhizome skill

- If an installed `rhizome` skill is available to the active harness, load it before acting when a change touches a boundary or contract that a subsystem note, spec, or decision record may document; when you need to know why something is built the way it is; when a Markdown note/attachment moves or a linked heading is renamed; when the work changes reusable intent, rationale, or an operating boundary that a durable note should record; or when the request names Rhizome, a session, search, validation, or typed notes. A trivial local edit whose effect is visible in the diff needs none of this.
- Markdown note/attachment moves and linked-heading renames go through the skill's mutation route, never raw filesystem or text edits.
- A more-specific workflow skill owns its deliverable and calls `rhizome` for mechanics. When one answer needs several Rhizome calls or a filtered result, use the skill's code-mode route (`rzm agent code execute`).
- For skill authoring, follow the harness's own skill-creation guidance first. If the user has not said, ask whether Rhizome capabilities such as semantic search, file context, typed queries, ontology-aware Markdown, validation, or safe note mutation would help. Rhizome enablement is opt-in.

## Integration failures

- If the `rhizome` skill, project launcher or pin, configuration, this block, or a minimal agent session is missing or broken, say the Rhizome-integrated experience is incomplete and name the failed layer. Stop explicit Rhizome operations and risky Markdown mutations until it works; for ordinary work, report the evidence gap to the owning skill. Never silently substitute generic shell behavior while implying Rhizome was used.
- If only the managed `rhizome` skill is missing and the launcher works, tell apart intentionally disabled guidance from broken files. With existing authorization, or after asking, run `init --agents <agents>` through the launcher, naming the agents this repository uses (`claude`, `codex`, `cursor`), to re-enable it, or repair the harness-specific skill path. If the launcher is also missing, follow the project's Rhizome installation guidance first.

### Repo configuration

- **Rhizome config**: `.rhizome/config.yml`
- **Ignore rules**: `.rhizome/ignore` (preferred)
- **Notes**: every Markdown and HTML file
- **Code indexing**: whole repository; language from each file's extension
- **Code anchors (never prompt)**: `python`, `cs`
- **Code anchors**: enabled
<!-- END RZM INIT RHIZOME BLOCK -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: core -->
## Core Identity

- Use note-backed `Person` nodes for accountable humans.
- Configure the local user with `rzm agent current-user set "<Person title>"`; validate with `rzm agent current-user validate`.
- Use `rzm agent current-user show` when you need to inspect the configured identity.
- Do not infer the current user from chat context, OS usernames, Git authors, or vault names.
<!-- END RZM INIT TEMPLATE BLOCK: core -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: agentic-engineering -->
## Agentic Engineering

Delivery work runs through the `agentic-engineering` skill: specs state intended behavior, an effort freezes a slice of it, and closure records what shipped. Start with `rzm agentic-engineering status`, which reports where work stands and suggests a route. Bundled defaults never replace this team's process.

## Route

| Situation | Route |
| --- | --- |
| Start, resume, or unclear work | `agentic-engineering status` |
| Clear, local, low-risk fix or bug | `agentic-engineering implement` |
| Define or revise intended behavior | `agentic-engineering specify` |
| Compare directions before choosing one | `agentic-engineering explore` |
| Freeze a slice into an effort, then plan it | `agentic-engineering effort`, then `agentic-engineering plan` |
| Review a change | `agentic-engineering review` |
| Close an effort on its branch before the pull request | `agentic-engineering close` |
| After a merge: owed checks, story status, unclosed efforts | `agentic-engineering settle` |
| Record a decision, or check work against recorded ones | `agentic-engineering decide` |
| A plan requested a formative-phase review | `foundation-review` |
| Ingest source material | `ingest-transcript` |

Routes are entry points into one task, not mandatory stops. A clear local task ends after its checks and a concise report. The core `rhizome` skill owns sessions, retrieval, validation, ontology-aware authoring, and safe mutations.

## Actions and views

`rzm agentic-engineering <action>` reads delivery state with `status`, `in-flight`, `history`, `show`, and `drift`, and writes records with `effort-new`, `effort-close`, `settle`, and `decision-record`. Write actions preview by default; apply one with `--dry-run false --plan <plan>` after the user has seen the edits.

| Agentic Engineering view | Shows |
| --- | --- |
| Home | What needs a person next, work waiting on review, and what shipped since the last release |
| Work | Efforts in flight, owed checks, and shipped efforts |
| Specs | Each spec's stories by delivery state |
| Decisions | Decisions waiting on a person, the decision log, and open questions |
| Upkeep | Drift between records and Git, unclosed efforts, and record gaps |

A request sent from a view names its route and record; check it against the files before acting.

## Precedence and boundaries

- The user's request comes first, then the team's policy in [docs/engineering/](docs/engineering/README.md), then skill defaults.
- An approved plan is authorization: resolve routine choices and complete every step it covers, across routes, review fixes, and fresh sessions. Stop for a material decision outside it, a destructive action, or a scope change, and name the skill file that stopped you.
- Quality-gate commands come from the local document; a bracketed placeholder is a setup gap, never a command to invent.
- Authorization phrases, and who opens and merges pull requests, come from `docs/engineering/review-and-approval.md`.
- Closed efforts are historical record; new effort-driven work gets a new effort, while a clear local fix stays local.

## Agent Modes

- `Agent Partnership` fits ambiguous, judgment-heavy decisions: short turns, one tension at a time, a recommendation with each question.
- `Agent Delegation` fits bounded production after the brief is clear: produce the artifact directly for human review.

## Installed Skills

- `agentic-engineering`: `.agents/skills/agentic-engineering/SKILL.md`
- `foundation-review`: `.agents/skills/foundation-review/SKILL.md`
- `ingest-transcript`: `.agents/skills/ingest-transcript/SKILL.md`
<!-- END RZM INIT TEMPLATE BLOCK: agentic-engineering -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: action-items -->
## Action Items

- Use `.agents/skills/action-items/SKILL.md` whenever creating, finding, updating, completing, assigning, or summarizing action items.
- Query action items through direct `ActionItem` recipes/roots, not through a conversation or meeting type.
- Use `rzm agent current-user validate` before answering "my action items"; configure with `rzm agent current-user set "<Person title>"` when missing.
- Add action items to the note where the commitment belongs, using `#action-item`, `assignee::`, and optional ISO `due:: YYYY-MM-DD`.
<!-- END RZM INIT TEMPLATE BLOCK: action-items -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: compounding -->
## Compounding

- Use `.agents/skills/compounding/SKILL.md` to mine agent sessions, review proposals, look up context shards, re-verify stale shards, or report where agents lose effort.
- Before editing files or running commands in an unfamiliar area, run `node .rhizome/modules/compounding/scripts/lookup.mjs --files <paths>` (or `--command "<cmd>"`, or `--task "<what you are doing>"`) and follow the rules it returns. With hooks on, matching shards also arrive automatically after reads and edits; lookup is still how to check before you start.
- When an investigation turns up a non-obvious fact about this repository, state it in one sentence in your reply. Mining reads replies, not tool output.
- Approved shards live in `docs/memory/context-shards/` and agent findings in `docs/memory/agent-findings/`; create or change them only through the skill's `shards.mjs`. Complete a finding by checking its action item.
<!-- END RZM INIT TEMPLATE BLOCK: compounding -->
