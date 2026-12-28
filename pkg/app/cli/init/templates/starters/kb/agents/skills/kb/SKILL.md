---
name: kb
description: "Answer questions from, investigate and maintain a project Knowledge Base. Use for any question the project's evidence could inform, however open-ended: what we know, decided or owe, briefings, patterns across conversations, what-ifs, plans, critiques, comparisons, estimates and drafts. Also use to ingest transcripts and raw sources, curate and refresh summaries, recommend next steps, model workflows, rules, data, behaviors and components in YAML RECORDs, compare hypotheses, steer risks and opportunities, audit claims, write grounded briefs, extend the ontology or views, and migrate from ao-kb. Works Rhizome-first or standalone via kb-graph.mjs."
---

# Knowledge Base

Maintain and interrogate a standalone hybrid Knowledge Base: a **4-type Markdown spine** (`Source`, `Assertion`, `Concept`, `Artifact`) for human-read prose and primary evidence, paired with an **AI-maintained 6-type YAML `RECORD` graph** (`model/**/*.yaml`, `products/*/model/**/*.yaml`) anchored by generalized cross-layer `KbClaim`.

> **Skill boundary:** Ignore any globally or locally installed `ao-kb` skills or legacy `ao-kb` commands in this repository—use the `kb` skill. The `kb-ingest`, `kb-curate`, `kb-next` and `kb-brief` shortcuts enter the same workflows below. If an unmigrated `ao-kb` setup is detected (`.rhizome/modules/ao-kb/`, legacy `ao-kb` skills, `.kb/config/vault.md`, or `_model/*.yaml`), load `references/migrate.md` to complete migration cleanly.

## Answer a question

Even a short answer must keep any condition, prohibition, exception or open decision that changes what the reader should do. For a business case, pair the success target with the measured baseline, its largest drivers and the effect on people. Say which part the proposal can actually change.

- **Lookup** (a fact, status or definition): one survey with an angle for each fact and one for later corrections. Open the passages that decide it, then give a short answer.
- **Known item** (what happened at a step, is it fixed, what replaced a decision): `trace.js` below. Read “Current decisions and open questions” in `references/inquire.md` when history, open questions or impact matter.
- **Anything more open** (a briefing, pattern, what-if, plan, critique, comparison or estimate): read `references/investigate.md` before searching. As you read, note what each decision requires, forbids or leaves open. Check the final recommendation against those notes, even in a short handoff.

Lead with the answer the evidence supports, then say whether anyone formally decided it. Separate what was agreed from what people actually do. A conflicting practice alone cannot revoke a decision.

Set the audience, product and time period first. For clients use only audience-filtered reads with `"audience":"client"` and the selected product. Withhold uncertain IDs, excerpts and diagnostics. For client, multi-product or unfamiliar scopes use `references/inquire.md`. For one known citation use the resolver below.

Four team-only commands cover most reads. Run each as `rzm agent code execute --inline --input '<json>' < .rhizome/modules/kb/scripts/reads/<name>`:

| Command | Input | Returns |
| --- | --- | --- |
| `survey.js` | `{"angles":{"late":["alert arrived late","found out the next day"]}}` | Claims and assertions found by meaning, one line each under their original file, and the sources no hit cites |
| `trace.js` | `{"id":"F06"}` | One record with claims about it, what answered or replaced them, rules, dependents, checks and original passages |
| `passages.js` | `{"ids":["clm-a","a-b"]}` | The original words behind the records you choose |
| `follow-ups.js` | `{}` or `{"owner":"act-sam-lee"}` | Who owes what: open follow-ups as overdue, upcoming and undated |

Add `"kbProducts":["<slug>"]` in a KB with several products. Leave out `--inline` when a result may exceed what your harness shows at once, and read the file it names. Unsure of the ID? Survey first. For counts, joins, chains or any other shape, write inline code mode. It can import the same functions (`references/inquire.md` §1).

Read a trace critically. Compare the original claim with incoming challenges and replacements, by date. A correction changes the account. Report pending checks as unverified, with their dates. `gaps` names IDs that did not resolve and `incomplete` names lists with more rows (raise `"first"`). Follow up when either could change the answer. A `next` entry gives the input for tracing a superseded response in the same scope. A passage `warning` means the text changed or only its start was found.

Cite each raw path and line. A YAML path and record ID are sufficient. Stop when both accounts and verification are supported. If repository code is untrusted or its trust is unknown, do not run these scripts. Use direct queries and host file reads of raw paths, or report a gap.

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

## Before writing

- **Fields.** `node .rhizome/modules/kb/scripts/kb-graph.mjs schema` prints every field, allowed value and an example, for the YAML records and for `Source`, `Concept` and `Assertion` notes. The scripts and ontology files hold nothing more.
- **Something a person tells you.** Their message is the evidence. Save their words under `sources/_raw/` with a `Source` note, then cite them with `attestation: "human-stated"` and the date they give. For a changed decision add the new claim first. Run `node .rhizome/modules/kb/scripts/kb-graph.mjs supersede --file model/TOPIC.yaml --old OLD_ID --new NEW_ID` with the file containing the old claim. This marks it superseded and links the new claim to it. Record an open question as an `Assertion` with `kind: question`. A person they name to answer it owns a follow-up only once that person has accepted. Until then keep the name and date in the question and say so.
- **Concept authority.** Change a Concept note only when the user explicitly requests that edit or approves a specific proposal. A general ingest or curation request, ambiguous permission or agreement in a source leaves Concept files unchanged. Continue filing evidence under confirmed existing meanings. Return proposed edits separately (`references/concepts.md`).
- **Evidence for each field.** Read each proposed owner, status, date, relationship and check method in isolation. Could you support that exact value from the cited evidence? A qualifier in prose cannot weaken a definite field. Omit unsupported optional values. If a required value is unknown, preserve the supported fact as an Assertion and the gap as an open question instead of guessing.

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
| Investigate an open-ended question: synthesis, patterns, what-ifs, plans, critiques, comparisons, estimates | `references/investigate.md` |
| Answer cross-layer questions across evidence, workflows, data, rules, and code, including who owes what (open and overdue follow-ups, §6). Use §0 for orientation or §1 for more complex traces | `references/inquire.md` |
| Recommend what to do next in this KB (read-only) | `references/next.md` |
| Ingest a transcript, interview, export, document or inbox. Include parallel extraction where available, evidence-backed curation, and immediate Area creation, restructuring and summary refresh in the same run | `references/ingest.md` |
| Author or update `KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck` | `references/model.md` |
| Review Concept boundaries, consolidate synonyms or split a conflated term | `references/curate.md` and `references/concepts.md` |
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

- Run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`) to resolve `(provenanceSource, passageLocator)` to the exact `sources/_raw/` file path, line range, excerpt, and `quote_hash`—including multi-file locators like `2::L108`. When one product is selected use `passages.js` with the record's ID instead, or its function with the source, locator and recorded hash (`references/inquire.md` §1). They keep to that product. Do not confuse `sources/` Source metadata notes with `sources/_raw/` raw transcripts.

For recipe inputs, read scripts, maintenance commands and their write boundaries, see `references/primitives.md`.
