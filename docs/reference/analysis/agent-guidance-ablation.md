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

The inventory, claim triage, scorecard, path exposure list, and prune manifest are written to `.rhizome/session-memory/eval/guidance/`. Round 2's scorecard and path exposure list are written to `.rhizome/session-memory/eval/guidance-r2/`. The runner stores raw task transcripts and control receipts in the supplied private study directory. Reproduce the inventory with `python3 scripts/agent-experience-evals/guidance_inventory.py <output-dir>`. Preparing the isolated checkouts and inspecting the prompt launches no model. Running and judging the fixed matrix uses the local Codex subscription. [Runner](../../../scripts/agent-experience-evals/guidance_ablation.py), [scorer](../../../scripts/agent-experience-evals/guidance_score.py), [Round 2 plan](../../../scripts/agent-experience-evals/guidance-ablation-r2.json).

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
