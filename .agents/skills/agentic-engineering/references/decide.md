# Decide

Deliverable: a decision recorded where it governs, or an answer that cites one. Decisions live as items in a `## Decisions` section: on the spec whose contract they shape, on the effort whose plan they settle, or in a decision log under `docs/decisions/` when they cut across specs. Prose already under a `## Decisions` heading stays valid.

- **Answer.** Run `query-recipe run --id decisions-touching --input path=<spec, effort, or log path or id>` and quote the accepted decision with its source. Check new requests and review findings against accepted decisions before acting; report a conflict instead of silently following either.
- For "What did we agree and what remains?", adapt [the linked effort example](decision-evidence.md). Follow explicit supersession. A newer proposal cannot replace an accepted decision. Check prose under Decisions when structured items are missing.
- Check landing only when asked. Use `rzm agentic-engineering history` for history alone. When both independent reads are needed and the action is trusted, launch the history CLI alongside the decision lookup in the host. Keep each outcome. If already using an authorized code-mode action, check `payload.status` even on `ok: true` and take history from `payload.result` on success. If refused, keep trust unchanged. Use available read-only Git history at a confirmed default ref or report landing unknown. Check `history.read.git` and match the exact frozen story to `history.onDefault[path]`. The first commit in `history.efforts[path]` may only add a plan. Inspect recorded delivery pull requests and the implementation at the closure revision in `history.closures[path]`. Use `show` for the effort at that revision. Check outstanding items on the effort itself. Cite agreement, landing, release and live verification separately when relevant. Qualify conclusions when evidence is missing.
- **Propose.** For an open choice, record it as `proposed` with the question and your recommendation. Present several together, numbered, so the user can answer in one line.
- **Record.** When the user decides, record it as `accepted` with their name in `by` and the reason in their words:

```bash
rzm agentic-engineering decision-record --target <spec, effort, or log> --title "<the decision>" --status accepted --by "<person>" --question "<question>" --why "<reason>" [--supersedes "<earlier title>"]
rzm agentic-engineering decision-record ... --dry-run false --plan <plan from the preview>
```

- **Change.** A reversed decision is a new accepted decision with `supersedes`; the action marks the earlier one `superseded`. Never edit an accepted decision's text.

Decision boundaries: only a person accepts a decision. A reviewer's score, an agent's recommendation, or silence is not one.
