# Onboarding

Onboarding is read-only orientation unless the same request also asks for a change. The deliverable is an informed answer or mental model, not a retrieval transcript.

Start or reuse one session with a precise intent. Pick only the surfaces that fill a gap: `file-context` for a known path, `semantic-query` for a question, `files` for exact paths, and `query-recipe list` or `ontology-reference` when typed notes matter. When orientation spans search or typed queries plus reading the top note bodies, compose them in one inline `rzm agent code execute <<'JS'` call (`references/code-mode.md`) with batched `rzm.files({ inputs, includeContent: true, budgetChars })` and a compact JS projection instead of chaining CLI calls and file reads. Batch independent reads. A good reading set is a hub, design, or `CONTEXT.md` document, an entrypoint, a core implementation or note, a boundary, and a test or example when relevant. Broad `find:` selectors, wildcards, and catalogs give inventory rather than an explanation of the architecture, so use them only when the question asks for inventory. Stop when the evidence answers the user's question.

Use code-symbol tools for exact proof and read structured warnings before claiming coverage. When sources disagree, apply the core evidence-authority rule: newer material is not automatically governing. Distinguish approved intent from observed behavior and state material uncertainty.

Keep ordinary code start minimal, and add rich selectors only when onboarding needs their bounded existing-index enrichment. [Sessions](sessions.md) describes what start returns when that enrichment is missing, stale, or incompatible; follow the structured warning's recommended `rzm index` command before relying on the richer packet.

Answer around how the area works, where its boundaries live, important invariants, failure modes, and good next reading. Mention retrieval degradation only when it materially limits confidence. If onboarding is preparation for a larger task, hand control back to the skill that owns that task.
