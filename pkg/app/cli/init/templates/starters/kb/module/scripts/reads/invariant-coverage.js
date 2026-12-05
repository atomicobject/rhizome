// Paginated cross-surface invariant coverage matrix over kbRule + kbItem + kbTransition + kbCheck + kbClaim.
// rzm agent code execute --session-id <id> --input '{"severity": null, "ruleKind": null}' < .rhizome/modules/kb/scripts/reads/invariant-coverage.js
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

const audience = modeling.normalizeAudience(args.audience);

const [rulesRes, componentsRes, transitionsRes, checksRes, claimsRes, sourcesRes] = await Promise.all([
  readLib.paginateRoot(
    rzm,
    'kbRule',
    'kbId ruleKind title rulebook category severity condition action exception confirmationStatus appliesToSurfaceKinds sourceField targetField codeRefs sensitivity products notePath ref { ref notePath } appliesToIds sourceSystemIds targetSystemIds',
    { pageSize, maxPages, filterArg: ruleFilterArg },
  ),
  readLib.paginateRoot(
    rzm,
    'kbItem',
    'kbId kind subkind name surfaceKind mode status owner autonomy humanGate sensitivity products notePath ref { ref notePath } enforcesIds governedByIds',
    { pageSize, maxPages, filterArg: 'filters: [{ field: "kind", op: eq, value: "component" }]' },
  ),
  readLib.paginateRoot(
    rzm,
    'kbTransition',
    'kbId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'kbCheck',
    'kbId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef sensitivity products notePath ref { ref notePath } subjectIds verifiesIds',
    { pageSize, maxPages },
  ),
  readLib.paginateRoot(
    rzm,
    'kbClaim',
    'kbId kind subkind headline statement predicate status confidence severity sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds',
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

const rawMatrixSnapshot = {
  rules: scopeFilter(rulesRes.rows),
  items: scopeFilter(componentsRes.rows),
  transitions: scopeFilter(transitionsRes.rows),
  checks: scopeFilter(checksRes.rows),
  claims: scopeFilter(claimsRes.rows),
  ...(sourcesRes && sourcesRes.items.length > 0 ? { sources: sourcesRes.items } : {}),
};
const effectiveMatrixSnapshot =
  audience === 'client'
    ? modeling.filterSnapshotForClient(rawMatrixSnapshot, {
        selectedProduct,
        selectedProducts,
        registeredProducts,
        redactAllSources: clientRedactionIncomplete,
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

const rows = matrix.rows.map((r) => ({
  ruleId: r.ruleId,
  title: r.title,
  ruleKind: r.ruleKind,
  rulebook: r.rulebook,
  severity: r.severity,
  requiredSurfaces: r.requiredSurfaces,
  coveredSurfaces: r.coveredSurfaces,
  missingSurfaces: r.missingSurfaces,
  coverageStatus: r.coverageStatus,
  unverifiedByChecks: r.unverifiedByChecks,
  surfaces: r.surfaces,
  activeEnforcerIds: r.activeEnforcers.map((c) => c.kbId ?? c.aoId ?? c.id),
  plannedEnforcerIds: r.plannedEnforcers.map((c) => c.kbId ?? c.aoId ?? c.id),
  enforcingTransitionIds: r.enforcingTransitions.map((t) => t.kbId ?? t.aoId ?? t.id),
  verifyingCheckIds: r.verifyingChecks.map((c) => c.kbId ?? c.aoId ?? c.id),
  passingCheckIds: r.passingChecks.map((c) => c.kbId ?? c.aoId ?? c.id),
  violatingClaimIds: r.violatingClaims.map((c) => c.kbId ?? c.aoId ?? c.id),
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
if (clientRedactionIncomplete) {
  coverage.source = {
    status: sourcesRes.error ? 'error' : 'truncated',
    count: sourcesRes.items.length,
    truncated: true,
    ...(sourcesRes.error ? { error: sourcesRes.error } : {}),
  };
  truncatedRoots.push('source');
}

// Single canonical non-duplicated coverage structure.
const payload = {
  summary: matrix.summary,
  activeSurfaces: matrix.activeSurfaces,
  rows,
  flags: matrix.flags,
  coverage,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
  ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
  scope: { ...scope, selectedProduct, selectedProducts, kbProducts, coverage: covered },
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 60000 });
