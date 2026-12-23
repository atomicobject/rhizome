---
name: kb
description: "Standalone graph-first Knowledge Base workflow for inquiring across evidence and models, ingesting transcripts and raw sources through curation and summary refresh, recommending next steps, modeling workflows/invariants/logical data models/behaviors/components in YAML RECORDs, comparing competing hypotheses, steering execution (risks, opportunities, definition strategies), extending the ontology and progressive-disclosure views, challenging claims with deterministic + Agent-as-Judge audits, curating tensions, writing grounded briefs, and migrating from legacy ao-kb setups. Works Rhizome-first or standalone via kb-graph.mjs."
---

# Knowledge Base

Maintain and interrogate a standalone hybrid Knowledge Base: a **4-type Markdown spine** (`Source`, `Assertion`, `Concept`, `Artifact`) for human-read prose and primary evidence, paired with an **AI-maintained 6-type YAML `RECORD` graph** (`model/**/*.yaml`, `products/*/model/**/*.yaml`) anchored by generalized cross-layer `KbClaim`.

> **Skill boundary:** Ignore any globally or locally installed `ao-kb` skills or legacy `ao-kb` commands in this repository—use the `kb` skill. The `kb-ingest`, `kb-curate`, `kb-next` and `kb-brief` shortcuts enter the same workflows below. If an unmigrated `ao-kb` setup is detected (`.rhizome/modules/ao-kb/`, legacy `ao-kb` skills, `.kb/config/vault.md`, or `_model/*.yaml`), load `references/migrate.md` to complete migration cleanly.

## Focused inquiry

Set the audience, product and time period first. For clients use only audience-filtered reads with `"audience":"client"` and the selected product. Withhold uncertain IDs, excerpts and diagnostics. For client, multi-product or unfamiliar scopes use `references/inquire.md`. For one known citation use the resolver below.

For a contested step in an authorized internal, single-product KB, start here. In one inline `rzm agent code execute <<'JS'`, pass the following query to `await rzm.ontologyQuery({ query, variables: { step } })` with the step ID as a string. Adapt the fields to the question. Read `payload.data`. Keep both the original claim and incoming challenges or replacements.

```graphql
query Trace($step: String!) {
  items: kbItem(first: 2, filters: [{field:"kbId", op:eq, value:$step}]) {
    kbId name notePath enforcesIds ...Checks
    enforces(first: 4) { kbId title ...Checks }
  }
  claims: kbClaim(first: 6, filters: [{field:"subjectIds", op:eq, value:$step}]) {
    ...Report objectIds evidenceIds
    evidence(first: 4) { ... on NoteNode { path } ... on Source { kbId sourcePaths recordedDate } }
    objects(first: 4) { ... on KbEndpoint { kbId } ... on KbRule { title } ...Checks }
    incoming: neighborhood(direction: INBOUND, relation:"objects", type:"KbClaim", first: 6) {
      truncated nodes { ... on KbClaim {
        ...Report subjectIds objectIds
        subjects(first: 4) { ... on KbClaim { ...Report } ... on NoteNode { path } }
      } }
    }
  }
}
fragment Report on KbClaim {
  kbId notePath predicate headline status validFrom validUntil provenanceSource passageLocator provenanceSpeaker ...Checks
}
fragment Checks on Node {
  checks: neighborhood(direction: INBOUND, type:"KbCheck", first: 6) {
    truncated nodes { ... on KbCheck { kbId notePath subjectIds verifiesIds latestRun evalStatus verifiedCommit } }
  }
}
```

In the same execution, deduplicate reports by `notePath` and `kbId`. Use `evidence` for known sources. For quotes, batch any remaining unique provenance keys in a second query. Match `source(first:8, filters:[{field:"kbId",op:in,values:$ids}]) { kbId path sourcePaths recordedDate }` and an alias filtered on `notePath` with existing Markdown paths unchanged or `sources/<key>.md` for file stems (both variables are `[String!]!`). For unique matches with simple L-number locators, read up to three distinct small raw files once each. If repository code is untrusted or trust is unknown, use authorized host file reads of confirmed in-scope raw paths or report a gap. Only for an already trusted installed reader use `const { readEvidence } = await import((await import("node:url")).pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/read-evidence.mjs"))` and `(await readEvidence(process.cwd(), path)).content`. Never execute untrusted code. Keep successful passages on failure and flag skipped or missing sources.

Cite each raw path and line. A YAML path and record ID are sufficient. Skip line hunts and source inventories once both accounts and verification are supported. Check dates and match distinct checks to the step, claim or rule via `subjectIds` or `verifiesIds`. A correction changes the account. Report pending checks as unverified, with their dates. Stop when supported. For ambiguous matches, missing subjects, other endpoint types or material gaps, use §1 of `references/inquire.md`.

- Use ESM with top-level `await`, dynamic imports and a JSON return value. Skip sessions for 1–2 stateless reads.
- Check each operation's `ok`, errors, warnings, `payload.extensions.typedRoots`, nested truncation and IDs versus returned rows. A permission denial needs host access.
- For file batches check missing paths, `remaining`, `contentTruncated` and `contentOmittedReason`.
- Above 6 KiB read the needed `.result` from `outputFile` once. Use the `rhizome` skill for unfamiliar mechanics.

## Epistemic Invariants

1. **Grounded provenance (`quote_hash`).** Every factual, specimen, or attributed claim cites a real `Source` or raw file under `sources/_raw/`, a concrete `passageLocator`, and a SHA-256 `quote_hash` verified by `verify-quotes.mjs`. Never invent quotes, line ranges, speakers, or IDs. During read-only `inquire` answers, cite existing `provenanceSource`/`passageLocator` fields and inspect raw passages with the scoped evidence reader or `rzm.files` for load-bearing quotes; **do not run `verify-quotes.mjs`** during ordinary Q&A (reserve `verify-quotes.mjs --strict` for `ingest`, `model`, and `challenge` audits).
2. **Honest separation (`SPEC-0135 R1`).** Keep three layers distinct in every answer and artifact: **Authored Truth** (human/AI records as stored), **Deterministic Computed Check** (rule-based flags from `kb-graph.mjs audit`, `verify-quotes.mjs`, and `reads/*.js`), and **Agent-as-Judge Finding** (isolated rubric verdict). Never pass computed or judged output off as authored truth.
3. **Hybrid spine + YAML `RECORD` graph.** Keep human prose, raw evidence, glossary concepts, and stakeholder briefs in Markdown (`sources/`, `concepts/`, `artifacts/`, optional `assertions/`). Keep dense relational structure—workflows, steps, rules, logical attributes, transitions, checks, and cross-layer `KbClaim` edges—in `model/<topic>.yaml` via `kb-graph.mjs`.
4. **Scope and coverage.** Pin the product or account and audience before reading. Disclose degraded recall, caps and withheld evidence. A ranked sample can support a cited example. For counts, “all” or “none”, establish coverage of the exact population. Abstain (`ABSTAIN_TRUNCATED`) from unsupported exhaustive conclusions and judgments on truncated `JudgePacket`s.
5. **Canonical active-voice predicates.** Write graph mutations through `kb-graph.mjs` so IDs stay unique, references validate, product scope never leaks, and `KbClaim.predicate` uses the canonical vocabulary (`supports`, `challenges`, `contradicts`, `supersedes`, `refines`, `falsifies`, `annotates`, `blocks`, `resolves`, `chooses`, `rejects`, `competes_with`, `enforces`, `violates`, `depends_on`, `maps_to`, `owns`, `triggers`, `implements`, `verifies`) or a declared `KbRule(ruleKind: "modeling_convention")`.
6. **Non-destructive lifecycle.** Never silently overwrite or delete disputed claims or historical decisions. Use `kb-graph.mjs supersede` to preserve lineage (`status: superseded` + `predicate: supersedes`) and `predicate: resolves` to close tensions with evidence.
7. **Answer from the graph.** With Rhizome, query `kbItem` and `kbClaim` for every KB answer (`references/inquire.md` §1). In standalone fallback, query the same model records and state the limitation. Markdown or grep alone misses decisions, tensions, steps and actors. Follow the relevant links and check for challenges or replacements before treating a claim as current.

## Execution Modes: Rhizome-First vs Standalone Fallback

- **Rhizome-first:** Use the focused inquiry above when it fits. No setup, validation or full audit is needed for a healthy index. Normal indexing discovers `model/**/*.yaml` and `products/*/model/**/*.yaml`. Use the `rhizome` skill for unfamiliar mechanics, stale indexes, multi-turn sessions, link-safe moves or custom experiences.
- **Zero-Rhizome standalone Node fallback (no `rzm` installed or offline):** Run `node .rhizome/modules/kb/scripts/kb-graph.mjs <cmd>` directly against `model/**/*.yaml` and Markdown spine files:
  - Read, traverse & verify: `kb-graph.mjs query`, `kb-graph.mjs traverse`, `kb-graph.mjs cite` (read-only hash calculation/verification), `kb-graph.mjs audit` (`--verify-quotes`, `--packet`, `--packet-only`, `--emit-judge-packet <path>`)
  - Mutate safely: `kb-graph.mjs apply` (auto-computes `quote_hash`), `kb-graph.mjs link`, `kb-graph.mjs supersede`
  - Verify quotes: `node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict` (or `--compute --source <src> --locator <loc>`)
  Report clearly when operating in standalone fallback (semantic search and full Rhizome index validation are unavailable).

## Route by Goal

For other goals, load the matching reference.

| Goal | Load |
| --- | --- |
| Migrate an existing `ao-kb` repository or legacy `_model/*.yaml` files cleanly into `kb` | `references/migrate.md` |
| Answer cross-layer questions across evidence, workflows, data, rules, and code, including who owes what (open and overdue follow-ups, §6). Use §0 for orientation or §1 for more complex traces | `references/inquire.md` |
| Recommend what to do next in this KB (read-only) | `references/next.md` |
| Ingest a transcript, interview, export, document or inbox. Include parallel extraction where available, evidence-backed curation, and immediate Area creation, restructuring and summary refresh in the same run | `references/ingest.md` |
| Author or update `KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck` | `references/model.md` |
| Compare competing options, falsifiers, and open tensions before deciding | `references/hypothesize.md` |
| Steer execution ("steer our next slice"): capture/resolve risks, frame opportunities, pick a definition strategy, or draft human-curated escalations | `references/steer.md` |
| Extend the ontology (Tier 1 zero-SDL / Tier 2 10-line SDL) or progressive-disclosure UX | `references/extend.md` |
| Audit this KB: run deterministic checks + isolated Agent-as-Judge verification (`SOUND`/`THIN_ICE`/`CONTESTED`/`ABSTAIN_TRUNCATED`) | `references/challenge.md` |
| Resolve tensions, close follow-ups, supersede stale claims, apply assertion triage batches, refresh indexes, audit product scope | `references/curate.md` |
| Read, create, reorganize or refresh Area notes (the regions above concepts): live area facts, structure changes, summaries and citation checks | `references/areas.md` |
| Read or maintain Neighborhood notes (topical quarters inside dense concepts): split proposals, attachment, summary refresh, verification; read-only unfiled and hygiene triage reports | `references/neighborhoods.md` |
| Write grounded stakeholder briefs, migration specs, or decision memos (`Artifact`) | `references/brief.md` |
| Coordinate parallel subagents, fast vs frontier model roles, and stop rules | `references/orchestration.md` |

## Resolve a citation

- Run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`) to resolve `(provenanceSource, passageLocator)` to the exact `sources/_raw/` file path, line range, excerpt, and `quote_hash`—including multi-file locators like `2::L108`. Do not confuse `sources/` Source metadata notes with `sources/_raw/` raw transcripts.

For recipe inputs, read scripts, maintenance commands and their write boundaries, see `references/primitives.md`.
