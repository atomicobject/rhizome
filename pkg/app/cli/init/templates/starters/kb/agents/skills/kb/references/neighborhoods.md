# Neighborhoods: Topical Quarters Inside Dense Concepts

Use this reference to read, propose, or maintain `Neighborhood` notes: the depth-1 subtopics that split one dense `Concept` (more than 30 eligible assertions) into 4 to 8 named quarters, so people in the Atlas and agents in inquiry see topics instead of a wall of claims (SPEC-0146). Also covers the read-only triage reports for unfiled claims and hygiene. To answer a question, you only need §4; the rest is maintenance.

A Neighborhood note lives at `neighborhoods/<concept-slug>/<slug>.md` and holds **judgment and an explicit member list only**: its owning `concept`, a sorted `members` list of `Assertion` `kbId`s, an agent-written `## Summary`, cited `## Findings`, and four stamps. Eligibility, unassigned claims, counts, and freshness are computed live on every read; nothing derived is written to a note, and `Concept`, `Area`, and `Assertion` files are never edited to record membership.

## 1. Who May Change What

| Change | Who |
| --- | --- |
| `## Summary` and `## Findings` text, `summarizedAt`, `rewrittenAt`, `patches` | Agents, only through `neighborhoods.mjs apply` |
| Append unassigned claims to accepted neighborhoods, prune stale member ids, `membershipUpdatedAt` | Agents, only through `neighborhoods.mjs attach --apply` |
| Initial split of a Concept, new, deleted, renamed, merged, or re-homed neighborhoods; `concept`, `audience`, `id` | A person. Agents run `propose-split --out <file>` and hand the proposal over; `propose-split --apply --from <file>` writes it only after a person approves |

Proposals for a person: a Concept whose unassigned pool reaches 6 or more claims ("new neighborhood proposal"), any neighborhood flagged `tooBig` (more than 35 eligible members; v1 never splits recursively), and new Concepts from `triage.mjs unfiled`. Agents apply its Area suggestions themselves through `references/areas.md` §3.

## 2. Membership and Identity

- **Eligible member:** an assertion that is a current member of the owning Concept (links it or is linked by it), is in product scope, and is neither withdrawn nor superseded. Only `kbId`s listed in `members` count; `## Findings` links never do.
- **Unassigned:** an eligible member of a split Concept absent from every one of its neighborhoods' `members`. Reads always report the Concept's live `unassignedCount`, so partial coverage is never mistaken for the whole Concept.
- **Many-to-many across Concepts:** a claim in two Concepts may belong to one neighborhood in each, but to only one neighborhood per Concept.
- **Stable id:** `nbhd-<12 hex>`, derived once from the Concept and the earliest initial member, then kept across renames.
- **Audience:** `client` (default) neighborhoods exclude restricted claims (sensitivity `team-only`, `leadership`, `internal`, `confidential`, `restricted`, or `private`) from naming, packets, and citations, while counting them in `restrictedCount`. If a member becomes restricted after `summarizedAt`, or the summary links to a restricted claim, client reads withhold the summary and affected findings ("Summary withheld pending client-safe refresh") until the next refresh.

## 3. Note Shape

```markdown
---
id: nbhd-3f9a1c2e7b4d
title: Contract renewal terms
concept: "[[concepts/clm]]"
members: [asr-0012, asr-0047, asr-0103]
audience: client
summarizedAt: 2026-12-01T09:00:00Z
rewrittenAt: 2026-12-01T09:00:00Z
patches: 0
membershipUpdatedAt: 2026-11-30T17:20:00Z
---
## Summary

## Findings
```

The scripts write and stamp these files; never edit `members` or the stamps by hand.

## 4. Read a Concept's Neighborhoods (fast, read-only)

```bash
rzm agent code execute --input '{"concept": "concepts/clm.md"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js
rzm agent code execute --input '{"concept": "concepts/clm.md", "audience": "client"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js
rzm agent code execute --input '{"concept": "concepts/clm.md", "includeCitations": true}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js
```

It returns the Concept's `split`, `eligibleCount`, `unassignedCount` (with `unassigned` headlines when 30 or fewer, and a `proposal` at 6 or more), and per neighborhood its `title`, cross-kind `summary` (facts, decisions, risks and open questions together), compact `findings` (`text`, `ok`, `citationCount` by default so 4–8 neighborhood concepts stay inline under 6 KiB; pass `"includeCitations": true` when drilling down into full per-finding `citations` objects with `target`, `path`, and `headline`), `memberCount`, `restrictedCount`, `summarizedAt`, `membershipUpdatedAt`, and the freshness flags `membershipStale`, `newSince`, `editedMembers`, `retiredMembers`, `newlyRestrictedMembers`, `failingFindings`, `clientWithheld`, `tooBig`, and `fresh`. `references/inquire.md` §7 says when to answer from summaries and when to drill into delta or member leaves. Ordinary questions never need §5 or §6.

## 5. Maintain Neighborhoods (mutation and audit gate)

Run from the repository root; every command prints JSON.

| Command | What it does |
| --- | --- |
| `node .rhizome/modules/kb/scripts/neighborhoods.mjs propose-split --concept concepts/<slug>.md [--concept ...] [--out <file>]` | Ward-clusters one or more dense Concepts (over 30 and up to 600 eligible claims, with no neighborhoods yet; `--force` overrides the minimum) from stored vectors, names and summarizes each cluster from full claim prose, and prints a proposal (an array when more than one `--concept` is given; with `--out`, also `<file>.md` for review). Writes nothing |
| `... propose-split --apply --from <file.json> [--concept <path>]` | Writes a reviewed proposal JSON verbatim with zero model calls after verifying the concept, concept id, live eligible members, recomputed neighborhood ids, and target files. Refuses and writes nothing on any conflict. Only after a person approves it. Plain `--apply` without `--from` still works, but warns because it re-proposes against the live index and may drift or spend |
| `node .rhizome/modules/kb/scripts/neighborhoods.mjs attach [--concept <path>] [--apply]` | Prunes stale member ids, then attaches unassigned claims by the two-band rule (auto at score ≥ 0.78 with a clear margin, Jev for the 0.72 to 0.78 gray band, below 0.72 stays unassigned). Rejections are cached, so an immediate rerun changes nothing. Without `--apply` it only reports |
| `node .rhizome/modules/kb/scripts/neighborhoods.mjs check` | Model-free `{needed, summary, context}` ranking: citation rot or client restriction (hard triggers), membership changed since summary, churn, patches, missing summary, stale ids, proposals |
| `node .rhizome/modules/kb/scripts/neighborhoods.mjs packet --top 5` | One bounded packet per neighborhood to refresh, with full member prose, `kind`, `confidence`, and `validFrom` (audience-filtered; superseded and withdrawn claims left out). `--neighborhood <path>` packets one |
| `node .rhizome/modules/kb/scripts/neighborhoods.mjs apply --neighborhood <path> --input <file.json> [--rewrite]` | Writes `{"summary": "...", "findings": ["..."]}` and stamps the note; refuses findings that fail verification |
| `node .rhizome/modules/kb/scripts/neighborhoods.mjs verify [--concept <path>] [--neighborhood <path>] [--full]` (or `rzm kb neighborhoods-verify`) | Hard errors (missing concept, ambiguous or duplicate member ids) and failing findings exit non-zero; stale ids are warnings. Run `rzm index` first if it flags text you just applied |

`--budget <USD>` caps model spend for `propose-split` and `attach`. The weekly `kb/neighborhoods` task (team scope, `every: 7d`) runs `check` for free and only starts an agent when a neighborhood needs it; its prompt is the same sequence by hand: `attach --apply`, `rzm index`, `packet --top 5`, write 2 to 4 summary sentences and 3 to 5 findings each citing member claims as wikilinks (synthesize facts, decisions, risks, and open questions together and keep hypothesis and guess hedging; a `patch` keeps what holds and folds in `changed` claims, a `rewrite` writes from the packet's claims), `apply`, then `verify` until it exits 0. Verify reasons match `references/areas.md` §5 (`uncited`, `unresolved`, `not-member`, `withdrawn`, `superseded`, `edited`, `restricted`).

When a Concept has more than 300 eligible claims or a `propose-split` proposal has more than 10 neighborhoods, review the largest clusters before running `--apply --from`. Size alone cannot justify a new Concept. If a cluster has a distinct meaning, follow [Concept review](concepts.md) and get explicit approval for the proposed Concept and transfers before making either change. After an approved split, verify the moved Assertions and reconsider neighborhoods for each Concept.

## 6. Read-Only Triage Reports (unfiled claims and hygiene)

`triage.mjs` never writes a vault note or a `supersedes` edge: it reads stored vectors through the `similarNodes` GraphQL root, asks Jev, and makes at most one naming call. Treat its output as proposals for a person or for the `curate` route (`references/curate.md`).

- `node .rhizome/modules/kb/scripts/triage.mjs unfiled [--limit N] [--budget USD] [--out <file>] [--json]` — Stage A matches assertions that link no Concept to existing Concepts (high ≥ 0.80, medium 0.70 to 0.80, review flag for Concepts with 3 or fewer members). Stage B matches Concepts with no Area to Areas. Stage C clusters the rest and proposes new Concept or Area names, demoting ephemeral scheduling chatter.
- `node .rhizome/modules/kb/scripts/triage.mjs hygiene (--concept <path> | --since <ISO> | --by-concept) [--budget USD] [--out <file>] [--json]` — scores near-duplicate pairs not already linked for `redundant`, `supersedes`, `contradicts`, and `resolves_question`. A scope is required.
- **Honest degradation:** when `rzm agent evaluate-batch --check-credentials` reports Jev unconfigured, both commands make no model calls and print embedding-only shortlists marked `unscreened` with the credential reason. Say so; never present unscreened candidates as judged. When stored vectors are unavailable, `similarNodes` fails with `SEMANTIC_UNAVAILABLE`: report it and stop.

`similarNodes` (exact cosine over already-stored embeddings, zero embedding API calls, bounded at 5,000 nodes per call) is also available to bespoke inline code mode for "what claims resemble this one" questions; it takes native `nodeId`s, so select `nodeId` alongside `kbId` first and disclose `unembeddedCount` and `truncated`.

## 7. Refresh affected Neighborhoods during ingest or curation

1. Check former and current Concepts (§4). Skip unsplit Concepts. For each affected split Concept run `node .rhizome/modules/kb/scripts/neighborhoods.mjs attach --concept <path> --apply` within the configured model budget. This reconciles the whole Concept. Record the returned `changed` paths and any unresolved assignments. Reindex after membership writes.
2. Include both the changed paths and existing Neighborhoods whose `members` contain an edited or retired assertion ID. For each, run `node .rhizome/modules/kb/scripts/neighborhoods.mjs packet --neighborhood <path>`. Do not use weekly ranking to select these notes.
3. Follow §5 to revise supported summaries and cited findings with `apply --neighborhood <path>`. Use only eligible, audience-safe members. Recheck affected members omitted by sampling. Preserve uncertainty, drop retired evidence and never reuse withheld text. If no eligible citation remains, report the gap. Skip identical, current, verified text.
4. Run `rzm index` after writes and `node .rhizome/modules/kb/scripts/neighborhoods.mjs verify --neighborhood <path>` for each target. Report any failure. Leave structural changes to a person. Weekly review compares accumulated evidence across sources and checks for membership drift.
