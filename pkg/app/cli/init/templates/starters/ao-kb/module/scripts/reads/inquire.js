// Cross-layer inquiry over the 4 Markdown spine roots (source, assertion, concept, artifact),
// all 6 YAML RECORD roots (kbItem, kbClaim, kbRule, kbAttribute, kbTransition, kbCheck),
// and discovered Tier 2 KbGraphRecord project types.
// Defaults to semantic-first per requested root whenever a query is provided (falling back
// per root honestly to lexical `text:` with explicit `recallMode`), hydrates 1-hop endpoints
// and top Markdown note bodies, enforces product & client-audience scope, and caps payload bytes.
// rzm agent code execute --session-id <id> --input '{"query":"checkout","limit":12}' < .rhizome/modules/ao-kb/scripts/reads/inquire.js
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

const limit = Number.isFinite(Number(args.limit)) && Number(args.limit) > 0
  ? Math.min(Math.floor(Number(args.limit)), 100)
  : 12;
const textQuery = String(args.text ?? args.query ?? '').trim();
const explicitSemanticFalse = args.semantic === false;
const explicitSemanticRequested = args.semantic !== undefined && args.semantic !== false;
const wantSemantic = !explicitSemanticFalse && (explicitSemanticRequested || textQuery.length > 0);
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

// Discover Tier 2 KbGraphRecord project types dynamically (including `sensitivity` when available).
const BUILTIN_GRAPH_TYPES = new Set(['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck']);
const { projectGraphTypes, projectGraphSpecs } = await readLib.discoverProjectGraphTypes(rzm, BUILTIN_GRAPH_TYPES);

const ENDPOINT_HYDRATE = [
  '... on KbEndpoint { aoId }',
  '... on Node { title ref { ref notePath } }',
  '... on Source { sensitivity }',
  '... on Assertion { sensitivity }',
  '... on Artifact { sensitivity }',
  '... on KbItem { sensitivity }',
  '... on KbClaim { sensitivity }',
  '... on KbRule { sensitivity }',
  '... on KbAttribute { sensitivity }',
  '... on KbTransition { sensitivity }',
  '... on KbCheck { sensitivity }',
].join(' ');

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
    selection: `aoId kind subkind name summary surfaceKind order status actor owner autonomy humanGate formalSpecRefs sensitivity products notePath ref { ref notePath } parentIds handledByIds enforcesIds parent { aoId name kind sensitivity } handledBy { aoId name kind surfaceKind sensitivity } enforces { aoId title severity ruleKind sensitivity }`,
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
    selection: `aoId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds enforcesIds behavior { aoId name sensitivity } fromState { ${ENDPOINT_HYDRATE} } event { ${ENDPOINT_HYDRATE} } toState { ${ENDPOINT_HYDRATE} } enforces { aoId title severity sensitivity }`,
  },
  {
    root: 'kbCheck',
    layer: 'yaml',
    selection: `aoId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef sensitivity products notePath ref { ref notePath } subjectIds verifiesIds subjects { ${ENDPOINT_HYDRATE} } verifies { ${ENDPOINT_HYDRATE} }`,
  },
  ...projectGraphSpecs.map((spec) => ({
    root: spec.root,
    layer: 'project',
    selection: spec.selection,
  })),
];

const requestedRoots = Array.isArray(args.roots) && args.roots.length > 0 ? new Set(args.roots) : null;
const activeSpecs = requestedRoots ? ROOT_SPECS.filter((s) => requestedRoots.has(s.root)) : ROOT_SPECS;

// Initial mode: semantic-first per requested root when wantSemantic && semanticTerms.length > 0.
// Never fall back to unfiltered browse rows when semantic was requested with empty terms.
let baseRecallMode = textQuery ? 'lexical' : wantSemantic ? 'unavailable' : 'browse';
let initialSemanticFallbackReason = null;

if (wantSemantic) {
  if (semanticTerms.length === 0) {
    baseRecallMode = textQuery ? 'lexical' : 'unavailable';
    initialSemanticFallbackReason = 'semantic recall requested with no terms';
  } else {
    baseRecallMode = 'semantic';
  }
}

const queryRoot = async (spec) => {
  if (baseRecallMode === 'unavailable') {
    return {
      root: spec.root,
      layer: spec.layer,
      recallMode: 'unavailable',
      rows: [],
      rawCount: 0,
      coverage: 'unavailable',
      truncated: false,
      fallbackReason: initialSemanticFallbackReason,
      error: initialSemanticFallbackReason ?? 'semantic recall unavailable',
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

  let usedMode = baseRecallMode;
  let fallbackReason = null;
  let r = await runQuery(`{ r: ${spec.root}(${buildArgs(usedMode)}) { ${spec.selection} } }`);

  // Per-root fallback from semantic -> lexical if this root doesn't support semantic yet.
  if (!r.ok && usedMode === 'semantic' && lexicalQuery) {
    fallbackReason = r.errors?.[0]?.message ?? r.stderr ?? 'semantic recall unavailable';
    usedMode = textQuery ? 'lexical' : 'lexical-fallback';
    r = await runQuery(`{ r: ${spec.root}(${buildArgs(usedMode)}) { ${spec.selection} } }`);
  }

  if (!r.ok) {
    return {
      root: spec.root,
      layer: spec.layer,
      recallMode: usedMode === 'lexical-fallback' || (wantSemantic && !textQuery) ? 'unavailable' : usedMode,
      rows: [],
      rawCount: 0,
      coverage: 'error',
      truncated: true,
      fallbackReason,
      error: r.errors?.[0]?.message ?? r.stderr ?? 'query failed',
    };
  }

  const rawRows = r.data?.r ?? [];
  const meta = r.typedRoots?.r;
  const scopedRows = rawRows.filter((row) =>
    modeling.inSelectedProductScope(row, productScope, registeredProducts),
  );
  const rootTruncated = Boolean(
    meta?.hasMore === true ||
      (meta?.nextOffset != null && meta.nextOffset > 0) ||
      meta?.status === 'unknown_candidate_bound' ||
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
    fallbackReason,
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
  const extraRestrictedIds = new Set();
  for (const res of results) {
    const col = rootToCollection[res.root];
    if (col) {
      snap[col] = res.rows;
    } else {
      for (const row of res.rows) {
        if (modeling.isRestrictedSensitivity(row?.sensitivity)) {
          if (typeof row.aoId === 'string' && row.aoId.trim()) extraRestrictedIds.add(row.aoId.trim());
          const np = row.notePath ?? row.path ?? row.ref?.notePath;
          if (typeof np === 'string' && np.trim()) extraRestrictedIds.add(np.trim());
        }
      }
    }
  }
  const clientFilter = modeling.filterSnapshotForClient(snap, {
    selectedProduct,
    selectedProducts,
    registeredProducts,
    extraRestrictedIds,
  });
  const filtered = clientFilter.snapshot;
  const restrictedIds = clientFilter.restrictedIds;
  for (const res of results) {
    const col = rootToCollection[res.root];
    if (col) {
      res.rows = filtered[col] ?? [];
    } else {
      res.rows = res.rows
        .filter((row) => !modeling.isRestrictedSensitivity(row?.sensitivity))
        .map((row) => modeling.stripRestrictedReferences(row, restrictedIds));
    }
  }
}

const byRootCounts = {};
const coverage = {};
const truncatedRoots = [];
const hits = [];

for (const res of results) {
  byRootCounts[res.root] = res.rows.length;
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

// One-shot Markdown body hydration for top N Markdown hits when `rzm.files` is available.
const includeBodyArg = args.includeBody;
const bodyLimit =
  includeBodyArg === false || includeBodyArg === 0
    ? 0
    : typeof includeBodyArg === 'number' && Number.isFinite(includeBodyArg) && includeBodyArg > 0
      ? Math.min(Math.floor(includeBodyArg), 20)
      : 6;

if (bodyLimit > 0 && typeof rzm?.files === 'function') {
  const topPaths = [];
  const seenPaths = new Set();
  for (const hit of hits) {
    if (hit.layer !== 'markdown' || typeof hit.path !== 'string' || !hit.path.trim()) continue;
    if (seenPaths.has(hit.path)) continue;
    seenPaths.add(hit.path);
    topPaths.push(hit.path);
    if (topPaths.length >= bodyLimit) break;
  }
  if (topPaths.length > 0) {
    try {
      const filesRes = await rzm.files({
        inputs: topPaths,
        includeContent: true,
        dedupe: false,
        budgetChars: 12000,
      });
      const entries = filesRes?.payload?.files ?? filesRes?.files ?? [];
      const excerptByPath = new Map();
      for (const entry of entries) {
        if (!entry || typeof entry.path !== 'string' || typeof entry.content !== 'string') continue;
        const ex = readLib.bodyExcerpt(entry.content, 700);
        if (ex) excerptByPath.set(entry.path, ex);
      }
      for (const hit of hits) {
        if (hit.layer === 'markdown' && hit.path && excerptByPath.has(hit.path)) {
          hit.bodyExcerpt = excerptByPath.get(hit.path);
        }
      }
    } catch {
      // Best-effort hydration; leave hits intact if rzm.files is unavailable or fails.
    }
  }
}

const okResults = results.filter((r) => !r.error);
const effectiveModes = new Set(okResults.map((r) => r.recallMode));
const hasLexical = effectiveModes.has('lexical') || effectiveModes.has('lexical-fallback');
const firstFallbackReason =
  initialSemanticFallbackReason ??
  results.find((r) => r.fallbackReason)?.fallbackReason ??
  null;
const overallRecallMode =
  baseRecallMode === 'unavailable' || (okResults.length === 0 && results.length > 0 && wantSemantic && !textQuery)
    ? 'unavailable'
    : effectiveModes.has('semantic') && !hasLexical
      ? 'semantic'
      : effectiveModes.has('semantic') && hasLexical
        ? 'mixed'
        : effectiveModes.has('lexical-fallback')
          ? 'lexical-fallback'
          : effectiveModes.has('lexical')
            ? 'lexical'
            : baseRecallMode;

const payload = {
  recallMode: overallRecallMode,
  ...(firstFallbackReason ? { semanticFallbackReason: firstFallbackReason } : {}),
  query: textQuery || null,
  semantic: wantSemantic ? semanticTerms : null,
  scope: { ...scope, selectedProduct, selectedProducts, aoProducts, coverage: covered },
  projectGraphTypes,
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
  coverage,
  totalHits: hits.length,
  byRootCounts,
  hits,
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 60000 });
