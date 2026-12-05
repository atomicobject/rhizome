// Paginated Event-Storm / Statechart / TLA+ behavior graph audit over kbItem + kbTransition + kbRule + kbCheck.
// rzm agent code execute --session-id <id> --input '{"behaviorId": null}' < .rhizome/modules/kb/scripts/reads/behavior-audit.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const scopeLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/scope.mjs`).href);
const readLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/kb-read.mjs`).href);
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
const targetBehaviorId = args.behaviorId ?? args.id ?? null;

const audience = modeling.normalizeAudience(args.audience);

const [itemsRes, transitionsRes, rulesRes, checksRes, sourcesRes] = await Promise.all([
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'kbId kind subkind name summary status lifecycleStates formalSpecRefs codeRefs sensitivity products notePath ref { ref notePath } parentIds enforcesIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'kbTransition',
    'kbId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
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
    'kbCheck',
    'kbId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef codeRefs sensitivity products notePath ref { ref notePath } subjectIds verifiesIds',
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

const rawBehaviorSnapshot = {
  items: scopeFilter(itemsRes.rows),
  transitions: scopeFilter(transitionsRes.rows),
  rules: scopeFilter(rulesRes.rows),
  checks: scopeFilter(checksRes.rows),
  ...(sourcesRes && sourcesRes.items.length > 0 ? { sources: sourcesRes.items } : {}),
};
const effectiveBehaviorSnapshot =
  audience === 'client'
    ? modeling.filterSnapshotForClient(rawBehaviorSnapshot, {
        selectedProduct,
        selectedProducts,
        registeredProducts,
        redactAllSources: clientRedactionIncomplete,
      }).snapshot
    : rawBehaviorSnapshot;

const graph = modeling.buildBehaviorGraph(effectiveBehaviorSnapshot);

const matchedBehaviors = targetBehaviorId
  ? graph.behaviors.filter((b) => b.id === targetBehaviorId)
  : graph.behaviors;

let edges = graph.edges;
let nodes = graph.nodes;
let proofs = graph.proofs;
let flags = graph.flags;

if (targetBehaviorId) {
  const behaviorEdges = matchedBehaviors.flatMap((b) => b.transitions);
  const edgeIds = new Set(behaviorEdges.map((e) => e.id));
  edges = graph.edges.filter((e) => edgeIds.has(e.id));

  const memberIds = new Set([targetBehaviorId]);
  for (const e of edges) {
    for (const id of [
      ...e.behaviorIds,
      ...e.fromStateIds,
      ...e.eventIds,
      ...e.toStateIds,
      ...e.emittedByIds,
      ...e.handledByIds,
      ...e.enforcesIds,
    ]) {
      memberIds.add(id);
    }
  }
  const proofIds = new Set(matchedBehaviors.flatMap((b) => b.proofs.map((p) => p.kbId ?? p.aoId ?? p.id)));
  for (const pid of proofIds) memberIds.add(pid);

  // Transitively include any state/event/behavior whose parentIds/parent chain reaches memberIds
  // so nested disconnected states remain in nodes & orphanNodeIds in agreement with ORPHAN_BEHAVIOR_NODE.
  let addedParentChild = true;
  while (addedParentChild) {
    addedParentChild = false;
    for (const n of graph.nodes) {
      if (memberIds.has(n.id)) continue;
      const parents = [
        ...(Array.isArray(n.item?.parentIds) ? n.item.parentIds : []),
        ...(Array.isArray(n.item?.parent)
          ? n.item.parent.map((p) => (typeof p === 'string' ? p : p?.kbId ?? p?.aoId ?? p?.id))
          : []),
      ];
      if (parents.some((pid) => memberIds.has(pid))) {
        memberIds.add(n.id);
        addedParentChild = true;
      }
    }
  }

  nodes = graph.nodes.filter((n) => memberIds.has(n.id));
  proofs = graph.proofs.filter((p) => proofIds.has(p.kbId ?? p.aoId ?? p.id));
  flags = graph.flags.filter(
    (f) =>
      memberIds.has(f.subjectRef) ||
      edgeIds.has(f.subjectRef) ||
      (Array.isArray(f.evidenceRefs) && f.evidenceRefs.some((ref) => memberIds.has(ref))),
  );
}

const orphanNodeIds = nodes.filter((n) => !n.connected).map((n) => n.id);
const staleProofCount = flags.filter((f) => f.code === 'STALE_PROOF').length;

const parts = [
  ['kbItem', itemsRes],
  ['kbTransition', transitionsRes],
  ['kbRule', rulesRes],
  ['kbCheck', checksRes],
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

// Single canonical non-duplicated structure: behaviors reference edges/proofs by ID,
// and nodes/edges/proofs/flags appear once at the top level.
const payload = {
  summary: {
    behaviorCount: matchedBehaviors.length,
    nodeCount: nodes.length,
    edgeCount: edges.length,
    orphanNodeCount: orphanNodeIds.length,
    proofCount: proofs.length,
    staleProofCount,
    flagCount: flags.length,
  },
  behaviors: matchedBehaviors.map((b) => ({
    id: b.id,
    name: b.name,
    status: b.status,
    lifecycleStates: b.lifecycleStates,
    formalSpecRefs: b.formalSpecRefs,
    transitionIds: b.transitions.map((t) => t.id),
    proofIds: b.proofs.map((p) => p.kbId ?? p.aoId ?? p.id),
  })),
  nodes: nodes.map(({ item: _item, ...rest }) => rest),
  edges: edges.map(({ transition: _transition, ...rest }) => rest),
  orphanNodeIds,
  proofs,
  flags,
  coverage,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
  ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
  scope: { ...scope, selectedProduct, selectedProducts, kbProducts, coverage: covered },
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 60000 });
