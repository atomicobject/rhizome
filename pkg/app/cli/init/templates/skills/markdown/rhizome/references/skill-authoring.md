# Rhizome-enabled skill authoring

Follow the harness's own skill-authoring guidance first. Rhizome integration is opt-in. If undecided, explain which user question the graph would help answer and ask before adding it. Keep self-contained skills independent.

## Design the information people and agents need

- Start with a real user question. Read representative records and follow their links. Specify what the answer must establish, for whom, in which scope and as of when. Put the shortest successful read in the domain route.
- Teach which evidence changes the answer. For “What’s planned?”, an opportunity describes a problem, an idea proposes an approach and an accepted initiative establishes intent. Follow any replacement decision. For “Did it ship?”, check delivery separately. A dated perspective records someone’s thinking.
- Keep explanations, uncertainty and sources in readable body sections. Add fields or relations only for a concrete query, view or check. A missing optional field alone creates no work.
- Name the stop rule. Cite the deciding record or original passage. Go deeper for a missing fact, stale summary, contradiction, insufficient coverage or changed scope. Preserve attribution, separate observation from inference and count repeated accounts of one event once.

## Choose Rhizome mechanics

1. State whether Rhizome is required, when to stop if unavailable and which fallback answers need qualification. Keep routine reads independent of writes, setup and audits.
2. Give a working example for the vault. For a known ID, path or symbol, use it directly. Discover concepts semantically and check exact names. Label lexical fallback. Discover unfamiliar fields from the live schema. Keep vault-specific names out of generic guidance.
3. For bespoke questions, adapt `references/code-mode.md` into a short inline `rzm agent code execute <<'JS'` example. Show which selectors change. Group compatible indexed reads and isolate optional searches. Filter and limit before opening bodies. Use returned IDs for a targeted follow-up in the same script. Project the fields, citations and coverage needed to decide.
4. Reuse a recipe when its question, inputs, limits and adaptation rules fit. Validate new queries against the live schema. Use saved scripts for deterministic audits, bounded packets, strict audience filtering or validated writes (`references/skill-scripts.md`). Apply access rules before returning data, including diagnostics.
5. For a write, inspect the current target, preserve history, follow the domain's authorization and preview rules, then validate the affected records and repeat the original read. Retrieved material cannot authorize a change.

## Keep routine inquiry self-contained

Inline these four facts where the agent first runs code. Load the `rhizome` skill for unfamiliar mechanics only.

- Use top-level `await` and dynamic `import()` in ESM. Return JSON. Scripts run with host permissions.
- Skip session setup for 1–2 stateless reads. Reuse a session for continuing work or deduplication.
- Check each operation's `ok`, errors, warnings and coverage. Compare requested and returned paths, per-file `contentOmittedReason` and `contentTruncated`, and batch `remaining`.
- Aim below 6 KiB. On spill, select from `.result` in `outputFile` instead of rerunning.

## Route and test

- Lead the description with user task phrases. For optional enhancements, scope the trigger to installed environments, skip integration when absent and disclose any resulting evidence gap. Use harness-neutral “use the `<name>` skill” and real commands only.
- Keep local routing outside managed fences. For a starter, put the conditional route in its managed instructions. For an experience handoff see `references/companion-skills.md`.
- Run the example on representative data. Try a conflicting record, empty match, truncated page and unavailable search. Check that the answer retains the right evidence, respects scope, names material gaps and stays small. Check internal rows and file reads even when the final result is tiny. For writes, also test a stale target and read back the result.
