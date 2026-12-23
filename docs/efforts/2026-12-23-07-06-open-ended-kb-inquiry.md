---
type: EffortNote
id: "EFF-2026-12-23-07-06"
aliases: ["EFF-2026-12-23-07-06"]
name: "Teach open-ended KB inquiry"
created-at: "2026-12-23T12:06:56Z"
status: complete
summary: "Let KB agents compose deep, efficient investigations for tasks no recipe covers, measured against the current skill and AO KB."
governing-specs: ["[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]"]
closed-at: "2026-12-23T15:59:55Z"
pull-requests: ["#352"]
---

# Teach open-ended KB inquiry

## Scope

Help an agent using the native kb skill answer questions that no recipe covers: synthesis, planning, what-if work, critique and comparison. Match reads and depth to the task. Use parallel tool calls and code mode to reach further in fewer rounds. Keep the precision delivered by EFF-2026-12-23-06-38.

Change only the shipped kb skill guidance, its tests and the evaluation. Schemas, scripts, actions, views, the engine, Area ownership and AO KB stay as they are. No publishing or live vaults. The only external send is the approved embedding of evaluation text. Deviations record two later changes to this scope.

## Spec Set (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-21)

## Stories In Scope (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US4|SPEC-0144-US4]]: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 modeling + 5 spine GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent `kb` router skill proven via live Neon + Sol evals and efficiency benchmarks.

## Spec Coverage Checklist

US4 calls for an outcome-driven router skill proven by behavioral evaluation with a held-out case. This effort covers the inquiry side of that. Engine changes and the Sol and Neon release gates stay outside it.

## Plan

The skill teaches inquiry through recipes for known shapes. It pairs small limits with frequent advice to stop. An open question has no route of its own, and broad briefings are sent to an example that starts from one known item.

1. **Evaluation first.** Render the same facts as a Rhizome vault and an AO KB 7.192.0 vault. Use one project for tuning. A separate author writes the second project, its questions and key. Do not read them until the guidance is frozen. Record rounds, parallel calls, tokens, time and cost from the trace.
2. **Guidance.** Judge the work first: lookup, trace or open investigation. Give open work one short reference with a method, a tested broad first read and rules for parallel reads, computation, counterevidence and stopping. Let the agent offer its own conclusions, marked as inference. Fold in the two unsupported inferences recorded in the previous effort.
3. **Verify.** Run the installed examples in integration tests, the changed-surface gate, a combined check against the Area branch and an independent review.

### Fixed before the first measured run

- Arms: the skill before this effort, the revised skill, AO KB 7.192.0. Same facts, model, effort and tools. Semantic search is on in the Rhizome arms, as in a normal install.
- One judge from another vendor scores all answers to a question in one pass, with arm labels hidden and order shuffled. Each `must` and `insight` point earns 0, 0.5 or 1. Each unsupported or wrong statement is listed and checked against the evidence. Usefulness to the person asking is scored 1 to 5.
- Promote when, on the held-out project, the revised skill beats the previous one on combined points for the open questions, has no more unsupported statements, and does not lose on the lookup. Report AO KB beside them.
- Cost, rounds and time are reported separately and never offset a quality loss. The lookup should not cost materially more than before.
- Count every assigned run. Rerun only for infrastructure failures and say so.

### Round two, fixed before its held-out runs

- Aim: complete answers. On points where the revised skill earned half credit, it had already read about 86% of the lines the key cites. The change is a check of the draft against the evidence, in both directions, before answering.
- Tune on the first held-out questions, which are now read. Another vendor's model writes new ones, on other topics, with one checkable idea per key point. They stay unread until the guidance is frozen.
- 24 runs, one per cell. Native vault: one lookup and seven open questions, the skill before this effort against the revised one. AO KB vault: one lookup and three open questions, AO KB against the revised skill on the migrated copy. More questions tell more than repeated runs.
- The promotion rule is unchanged. Unsupported statements are also reported per 1,000 words, since answers may get longer.
- Speed and usage limit, added at the user's request before any held-out run: on the open native questions, median time and mean cost per answer stay within 25% of the previous skill, measured with both arms running side by side. A miss blocks promotion. Prefer a script that shows the evidence in one call. A follow-up pass must be selective, and run beside other work where it can.
- Call the gain clear only if the revised skill wins at least six of the seven open native questions. Report it as suggestive below that.

## Plan Approval

The user approved the proposed slice in chat on 2026-12-23: “Yes. Also, make sure that the agents are doing a good job of using parallel tool calls, code mode, etc., to expand the depth and be effective and open-ended use cases while still being efficient for the depth and complexity of the task.” This checkout has no configured current user, so `plan-approved-by` stays unset.

After the first held-out result the user approved round two in chat on 2026-12-23: “1 y. 2 after next round.” The second part answers whether to commit and open a pull request. After the speed and cost results the user accepted the added cost: “~38% is fine”.

Before any measured run the user approved embeddings, “if it's needed”. Meaning-based discovery is part of the behavior under test, so each evaluation vault is embedded once. Copies carry their vectors. The vaults were synthetic at first and private copies later (see Deviations). A copied vault made no corpus requests on reindexing, against two for the original.

## Original Intended Delivery

An agent with the installed kb skill handles an unfamiliar, open-ended request with a broader and deeper answer than before, using no more rounds than the work needs, and still answers a lookup quickly.

## Actual Delivered

The kb skill handles open-ended questions, with three read scripts over one importable library and a check of the draft against the evidence. It met every quality rule and the time limit. It missed the cost limit, which the user accepted.

Open native questions, blind graded, one judge. Unsupported statements are material + minor.

| Round | Arm | Points | Unsupported | Median time | Mean cost |
| --- | --- | --- | --- | --- | --- |
| One, 5 questions twice | previous | 66.0 of 112 | 1 + 6 | not compared | $1.02 |
| One | first revision, not promoted | 69.5 of 112 | 1 + 7 | not compared | $1.05 |
| Two, 7 new questions | previous | 60.5 of 92 | 2 + 2 | 45.7 s | $0.67 |
| Two | self-check added | 67.0 of 92 | 1 + 3 | 62.7 s | $0.92 |
| Two, repeated | previous | 63.5 of 92 | 0 + 7 | 53.7 s | $0.66 |
| Two, repeated | output trimmed, shipped with later fixes | 67.5 of 92 | 1 + 3 | 61.9 s | $0.92 |

- **Confidence.** The held-out run won seven of seven questions. The repeat won four of seven, on questions that were no longer unread. Together that is 134.5 against 124 of 184 points.
- **Source of the gain.** Part of it is that agents now load the skill. They loaded the previous one in 4 of 14 native open runs and the revised one in all 14.
- **AO KB.** On an AO KB vault the revised skill, before the trim, scored 28.5 of 43 against 27.0 for AO KB 7.192.0 over three questions, and cost $1.40 against $1.08. In round one they tied. This shows parity or a small lead, not a ceiling in AO KB.
- **Lookups.** The trimmed version gave the right current fact in both lookups, checked by the author, in about 16 s each. One of them covers a minor key detail only in part, as the previous skill's answer did.
- **Limits.** One judge model, two private vaults, one candidate model.

## Execution Notes

- 2026-12-23T12:06:56Z — Work began on top of the uncommitted changes from EFF-2026-12-23-06-38, which form the baseline arm.
- 2026-12-23 — Six tuning questions on the native vault shaped the guidance over four drafts. The scripted drafts used all three commands unmodified, where agents had retyped and trimmed the inline program.
- 2026-12-23 — First freeze, before any held-out run. SHA-256 over the skill and script files: `81e5dbd1f78a…`. The questions and key were written by another vendor's model and were unread by the author of the guidance.
- 2026-12-23 — AO KB binds its index to the vault's absolute path, so a copied vault starts with stale bindings. Each AO KB run refreshes them first and passes AO KB's own readiness check.
- 2026-12-23 — An independent review (Astra 6.3) ran beside the held-out runs and returned not ready. It reproduced audience and product scope leaks, a citation joined to an unrelated Source, missed corrections declared by the other note, and an example that called complaints answered from edges alone. All were fixed, with installed tests.
- 2026-12-23 — The fixes changed the frozen scripts. Sixteen completed runs of the first freeze were set aside unread and four more were stopped. They are not scored. The baseline and AO KB runs stand. The revised arm runs again after a second freeze.
- 2026-12-23 — Two more review rounds found narrower cases of the same faults: product tags inside raw Markdown, links by path or alias, replacements from another product, and time locators. Each has an installed test. A strict time match had broken 792 real citations, which the vault-wide audit caught. After the fix, all 1,448 citations with a locator open again.
- 2026-12-23 — Second freeze: `74f8d9c51479…`. The held-out answers and key were still unread.
- 2026-12-23 — Found outside this scope: `text:` search on notes skips frontmatter and the text above a note's first section heading, and still reports complete coverage. In a real vault it found 1 of 20 sampled assertions from their own headline words. The survey discloses this when it falls back to word search.
- 2026-12-23 — Fixes after the second freeze: product scope for links found in note bodies, more than 200 replacement targets, and a crash when one survey matched more than about 1,000 filter values. No held-out run hit the crash. On 120 sampled records in each vault, traces from the frozen and final code were identical. Surveys differed only in the tail of semantic search, as two runs of the same code also do.
- 2026-12-23 — One revised run sent a short second message after its answer, and the harness had kept only that message. Its packet was rebuilt with both before grading. The other 39 runs sent one message. The harness now keeps every message.
- 2026-12-23 — All 40 answers were graded blind by one judge model (Astra 6.3) before any label was opened. Both material errors in the native arms were checked at source and are real. The judge noted problems in the key for two questions. No score was changed after unblinding.
- 2026-12-23 — `make check-changed` passed apart from one package outside this change, `tools/cloudproto/internal/readerclient`, which hit its ten-minute limit under heavy load. Alone it passes in 9 seconds.
- 2026-12-23 — Round two tuning, five old questions, one run each, graded blind together. The agent checks its own draft against its evidence: 38 points, against 32.5 for the previous skill and 32.5 for the first revision. Two unsupported statements against three and five. Mean cost $1.14 against $1.02, mean time 75 s against 85 s.
- 2026-12-23 — A second reader was tried and dropped. Placed at the end of the reference, five of five agents skipped it. Placed up front, the one finished run cost $1.79 and took 142 s, against $0.81 and 56 s for the self-check on the same question. The other two runs were stopped to save usage.
- 2026-12-23 — Third freeze, before the new questions were finished or read. SHA-256 over the skill and script files: `74c73380c9b6…`.
- 2026-12-23 — Round two held-out result, 24 runs, graded blind. Native open questions: 67.0 of 92 points against 60.5, winning all seven. Unsupported statements 1 material + 3 minor against 2 + 2, or 1.00 against 1.19 per 1,000 words. AO KB vault, three questions: 28.5 against 27.0 of 43, unsupported 1 + 3 against 2 + 4. Lookups were level. Every quality rule was met.
- 2026-12-23 — The speed and usage limit was missed. Native median time was 62.7 s against 45.7 s (+37%) and mean cost $0.92 against $0.67 (+38%). This version was not promoted.
- 2026-12-23 — Part of the gain comes from the skill being used at all. Agents loaded the previous skill in 2 of 7 native open runs and the revised one in all 7. The rest of the previous arm is plain file search.
- 2026-12-23 — The added cost was mostly output from the new commands, about 39 KB per answer. `survey.js` now gives a claim and the assertion it repeats one line, takes 8 rows per search and lists 15 uncited sources. `trace.js` gives claims that only share a target one line each. Replaying the recorded calls, trace output fell by 52% and survey output by 31%. The warning about `cd` moved ahead of the first reads. The library and its evidence are unchanged apart from the default row count.
- 2026-12-23 — Trimmed version against the previous skill, the same seven questions, side by side. Median time 61.9 s against 53.7 s (+15%), inside the limit. Mean cost $0.92 against $0.66 (+39%), outside it: agents spent the saved room on more of the original transcripts.
- 2026-12-23 — Graded blind, the trimmed version kept its quality: 67.5 of 92 against 67.0 before the trim. No further tuning: about a third of the remaining extra tokens is the skill's text and command output, and the rest is transcripts agents chose to read.
- 2026-12-23 — Final review, first round (Astra 6.3), not ready. Six findings, all reproduced and fixed: a caveat that named another product's claim, links lost because one query selected a field twice, a survey line that hid a differing status or speaker, traces that demoted refinements and dropped responses, a shipped example that failed on an unclear ID, and an evaluation script that ran in an existing folder.
- 2026-12-23 — Final review, second round (Astra 6.3, fresh), not ready. The first six held. Seven more were reproduced and fixed: other products' records reaching a scoped read through links and index warnings, draft and rejected replacements retiring a live decision, a name shared by two notes counted as pointing at both, missing support, answer and corroboration links, a claim's own broken references left unreported, time locators opening the wrong line, and evaluation output inside the copy.
- 2026-12-23 — Final review, third round (Astra 6.3, fresh), not ready. The seven held. Five more were reproduced and fixed: a citation that resolved to another product's Source showed its path, a note that names a draft as its replacement read as superseded, links spelled with `.md` or a heading were missed from the other end, an answer's broken evidence went unreported, and a repeated end time cut a correction off. Links are no longer matched by listing spellings: the reads fetch the declared links and resolve each one.
- 2026-12-23 — Final review, fourth round (Astra 6.3, fresh), not ready. The five held. Four more were fixed: links by ID in another note's body, a time mentioned in speech taken as the end of a span, a shipped example that dropped the sign that a passage was cut, and guidance that pointed to a deleted query.
- 2026-12-23 — Final review, fifth round (Astra 6.3, fresh), not ready. Three of the four held in full. Three more were fixed: a note whose body names its replacement by ID still read as active, a clock time at the start of a wrapped line ended a quoted span, and one more pointer to a deleted query. Also fixed: links after the first on one line, and IDs that two records share in `passages.js`. Rounds three to five each found another way of writing a link, so a test now covers every combination of relation, place and spelling, read from both ends. Repeating that test under load showed that traces run side by side could fill the query queue. Each trace now looks up links in one query, and 16 at once finish cleanly on both vaults.
- 2026-12-23 — Final review, sixth round (Astra 6.3, fresh), not ready. All three held. Two more were fixed: a link followed by an explanation or a second link was missed from the other end, and an answer's own broken evidence went unreported. Reverse links now come from the engine's backlinks, which cover all 1,972 Connections links in the two vaults. The combination test grew to 128 cases.
- 2026-12-23 — Final review, seventh round (Astra 6.3, fresh), not ready. The two from round six held. Four more were fixed: a claim that a proposed option replaces a decision retired that decision, a link inside a line's explanation counted as one of its targets, `first` could not widen the reverse-link lists, and an unqualified locator opened a later file when the Source's first file was outside the selected products. Only the links listed first on a line count now. Words that hold another link, or come before any link, are reported as a gap. No typed line in either vault has such words.
- 2026-12-23 — Final review, eighth round (Astra 6.3, fresh), not ready. The four from round seven held. Two pieces of guidance were fixed: the advice to search original files skipped the reader's product checks, and the shipped example called matching records complaints and counted them. A Source named in a line's explanation is now masked like an assertion when it belongs to another product.
- 2026-12-23 — Ninth round (Astra 6.3, fresh, limited to the round-eight fixes), not ready. Those fixes held. The guide sent agents to Area summaries, which cover every product, even with one product selected. Rounds eight and nine found the same fault in different places: nothing said which reads respect a selected product. A rule in `inquire.md` now covers every kind of read, and the other files point to it.
- 2026-12-23 — Tenth round (Astra 6.3, fresh, limited to that rule), not ready. The rule vouched for older readers that do not keep to a product in every mode. It now vouches only for `survey.js`, `trace.js` and `passages.js`, which earlier rounds tested, and tells the agent to check rows from any other read.
- 2026-12-23 — Eleventh round (Astra 6.3, fresh, limited to the narrowed rule), not ready. The rule held for the older readers. Two more were fixed: the citation advice dropped the recorded hash, so changed text went unnoticed, and a Markdown original whose frontmatter ends in `...` ignored its product tag. A file whose product tag cannot be read now stays closed, and a test covers nine ways of writing the tag. A comment after the product list in `.kb/config/vault.md` no longer empties the list. That last fault predates this effort and affected every scoped read.
- 2026-12-23 — Twelfth round (Astra 6.3, fresh, limited to those fixes), not ready. The new check on product tags also closed files that only mention products in a title or a comment. It now looks for a `products` key. A comment line inside the vault's product list no longer cuts the list short.
- 2026-12-23 — Decision: independent review ends at round twelve. Its one blocker was small, and is fixed and tested, but that last fix has had no second reader. The pull request's own review is the next one.
- 2026-12-23 — Greptile's review of the pull request found two more, both fixed: a replacement claim whose replacement was never recorded still retired the old decision, and `ask.py` could write its results into the original vault.
- 2026-12-23 — Decision: when a note says it was superseded by another product's note, a scoped read keeps the note's own word and never names the other note. IDs a record itself authors stay visible.
- 2026-12-23 — Time locators now use the recorded hash to find the quoted lines. In the AO KB vault, 56 of 161 timed citations had opened one caption too early. All 2,428 citations with a locator in the two vaults now open, and every recorded hash matches.
- 2026-12-23 — The shipped code differs from the graded version only by these fixes. Replaying 36 recorded calls gave 5% more trace output and 0.1% more survey output. Traces of Markdown assertions grew by 27% to 42%, because they had been missing links the note itself declares. The graded runs were not repeated.

## Deviations

- **Real vaults instead of synthetic ones.** On 2026-12-23, before any held-out run, the user asked to “just use an existing vault”. Evaluation uses isolated copies of two private project vaults with their Git remotes removed: a native kb vault with about 1,300 assertions, and an AO KB vault with about 1,000. Questions, answers and vault details stay out of this repository.
- **AO KB comparison.** The two vaults hold different projects, so the same facts are not rendered twice. The old and revised skills are compared on the native vault. AO KB 7.192.0 is compared on its own vault, installed as its team uses it, against a migrated copy of that vault. Both copies share one embedding pass. The vault had not been embedded before, and its configuration already named the provider.
- **Scripts added.** The plan excluded scripts. On 2026-12-23 the user asked to consider “a canned query in a script or query recipe” for targeted retrieval, keeping code mode examples so agents “know how to recombine the capabilities”. Tuning traces agreed: agents retyped the search program each time and trimmed it. The skill now ships three read commands over one importable library, in place of about 190 lines of inline program.
- **Cost limit waived.** The 25% cost limit was missed by both versions. The user accepted the added cost on 2026-12-23.
- **Agents under test cannot reach the live code checkouts.** Some early tuning runs followed notes in the vault into them, read-only. Later runs deny reads and writes to that folder in every arm. Nothing else outside the copy is blocked.

## Closure Checklist

- [x] Required quality gates pass. `make check-changed`, the starter tests, the content tests and the installed KB tests pass on the final code. After the rebase onto main everything passed again except `tools/cloudproto/internal/readerclient`, outside this change, which hung under load and passes alone.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- `text:` search on notes misses frontmatter and text above the first section heading while reporting complete coverage. This needs an engine fix of its own.
- When one GraphQL query selects a section field twice with different subfields, the engine returns an empty object and reports success. It should merge the selections or refuse the query.
- An original under one product's folder but tagged with another counts as the folder's. The shared scope rule gives folders precedence.
- Older reads leak past a selected product. All predate this effort, and the guidance now steers around them:
  - `inquire.js` with `"verbose": true` returns the names of linked records from other products, for the client audience too.
  - `kb-graph.mjs cite --product` returns text from a raw file named directly.
  - `orient.js` with `"counts": true` counts every product. `inventory.js` on `KbGraphRecord` treats tagged records as shared.
  - `areas.js` ignores the product, and `neighborhoods.js` filters members but not summary text.
  - The follow-up query in `inquire.md` §6 drops untagged shared records and admits a `*` record filed under another product's folder.
- `survey.js` files a hit under a Source's first original even when that file is missing or not text. `passages.js` opens the right one.
- When one note's file name equals another note's ID, a single link can mark both as superseded: the reads prefer the ID, the engine the file name.
- The reads miss frontmatter links that use a target's alias or another letter case.
- `migrate-from-ao-kb.mjs` keeps locally edited `ao-kb` ontology files. The migrated vault then fails to load with a duplicate type error.

## Status

Complete. The reads and guidance shipped as described above. The cost limit was waived. The pull request follows closure.
