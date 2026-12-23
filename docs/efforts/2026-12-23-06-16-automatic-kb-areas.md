---
type: EffortNote
id: "EFF-2026-12-23-06-16"
aliases: ["EFF-2026-12-23-06-16"]
name: "Create and evolve KB Areas automatically"
created-at: "2026-12-23T11:16:43Z"
status: complete
summary: "Ingest, curation and the weekly task create and evolve the Area hierarchy without a person's approval, then report what changed."
governing-specs: ["[[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]"]
pull-requests: ["#350"]
closed-at: "2026-12-23T14:04:33Z"
---

# Create and evolve KB Areas automatically

## Scope

The native KB starter creates Areas and keeps their structure current by itself. Ingest, standalone curation and the weekly `kb/areas` task place new topics, create, split, re-parent and merge areas, refresh the affected summaries and report what changed.

Excluded: Neighborhood splits and new Concepts, which keep their approval rules. The legacy `ao-kb` starter, live vaults, and automatic layout (`pin`) or `audience` changes are also excluded.

## Spec Set (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]] (last updated 2026-12-23)

## Stories In Scope (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US2|SPEC-0145-US2]]: A KB maintainer describes about 5 to 6 regions as Area notes that link concepts and name domain tags, and Rhizome validates them.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US5|SPEC-0145-US5]]: A weekly scheduled task scores every area with a model-free check, and its prompt refreshes only the top few areas from bounded packets.

## Spec Coverage Checklist

- [x] US5: `areas.mjs structure` works with and without Areas and stays bounded.
- [x] US5: `areas.mjs evolve` creates, updates and merges, refuses invalid batches before writing, and is idempotent.
- [x] US5: the check asks for work when established topics have no area, including on a KB with no Areas.
- [x] US5: an ingest through the installed skill creates Areas on an empty KB, and a later ingest evolves them, without asking.
- [x] US2: the skill, ontology, guide and views describe agent-owned structure, and no text asks a person to approve it.

## Plan

Today the skill, the ontology's confirmation policies and the weekly prompt each forbid agents to change structure, and `areas.mjs check` reports nothing to do on a KB with no Areas.

1. Add `structure` (read-only packet) and `evolve` (validated idempotent batch) to `areas.mjs`, and let the check see unplaced topics. Remove the ontology's confirmation policies on `parent`, `concepts` and `domains`. Cover each refusal, reruns and interruption in `testdata/kb/areas.test.mjs`.
2. Rewrite the skill's ingest, curate and Areas references, the weekly prompt, the guide and SPEC-0145 so one structure pass runs before summaries are refreshed.
3. Prove it with a fresh agent that ingests two transcripts through the installed skill in a disposable vault. Then run the repository gates and an independent review.

## Plan Approval

Drew Colthorp approved this work on 2026-12-23. He agreed to agent-owned Area maintenance with "Yes. It should also be automatically evolved after/as part of ingesting new content", then authorized delivery with "Can you fix these for me and deliver /full-send? Opus workers". No current user is configured, so `plan-approved-by` stays absent.

## Original Intended Delivery

A person ingests sources and finds a current map of the KB, without setting up Areas or approving them.

## Actual Delivered

- `areas.mjs structure` prints one bounded packet: the tree, the topics no area holds and crowded or overlapping areas. `areas.mjs evolve` applies one batch that creates, updates or merges areas. It checks the whole batch first, writes nothing when any part is invalid, and reapplying it changes nothing.
- `areas.mjs check` also asks for work when established topics have no area, including on a KB with no Areas. An area with nothing its audience can cite never asks for work.
- Ingest, standalone curation and the weekly task run the same structure pass, then refresh the affected text and report what changed. The ontology no longer asks for confirmation of `parent`, `concepts` or `domains`.
- Client areas are better protected. Text that links to a claim that became restricted is withheld from every packet and rewritten. A client summary or finding may link to a note only by plain wikilink, so nothing the index can't follow hides such a claim.
- `evolve` creates areas only where Rhizome indexes them, and the weekly check starts no run while it can't see any.
- A person still owns `pin`, `products` and an existing area's `audience`. `evolve` also refuses a merge that would lose a person's notes, fields or incoming links.
- Explore's empty state offers to create the first areas and says ingest does it too. It was not checked on screen: a disposable vault needs `rzm trust` from a person at a terminal before it shows module views.

## Execution Notes

- 2026-12-23T11:32:10Z Merged `structure` and `evolve`. A merge that would drop a person's `pin` is refused.
- 2026-12-23T11:42:00Z A fresh agent ingested two invented interviews through the installed skill in a disposable KB with no Areas. The request did not mention Areas. The first ingest created three Areas and the second added one and refreshed the others, without asking. All 34 claims were filed, all 54 quotes and every finding verified, and the weekly check reported nothing to do.
- 2026-12-23T11:44:00Z That run showed the skill never said that only `domain/` tags count as topics. Fixed in the ingest and Areas references.
- 2026-12-23T11:45:00Z Astra round 1 returned ten findings. Nine accepted, with a smaller fix for the product-scope finding. The tenth is partly declined: `evolve` still reads every Markdown note for its name and aliases, as `assertions.mjs` does, and took 1.8 to 2.8 seconds at 50,000 claims. The repeated scan per merge is removed.
- 2026-12-23T13:10:00Z Astra round 2 passed the round 1 fixes and returned six findings. Four shared one cause: they treated an Area's `products` as an isolation boundary, which membership has never honored. The packet filter from round 1 is removed and only a person sets `products`. An area with nothing its audience can cite is no longer due, and `./` wikilinks now resolve, so a merge cannot break one.

## Review Ledger

| Round | Reviewer | Head | Verdict | Findings and resolution |
| --- | --- | --- | --- | --- |
| 1 | Codex GPT-6.3 Astra (xhigh) | `3e0b0d852` | `CHANGES` | Ten findings. Nine fixed. One partly declined: `evolve` still reads the vault for names and aliases on every batch. |
| 2 | Codex GPT-6.3 Astra (xhigh) | `953e5f7d0` | `CHANGES` | Round 1 fixes confirmed. Six findings. Four came from treating `products` as an isolation boundary, so the filter is gone and only a person sets the field. The other two are fixed directly. |
| 3 | Codex GPT-6.3 Astra (xhigh) | `0605703b2` | `CHANGES` | Round 2 fixes confirmed. Six findings, all fixed: withheld child summaries, the wrong checkout in task runs, partial-path links, edits made during a write, status counted differently from packets, and reruns after a merged parent is gone. |
| 4 | Codex GPT-6.3 Astra (xhigh) | `81060968b` | `CHANGES` | Round 3 cases confirmed. Four findings, all fixed. Rounds 1 to 4 each found a link form the scripts' own link reader missed, so the shared resolver is back to its behavior on `main` and a merge asked Rhizome for incoming links instead. Restricted citations are found from the index, and the weekly task can finish when an area has nothing left to cite. |
| 5 | Codex GPT-6.3 Astra (xhigh) | `fc948da68` | `CHANGES` | Round 4 cases confirmed. Three findings, all fixed. Merges kept finding new ways to lose something because they tried to prove a deletion safe. They now delete only a note in the exact shape `evolve` and `apply` write, and only when no other file mentions its name. A restricted claim linked anywhere in a client area counts, not only in its findings. |
| 6 | Codex GPT-6.3 Astra (xhigh) | `eba8215e7` | `CHANGES` | Round 5 cases confirmed. Four findings, all fixed: a frontmatter comment after an apostrophe, comments dropped from notes that stay, relative links to restricted claims in a new summary, and a weekly run repeated for a link only a person can fix. `apply` also keeps underlined sections, a fault it already had on `main`. |
| 7 | Codex GPT-6.3 Astra (xhigh) | `9b99fc5ca` | `CHANGES` | Round 6 cases confirmed. Three findings, all fixed: quoted words lost from a moved comment, a product label lost when merging inside a product folder, and a weekly run still repeated for two shapes of restricted link outside the agent's text. |
| 8 | Codex GPT-6.3 Astra (xhigh) | `bf80cf6e1` | `CHANGES` | Round 7 cases confirmed. One blocker, fixed: an area created in a folder Rhizome ignores, such as `areas/vendor/`, was never indexed and restarted the weekly run. New areas now go directly under `areas/`. A new area also cannot take any existing note's file name. |
| PR 1 | Greptile on PR #350 | `bf80cf6e1` | `2/5` | Two findings, both valid. A restricted claim linked with Markdown rather than a wikilink passed `apply` and was reported as outside the text: fixed for inline links and link definitions, in the summary and findings. A new area could take an ordinary note's file name: already fixed after round 8. |
| 9 | Codex GPT-6.3 Astra (xhigh) | `03a2379ee` | `CHANGES` | Round 8 cases confirmed. One blocker, fixed: with a `notes.includes` list that leaves out `areas/`, every new area was invisible and the weekly run repeated. `evolve` now refuses and names the command that fixes it, the readiness check covers `areas/`, and the weekly check starts no run while the index can see no areas. Also fixed: a new area could take the file name of raw evidence or an HTML note, which the disk scan skips; `evolve` now asks the index. |
| PR 2 | Greptile on PR #350 | `bf9862c40` | `4/5` | One finding, valid: the new include check compared exact patterns, so it refused a working `areas/*.md`. It now matches the new area's path against each pattern. |
| 10 | Codex GPT-6.3 Astra (xhigh) | `bf9862c40` | `CHANGES` | Round 9 cases confirmed. One blocker, fixed: the index leaves Markdown links out of an area's links, so a client summary with one to a claim that later became restricted still reached a new parent's packet. Reading Area notes now resolves those links, for every command. Also fixed: `verify` named the summary for a link in a finding. Not changed: the config reader misses `notes: {includes: [...]}` written inline, as on `main`; it costs at most one weekly run. |
| PR 3 | Greptile on PR #350 | `9136fe3ef` | `5/5` | No findings. |
| 11 | Codex GPT-6.3 Astra (xhigh) | `9136fe3ef` | `CHANGES` | Round 10 cases confirmed. One blocker, the third of its kind: a reference-style link whose definition sits in another section still hid a restricted claim. The design changed instead of reading one more spelling: in a client area, a summary or finding that links to a note other than by wikilink is refused, failed by `verify`, withheld and rewritten. Not changed: unusual include patterns such as `areas/area-b*.md` can hold back the first weekly run, with a message that names the fix. |
| PR 4 | Greptile on PR #350 | `374339b32` | `5/5` | No findings. |
| 12 | Codex GPT-6.3 Astra (xhigh) | `374339b32` | `CHANGES` | Round 11 cases confirmed. One blocker, fixed: the new check dropped the label of a numbered citation such as `[[1]](../assertions/x.md)` before looking for a link. It now reads the text as written and matches link definitions by label, which also stops it refusing unrelated brackets. Then checked against a CommonMark parser on generated links: that found `<obsidian://…>` autolinks, also fixed, and no other miss. |
| PR 5 | Greptile on PR #350 | `b309a23e1` | `5/5` | No findings. |
| 13 | Codex GPT-6.3 Astra (xhigh) | `b309a23e1` | `CHANGES` | Round 12 cases confirmed. One blocker, fixed: a definition label broken across quoted lines or folded to capitals, and an escaped `[[x\|y]]` in a table, still passed. The check is reversed: it allows prose, plain wikilinks and web links, and counts anything else Markdown could read as a link. A CommonMark parser found no miss in 336,000 generated notes, with these forms included. |
| PR 6 | Greptile on PR #350 | `eba9cce02` | `5/5` | No findings. |
| 14 | Codex GPT-6.3 Astra (xhigh) | `eba9cce02` | `CHANGES` | Round 13 cases confirmed. One blocker, fixed: Rhizome's index leaves out a wikilink with code in its alias, so a restricted claim behind one went unseen. Client text's own wikilinks are now resolved whenever the index did not list them. Also fixed: back-to-back citations were refused in a note that defines links. |

Later verdicts, on the commit that closes this effort, are recorded on the pull request.

## Deviations

Reviews ran on Astra 6.3 in place of the policy's Sol loop, at Drew's direction ("astra for review not sol").

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- The sensitivity guidance in `steer.md` does not cover security weaknesses or audit failures, and new Areas default to `client`. Extend the guidance and have ingest load it.
- `ingest.md` never lists the allowed Assertion `kind` and `confidence` values or shows a complete Assertion note, so an agent reads view code to find them.
- Rhizome's own backlink reader misses Markdown links with a title or angle brackets, such as `[x](<a.md>)`, so `rzm agent files --include-backlinks` and note moves can miss them.
- Check Explore's empty state on screen in a trusted KB with no Areas.
- After the first few runs on a real KB, review whether the groupings are useful, especially merges and renames. Only small invented KBs were tested.
- The KB readiness check misreads `notes: {includes: [...]}` written on one line.
- Rhizome's index leaves out a wikilink whose alias contains code, such as ``[[note|`name`]]``, and an escaped one in a table, so backlinks miss them.
- `rzm init --search off` writes `provider: voyage` without disabling embeddings.

## Status

Complete. Delivered in [PR #350](https://github.com/atomicobject/rhizome/pull/350). The follow-ups above are open and none blocks this work.
