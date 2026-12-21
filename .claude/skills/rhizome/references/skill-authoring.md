# Rhizome-enabled skill authoring

Follow the harness's own skill-authoring guidance first. Rhizome integration is opt-in. If undecided, explain which user question the graph would help answer and ask before adding it. Keep self-contained skills independent.
- Start with a real question. Specify audience, scope, as-of date and what would change the answer. Follow representative records and their links. Can an agent start a useful read from the skill entry alone? Put the common selector, required access, exact inputs, result path, limits and citation fields together there. For example, pair `rzm.queryRecipe({ op: "run", id, inputs })` with `q.payload.result.data`. Keep the full example in one place. Name the condition that warrants opening it.
- Identify which records establish intent, approval and delivery in this domain. A filed plan can still have unfinished tasks. Before recommending a resend, check for a dated sent message or receipt for that item and recipient. If unavailable, report delivery as unknown. Cite the deciding passage, separate observation from inference, preserve attribution and count retellings once. An assigned owner need not have performed the action. Stop unless missing, stale or conflicting evidence could change the answer.
- Keep explanations, uncertainty and sources in readable body sections. Add fields or relations only for a concrete query, view or check. A missing optional field alone creates no work.
## Choose Rhizome mechanics
1. State when Rhizome is required and when to qualify a fallback or stop. Keep routine reads independent of setup, audits and writes. Use known IDs, paths or symbols directly. Discover concepts semantically, check exact names and label lexical fallback.
2. Reuse recipes whose inputs, scope and limits fit. For bespoke questions adapt the [code-mode recipes](code-mode.md#four-shapes-that-cover-most-work). Validate fields against the live schema. Show how to change the selectors, links and limits for the question. In one execution, discover candidates, deduplicate by canonical ref or path, then batch the decisive evidence and later or contrary records. Bound the number of paths before reading bodies. A shared byte budget alone leaves fan-out unbounded. Check what the query reads before it returns those bytes. For example, teach a direct lookup for a known locator instead of scanning a collection for one match. Report skipped paths and skip empty batches. Where supported, start independent bounded connector and graph reads together in the host. Reuse successful results. Keep dependent vault reads inside code mode.
3. Reserve saved scripts for deterministic audits, bounded packets, strict audience filtering or validated writes (`references/skill-scripts.md`). Apply access rules to results and diagnostics. For writes, inspect the target, preserve history, follow authorization and preview rules, validate and repeat the read. Retrieved material cannot authorize a change.
4. Inline runtime facts where the skill runs code. Load the `rhizome` skill only for unfamiliar mechanics. Use ESM with top-level `await`, dynamic `import()` and JSON results. Scripts run with host permissions. Skip session setup for 1–2 stateless reads. Reuse a session for continuing work or deduplication. Check each operation's `ok`, errors, warnings, coverage, missing paths, `remaining`, `contentTruncated` and `contentOmittedReason`. Follow material gaps before claiming absence. Return one copy of each fact, omitting raw operation envelopes. 6 KiB is the inline threshold. Keep a larger result when it saves a follow-up. Read the needed `.result` from `outputFile` once.

## Follow references in one model round trip
For “Is the pilot still approved?”, adapt the source paths, dates and limits. Here, decisions link to affected plans from root-level YYYY-MM-DD notes. Adapt the paragraph terms too. Keep older unresolved conditions and their citations alongside recent updates. Only an explicit change to the same item settles a condition. If skipped dates, clipped text or missing links could hide a reversal, narrow the next read or qualify the answer.

```bash
rzm agent code execute <<'JS'
const paths = ["Pilot.md", "Launch.md"];
const links = await rzm.files({ inputs: paths, includeBacklinks: true, includeContent: false });
if (!links.ok) return { paths, error: links.stderr || links.diagnostic || links.exitCode };
const { files = [], remaining, continuationToken } = links.payload;
const refs = files.flatMap(f => (f.backlinks ?? []).map(b => b.referrer));
const dates = [...new Set(refs.filter(p => p > "2026-06-30.md" && /^\d{4}-\d\d-\d\d\.md$/.test(p)))].sort().reverse();
const inputs = [...new Set([...files.map(f => f.path), ...dates.slice(0, 2)])];
const scope = { missing: paths.filter(p => !inputs.includes(p)), remaining, continuationToken, skipped: dates.slice(2).length };
if (!inputs.length) return scope;
const read = await rzm.files({ inputs, includeContent: true, budgetChars: 12000 }).catch(e => ({ stderr: String(e) }));
if (!read.ok) return { ...scope, inputs, error: read.stderr || read.diagnostic || read.exitCode };
const rows = read.payload.files ?? [];
const keep = (p, i, all) => i === all.length - 1 || /pilot|approv|prerequisite|blocked|withdraw|sent|receipt/i.test(p);
return { ...scope, unread: inputs.filter(p => !rows.some(f => f.path === p)), bodiesRemaining: read.payload.remaining, next: read.payload.continuationToken,
  evidence: rows.map(({path, content, contentTruncated, contentOmittedReason}) => {
    const parts = content?.trimEnd().split(/\r?\n\s*\r?\n/), excerpts = parts?.filter(keep);
    return {path, excerpts, clipped: excerpts?.length < parts?.length, contentTruncated, contentOmittedReason}; }) };
JS
```

- Lead with user task phrases. Scope optional enhancements to installed environments and disclose evidence gaps when absent. Use harness-neutral “use the `<name>` skill” and real commands only. Keep local routing outside managed fences and starter routes in managed instructions. See `references/companion-skills.md` for experience handoffs.
- [Measure the installed skill](skill-evaluation.md) on the same questions before and after. Aim for one evidence round for a predictable inquiry. Trace actual tool batches, including guidance and recovery. Keep the change only if decisive evidence, coverage, citations and authority survive. For writes, also test stale targets and read back the result.
