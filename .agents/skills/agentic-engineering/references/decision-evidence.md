# What did we agree and what remains?

For agreement alone, use `decisions-touching`. For one known effort, use `effort-execution-context`. For a question spanning both, adapt this read to the spec, story and evidence needed. It samples up to two linked Markdown efforts in the indexed checkout. Adapt the effort selection and passage terms to the named story or deliverable. Include earlier blockers and their citations even when the latest update covers other work. Keep other worktrees and default-branch history separate. When a prerequisite depends on a linked decision log, read its text before returning. The plan section’s `workspace.sourceLinks` can resolve a heading link missing from the note’s general `linked` list. Omit that selection when the effort itself settles the question. This example includes the selected Markdown paths in the final batch for section line numbers. Drop `...refs` from `paths` and omit `locations` when section names suffice.

```bash
rzm agent code execute <<'JS'
const path = "docs/specs/product/receipts.md";
const run = await rzm.queryRecipe({ op: "run", id: "decisions-touching", inputs: { path } }).catch(e => ({ stderr: String(e) }));
const result = run.payload?.result;
const note = result?.data?.note;
const evidence = { path, coverage: result?.extensions, errors: result?.errors, warnings: result?.extensions?.warnings ?? [] };
if (!run.ok || !note) return { ...evidence, gap: run.stderr || run.diagnostic || "Unresolved spec" };
const { specs = [], efforts: related = [], logs = [], governingSpecs = [] } = note;
const records = [note, specs, related, logs, governingSpecs].flat().filter(Boolean);
const unique = [...new Map(records.map(r => [r.path, r])).values()];
const decisions = unique.flatMap(r => (r.decisions?.decisions ?? []).map(d => ({
  path: r.path, ref: d.ref?.ref, title: d.title, status: d.status ?? "accepted", decided: d.decided,
  by: d.by?.displayName, supersedes: d.supersedes
})));
decisions.sort((a, b) => Number(!!b.supersedes) - Number(!!a.supersedes) || (b.decided ?? "").localeCompare(a.decided ?? ""));
const active = e => ["active", "planned"].includes(e.status);
const candidates = unique.filter(e => e.path.startsWith("docs/efforts/"))
  .sort((a, b) => Number(active(b)) - Number(active(a)) || b.path.localeCompare(a.path)).map(e => e.path);
const refs = candidates.filter(p => p.endsWith(".md")).slice(0, 2);
const summary = {
  ...evidence, decisions: decisions.slice(0, 8), omittedDecisions: Math.max(0, decisions.length - 8),
  checkProse: unique.filter(r => r.decisions && !r.decisions.decisions?.length).map(r => r.path),
  atLimit: specs?.length >= 20 || related?.length >= 50 || logs?.length >= 20,
  skippedEfforts: candidates.filter(p => !refs.includes(p))
};
if (!refs.length) return summary;
const read = await rzm.ontologyQuery({ variables: { refs, spec: note.path }, query: `query Tasks($refs: [String!]!, $spec: String!) {
  userStory(first: 8, filters: [{field:"notePath", op:eq, value:$spec}]) { id status }
  nodes(refs: $refs, first: 2) {
    pageInfo { truncated }
    items { requestedRef error { code } node { ... on EffortNote {
      path status planApprovedBy closedAt pullRequests
      storiesInScopeFrozen { content } plan {
        content
        workspace { sourceLinkCount sourceLinks(first: 8, offset: 0) {
          authoredTarget resolved resolvedRef { notePath }
        } }
      }
      planApproval { content } actualDelivered { content }
      closureChecklist { content } owedChecks { content }
    } } }
  }
}` }).catch(e => ({ ok: false, stderr: String(e) }));
const p = read.payload, batch = p?.data?.nodes;
const efforts = (batch?.items ?? []).map(({ requestedRef, error, node }) => {
  if (!node?.path) return { requestedRef, gap: error ?? "Unresolved effort" };
  const { path, status, planApprovedBy, closedAt, pullRequests, ...sections } = node;
  const excerpts = Object.entries(sections).map(([section, value]) => {
    const parts = value?.content?.trimEnd().split(/\r?\n\s*\r?\n/);
    const kept = parts?.filter((text, i) => section === "planApproval" || parts.length <= 2 || i === parts.length - 1 ||
      /SPEC-0001-US1\b|receipt|send|\[[ x]\]|blocked|requires|revert|defer/i.test(text));
    return { section, text: kept?.join("\n…\n") ?? null, clipped: kept?.length < parts?.length };
  });
  const links = sections.plan?.workspace;
  return { requestedRef, path, status, planApprovedBy, closedAt, pullRequests, excerpts,
    links: links?.sourceLinks, linkCount: links?.sourceLinkCount };
});
const targets = efforts.flatMap(e => (e.links ?? []).filter(l => l.resolved).map(l => l.resolvedRef?.notePath));
const logPaths = [...new Set(targets.filter(path => path?.startsWith("docs/decisions/")))];
const paths = [...new Set([...logPaths.slice(0, 3), ...refs])];
const notes = paths.length ? await rzm.files({ inputs: paths, includeContent: true, budgetChars: 24000 })
  .catch(e => ({ ok: false, stderr: String(e) })) : null;
const sources = notes?.payload?.files ?? [];
const locations = sources.filter(f => refs.includes(f.path)).map(f => ({
  path: f.path, contentOmittedReason: f.contentOmittedReason, contentTruncated: f.contentTruncated,
  headings: f.content?.split(/\r?\n/).flatMap((line, i) => /^## (Plan|Stories In Scope|Actual Delivered|Closure Checklist|Owed Checks)\b/.test(line) ? [[i + 1, line]] : [])
}));
return { ...summary, locations, skippedLogs: logPaths.slice(3), prerequisites: sources.filter(f => logPaths.includes(f.path)).map(({ path, content, contentOmittedReason, contentTruncated }) =>
    ({ path, content, contentOmittedReason, contentTruncated })),
  unread: paths.filter(path => !sources.some(f => f.path === path)), remaining: notes?.payload?.remaining,
  readError: notes && !notes.ok ? notes.stderr || notes.diagnostic || notes.exitCode : undefined,
  stories: p?.data?.userStory, efforts, warnings: [...summary.warnings, ...(p?.extensions?.warnings ?? [])],
  missing: refs.filter(ref => !efforts.some(e => e.requestedRef === ref)),
  detail: { ok: !!read.ok && !p?.errors?.length, failure: read.ok ? undefined : read.stderr || read.diagnostic,
    errors: p?.errors, coverage: p?.extensions, page: batch?.pageInfo } };
JS
```

Cite decisions by ref and date, the effort by path and section, and prerequisites by their resolved path and heading. These are usable citations. Reopen a file only if a material fact is missing or the user needs a more precise locator. The recipe treats a decision without status as accepted. Verify the person’s words before inferring approval. Read prose-only sections before inferring silence. Match the frozen story ID to its authored status. Check `detail.coverage.typedRoots.userStory` before treating a missing story as absent. Separate open plan and closure tasks, recorded delivery and owed checks. A later proposal or a backlink alone settles none of them.

Check each plan’s returned links against `linkCount` and inspect unresolved targets. Adapt the directory filter to the kind of prerequisite. If the answer turns on omitted decisions, a reached limit, skipped efforts, clipped text, failed reads or stale evidence, narrow to the affected record and section. If this selection would omit a decisive passage, keep it even when the result spills. For HTML efforts use `effort-execution-context` and its explicit component paths. Check deviations and execution notes if tasks conflict with delivery. For landing or release, follow `references/decide.md`. Leave unsupported conclusions unknown. This read authorizes no edits.
