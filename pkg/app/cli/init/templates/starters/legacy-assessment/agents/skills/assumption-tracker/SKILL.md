---
name: assumption-tracker
description: >-
  Use when documenting a legacy codebase and you need to flag uncertain
  findings as structured assumptions for human validation, or when
  synthesizing open assumptions into kickoff meeting questions. Two modes:
  flag (during documentation) and synthesize (before meetings).
---

# Assumption Tracker

## Goal

Surface every point of uncertainty during legacy codebase analysis and route it to the right human review. Undocumented assumptions become silent defects in the documentation. Explicit, queryable assumption items become meeting agendas.

## When to use

- **Flag mode**: while documenting code — whenever the code alone is ambiguous, naming is unclear, or business logic appears to be driven by convention rather than code
- **Synthesize mode**: before a client kickoff meeting or clarification session — to turn all open assumptions into a prioritized question list organized by subsystem and type
- When the code or a cited source does not directly establish a claim the agent is about to document

## Non-goals

- Do not use this to track bugs or implementation issues — those belong in the project's issue tracker
- Do not use for uncertain implementation decisions on AO's delivery work — use the spec `Open Questions` section for that

## Operating mode

- **Flag mode**: `Agent Delegation`. Write assumption items directly once their owner is resolved; ask only when the required Person cannot be resolved.
- **Synthesize mode**: `Agent Partnership` — review the grouped list with the user before finalizing meeting questions

## Assumption Markup Convention

Put one of the four tags below on the checkbox line, before or after `#action-item`.

```markdown
- [ ] Confirm: what does status=7 mean in the orders table? #action-item #assumption/business-logic
  assignee:: <Person title>
  due:: <next client meeting date, YYYY-MM-DD>
```

**The four assumption types:**

| Tag | Use for |
|---|---|
| `#assumption/business-logic` | Unknown business rule, domain meaning, or process decision encoded in the system |
| `#assumption/schema` | Uncertain field meaning, implicit relationship, constraint, or data type intent |
| `#assumption/integration` | Unclear integration point between modules, systems, or the legacy/2.0 boundary |
| `#assumption/process` | Uncertain workflow, operational process, or how the system is actually used in practice |

## Flag Mode Procedure

When encountering an uncertain finding while documenting:

1. **Identify the uncertainty** — is the code itself ambiguous, or is the business meaning unclear even if the code is clear? Both warrant a flag.
2. **Choose the right type** — pick from the four types above; if it spans two types, pick the one closest to the meeting conversation you'd need to have
3. **Write a specific "Confirm: X" statement** — name the exact claim being confirmed, not a vague topic
4. **Place the item in context** — write it in the note that documents the file, table, or module where the uncertainty lives; a catch-all file such as `misc-assumptions.md` defeats querying by subsystem
5. **Assign the owner.** Use the person the user named. Otherwise, run `rzm agent current-user validate` and use the resolved current user. Follow `action-items` for Person resolution and validation. If the named owner or current user cannot resolve to a Person, ask the user to select or create that Person before writing the item.
6. **Set the due date.** Use the next known client meeting date. If no meeting date is known, omit the optional due date.

Flag mode is done for a note when every documented claim that the code or a cited source does not directly establish has a "Confirm: X" item with a resolved Person assignee, and ActionItem validation passes.

### Good vs. bad assumption items

| Good ✓ | Bad ✗ |
|---|---|
| `Confirm: status=7 in orders means "shipped" based on the handling in OrderController.php:142` | `Ask about order statuses` |
| `Confirm: the customer_code field is always the same as erp_id for legacy customers` | `Unclear customer ID fields` |
| `Confirm: the EDI 850 inbound flow always creates a new order even if a duplicate PO number exists` | `EDI handling needs review` |
| `Confirm: commission_rate on line items overrides the customer-level rate when non-null` | `Commission calculation questions` |

## Synthesize Mode Procedure

Before a client kickoff or clarification session:

1. **Group open assumptions by note in one read-only call.** The recipe returns up to 100 open action items per page. Check only the first line of each item's `content` for a supported tag outside inline code. Later lines can mention other assumptions. Use `title` for display because it omits tags.
   ```bash
   rzm agent code execute <<'JS'
   const byNote = {}, errors = [], warnings = [];
   let rowsRead = 0, assumptionCount = 0, offset = 0, pageInfo, nextFailed;
   while (true) {
     let response;
     try {
       response = offset === 0
         ? await rzm.queryRecipe({ op: "run", id: "assessment-assumptions" })
         : await rzm.ontologyQuery({
             query: `query($offset: Int!) {
               actionItem(first: 100, offset: $offset, filters: [{ field: "done", op: eq, value: "false" }], sort: [{ field: "notePath", direction: asc }]) {
                 ref { ref notePath } title content done assignee { title displayName } due notePath
               }
             }`,
             variables: { offset },
           });
     } catch (err) {
       nextFailed = { code: err?.code, message: err?.message ?? String(err) };
       break;
     }
     const page = offset === 0 ? response.payload?.result : response.payload;
     if (!response.ok && !page?.errors?.length) {
       nextFailed = { exitCode: response.exitCode, stderr: response.stderr, diagnostic: response.diagnostic };
       break;
     }
     errors.push(...(page?.errors ?? []));
     warnings.push(...(page?.extensions?.warnings ?? []));
     pageInfo = page?.extensions?.typedRoots?.actionItem;
     const rows = page?.data?.actionItem;
     if (!Array.isArray(rows)) {
       errors.push({ message: "Missing action items", offset });
       break;
     }
     rowsRead += rows.length;
     for (const item of rows) {
       if (!item?.content) {
         errors.push({ message: "Missing checkbox content", ref: item?.ref?.ref });
         continue;
       }
       const line = item.content.split(/\r?\n/, 1)[0].replace(/(?<!`)(`+)(?!`).*?(?<!`)\1(?!`)/g, " ");
       const type = line.match(/(?:^|[\s([{])#assumption\/(business-logic|schema|integration|process)(?![\p{L}\p{N}_\/-])/u)?.[1];
       if (!type || item.done !== false) continue;
       (byNote[item.notePath] ??= []).push({ type, title: item.title, assignee: item.assignee?.displayName ?? item.assignee?.title, due: item.due });
       assumptionCount++;
     }
     if (!pageInfo?.hasMore || !(pageInfo.nextOffset > offset)) break;
     offset = pageInfo.nextOffset;
   }
   const complete = !nextFailed && !errors.length && !warnings.length &&
     pageInfo?.status === "complete" && pageInfo.hasMore === false;
   const meta = { complete, partial: !complete, coverage: pageInfo?.status ?? "unknown", rowsRead, assumptionCount, errors, warnings, nextFailed };
   const payload = { ...meta, byNote };
   const encodedBytes = Buffer.byteLength(JSON.stringify({ ok: true, result: payload }).replace(/[<>&\u2028\u2029]/g, "\\u0000"), "utf8");
   if (encodedBytes <= 10_000) return payload;
   const [fs, os, path] = await Promise.all([import("node:fs"), import("node:os"), import("node:path")]);
   const sections = Object.entries(byNote).map(([notePath, items]) =>
     `## ${notePath}\n` + items.map(i => `- [${i.type}] ${i.title}${i.assignee ? ` (assignee: ${i.assignee})` : ""}${i.due ? ` (due: ${i.due})` : ""}`).join("\n"));
   const md = [`<!-- ${JSON.stringify(meta)} -->`, ...sections].join("\n\n");
   const outPath = path.join(fs.mkdtempSync(path.join(os.tmpdir(), "rzm-")), "assumptions.md");
   fs.writeFileSync(outPath, md, { encoding: "utf8", mode: 0o600 });
   return { outPath, bytes: Buffer.byteLength(md, "utf8"), lines: md.split("\n").length, ...meta };
   JS
   ```
   This read needs no session. Use dynamic imports in code mode. For results over 6 KiB, read `.result` from `outputFile`. If the result gives an `outPath`, read the grouped Markdown there. For unfamiliar mechanics, use the `rhizome` skill's code-mode reference.

   Without code mode, run `rzm agent query-recipe run --id assessment-assumptions`. Follow `result.extensions.typedRoots.actionItem.nextOffset` with the query above using `rzm agent ontology-query`. Each continuation uses `extensions.typedRoots.actionItem`. Apply the same checkbox-line rule on every page.
2. **Verify completeness before drafting.** Check each operation's `ok`, errors, warnings, and coverage. Label the draft partial and state the gap if a read fails, reports errors or warnings, or lacks complete coverage. If a question needs surrounding prose, batch only the relevant paths with `rzm.files({ inputs, includeContent: true, budgetChars })`. Check `remaining`, `contentTruncated`, and `contentOmittedReason` before relying on that prose.
3. **Order groups by subsystem and type**:
   - Group first by subsystem (source `notePath` → the module being documented)
   - Within each subsystem, order by assumption type tag: `business-logic` → `integration` → `schema` → `process`
4. **Draft the questions**: turn each "Confirm: X" item into a direct question for the technical lead or domain expert, and merge items that one answer would settle.
5. **Order groups by meeting priority**:
   - First: `business-logic` and `integration` (highest business risk, block documentation accuracy)
   - Second: `schema` and `process` (important but usually answerable from the team quickly)
6. **Output to `docs/assessment/kickoff-questions.md`** with this structure:

```markdown
# Kickoff Questions — [Date]

## [Subsystem Name]

### Business Logic
1. [Question from assumption item — cite the relevant code location if helpful]

### Schema
1. [Question from assumption item]

## [Next Subsystem]
...
```

Synthesize mode is done when retrieval covers all open action items in the requested scope, every open item with a supported assumption tag appears as a question or is merged into one, and the user has reviewed the grouped list. A partial draft is not complete.

## Guardrails

- **Don't assume the answer** — the purpose of flagging is to schedule human validation; do not fill in the answer and mark it done without a real conversation

## Reference notes

- See `action-items` skill for full ActionItem authoring, query, and update workflow
- Engagement workflow chain: `legacy-codebase-assessor` (assess; its findings note seeds candidate assumption types per priority file) → `assumption-tracker` (this skill) → `client-harness-builder` (package validated documentation into client-facing deliverables)
