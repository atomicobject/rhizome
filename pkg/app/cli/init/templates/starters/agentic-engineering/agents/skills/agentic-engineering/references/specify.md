# Specify

Deliverable: one coherent spec with observable commitments, non-goals, open questions, and durable links to governing context. Given a spec path, revise it; given rough input, draft a strawman with `[TODO: ...]` markers, then rewrite it as one cohesive contract rather than appending reactions. Ask only the questions whose answers would change the draft. Keep one spec per coherent concern. Use `references/spec-template.md` for shape: new stories start `draft` and become `ready` when their criteria are observable. Route provenance-bearing source material to `ingest-transcript` first.

Ground the contract in existing code, decisions, and user intent. Run `query-recipe run --id decisions-touching --input path=<spec id or path>` and treat accepted decisions as constraints. When prior typed context could change the contract, run one bounded `query-recipe run --id topic-typed-survey`. Semantic ranking is weak on exact terms: when the contract turns on an id, identifier, error string, or config key, also find every typed record naming it with `text:` on a typed root, such as `specLike(text: "<term>")`. When combining decisions, surveys, exact-term queries, and top note bodies, run them together in one inline `rzm agent code execute <<'JS'` call (`rhizome` skill's code-mode reference) with batched `rzm.files({ inputs, includeContent: true, budgetChars })` and a compact projection instead of sequential CLI and file-read turns. Consult `docs/engineering/documentation.md` and `docs/engineering/review-and-approval.md` when the spec names documentation or review obligations.

<!-- rzm:skill-slot id="context.after-discovery" mode="extension" -->
<!-- /rzm:skill-slot -->

<!-- rzm:skill-slot id="context.constraint-extraction" mode="extension" -->
<!-- /rzm:skill-slot -->

## Editing a frozen spec

Before revising a spec that a `planned` or `active` effort holds frozen, read it with `query-recipe run --id frozen-spec-index-pack`; use `query-recipe run --id frozen-spec-detail-pack` only when the index leaves a contract ambiguous. After the edit, update `last-updated` and run `rzm agent validate frozen-scope-drift --max-issues 1000`, raising the limit until `issueCount` matches the issues returned. Record a deviation on each affected effort or refreeze it; an effort whose Deviations already acknowledge this edit (`frozen-scope-drift acknowledged` with the spec id) needs no second one. The findings are a closure gate.

## Traceability links

When code, tests, or notes cite requirement context, link the smallest durable node: an acceptance criterion for one observable criterion, a story for several criteria of one story, the spec for cross-story behavior, and a reference or decision for rationale. Take links from recipe `locator.wikilink` values or `rzm agent node-link --target '<spec-path>#<story-or-criterion>' --ensure plan`; never hand-write `file#SPEC-...` targets. When a locator reports `requiresFix`, repair it through a write-capable Rhizome surface only when authorized, or link the nearest durable parent and record the precise target as a follow-up.

Decision boundaries: the human owns material product and scope choices; present them through `decide` with a recommendation. Continue to `effort` when the contract is stable.
