# Decide

Deliverable: a decision recorded where it governs, or an answer that cites one. Decisions live as items in a `## Decisions` section: on the spec whose contract they shape, on the effort whose plan they settle, or in a decision log under `docs/decisions/` when they cut across specs. Prose already under a `## Decisions` heading stays valid.

- **Answer.** Run `query-recipe run --id decisions-touching --input path=<spec, effort, or log path or id>` and quote the accepted decision with its source. Check new requests and review findings against accepted decisions before acting; report a conflict instead of silently following either.
- **Check delivery only when asked.** For “Did we agree and ship it?”, run `rzm.queryRecipe({op:"run", id:"decisions-touching", inputs:{path}})` in code mode for the known record. When independent, overlap it with `rzm.actionRun({id:"agentic-engineering/history"})` using `Promise.allSettled`. Inspect both outcomes. Under the recipe's `payload.result.data.note`, consider the note, governing specs, linked specs, efforts and logs. Select the relevant `decisions.decisions` entries with status, supersession, date, author and record path. Keep errors and nested truncation visible.
- Check `history.read.git` and match the exact frozen story to `history.onDefault[path]`. The first commit in `history.efforts[path]` may only add a plan. Inspect recorded delivery pull requests and the implementation at the closure revision in `history.closures[path]`. Use `show` for the effort at that revision. Check outstanding items on the effort itself. Cite agreement, landing, release and live verification separately when relevant. Qualify conclusions when evidence is missing.
- **Propose.** For an open choice, record it as `proposed` with the question and your recommendation. Present several together, numbered, so the user can answer in one line.
- **Record.** When the user decides, record it as `accepted` with their name in `by` and the reason in their words:

```bash
rzm agentic-engineering decision-record --target <spec, effort, or log> --title "<the decision>" --status accepted --by "<person>" --question "<question>" --why "<reason>" [--supersedes "<earlier title>"]
rzm agentic-engineering decision-record ... --dry-run false --plan <plan from the preview>
```

- **Change.** A reversed decision is a new accepted decision with `supersedes`; the action marks the earlier one `superseded`. Never edit an accepted decision's text.

Decision boundaries: only a person accepts a decision. A reviewer's score, an agent's recommendation, or silence is not one.
