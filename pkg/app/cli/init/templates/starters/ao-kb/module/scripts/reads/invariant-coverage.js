// Paginated cross-surface invariant coverage matrix over kbRule + kbItem + kbTransition + kbCheck + kbClaim.
// rzm agent code execute --session-id <id> --input '{"severity": null, "ruleKind": null}' < .rhizome/modules/ao-kb/scripts/reads/invariant-coverage.js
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

const ruleFilters = [];
if (typeof args.ruleKind === 'string' && args.ruleKind.trim()) {
  ruleFilters.push(`{ field: "ruleKind", op: eq, value: ${JSON.stringify(args.ruleKind.trim())} }`);
}
if (typeof args.severity === 'string' && args.severity.trim()) {
  ruleFilters.push(`{ field: "severity", op: eq, value: ${JSON.stringify(args.severity.trim())} }`);
}
if (typeof args.rulebook === 'string' && args.rulebook.trim()) {
  ruleFilters.push(`{ field: "rulebook", op: eq, value: ${JSON.stringify(args.rulebook.trim())} }`);
}
const ruleFilterArg = ruleFilters.length > 0 ? `filters: [${ruleFilters.join(', ')}]` : '';

const [rulesRes, componentsRes, transitionsRes, checksRes, claimsRes] = await Promise.all([
  paginateRoot(
    'kbRule',
    'aoId ruleKind title rulebook category severity condition action exception confirmationStatus appliesToSurfaceKinds sourceField targetField codeRefs sensitivity products notePath ref { ref notePath } appliesToIds sourceSystemIds targetSystemIds',
    ruleFilterArg,
  ),
  paginateRoot(
    'kbItem',
    'aoId kind subkind name surfaceKind mode status owner autonomy humanGate sensitivity products notePath ref { ref notePath } enforcesIds governedByIds',
    'filters: [{ field: "kind", op: eq, value: "component" }]',
  ),
  paginateRoot(
    'kbTransition',
    'aoId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
  ),
  paginateRoot(
    'kbCheck',
    'aoId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef sensitivity products notePath ref { ref notePath } subjectIds verifiesIds',
  ),
  paginateRoot(
    'kbClaim',
    'aoId kind subkind headline statement predicate status confidence severity sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds',
  ),
]);

const scopeFilter = (rows) =>
  rows.filter((row) => modeling.inSelectedProductScope(row, selectedProduct, registeredProducts));

const audience = modeling.normalizeAudience(args.audience);
const rawMatrixSnapshot = {
  rules: scopeFilter(rulesRes.rows),
  items: scopeFilter(componentsRes.rows),
  transitions: scopeFilter(transitionsRes.rows),
  checks: scopeFilter(checksRes.rows),
  claims: scopeFilter(claimsRes.rows),
};
const effectiveMatrixSnapshot =
  audience === 'client'
    ? modeling.filterSnapshotForClient(rawMatrixSnapshot, {
        selectedProduct,
        registeredProducts,
      }).snapshot
    : rawMatrixSnapshot;

const matrix = modeling.buildInvariantCoverageMatrix(
  effectiveMatrixSnapshot,
  {
    severity: args.severity,
    ruleKind: args.ruleKind,
    rulebook: args.rulebook,
    surfaceKinds: args.surfaceKinds,
  },
);

const missingSurfaces = matrix.rows
  .filter((r) => r.missingSurfaces.length > 0)
  .map((r) => ({
    ruleId: r.ruleId,
    title: r.title,
    severity: r.severity,
    coverageStatus: r.coverageStatus,
    missingSurfaces: r.missingSurfaces,
    unverifiedByChecks: r.unverifiedByChecks,
  }));

const violations = matrix.rows
  .filter((r) => r.coverageStatus === 'violated')
  .map((r) => ({
    ruleId: r.ruleId,
    title: r.title,
    severity: r.severity,
    violatingClaimIds: r.violatingClaims.map((c) => c.aoId ?? c.id),
    violatingClaims: r.violatingClaims,
  }));

const parts = [
  ['kbRule', rulesRes],
  ['components', componentsRes],
  ['kbTransition', transitionsRes],
  ['kbCheck', checksRes],
  ['kbClaim', claimsRes],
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
  matrix,
  rows: matrix.rows,
  summary: matrix.summary,
  activeSurfaces: matrix.activeSurfaces,
  missingSurfaces,
  violations,
  flags: matrix.flags,
  coverage,
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
  scope: { ...scope, selectedProduct, aoProducts, coverage: covered },
};
