---
name: action-items
description: Create, query, update, assign, or summarize `#action-item` commitments (including "my action items"). Not for effort closure or spec/gate checklists.
---

# Action Items

For a named note without a personal filter, go straight to [Finding or querying](#finding-or-querying). Use the recipe alone for checkbox status. For what actually remains, include later evidence in that execution. No setup or directory survey is needed for a scoped read.

## Required Setup

- Before answering "my action items", "what do I owe", "show my todos", or similar, run `rzm agent current-user validate`.
- If current-user state is missing, unresolved, or not a `Person`, stop and guide the user to create/select a `Person` note, then run `rzm agent current-user set "<Person title>"`.
- Never infer the current user from chat context, OS username, Git author, vault name, or prose.

## Creating Or Modifying

1. Run `rzm agent ontology-authoring-guide --type ActionItem`.
2. Add action items near the source context that created them, not in a central catch-all file unless requested.
3. Author an action item as a checkbox item marked `#action-item`.
4. Put structured fields on following item-local lines when possible:

```md
- [ ] Update rollout note #action-item
  assignee:: <Person title or ref>
  due:: 2026-05-12
```

- `assignee::` must resolve to a `Person`.
- `due::` is optional and must be ISO `YYYY-MM-DD`.
- Do not create free-text assignees that do not resolve to a `Person`.
- Action items may be added to any in-scope note; the global `ActionItem` source finds marked checkbox items without requiring the note to be a conversation or meeting.

## Finding Or Querying

- Prefer bundled query recipes for standard lookups:
  - `rzm agent query-recipe run --id all-action-items`
  - `rzm agent query-recipe run --id my-action-items --input assignee=<validated Person ref>`
  - `rzm agent query-recipe run --id assigned-action-items --input assignee=<Person title or ref>`
  - `rzm agent query-recipe run --id action-items-in-note --anchor <note path>`
- For custom groups or filters, use `rzm.ontologyQuery` on `actionItem`. Preserve separate tasks even when they share a note.

For "what actually remains on this note?", adapt the path and selection below. The task query and backlink lookup both know the path, so start them together. For a list across notes, filter tasks first and batch their distinct paths.

```bash
rzm agent code execute <<'JS'
const path = "Outreach.md";
const safe = promise => promise.catch(e => ({ ok: false, stderr: String(e) }));
const [q, links] = await Promise.all([
  safe(rzm.queryRecipe({ op: "run", id: "action-items-in-note", inputs: { path } })),
  safe(rzm.files({ inputs: [path], includeContent: false, includeBacklinks: true }))
]);
const result = q.payload?.result;
const open = result?.data?.actionItem?.filter(i => !i.done).map(i => ({
  ref: i.ref.ref, title: i.title, due: i.due, assignee: i.assignee?.displayName
}));
const note = links.payload?.files?.find(f => f.path === path);
const refs = [...new Set((note?.backlinks ?? []).map(b => b.referrer))];
const inputs = [path, ...refs.filter(p => p !== path).slice(0, 6)];
const docs = await safe(rzm.files({ inputs, includeContent: true, budgetChars: 12000 }));
const files = docs.payload?.files ?? [];
return { path, open, coverage: result?.extensions, errors: result?.errors,
  failures: [q, links, docs].flatMap((r, i) => r.ok ? [] : [{ read: ["tasks","links","notes"][i], error: r.stderr || r.diagnostic || r.exitCode }]),
  missingAnchor: !note, skipped: refs.filter(p => !inputs.includes(p)).length,
  missing: inputs.filter(p => !files.some(f => f.path === p)), remaining: docs.payload?.remaining,
  notes: files.map(({ path, content, contentTruncated, contentOmittedReason }) => ({
    path, lines: content?.trimEnd().split(/\r?\n/).map((text, i) => [i + 1, text]), contentTruncated, contentOmittedReason
  })) };
JS
```

Keep short notes whole. For long ones, select dated passages for **each** task after numbering lines. Filtering on the first task’s terms can hide progress on the others. For each item, give its checkbox state, actual progress and remaining work with citations. Distinguish a draft, dispatch and confirmed receipt. Name the sender only when evidence identifies them. Verify dispatch for the same item and recipient before recommending a resend. Leave checkboxes unchanged during inquiry.

> 1. Use ESM, top-level `await`, dynamic `import()` and a JSON return value.
> 2. Skip session setup for 1–2 stateless reads.
> 3. Check each `ok`, errors, warnings, coverage, missing paths, `remaining`, `contentOmittedReason` and `contentTruncated`. Label clipped excerpts.
> 4. Exceed 6 KiB when the evidence saves another read. On spill select from `.result` in `outputFile`. Use the `rhizome` skill for unfamiliar mechanics.

- Keep queries rooted at `actionItem`, not at a containing conversation/meeting/spec/project root.
- The installed Action Items view defaults to all open items. Use its `Mine` filter only after current-user validation succeeds; the filter binds from `ontology.currentUser.resolvedRef`.

## Updating

- Completion should toggle only the checkbox token.
- Assignee, due date, and text edits should use source-span-aware edit paths when available.
- After an edit that adds or changes `assignee::`, `due::`, or the `#action-item` marker, run `rzm agent validate ontology` so a bad Person reference or date is caught while the note is still open. A completion toggle needs no validation.
