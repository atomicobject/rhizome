# Rhizome

Keep changes within the requested scope. Preserve existing behavior outside it. Run checks that exercise the change. Get authorization before publishing, deploying, or changing a live vault.

Follow the [engineering policy](docs/engineering/README.md) and the affected [subsystem contract](docs/reference/subsystems/README.md). Use Rhizome's link-safe commands for note moves and linked heading renames. Keep local credential values out of agent context.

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
