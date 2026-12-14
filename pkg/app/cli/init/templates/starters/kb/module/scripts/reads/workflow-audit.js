// Paginated workflow swimlane, handoff, and grounding audit over kbItem + kbClaim + kbRule.
// rzm agent code execute --session-id <id> --input '{"workflowId": null}' < .rhizome/modules/kb/scripts/reads/workflow-audit.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const scopeLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/scope.mjs`).href);
const readLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/kb-read.mjs`).href);
const grounding = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/assertion-grounding.mjs`).href);
const modeling = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/modeling-core.mjs`).href);

const scope = await scopeLib.projectionScope();
const {
  kbProducts,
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
  ? `filters: [{ field: "kbId", op: eq, value: ${JSON.stringify(String(targetWorkflowId))} }]`
  : `filters: [{ field: "kind", op: eq, value: "workflow" }]`;

const audience = modeling.normalizeAudience(args.audience);

const [workflowsRes, stepsRes, componentsRes, claimsRes, rulesRes, assertionsRes, sourcesRes] = await Promise.all([
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'kbId kind subkind name summary mode order status actor owner sensitivity products notePath ref { ref notePath } conceptIds enforcesIds',
    { pageSize, maxPages, filterArg: workflowFilter },
  ),
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'kbId kind subkind name summary surfaceKind mode order status actor owner sensitivity products notePath ref { ref notePath } parentIds conceptIds handledByIds enforcesIds',
    { pageSize, maxPages, filterArg: 'filters: [{ field: "kind", op: eq, value: "step" }]' },
  ),
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'kbId kind subkind name surfaceKind mode status owner sensitivity products notePath ref { ref notePath } conceptIds enforcesIds',
    { pageSize, maxPages, filterArg: 'filters: [{ field: "kind", op: eq, value: "component" }]' },
  ),
  readLib.paginateRoot(
    rzm,
    'kbClaim',
    'kbId kind subkind headline statement predicate status confidence attestation severity sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'kbRule',
    'kbId ruleKind title rulebook severity sensitivity confirmationStatus appliesToSurfaceKinds products notePath ref { ref notePath } appliesToIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'assertion',
    // Only the fields step grounding and redaction read. Sources and Connections sections are read
    // below, for the assertions that decide an answer. A note's ref only feeds client redaction.
    `kbId kind status sensitivity products path provenanceSource supportsRows contradictsRows frontmatterSupports frontmatterRefines frontmatterContradicts concepts { kbId path }${audience === 'client' ? ' ref { ref notePath }' : ''}`,
    { pageSize, maxPages },
  ),
  audience === 'client'
    ? readLib.fetchClientSources(rzm, {
        selection: 'kbId title path sensitivity products ref { notePath }',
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
  const rowId = row.kbId ?? row.aoId ?? row.id;
  if (rowId && !itemById.has(rowId)) itemById.set(rowId, row);
}

const scopedItems = [...itemById.values()];
const scopedClaims = scopeFilter(claimsRes.rows);
const scopedRules = scopeFilter(rulesRes.rows);
const effectiveSnapshot = (assertionRows) => {
  const rawWorkflowSnapshot = {
    items: scopedItems,
    claims: scopedClaims,
    rules: scopedRules,
    assertions: scopeFilter(assertionRows),
    ...(sourcesRes && sourcesRes.items.length > 0 ? { sources: sourcesRes.items } : {}),
  };
  return audience === 'client'
    ? modeling.filterSnapshotForClient(rawWorkflowSnapshot, {
        selectedProduct,
        selectedProducts,
        registeredProducts,
        redactAllSources: clientRedactionIncomplete,
      }).snapshot
    : rawWorkflowSnapshot;
};
const swimlanesOf = (snapshot) => modeling.buildWorkflowSwimlanes(snapshot, { sourceOrderPreserved: false });
const memberIdsOf = (swimlanes) =>
  new Set([
    targetWorkflowId,
    ...swimlanes.workflows.filter((w) => w.id === targetWorkflowId).flatMap((w) => w.steps.map((s) => s.id)),
  ]);

// Which steps belong to which workflow never depends on assertions, so the scan alone names the steps
// an answer reports: all of them, or for one workflow its own steps and any step a reported flag cites.
const scannedSnapshot = effectiveSnapshot(assertionsRes.rows);
const scanned = swimlanesOf(scannedSnapshot);
let reportedSteps = [...scanned.workflows.flatMap((w) => w.steps), ...scanned.unassignedSteps];
if (targetWorkflowId) {
  const memberIds = memberIdsOf(scanned);
  const names = (claim) =>
    [claim?.kbId, claim?.aoId, claim?.id, claim?.ref?.ref, claim?.notePath, claim?.ref?.notePath, claim?.path].some(
      (id) => typeof id === 'string' && memberIds.has(id.trim()),
    );
  reportedSteps = reportedSteps.filter((s) => memberIds.has(s.id) || s.supportingClaims.some(names));
}
await grounding.readGroundingSections(rzm, {
  res: assertionsRes,
  items: reportedSteps.map((s) => s.item),
  claims: scannedSnapshot.claims,
  view: (rows) => effectiveSnapshot(rows).assertions,
});

const result = swimlanesOf(effectiveSnapshot(assertionsRes.rows));

const matchedWorkflows = targetWorkflowId
  ? result.workflows.filter((w) => w.id === targetWorkflowId)
  : result.workflows;

const handoffs = matchedWorkflows.flatMap((w) =>
  w.handoffs.map((h) => ({ workflowId: w.id, workflowName: w.name, ...h })),
);

const verbose = args.verbose === true;

const compactStep = (s) => {
  const enforcesIds = [
    ...new Set([
      ...(Array.isArray(s.item?.enforcesIds) ? s.item.enforcesIds : []),
      ...(Array.isArray(s.rules) ? s.rules.map((r) => r?.kbId ?? r?.aoId ?? r?.id).filter(Boolean) : []),
    ]),
  ];
  const supportingClaimIds = (s.supportingClaims ?? []).map((c) => c?.kbId ?? c?.aoId ?? c?.id).filter(Boolean);
  const challengingClaimIds = (s.challengingClaims ?? []).map((c) => c?.kbId ?? c?.aoId ?? c?.id).filter(Boolean);
  return {
    id: s.id,
    name: s.name,
    order: s.order ?? null,
    actor: s.actor ?? null,
    mode: s.item?.mode ?? null,
    status: s.status ?? null,
    surfaceKind: s.item?.surfaceKind ?? null,
    handledByIds: s.handledByIds ?? [],
    enforcesIds,
    grounded: Boolean(s.grounded),
    supportingClaimIds,
    challengingClaimIds,
    supportingClaimCount: supportingClaimIds.length,
    challengingClaimCount: challengingClaimIds.length,
    notePath: s.item?.notePath ?? s.item?.ref?.notePath ?? null,
  };
};

// Avoid duplicating handoff arrays inside each workflow object; expose canonical top-level `handoffs`.
const workflows = matchedWorkflows.map(({ handoffs: wfHandoffs, steps, claims, rules, item, ...rest }) =>
  verbose
    ? {
        ...rest,
        steps,
        claims,
        rules,
        item,
        handoffCount: wfHandoffs.length,
      }
    : {
        ...rest,
        mode: item?.mode ?? null,
        notePath: item?.notePath ?? item?.ref?.notePath ?? null,
        claimIds: (claims ?? []).map((c) => c?.kbId ?? c?.aoId ?? c?.id).filter(Boolean),
        enforcesIds: [
          ...new Set([
            ...(Array.isArray(item?.enforcesIds) ? item.enforcesIds : []),
            ...(Array.isArray(rules) ? rules.map((r) => r?.kbId ?? r?.aoId ?? r?.id).filter(Boolean) : []),
          ]),
        ],
        steps: steps.map(compactStep),
        handoffCount: wfHandoffs.length,
      },
);

const unassignedSteps = targetWorkflowId
  ? []
  : verbose
    ? result.unassignedSteps
    : result.unassignedSteps.map(compactStep);

const scopedWorkflowMemberIds = targetWorkflowId ? memberIdsOf(result) : null;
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
  unassignedSteps,
  handoffs,
  flags,
  coverage,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
  ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
  scope: { ...scope, selectedProduct, selectedProducts, kbProducts, coverage: covered },
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 60000 });
