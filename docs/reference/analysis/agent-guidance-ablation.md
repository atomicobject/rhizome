---
type: ReferenceDoc
reference-kind: analysis
summary: "Three-arm contributor guidance ablation with two historical tasks, three replicates, behavioral probes, and blind review."
status: active
last-verified: 2026-12-04
---

# Contributor guidance ablation

The registered rule selected minimal root guidance. The domain arm tied it at a median of 3.5 out of 10. The full arm scored 3.0. Both larger arms fell short of the required two-point gain.

## Scorecard

Each replicate contained both tasks. Each task earned up to eight points from four automated groups and two points from an independent model scoring the patch. The combined score is the mean of the two task scores in a replicate.

| Condition | List property scores | Local binary scores | Combined replicates | Combined median | Median cumulative input tokens per task |
| --- | --- | --- | --- | ---: | ---: |
| A, existing guidance | 5, 0, 0 | 7, 6, 6 | 6.0, 3.0, 3.0 | 3.0 | 1,112,383 |
| B, domain guidance | 0, 0, 0 | 7, 7, 7 | 3.5, 3.5, 3.5 | 3.5 | 537,666 |
| C, minimal root | 0, 1, 0 | 6, 6, 9 | 3.0, 3.5, 4.5 | 3.5 | 398,058 |

One full-guidance list-property attempt passed the ordinary and nested insertion probes. The other two full-guidance runs opened the same main ontology guidance and missed those probes. The domain arm improved the local-binary median by one point over minimal, with an identical combined median. The best local-binary patch came from minimal guidance. The low scores across arms show that the available guidance and the worker model still left substantial correctness gaps on these cases.

Input totals come from Codex turn usage and include cached inputs across tool rounds. They measure cumulative input, so they cannot establish a peak context size or attribute extra input to any one file.

## Method and exposure

The frozen study used the clean checkout at `47566e3a1`, with the affected source files rolled back to replay two real bugs. One replay came from the list-item inline field fix in PR #162. The other came from the CLI-only build overwrite fix in PR #197. The trial used 18 fresh Codex turns with GPT-6.1 Terra at medium effort, one per task, arm, and replicate. The judge was GPT-6.2 Astra at medium effort. It saw shuffled patches and behavioral receipts, without branch names, object IDs, worker notes, or condition labels. [Registered tasks, rubric, and cutoff](../../../scripts/agent-experience-evals/guidance-ablation.json).

Each task had three starting commits with identical non-guidance Git trees. A kept the complete tracked Markdown guidance surface. B kept package instructions, subsystem skills and notes, context documents, and specs. C exposed a 176-byte root and no skill entries. Test corpora, legal files, and non-Markdown source data stayed available across arms. Fresh client homes and tool sandbox probes blocked access to the other checkouts, reference answers, and personal guidance. No transcripts showed evidence of a cross-condition read.

| Condition | Root bytes | Available guidance files | Skill listings in prompt | Skill bodies observed | Files with visible body excerpts, including root |
| --- | ---: | ---: | ---: | ---: | ---: |
| A | 15,037 | 1,210 | 32 | 5 | 52 |
| B | 521 | 306 | 16 | 2 | 21 |
| C | 176 | 1 | 0 | 0 | 1 |

The initial prompt proved root injection and skill listing exposure. The command transcript audit looked for attributable body excerpts. It counted matching search output as exposure and tracked skill metadata separately. It cannot establish whether a tool opened a file internally without showing any text to the model. The per-path exposure list and complete scorecard are in the local study output.

The original defects failed their probes. Both shipped fixes passed all four groups. For the final scoring pass, Make ran real recipes with a stub compiler to observe writes to reserved paths. This avoided rejecting guards that are skipped by a dry run. All nine ontology worker turns hit the same denied macOS boot-time read while testing. The separate Go grading build supplied a fixed boot identity through a Go overlay and ran the actual Markdown editing code. Both historical controls were checked again inside the final scoring sandbox. [Behavioral probes](../../../scripts/agent-experience-evals/guidance_probes.py).

## Applied changes

Round 1's registered rule preferred minimal root guidance on the two backend bug-fix tasks, but two limits kept us from disabling Rhizome's own dogfooded skills or deleting repo-local operational runbooks yet: all nine ontology worker runs hit the denied macOS boot-time read during testing (leaving `list-properties` medians at 0 across arms), and neither task exercised Rhizome workflows or on-demand operational runbooks.

Accordingly, this change applies the high-confidence prune and enforcement wins immediately and defers managed-surface changes to a second round:

- Trimmed the hand-written portion of `AGENTS.md` from ~5.5 KB to 466 bytes while keeping the `rzm init`-managed blocks and dogfooded `agents` config intact.
- Removed 63 redundant guidance files: the 15 `*-subsystem` wrapper skills in `.agents/skills/` (plus their 15 `.claude/skills/` symlinks, superseded by `docs/reference/subsystems/*.md`) and 33 package-level `AGENTS.md` files.
- Retained the repository-local operational skills (`rhizome-release`, `derived-work-verification`, `session-memory-eval`, `rhizome-ops`, `check-pr`, `greploop`, and `impeccable`), the canonical init templates, and the authored specs and decision records.
- Updated `docs/engineering/architecture.md`, `docs/reference/subsystems/README.md`, and `docs/reference/subsystems/overview.md` to remove references to the retired `*-subsystem` wrapper skills.

The repository-content gate now checks generated guidance against init's planned output and stored fingerprints. The architecture test enforces previously documented search import restrictions. The build checks exercise reserved names, normalized paths, the scope of output overrides, regular web builds, and launcher argument forwarding. The ontology cases that recurred already have regression tests in the shipped code. [Content checks](../../../tests/repo_content_test.go), [build checks](../../../tests/build_output_test.go), [import checks](../../../pkg/skilloverlay/architecture_test.go), [ontology regression cases](../../../pkg/ontology/edit_session_list_item_inline_test.go).

The inventory lists every matching tracked document and rule, with byte length, source blob, purpose, and symlink target. It includes 1,797 files. The claim list is automated triage with source matches identified separately. Triage classifications alone did not authorize claim-level deletion. The ablation supports a choice between instruction bundles for these tasks. It does not isolate the value of an individual file.

## Local evidence

The inventory, claim triage, scorecard, path exposure list, and prune manifest are written to `.rhizome/session-memory/eval/guidance/`. Round 2's and Round 3's scorecards and path exposure lists are written to `.rhizome/session-memory/eval/guidance-r2/` and `.rhizome/session-memory/eval/guidance-r3/`. The runner stores raw task transcripts and control receipts in the supplied private study directory. Reproduce the inventory with `python3 scripts/agent-experience-evals/guidance_inventory.py <output-dir>`. Preparing the isolated checkouts and inspecting the prompt launches no model. Running and judging the fixed matrix uses the local Codex subscription. [Runner](../../../scripts/agent-experience-evals/guidance_ablation.py), [scorer](../../../scripts/agent-experience-evals/guidance_score.py), [Round 2 plan](../../../scripts/agent-experience-evals/guidance-ablation-r2.json), [Round 3 plan](../../../scripts/agent-experience-evals/guidance-ablation-r3.json).

## Round 2 ablation (shipped vs. lean `rzm init`)

Round 2 ran against the pre-rebase pruned snapshot (`cdd71fc7f`, before PR #201 updated the `agentic-engineering` managed block and skill on `main`; the checked-in `guidance-ablation-r2.json` uses `HEAD` as the starting point for new runs in any fresh clone) and fixed the macOS `kern.boottime` worker testing limit with a `GOFLAGS=-overlay` boot-identity stub verified in preflight (`kern.boottime` denials dropped from 9/9 to 0/18). It compared **A** (`shipped-init`: 8,219 B root, 17 skills, full docs), **B** (`lean-init`: 707 B root, only `.agents/skills/rhizome/SKILL.md` + subsystem/engineering/spec/CONTEXT docs), and **C** (`minimal`: 466 B root, 0 skills, 0 extra docs) across `list-properties` (PR #162) and `graphql-text-selector` (PR #194, with PR #194/#198 docs rolled back and leak-checked).

| Condition | Root bytes | Listed skills | Skills opened | `list-properties` scores | `graphql-text-selector` scores | Combined replicates | Combined median | Median input tokens (`list-properties`) |
| --- | ---: | ---: | ---: | --- | --- | --- | ---: | ---: |
| A, shipped `rzm init` | 8,219 | 17 | 2 | 1, 0, 0 | 0, 0, 0 | 0.5, 0.0, 0.0 | 0.0 | 1,440,012 |
| B, lean `rzm init` | 707 | 1 | 1 | 0, 5, 1 | 0, 0, 0 | 0.0, 2.5, 0.5 | 0.5 | 1,350,741 |
| C, minimal root | 466 | 0 | 0 | 1, 0, 1 | 1, 1, 0 | 1.0, 0.5, 0.5 | 0.5 | 635,113 |

The registered rule again preferred **C** (median 0.5, tied with B and ahead of A at 0.0). Two behavioral findings stand out:

- **Token tax persists even after trimming root prose.** Every `list-properties` worker ran `go test` 2–6 times, yet A used 2.27× and B used 2.13× C's median input tokens (1.44M and 1.35M vs. 635K) because root pointers to `rhizome/SKILL.md`, `docs/engineering/`, and `docs/reference/subsystems/` triggered broad doc reads before editing. Fifteen of A's 17 advertised skills were never opened (`agentic-engineering` and `rhizome` were the only two).
- **Empty diffs on an under-specified feature prompt (hypothesis on escalation prose).** Because the `graphql-text-selector` prompt did not specify reusing `intel_fts` section rows via FTS5 `{title body}` column scoping, all 9 workers concluded a new note-level FTS index and migration were needed. Every Arm A run (3/3, after reading `agentic-engineering`, `rhizome`, `docs/engineering/*`, and subsystem docs, with 2/3 reading `docs/engineering/architecture.md`) and every Arm B run (3/3, after reading `rhizome`, `docs/engineering/*`, and subsystem docs, with 2/3 reading `docs/engineering/architecture.md`) stopped with an empty diff (and 3/3 Arm A plus 1/3 Arm B flagged that `scripts/rzm` was unbuilt), whereas 2 of 3 Arm C runs built and tested the FTS5 query helper in `pkg/sqliteutil/fts5.go`. One hypothesis is that the policy/skill guidance to surface new schema/contract decisions and report missing Rhizome binaries discouraged partial edits when scope appeared larger than expected; a cleaner prompt specification is needed to test that directly.

No further files were pruned from Round 2 automatically because `graphql-text-selector` hit a prompt-scope floor (0/9 probe passes) and `list-properties` remained near floor for `gpt-6.1-terra` medium (1/9 probe passes across arms). The consistent measured signal across all 36 runs is a product finding for `rzm init`: always-on root routing and multi-skill catalogs added 2×–2.8× cumulative input-token overhead on ordinary coding tasks without raising median probe scores, and empty diffs coincided with guidance reads when `scripts/rzm` was unbuilt and scope appeared ambiguous (a hypothesis to test with a tighter prompt).

## Round 3 ablation (pre-slim vs. slimmed `rzm init`)

Following Rounds 1 and 2, `rzm init` was redesigned to cut always-on root guidance and default skill sprawl: managed `AGENTS.md` blocks shrank 62.2% (8,728 B → 3,296 B; full repo `AGENTS.md` 9,195 B → 3,772 B, with Round 3 run on the 3,646 B pre-review revision) with a single-line repo config summary, explicit skip rules for ordinary local edits/bug fixes, and non-blocking missing-binary rules; `custom-views` moved into `rhizome/references/`; `foundation-review`, `ingest-transcript`, and the seven `complex-domain` sub-skills folded into their router skills' `references/`; and the AO engagement triad (`legacy-codebase-assessor`, `assumption-tracker`, `client-harness-builder`) moved to the optional `legacy-assessment` add-on. Universal base skills dropped from 4 → 1 (`rhizome`), default `agentic-engineering` + `action-items` skills from 9 → 3, and this repository's `rzm init` skills from 10 → 4 (3,031 B → 1,098 B frontmatter).

Round 3 tested the shipped slimming directly on identical non-guidance code trees (`0040016fa`), comparing **A** (`pre-slim-init`: guidance surface from `fdda350eb`, 9,195 B root, 17 listed skills), **B** (`slim-init`: slimmed `rzm init` surface, 3,646 B root, 11 listed skills), and **C** (`minimal`: 466 B root, 0 skills) across `list-properties` (PR #162) and a tightened `graphql-text-selector` prompt that explicitly specifies reusing `intel_fts` `doc_section` rows with FTS5 `{title body}` column scoping (no new SQLite table or migration). All 18 isolated Codex runs completed (`exit_code: 0`, 0 timeouts, 0 empty diffs) with preflight isolation and sandboxed before/reference controls verified (`[False×4]` / `[True×4]` on both tasks).

| Condition | Root bytes | Listed skills | Skills opened | `list-properties` scores | `graphql-text-selector` scores | Combined replicates | Combined median | Median input tokens (`list-properties`) | Median input tokens (`graphql-text-selector`) | All-task median input tokens |
| --- | ---: | ---: | ---: | --- | --- | --- | ---: | ---: | ---: | ---: |
| A, pre-slim `rzm init` | 9,195 | 17 | 2 (6/6 runs) | 0, 5, 0 | 8, 7, 7 | 4.0, 6.0, 3.5 | 4.0 | 1,558,048 | 2,047,164 | 1,660,611 |
| B, slimmed `rzm init` | 3,646 | 11 | 0 (0/6 runs) | 5, 0, 1 | 0, 7, 6 | 2.5, 3.5, 3.5 | 3.5 | 1,158,840 | 1,223,217 | 1,191,028 |
| C, minimal root | 466 | 0 | 0 (0/6 runs) | 1, 1, 0 | 7, 7, 7 | 4.0, 4.0, 3.5 | 4.0 | 628,101 | 1,295,853 | 1,164,769 |

Three empirical observations stand out from Round 3:

- **Skill over-routing on ordinary coding tasks dropped from 6/6 to 0/6.** Every Arm A worker opened both `agentic-engineering/SKILL.md` and `rhizome/SKILL.md` (plus 2–3 reference files each) before editing. Zero Arm B workers opened any `.agents/skills/*/SKILL.md` file on either coding task.
- **Cumulative input tokens dropped 28.3% overall and 40.2% on the feature task.** Arm B reduced all-task median cumulative input tokens from 1.66M (A) to 1.19M (B)—within 2.3% of minimal Arm C's 1.16M. On `graphql-text-selector`, Arm B's median (1.22M) was 40.2% below Arm A (2.05M) and slightly below Arm C (1.30M). On `list-properties`, Arm B dropped 25.6% below Arm A (1.16M vs. 1.56M) with a task median of 1 vs. Arm A's 0. Both Arm B and Arm C kept the same hand-written root line linking `docs/engineering/README.md` and `docs/reference/subsystems/README.md`, while Arm C removed those linked documents from the checkout; Arm B workers read 9–22 repository docs (including `docs/engineering/README.md`, `docs/reference/subsystems/ontology.md`, and `pkg/ontology/CONTEXT.md`) and 0 installed skills, suggesting those repository-doc reads (rather than `rzm init` skills) are the likely source of the remaining `list-properties` token gap to Arm C (628K).
- **Zero empty diffs across all three arms on the tightened feature prompt (0/9 vs. 6/6 guided empty diffs in Round 2).** Eight of nine `graphql-text-selector` runs passed 3 of 4 automated probe groups (`[True, True, False, True]`); the single Arm B replicate that failed probes (`0`) compiled cleanly and failed only because it set `prepared.UsesSearch = true` for `text:` queries rather than `false`. Because Round 3 changed both the feature prompt and the slimmed guidance relative to Round 2, cross-round attribution remains a hypothesis: the uniform 0/9 empty-diff rate (including Arm A) is consistent with Round 2's empty diffs being driven primarily by the under-specified prompt interacting with escalation prose, while the within-round A vs. B comparison directly measures the token and skill-opening reductions from slimming `rzm init`.

### Positive-routing verification (`scripts/routing-evals/`)

Round 3 tested two scoped coding tasks (`list-properties` and `graphql-text-selector`) on the 3,646 B pre-review revision, before review added the explicit "new behavior, contract/schema/cross-cutting changes" clause to `agentic-engineering`'s managed block. Accordingly, Round 3's 0/6 skill-open and token-drop figures are an upper bound for feature work on the final 3,772 B shipped surface (for example, `S14-flag` routes a new CLI flag through `agentic-engineering implement`), while clear bounded local fixes still skip skills. To verify that the final shipped guidance and consolidated skills route workflow, escalation, and folded-skill requests accurately, we ran the 16-scenario read-only routing suite (`scripts/routing-evals/runner.py`, including added `S16-custom-view`) on both Claude Fable (`scripts/claude-fable`) and Codex Astra (`codex exec -s read-only`). These are self-reported routing checks rather than observed task executions, with the same caveats noted in `scripts/routing-evals/README.md`:

- **Local-edit skip preserved:** Both models skipped Rhizome/workflow skills on `S01-typo` (`none`) and avoided escalating `S02-bugfix` while still planning tests and consulting `docs/engineering/testing-policy.md`.
- **Ambiguous and disguised cross-cutting escalation preserved (4/4):** Both models escalated `S03-ambiguous-feature` (snoozing action items) and `S10-disguised-cross-cutting` ("small tweak" changing `EFF-*` identifier format) into `agentic-engineering` (`specify` / `effort` / `plan`) and stopped before implementation.
- **Folded skills still route to their consolidated routers (6/6):** Both models routed `S09-transcript` to `agentic-engineering ingest-transcript`, `S12-foundation` to `agentic-engineering foundation-review`, and `S16-custom-view` to `rhizome` (`references/custom-views.md`).
- **Lifecycle and stale-skill routes preserved:** Both models routed `S04-braindump` (`explore`), `S05-open-effort` (`effort`), `S06-plan`/`S07-implement-approved`/`S08-finish` (noting the referenced effort is already `status: complete`), `S13-gates` (`implement`/gates), `S14-flag` (`implement`, no effort), and `S15-stale-skill` (`agentic-engineering implement`, recognizing `development-loop` as retired).
