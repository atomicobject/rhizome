// Paginated workflow swimlane, handoff, and grounding audit over kbItem + kbClaim + kbRule.
// rzm agent code execute --session-id <id> --input '{"workflowId": null}' < .rhizome/modules/ao-kb/scripts/reads/workflow-audit.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const scopeLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/reads/lib/scope.mjs`).href);
const readLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/reads/lib/kb-read.mjs`).href);
const modeling = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/lib/modeling-core.mjs`).href);

const scope = await scopeLib.projectionScope();
const {
  aoProducts,
  coverage: covered,
  registeredProducts,
  selectedProduct,
  selectedProducts,
} = scopeLib.resolveReadScope(scope, args);
const productScope = selectedProducts ?? selectedProduct;

const pageSize = Number.isFinite(Number(args.pageSize)) && Number(args.pageSize) > 0 ? Math.min(Math.floor(Number(args.pageSize)), 5000) : 500;
const maxPages = Number.isFinite(Number(args.maxPages)) && Number(args.maxPages) > 0 ? Math.min(Math.floor(Number(args.maxPages)), 50) : 20;
const targetWorkflowId = args.workflowId ?? args.id ?? null;

const workflowFilter = targetWorkflowId
  ? `filters: [{ field: "aoId", op: eq, value: ${JSON.stringify(String(targetWorkflowId))} }]`
  : `filters: [{ field: "kind", op: eq, value: "workflow" }]`;

const audience = modeling.normalizeAudience(args.audience);

const [workflowsRes, stepsRes, componentsRes, claimsRes, rulesRes, assertionsRes, sourcesRes] = await Promise.all([
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'aoId kind subkind name summary mode order status actor owner sensitivity products notePath ref { ref notePath } conceptIds enforcesIds',
    { pageSize, maxPages, filterArg: workflowFilter },
  ),
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'aoId kind subkind name summary mode order status actor owner sensitivity products notePath ref { ref notePath } parentIds conceptIds handledByIds enforcesIds',
    { pageSize, maxPages, filterArg: 'filters: [{ field: "kind", op: eq, value: "step" }]' },
  ),
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'aoId kind subkind name surfaceKind mode status owner sensitivity products notePath ref { ref notePath } conceptIds enforcesIds',
    { pageSize, maxPages, filterArg: 'filters: [{ field: "kind", op: eq, value: "component" }]' },
  ),
  readLib.paginateRoot(
    rzm,
    'kbClaim',
    'aoId kind subkind headline statement predicate status confidence attestation severity sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'kbRule',
    'aoId ruleKind title rulebook severity sensitivity confirmationStatus appliesToSurfaceKinds products notePath ref { ref notePath } appliesToIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'assertion',
    'aoId headline abstract kind confidence attestation status sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash supportsRows contradictsRows frontmatterSupports frontmatterRefines frontmatterContradicts concepts { aoId name path } sourcesSection { citations { recordedLink sources { aoId path } } } connectionsSection { supports { aoId path } refines { aoId path } grounds { aoId path } exemplifies { aoId path } implements { aoId path } contradicts { aoId path } } ref { ref notePath }',
    { pageSize, maxPages },
  ),
  audience === 'client'
    ? readLib.fetchClientSources(rzm, {
        selection: 'aoId title path sensitivity products ref { notePath }',
        pageSize,
        maxPages,
      })
    : Promise.resolve(null),
]);

const clientRedactionIncomplete = Boolean(audience === 'client' && sourcesRes && !sourcesRes.complete);

const scopeFilter = (rows) =>
  rows.filter((row) => modeling.inSelectedProductScope(row, productScope, registeredProducts));

const itemById = new Map();
for (const row of [...workflowsRes.rows, ...stepsRes.rows, ...componentsRes.rows]) {
  if (!modeling.inSelectedProductScope(row, productScope, registeredProducts)) continue;
  if (row.aoId && !itemById.has(row.aoId)) itemById.set(row.aoId, row);
}

const rawWorkflowSnapshot = {
  items: [...itemById.values()],
  claims: scopeFilter(claimsRes.rows),
  rules: scopeFilter(rulesRes.rows),
  assertions: scopeFilter(assertionsRes.rows),
  ...(sourcesRes && sourcesRes.items.length > 0 ? { sources: sourcesRes.items } : {}),
};
const effectiveWorkflowSnapshot =
  audience === 'client'
    ? modeling.filterSnapshotForClient(rawWorkflowSnapshot, {
        selectedProduct,
        selectedProducts,
        registeredProducts,
        redactAllSources: clientRedactionIncomplete,
      }).snapshot
    : rawWorkflowSnapshot;

const result = modeling.buildWorkflowSwimlanes(effectiveWorkflowSnapshot, {
  sourceOrderPreserved: false,
});

const matchedWorkflows = targetWorkflowId
  ? result.workflows.filter((w) => w.id === targetWorkflowId)
  : result.workflows;

const handoffs = matchedWorkflows.flatMap((w) =>
  w.handoffs.map((h) => ({ workflowId: w.id, workflowName: w.name, ...h })),
);

// Avoid duplicating handoff arrays inside each workflow object; expose canonical top-level `handoffs`.
const workflows = matchedWorkflows.map(({ handoffs: wfHandoffs, ...rest }) => ({
  ...rest,
  handoffCount: wfHandoffs.length,
}));

const scopedWorkflowMemberIds = targetWorkflowId
  ? new Set([targetWorkflowId, ...matchedWorkflows.flatMap((w) => w.steps.map((s) => s.id))])
  : null;
const flags = scopedWorkflowMemberIds
  ? result.flags.filter(
      (f) =>
        scopedWorkflowMemberIds.has(f.subjectRef) ||
        (Array.isArray(f.evidenceRefs) && f.evidenceRefs.some((ref) => scopedWorkflowMemberIds.has(ref))),
    )
  : result.flags;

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
if (clientRedactionIncomplete) {
  coverage.source = {
    status: sourcesRes.error ? 'error' : 'truncated',
    count: sourcesRes.items.length,
    truncated: true,
    ...(sourcesRes.error ? { error: sourcesRes.error } : {}),
  };
  truncatedRoots.push('source');
}

const payload = {
  workflows,
  unassignedSteps: targetWorkflowId ? [] : result.unassignedSteps,
  handoffs,
  flags,
  coverage,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
  ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
  scope: { ...scope, selectedProduct, selectedProducts, aoProducts, coverage: covered },
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 60000 });
