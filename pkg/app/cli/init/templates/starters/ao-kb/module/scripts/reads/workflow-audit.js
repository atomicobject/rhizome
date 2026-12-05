// Paginated workflow swimlane, handoff, and grounding audit over kbItem + kbClaim + kbRule.
// rzm agent code execute --session-id <id> --input '{"workflowId": null}' < .rhizome/modules/ao-kb/scripts/reads/workflow-audit.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const scopeLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/reads/lib/scope.mjs`).href);
const modeling = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/lib/modeling-core.mjs`).href);

const scope = await scopeLib.projectionScope();
const aoProducts = args.aoProducts ?? null;
const covered = scopeLib.coverage(scope, aoProducts);
const registeredProducts = scope.registeredProducts?.length ? scope.registeredProducts : scope.products;
const selectedProduct =
  args.product ??
  (scope.kind === 'marked-product'
    ? scope.products[0]
    : Array.isArray(aoProducts) && aoProducts.length === 1
      ? aoProducts[0]
      : null);

const pageSize = Number.isFinite(Number(args.pageSize)) && Number(args.pageSize) > 0 ? Math.min(Number(args.pageSize), 5000) : 500;
const maxPages = Number.isFinite(Number(args.maxPages)) && Number(args.maxPages) > 0 ? Math.min(Number(args.maxPages), 50) : 20;
const targetWorkflowId = args.workflowId ?? args.id ?? null;

async function paginateRoot(root, selection, filterArg = '') {
  const rows = [];
  let offset = 0;
  let status = 'complete';
  let truncated = false;
  let error = null;

  for (let page = 0; page < maxPages; page++) {
    const queryArgs = `first: ${pageSize}, offset: ${offset}${filterArg ? `, ${filterArg}` : ''}`;
    const r = await rzm.ontologyQuery({ query: `{ r: ${root}(${queryArgs}) { ${selection} } }` });
    if (!r.ok || r.payload?.errors?.length) {
      error = r.payload?.errors?.[0]?.message ?? r.stderr ?? 'query failed';
      status = 'error';
      truncated = true;
      break;
    }
    const batch = r.payload?.data?.r ?? [];
    rows.push(...batch);
    const meta = r.payload?.extensions?.typedRoots?.r;
    status = meta?.status ?? (batch.length < pageSize ? 'complete' : 'unknown');
    if (meta?.nextOffset != null && meta.nextOffset > offset) {
      offset = meta.nextOffset;
      if (page === maxPages - 1) truncated = true;
      continue;
    }
    if (meta?.hasMore === true || (meta?.status && meta.status !== 'complete' && batch.length >= pageSize)) {
      truncated = true;
    }
    break;
  }

  return { root, rows, status, truncated, error };
}

const workflowFilter = targetWorkflowId
  ? `filters: [{ field: "aoId", op: eq, value: ${JSON.stringify(String(targetWorkflowId))} }]`
  : `filters: [{ field: "kind", op: eq, value: "workflow" }]`;

const [workflowsRes, stepsRes, componentsRes, claimsRes, rulesRes, assertionsRes] = await Promise.all([
  paginateRoot(
    'kbItem',
    'aoId kind subkind name summary mode order status actor owner sensitivity products notePath ref { ref notePath } conceptIds enforcesIds',
    workflowFilter,
  ),
  paginateRoot(
    'kbItem',
    'aoId kind subkind name summary mode order status actor owner sensitivity products notePath ref { ref notePath } parentIds conceptIds handledByIds enforcesIds',
    'filters: [{ field: "kind", op: eq, value: "step" }]',
  ),
  paginateRoot(
    'kbItem',
    'aoId kind subkind name surfaceKind mode status owner sensitivity products notePath ref { ref notePath } conceptIds enforcesIds',
    'filters: [{ field: "kind", op: eq, value: "component" }]',
  ),
  paginateRoot(
    'kbClaim',
    'aoId kind subkind headline statement predicate status confidence attestation severity sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds',
  ),
  paginateRoot(
    'kbRule',
    'aoId ruleKind title rulebook severity sensitivity confirmationStatus appliesToSurfaceKinds products notePath ref { ref notePath } appliesToIds',
  ),
  paginateRoot(
    'assertion',
    'aoId headline abstract kind confidence attestation status sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash supportsRows contradictsRows frontmatterSupports frontmatterRefines frontmatterContradicts concepts { aoId name path } sourcesSection { citations { recordedLink sources { aoId path } } } connectionsSection { supports { aoId path } refines { aoId path } grounds { aoId path } exemplifies { aoId path } implements { aoId path } contradicts { aoId path } } ref { ref notePath }',
  ),
]);

const scopeFilter = (rows) =>
  rows.filter((row) => modeling.inSelectedProductScope(row, selectedProduct, registeredProducts));

const itemById = new Map();
for (const row of [...workflowsRes.rows, ...stepsRes.rows, ...componentsRes.rows]) {
  if (!modeling.inSelectedProductScope(row, selectedProduct, registeredProducts)) continue;
  if (row.aoId && !itemById.has(row.aoId)) itemById.set(row.aoId, row);
}

const audience = modeling.normalizeAudience(args.audience);
const rawWorkflowSnapshot = {
  items: [...itemById.values()],
  claims: scopeFilter(claimsRes.rows),
  rules: scopeFilter(rulesRes.rows),
  assertions: scopeFilter(assertionsRes.rows),
};
const effectiveWorkflowSnapshot =
  audience === 'client'
    ? modeling.filterSnapshotForClient(rawWorkflowSnapshot, {
        selectedProduct,
        registeredProducts,
      }).snapshot
    : rawWorkflowSnapshot;

const result = modeling.buildWorkflowSwimlanes(effectiveWorkflowSnapshot, {
  sourceOrderPreserved: false,
});

const workflows = targetWorkflowId
  ? result.workflows.filter((w) => w.id === targetWorkflowId)
  : result.workflows;
const handoffs = workflows.flatMap((w) =>
  w.handoffs.map((h) => ({ workflowId: w.id, workflowName: w.name, ...h })),
);

const parts = [
  ['workflows', workflowsRes],
  ['steps', stepsRes],
  ['components', componentsRes],
  ['kbClaim', claimsRes],
  ['kbRule', rulesRes],
  ['assertion', assertionsRes],
];
const coverage = {};
const truncatedRoots = [];
for (const [label, res] of parts) {
  coverage[label] = {
    status: res.status,
    count: res.rows.length,
    truncated: res.truncated,
    ...(res.error ? { error: res.error } : {}),
  };
  if (res.truncated) truncatedRoots.push(label);
}

return {
  workflows,
  unassignedSteps: targetWorkflowId ? [] : result.unassignedSteps,
  handoffs,
  flags: result.flags,
  coverage,
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
  scope: { ...scope, selectedProduct, aoProducts, coverage: covered },
};
