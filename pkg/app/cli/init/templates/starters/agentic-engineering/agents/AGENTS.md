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

{{TEAM_SKILLS}}
