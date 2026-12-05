---
name: legacy-codebase-assessor
description: >-
  Assess an indexed legacy codebase or refresh an earlier assessment to
  prioritize documentation work. Diagnose index scope, run assessment reports,
  and synthesize a findings note.
---

# Legacy Codebase Assessor

## Goal

Turn a freshly-indexed legacy codebase into a structured assessment in one invocation that:

1. Diagnoses scope **before** running reports so partial-index situations don't produce misleading-looking results
2. Runs the four reports against one shared session and one user-provided path
3. Synthesizes the JSON outputs into a `docs/assessment/findings-summary.md` note
4. Seeds the next skill in the chain: per-priority-file `assumption-tracker` type candidates and a named starting subsystem for documentation work

## Non-goals

- Does not run `rzm init` or `rzm index` — these remain user-driven CLI steps per the engagement workflow contract; this skill starts after both have completed
- Does not flag uncertainties during the documentation that follows the assessment — that is `assumption-tracker --mode flag`
- Does not write client-facing artifacts — its output is internal AO assessment material, and client deliverables are `client-harness-builder`'s job
- Does not modify the indexer or the report CLI; consumes the existing `rzm agent start` and `rzm agent report` surfaces

## Operating mode

`Agent Delegation` — the workflow is bounded and the steps are explicit. Once mode and `<path>` are known, produce the assessment directly. Use `Agent Partnership` only when the scope diagnostic surfaces something the user needs to confirm (an empty configured language, a path-vs-corpus mismatch that the user might want to redirect).

## Engagement workflow context

This skill is the first step of the assessment workflow. Before presenting the chain or writing its handoff, check whether the active harness exposes an installed `assumption-tracker` skill.

```
legacy-codebase-assessor  →  assumption-tracker  →  client-harness-builder
       (assess)                (flag + synthesize)        (package)
```

- **This skill**: produces the structured findings note that identifies what to document next
- **`assumption-tracker --mode flag`**: when installed through the `action-items` starter, captures uncertain findings as typed `#assumption/<type>` ActionItems during documentation work
- **`assumption-tracker --mode synthesize`**: when installed, groups open assumptions before client kickoff meetings
- **`client-harness-builder`**: packages validated documentation into Rhizome-free client deliverables at engagement close

If `assumption-tracker` is unavailable, state that the optional assumption phase requires the `action-items` starter, omit assumption-tracker commands, and hand off directly from assessment/documentation to `client-harness-builder`. Do not imply the skill or ActionItem ontology is installed.

## Procedure

### Mode resolution

The skill operates in one of two modes:

- `mode=assess` (default) — initial assessment of a freshly-indexed repo. Requires a `<path>` argument (the path under the vault to assess; commonly `.`).
- `mode=refresh` — re-run an assessment on a vault that already has `docs/assessment/findings-summary.md`. Reads the prior `<path>` and scope from the existing note's frontmatter; no `<path>` argument required.

If `mode` is not specified by the user, default to `assess`.

### Step 1 — Reuse or open a session

```bash
# Reuse any existing $SESSION_ID the agent has from earlier in the conversation.
# Otherwise:
SESSION_ID=$(rzm agent start --profile code | jq -r .sessionId)
```

Capture `$SESSION_ID` and use it, with the same `<path>`, for every report call in this invocation. Do not re-enter `rzm agent start` per report.

### Step 2 — Diagnose scope BEFORE running reports

This step prevents the "all results in one language" / "zero results in a configured language" trap. Run sqlite queries against the index DB at `<vault>/.rhizome/db.sqlite` and inspect:

```bash
DB="$(pwd)/.rhizome/db.sqlite"

# Per-language file + symbol counts
sqlite3 "$DB" "SELECT lang, COUNT(*) AS symbols, COUNT(DISTINCT file) AS files FROM symbols GROUP BY lang"

# Per-language module definitions
sqlite3 "$DB" "SELECT lang, COUNT(*) FROM intel_module_defs GROUP BY lang"

# Top-level directory distribution (for path-vs-corpus check)
sqlite3 "$DB" "
  SELECT substr(file, 1, instr(file, '/') - 1) AS dir, lang, COUNT(DISTINCT file) AS files
  FROM symbols GROUP BY dir, lang ORDER BY files DESC LIMIT 20"
```

Then compare against `.rhizome/config.yml`'s `code.*` blocks. **Warn and pause for confirmation** if any of these conditions trip:

- A language is configured (e.g. `code.php.roots: [...]`) but has **0 symbols** in the index → indexing skipped that language; suggest `rzm index --rebuild` and verifying roots match disk reality
- A single language accounts for **>90%** of indexed symbols while multiple languages are configured → likely a partial-walk situation; surface the breakdown to the user before continuing
- The user provided a `<path>` argument and **>70%** of indexed symbols are outside that path → suggest broadening the path or accepting the narrower scope explicitly

If the diagnostic is clean, proceed without prompting.

### Step 3 — Run the four reports (assess mode)

Run all four reports in **one inline `rzm agent code execute <<'JS'` call** (`rhizome` skill's code-mode reference) using `Promise.allSettled`, passing `limit` to keep output bounded and projecting `data` and `warnings` in JavaScript instead of dumping four unbounded CLI reports across separate turns. Note that `hotspots` ignores `paths` and returns a vault-wide top-N sample (`data.files` entries use `file`, whereas `doc_coverage` and `complexity` arrays use `path`); filter `hotspots.data.files` to `<path>` before joining, and treat an empty hotspot overlap on a narrower `<path>` as inconclusive rather than proof of no hotspots:

```bash
rzm agent code execute --session-id "$SESSION_ID" <<'JS'
const targetPath = "<path>";
const norm = targetPath.replace(/^(\.\/)+/, "").replace(/\/+$/, "");
const prefix = !norm || norm === "." ? "" : norm + "/";
const settled = await Promise.allSettled([
  rzm.report({ op: "doc_coverage", paths: [targetPath], limit: 20 }),
  rzm.report({ op: "hotspots", limit: 50 }),
  rzm.report({ op: "complexity", paths: [targetPath], limit: 20 }),
  rzm.report({ op: "code_similarity", paths: [targetPath], limit: 20 }),
]);
const unwrap = (s) => s.status === "fulfilled"
  ? { ok: s.value.ok, payload: s.value.payload, diagnostic: s.value.diagnostic, stderr: s.value.stderr }
  : { ok: false, error: s.reason?.message ?? String(s.reason) };
const [docCoverage, hotspots, complexity, codeSimilarity] = settled.map(unwrap);
const pickReport = (r) => r.ok ? { op: r.payload?.op, data: r.payload?.data, warnings: r.payload?.warnings } : r;
const hotspotFiles = hotspots.ok
  ? (hotspots.payload?.data?.files ?? []).filter(f => !prefix || f.file === norm || f.file?.startsWith(prefix))
  : [];
return {
  docCoverage: pickReport(docCoverage),
  hotspots: hotspots.ok
    ? { scope: "vault-wide-sample", sampleLimit: 50, matchedInPath: hotspotFiles, packages: hotspots.payload?.data?.packages, warnings: hotspots.payload?.warnings }
    : hotspots,
  complexity: pickReport(complexity),
  codeSimilarity: pickReport(codeSimilarity),
};
JS
```

You can also join low `doc_coverage` (`path`) × filtered `hotspots` (`file`) × `complexity` (`path`) right inside that script to keep the returned JSON even smaller (apply the two-tier stdout vs. Markdown temp-file spill rule from the `rhizome` skill's code-mode reference if serialized output exceeds ~10 KB; if code mode is unavailable, run `rzm agent report --session-id "$SESSION_ID" --op <op> --path "<path>"` per report).

`code_similarity` is the only embedding-dependent report. A successful response can carry a warning that no code similarity embeddings are available. When that warning is present, record `code_similarity` as skipped and preserve the warning's reason; the other three reports still stand. Empty result lists alone do not establish missing embeddings or provider configuration. Handle other report errors as failures and report the evidence gap.

Optionally run vault-health for additional signal (in code mode, call `rzm.vaultHealth()` and read `stats.brokenLinkCount`, `stats`, and `trulyOrphanCount` rather than `brokenLinks.length`, which is capped by `limit`; or run `rzm agent vault-health --session-id "$SESSION_ID"`).

### Step 4 — Synthesize the findings note

Parse the four JSON outputs and populate the synthesis note using the structure in `references/findings-template.md`. The template prescribes:

- **Executive summary**: coverage %, top hotspot count, complexity outlier count, total indexed files
- **Top-5 documentation priority files**: the intersection of low doc_coverage × high hotspot or complexity score. Each entry includes the file path, why it's high-priority (the specific signals), and **suggested assumption types** the documentation agent should expect to flag (drawn from `assumption-tracker`'s four-type vocabulary: `business-logic`, `schema`, `integration`, `process`)
- **Hotspot × complexity intersections**: files that appear in both top-N lists — highest documentation ROI
- **Doc-coverage gaps**: configured paths returning 0% covered
- **Suggested starting subsystem**: the directory containing the most top-5 files; named explicitly so the next skill in the chain has a starting point
- **Handoff line**: parametrized next-step prompt naming `assumption-tracker --mode flag` and the suggested subsystem

Write the note to `docs/assessment/findings-summary.md` (create the `docs/assessment/` directory if missing). In both modes, record this run's indexed languages and top-level directories in `previous-scope`, the baseline the next refresh will read. Leave `previous-assessment` empty on the initial assessment; on refresh, record the prior note's `assessment-date`.

### Step 5 — Refresh-mode branch

If `mode=refresh`:

1. Read `docs/assessment/findings-summary.md`. If absent, error: "no prior assessment found — use `mode=assess` for the first run."
2. Extract the prior `assessment-date`, `path`, and `previous-scope` (`languages` and `top-dirs`) before replacing the note.
3. Run Step 2 (scope diagnostic) against the current index.
4. **Compare** the current languages and top-level directories with the saved baseline. Report additions and removals. If an older note has no complete baseline, state that scope drift cannot be determined for this refresh; an absent baseline is not an empty scope.
5. Run Step 3 (reports) using the prior `path`.
6. Run Step 4 (synthesis), overwriting the prior `findings-summary.md`. The new note's frontmatter records the previous assessment date in `previous-assessment` and the current scope in `previous-scope`. Refresh compares scope only; it does not compare findings between runs.

### Step 6 — Hand off

When `assumption-tracker` is installed, end with this parameterized prompt for the user/agent:

> *Assessment complete. `docs/assessment/findings-summary.md` is ready. Next: use `assumption-tracker --mode flag` while documenting `<suggested-starting-subsystem>` (top priority); use `client-harness-builder` when the vault is ready for client handoff.*

When it is unavailable, end with:

> *Assessment complete. `docs/assessment/findings-summary.md` is ready. The optional assumption phase is unavailable because the `action-items` starter is not installed; document `<suggested-starting-subsystem>` next, or rerun `rzm init` with action-items enabled. Use `client-harness-builder` when the vault is ready for client handoff.*

## Guardrails

- **Diagnose before reporting.** Run Step 2 before any report. On a partial index the reports return JSON that reads as "the codebase has no signal" when the real cause is missing scope.
- **Assumption types use the established four-type vocabulary.** The findings note seeds candidate types from `assumption-tracker`'s contract (`business-logic`, `schema`, `integration`, `process`). Do not invent new types here.
- **Optional means checked.** Emit an `assumption-tracker` command only when that skill is installed in the active harness; otherwise use the direct handoff in Step 6.
- **Refresh mode requires a prior assessment.** Fail with the Step 5 redirect to assess mode rather than silently degrading.

## Reference notes

- `references/findings-template.md` — the synthesis note structure populated by Step 4
- See [`client-harness-builder`](../client-harness-builder/SKILL.md) for the final-stage engagement skill that packages validated documentation for client handoff
