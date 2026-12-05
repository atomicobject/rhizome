// Cross-layer inquiry over the 4 Markdown spine roots (source, assertion, concept, artifact),
// all 6 YAML RECORD roots (kbItem, kbClaim, kbRule, kbAttribute, kbTransition, kbCheck),
// and discovered Tier 2 KbGraphRecord project types.
// Supports `query`/`text` and `semantic` (trying `semantic:` first when requested, falling back
// honestly to `text:` with explicit `recallMode`), hydrates 1-hop endpoints, applies
// `inSelectedProductScope`, and reports truncation/coverage explicitly.
// rzm agent code execute --session-id <id> --input '{"query":"checkout","semantic":true,"limit":20}' < .rhizome/modules/ao-kb/scripts/reads/inquire.js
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

const limit = Number.isFinite(Number(args.limit)) && Number(args.limit) > 0 ? Math.min(Number(args.limit), 200) : 25;
const textQuery = String(args.text ?? args.query ?? '').trim();
const wantSemantic = Boolean(args.semantic);
const semanticTerms = Array.isArray(args.semantic)
  ? args.semantic.map((t) => String(t).trim()).filter(Boolean)
  : typeof args.semantic === 'string' && args.semantic.trim()
    ? [args.semantic.trim()]
    : textQuery
      ? [textQuery]
      : [];
const lexicalQuery = textQuery || semanticTerms.join(' ').trim();

const runQuery = async (query) => {
  const r = await rzm.ontologyQuery({ query });
  return {
    ok: Boolean(r.ok && !r.payload?.errors?.length),
    data: r.payload?.data ?? null,
    errors: r.payload?.errors ?? null,
    typedRoots: r.payload?.extensions?.typedRoots ?? null,
    stderr: r.stderr ?? null,
  };
};

// Discover Tier 2 KbGraphRecord project types dynamically.
const BUILTIN_GRAPH_TYPES = new Set(['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck']);
const graphMeta = await runQuery('{ __type(name: "KbGraphRecord") { possibleTypes { name } } }');
const projectGraphTypes = [];
const projectGraphRoots = [];
for (const { name } of graphMeta.data?.__type?.possibleTypes ?? []) {
  if (BUILTIN_GRAPH_TYPES.has(name)) continue;
  projectGraphTypes.push(name);
  projectGraphRoots.push(name[0].toLowerCase() + name.slice(1));
}

const ENDPOINT_HYDRATE = '... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } }';

const ROOT_SPECS = [
  {
    root: 'source',
    layer: 'markdown',
    selection: 'aoId name headline abstract kind status recordedDate sensitivity products path ref { ref notePath }',
  },
  {
    root: 'assertion',
    layer: 'markdown',
    selection: 'aoId headline abstract kind confidence attestation status priority horizon sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash ref { ref notePath }',
  },
  {
    root: 'concept',
    layer: 'markdown',
    selection: 'aoId name headline abstract aliases tags products path ref { ref notePath }',
  },
  {
    root: 'artifact',
    layer: 'markdown',
    selection: 'aoId name headline abstract status artifactType sensitivity products path ref { ref notePath }',
  },
  {
    root: 'kbItem',
    layer: 'yaml',
    selection: `aoId kind subkind name summary surfaceKind order status actor owner autonomy humanGate formalSpecRefs sensitivity products notePath ref { ref notePath } parentIds handledByIds enforcesIds parent { aoId name kind } handledBy { aoId name kind surfaceKind } enforces { aoId title severity ruleKind }`,
  },
  {
    root: 'kbClaim',
    layer: 'yaml',
    selection: `aoId kind subkind headline statement predicate status confidence attestation severity optionGroup decidedOn deciders observed expected sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds subjects { ${ENDPOINT_HYDRATE} } objects { ${ENDPOINT_HYDRATE} } evidence { ${ENDPOINT_HYDRATE} }`,
  },
  {
    root: 'kbRule',
    layer: 'yaml',
    selection: `aoId ruleKind title rulebook category severity condition action confirmationStatus appliesToSurfaceKinds sensitivity products notePath ref { ref notePath } appliesToIds appliesTo { ${ENDPOINT_HYDRATE} }`,
  },
  {
    root: 'kbAttribute',
    layer: 'yaml',
    selection: `aoId name summary dataType cardinality keyRole nullable sensitivity sourceSystems sourceColumns products notePath ref { ref notePath } ownerIds referencesEntityIds owner { ${ENDPOINT_HYDRATE} } referencesEntity { ${ENDPOINT_HYDRATE} }`,
  },
  {
    root: 'kbTransition',
    layer: 'yaml',
    selection: `aoId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds enforcesIds behavior { aoId name } fromState { ${ENDPOINT_HYDRATE} } event { ${ENDPOINT_HYDRATE} } toState { ${ENDPOINT_HYDRATE} } enforces { aoId title severity }`,
  },
  {
    root: 'kbCheck',
    layer: 'yaml',
    selection: `aoId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef sensitivity products notePath ref { ref notePath } subjectIds verifiesIds subjects { ${ENDPOINT_HYDRATE} } verifies { ${ENDPOINT_HYDRATE} }`,
  },
  ...projectGraphRoots.map((root) => ({
    root,
    layer: 'project',
    selection: '__typename aoId title ref { ref notePath }',
  })),
];

const requestedRoots = Array.isArray(args.roots) && args.roots.length > 0 ? new Set(args.roots) : null;
const activeSpecs = requestedRoots ? ROOT_SPECS.filter((s) => requestedRoots.has(s.root)) : ROOT_SPECS;

// Determine honest recallMode: try semantic probe if semantic requested; fall back to lexical `text:`.
// Never fall back to unfiltered browse rows when semantic was requested!
let recallMode = textQuery ? 'lexical' : wantSemantic ? 'unavailable' : 'browse';
let semanticFallbackReason = null;

if (wantSemantic) {
  if (semanticTerms.length === 0) {
    recallMode = textQuery ? 'lexical' : 'unavailable';
    semanticFallbackReason = 'semantic recall requested with no terms';
  } else {
    const probe = await runQuery(`{ kbClaim(first: 1, semantic: ${JSON.stringify(semanticTerms)}) { aoId } }`);
    if (probe.ok) {
      recallMode = 'semantic';
    } else {
      recallMode = textQuery ? 'lexical' : lexicalQuery ? 'lexical-fallback' : 'unavailable';
      semanticFallbackReason = probe.errors?.[0]?.message ?? probe.stderr ?? 'semantic recall unavailable';
    }
  }
}

const queryRoot = async (spec) => {
  if (recallMode === 'unavailable') {
    return {
      root: spec.root,
      layer: spec.layer,
      recallMode: 'unavailable',
      rows: [],
      rawCount: 0,
      coverage: 'unavailable',
      truncated: false,
      error: semanticFallbackReason ?? 'semantic recall unavailable',
    };
  }

  const buildArgs = (mode) => {
    const parts = [`first: ${limit}`];
    if (mode === 'semantic' && semanticTerms.length > 0) {
      parts.push(`semantic: ${JSON.stringify(semanticTerms)}`);
    } else if ((mode === 'lexical' || mode === 'lexical-fallback') && lexicalQuery) {
      parts.push(`text: ${JSON.stringify(lexicalQuery)}`);
    }
    return parts.join(', ');
  };

  let usedMode = recallMode;
  let r = await runQuery(`{ r: ${spec.root}(${buildArgs(usedMode)}) { ${spec.selection} } }`);

  // Per-root fallback from semantic -> lexical if a specific root doesn't support semantic yet.
  if (!r.ok && usedMode === 'semantic' && lexicalQuery) {
    usedMode = textQuery ? 'lexical' : 'lexical-fallback';
    r = await runQuery(`{ r: ${spec.root}(${buildArgs(usedMode)}) { ${spec.selection} } }`);
  }

  if (!r.ok) {
    return {
      root: spec.root,
      layer: spec.layer,
      recallMode: usedMode === 'lexical-fallback' || (wantSemantic && !textQuery) ? 'unavailable' : usedMode,
      rows: [],
      coverage: 'error',
      truncated: true,
      error: r.errors?.[0]?.message ?? r.stderr ?? 'query failed',
    };
  }

  const rawRows = r.data?.r ?? [];
  const meta = r.typedRoots?.r;
  const scopedRows = rawRows.filter((row) =>
    modeling.inSelectedProductScope(row, selectedProduct, registeredProducts),
  );
  const rootTruncated = Boolean(
    meta?.hasMore === true ||
      (meta?.nextOffset != null && meta.nextOffset > 0) ||
      (meta?.status && meta.status !== 'complete' && rawRows.length >= limit),
  );

  return {
    root: spec.root,
    layer: spec.layer,
    recallMode: usedMode,
    rows: scopedRows,
    rawCount: rawRows.length,
    coverage: meta?.status ?? (rootTruncated ? 'truncated' : 'complete'),
    truncated: rootTruncated,
    error: null,
  };
};

const audience = modeling.normalizeAudience(args.audience);

// Query in bounded batches of 6.
const results = [];
for (let i = 0; i < activeSpecs.length; i += 6) {
  results.push(...(await Promise.all(activeSpecs.slice(i, i + 6).map(queryRoot))));
}

if (audience === 'client') {
  const rootToCollection = {
    source: 'sources',
    assertion: 'assertions',
    concept: 'concepts',
    artifact: 'artifacts',
    kbItem: 'items',
    kbClaim: 'claims',
    kbRule: 'rules',
    kbAttribute: 'attributes',
    kbTransition: 'transitions',
    kbCheck: 'checks',
  };
  const snap = {};
  for (const res of results) {
    const col = rootToCollection[res.root];
    if (col) snap[col] = res.rows;
  }
  const filtered = modeling.filterSnapshotForClient(snap, { selectedProduct, registeredProducts }).snapshot;
  for (const res of results) {
    const col = rootToCollection[res.root];
    if (col) {
      res.rows = filtered[col] ?? [];
    } else {
      res.rows = res.rows.filter((row) => !modeling.isRestrictedSensitivity(row?.sensitivity));
    }
  }
}

const byRoot = {};
const coverage = {};
const truncatedRoots = [];
const hits = [];

for (const res of results) {
  byRoot[res.root] = res.rows;
  coverage[res.root] = {
    status: res.coverage,
    count: res.rows.length,
    truncated: res.truncated,
    recallMode: res.recallMode,
    ...(res.error ? { error: res.error } : {}),
  };
  if (res.truncated) truncatedRoots.push(res.root);
  for (const row of res.rows) {
    hits.push({
      root: res.root,
      layer: res.layer,
      id: row.aoId ?? row.path ?? row.ref?.notePath ?? '',
      title: row.name ?? row.headline ?? row.title ?? row.statement ?? row.aoId ?? '',
      path: row.notePath ?? row.path ?? row.ref?.notePath ?? null,
      record: row,
    });
  }
}

const okResults = results.filter((r) => !r.error);
const effectiveModes = new Set(okResults.map((r) => r.recallMode));
const hasLexical = effectiveModes.has('lexical') || effectiveModes.has('lexical-fallback');
const overallRecallMode =
  recallMode === 'unavailable' || (okResults.length === 0 && results.length > 0 && wantSemantic && !textQuery)
    ? 'unavailable'
    : effectiveModes.has('semantic') && !hasLexical
      ? 'semantic'
      : effectiveModes.has('semantic') && hasLexical
        ? 'mixed'
        : effectiveModes.has('lexical-fallback')
          ? 'lexical-fallback'
          : recallMode;

return {
  query: textQuery || null,
  semantic: wantSemantic ? semanticTerms : null,
  recallMode: overallRecallMode,
  ...(semanticFallbackReason ? { semanticFallbackReason } : {}),
  scope: { ...scope, selectedProduct, aoProducts, coverage: covered },
  projectGraphTypes,
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
  coverage,
  totalHits: hits.length,
  byRoot,
  hits,
};
