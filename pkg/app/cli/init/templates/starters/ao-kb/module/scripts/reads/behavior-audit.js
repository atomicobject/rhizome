// Paginated Event-Storm / Statechart / TLA+ behavior graph audit over kbItem + kbTransition + kbRule + kbCheck.
// rzm agent code execute --session-id <id> --input '{"behaviorId": null}' < .rhizome/modules/ao-kb/scripts/reads/behavior-audit.js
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
const targetBehaviorId = args.behaviorId ?? args.id ?? null;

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

const [itemsRes, transitionsRes, rulesRes, checksRes] = await Promise.all([
  paginateRoot(
    'kbItem',
    'aoId kind subkind name summary status lifecycleStates formalSpecRefs codeRefs sensitivity products notePath ref { ref notePath } parentIds enforcesIds',
  ),
  paginateRoot(
    'kbTransition',
    'aoId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
  ),
  paginateRoot(
    'kbRule',
    'aoId ruleKind title rulebook severity sensitivity confirmationStatus appliesToSurfaceKinds products notePath ref { ref notePath } appliesToIds',
  ),
  paginateRoot(
    'kbCheck',
    'aoId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef codeRefs sensitivity products notePath ref { ref notePath } subjectIds verifiesIds',
  ),
]);

const scopeFilter = (rows) =>
  rows.filter((row) => modeling.inSelectedProductScope(row, selectedProduct, registeredProducts));

const audience = modeling.normalizeAudience(args.audience);
const rawBehaviorSnapshot = {
  items: scopeFilter(itemsRes.rows),
  transitions: scopeFilter(transitionsRes.rows),
  rules: scopeFilter(rulesRes.rows),
  checks: scopeFilter(checksRes.rows),
};
const effectiveBehaviorSnapshot =
  audience === 'client'
    ? modeling.filterSnapshotForClient(rawBehaviorSnapshot, {
        selectedProduct,
        registeredProducts,
      }).snapshot
    : rawBehaviorSnapshot;

const graph = modeling.buildBehaviorGraph(effectiveBehaviorSnapshot);

const behaviors = targetBehaviorId
  ? graph.behaviors.filter((b) => b.id === targetBehaviorId)
  : graph.behaviors;
const orphanNodes = graph.nodes.filter((n) => !n.connected);
const staleProofs = graph.flags.filter((f) => f.code === 'STALE_PROOF');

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

return {
  graph,
  behaviors,
  orphanNodes,
  staleProofs,
  proofs: graph.proofs,
  flags: graph.flags,
  coverage,
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
  scope: { ...scope, selectedProduct, aoProducts, coverage: covered },
};
