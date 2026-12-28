// Cross-layer inquiry over the 4 Markdown spine roots (source, assertion, concept, artifact),
// all 6 YAML RECORD roots (kbItem, kbClaim, kbRule, kbAttribute, kbTransition, kbCheck),
// and discovered Tier 2 KbGraphRecord project types.
// Defaults to semantic-first per requested root whenever a query is provided (falling back
// per root honestly to lexical `text:` with explicit `recallMode`), hydrates 1-hop endpoints
// for verbose and client-audience reads and top Markdown note bodies, enforces product &
// client-audience scope, and caps payload bytes.
// rzm agent code execute --session-id <id> --input '{"query":"checkout","limit":12}' < .rhizome/modules/kb/scripts/reads/inquire.js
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
    sourceUnavailable: r.payload?.extensions?.warnings?.some((w) => w.code === 'source_unavailable'),
    stderr: r.stderr ?? null,
  };
};

// Discover Tier 2 KbGraphRecord project types dynamically (including `sensitivity` when available).
const BUILTIN_GRAPH_TYPES = new Set(['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck']);
const { projectGraphTypes, projectGraphSpecs } = await readLib.discoverProjectGraphTypes(rzm, BUILTIN_GRAPH_TYPES);

const tier2SensitivityFragments = projectGraphSpecs
  .filter(
    (spec) =>
      spec.hasSensitivity !== false &&
      spec.selection.split(/\s+/).includes('sensitivity') &&
      /^[A-Za-z_][A-Za-z0-9_]*$/.test(spec.name),
  )
  .map((spec) => `... on ${spec.name} { projectSensitivity: sensitivity }`);

const ENDPOINT_HYDRATE = [
  '__typename',
  '... on KbEndpoint { kbId }',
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
  ...tier2SensitivityFragments,
].join(' ');

const audience = modeling.normalizeAudience(args.audience);
const scopedClient = audience === 'client' && productScope != null;
const verbose = args.verbose === true;
// A compact internal hit keeps ids and scalars only. Related records are read when the full
// record is returned (verbose) or client redaction needs each endpoint's type and sensitivity.
const hydrateEndpoints = verbose || audience === 'client';
const rel = (field, selection = ENDPOINT_HYDRATE) => (hydrateEndpoints ? ` ${field} { ${selection} }` : '');

const ROOT_SPECS = [
  {
    root: 'source',
    layer: 'markdown',
    selection: 'kbId name headline abstract kind status recordedDate sensitivity products path ref { ref notePath }',
  },
  {
    root: 'assertion',
    layer: 'markdown',
    selection: 'kbId headline abstract kind confidence attestation status priority horizon sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash ref { ref notePath }',
  },
  {
    root: 'concept',
    layer: 'markdown',
    selection: 'kbId name headline abstract aliases tags products path ref { ref notePath }',
  },
  {
    root: 'artifact',
    layer: 'markdown',
    selection: 'kbId name headline abstract status artifactType sensitivity products path ref { ref notePath }',
  },
  {
    root: 'kbItem',
    layer: 'yaml',
    selection: `kbId kind subkind name summary surfaceKind order status optionGroup actor owner autonomy humanGate formalSpecRefs sensitivity products notePath ref { ref notePath } parentIds handledByIds enforcesIds${rel('parent', 'kbId name kind sensitivity')}${rel('handledBy', 'kbId name kind surfaceKind sensitivity')}${rel('enforces', 'kbId title severity ruleKind sensitivity')}`,
  },
  {
    root: 'kbClaim',
    layer: 'yaml',
    selection: `kbId kind subkind headline statement predicate status confidence attestation severity validFrom validUntil optionGroup decidedOn deciders observed expected sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash subjectIds objectIds evidenceIds${rel('subjects')}${rel('objects')}${rel('evidence')}`,
  },
  {
    root: 'kbRule',
    layer: 'yaml',
    selection: `kbId ruleKind title rulebook category severity condition action confirmationStatus appliesToSurfaceKinds sensitivity products notePath ref { ref notePath } appliesToIds${rel('appliesTo')}`,
  },
  {
    root: 'kbAttribute',
    layer: 'yaml',
    selection: `kbId name summary dataType cardinality keyRole nullable sensitivity sourceSystems sourceColumns products notePath ref { ref notePath } ownerIds referencesEntityIds${rel('owner')}${rel('referencesEntity')}`,
  },
  {
    root: 'kbTransition',
    layer: 'yaml',
    selection: `kbId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds enforcesIds${rel('behavior', 'kbId name sensitivity')}${rel('fromState')}${rel('event')}${rel('toState')}${rel('enforces', 'kbId title severity sensitivity')}`,
  },
  {
    root: 'kbCheck',
    layer: 'yaml',
    selection: `kbId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef sensitivity products notePath ref { ref notePath } subjectIds verifiesIds${rel('subjects')}${rel('verifies')}`,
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
// The engine's message once one root learns the vault has no embedding provider.
let semanticUnavailableReason = null;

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

  const run = (mode) => runQuery(`{ r: ${spec.root}(${buildArgs(mode)}) { ${spec.selection} } }`);
  let usedMode = baseRecallMode;
  // A vault with no embedding provider already answered: go straight to lexical, same reason.
  let fallbackReason = usedMode === 'semantic' && lexicalQuery ? semanticUnavailableReason : null;
  let r = fallbackReason ? null : await run(usedMode);

  // Per-root fallback from semantic -> lexical if this root doesn't support semantic yet.
  if (!r?.ok && usedMode === 'semantic' && lexicalQuery) {
    if (r) {
      fallbackReason = r.errors?.[0]?.message ?? r.stderr ?? 'semantic recall unavailable';
      if (readLib.isSemanticUnavailable(fallbackReason)) fallbackReason = semanticUnavailableReason = readLib.WORDS_ONLY;
    }
    usedMode = textQuery ? 'lexical' : 'lexical-fallback';
    r = await run(usedMode);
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
    r.sourceUnavailable ||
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
    coverage: r.sourceUnavailable ? 'source_unavailable' : meta?.status ?? (rootTruncated ? 'truncated' : 'complete'),
    truncated: rootTruncated,
    fallbackReason,
    error: null,
  };
};

// Query in bounded batches of 6. In semantic mode the first root goes alone: its answer says
// whether semantic recall exists at all, so the rest never repeat a failure that is vault-wide.
const results = [];
if (baseRecallMode === 'semantic' && activeSpecs.length > 0) results.push(await queryRoot(activeSpecs[0]));
for (let i = results.length; i < activeSpecs.length; i += 6) {
  results.push(...(await Promise.all(activeSpecs.slice(i, i + 6).map(queryRoot))));
}

let clientRestrictedIds = null;
let clientRedactionIncomplete = false;
let clientSourceLookup = null;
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
  const extraVisibleNonSourceIds = new Set();
  const addTokensToSet = (targetSet, row) => {
    if (!row || typeof row !== 'object') return;
    if (typeof row.kbId === 'string' && row.kbId.trim()) targetSet.add(row.kbId.trim());
    if (typeof row.aoId === 'string' && row.aoId.trim()) targetSet.add(row.aoId.trim());
    if (typeof row.id === 'string' && row.id.trim()) targetSet.add(row.id.trim());
    if (typeof row.ref?.ref === 'string' && row.ref.ref.trim()) targetSet.add(row.ref.ref.trim());
    for (const rawPath of [row.notePath, row.path, row.ref?.notePath]) {
      if (typeof rawPath !== 'string' || !rawPath.trim()) continue;
      const trimmed = rawPath.trim();
      const norm = trimmed.replace(/\\/g, '/').replace(/^\.\//, '').replace(/^\/+/, '');
      if (/\.ya?ml$/i.test(norm)) continue;
      targetSet.add(trimmed);
      if (norm) {
        targetSet.add(norm);
        targetSet.add(norm.replace(/\.md$/i, ''));
        const stem = norm.split('/').pop()?.replace(/\.md$/i, '').trim();
        if (stem) targetSet.add(stem);
      }
    }
  };

  const addRestrictedTokens = (row) => addTokensToSet(extraRestrictedIds, row);
  // Always paginate `source` in client mode so restricted Source IDs/paths/stems are scrubbed
  // from provenanceSource, evidenceIds, and sourceReferences even when `roots` omits `source`
  // or top-N search misses that Source. Fail closed if the lookup is incomplete or errors.
  const sourcePageSize = Number(args.sourcePageSize ?? args.pageSize);
  const sourceMaxPages = Number(args.sourceMaxPages ?? args.maxPages);
  clientSourceLookup = await readLib.fetchClientSources(rzm, {
    selection: scopedClient ? 'kbId path sensitivity products sourcePaths' : 'kbId path sensitivity sourcePaths',
    includeUnclassified: scopedClient,
    ...(Number.isFinite(sourcePageSize) && sourcePageSize > 0 ? { pageSize: Math.floor(sourcePageSize) } : {}),
    ...(Number.isFinite(sourceMaxPages) && sourceMaxPages > 0 ? { maxPages: Math.floor(sourceMaxPages) } : {}),
  });
  clientRedactionIncomplete = !clientSourceLookup.complete;
  const normalizeRef = (ref) => String(ref ?? '').trim().replace(/\\/g, '/').replace(/^\.\//, '');
  const { selectLocator } = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/locators-core.mjs`).href);
  const sourceFiles = new Map();
  const rawAccess = new Map();
  const hiddenFiles = new Set();
  for (const row of clientSourceLookup.items) {
    const restricted = modeling.isRecordRestricted(row);
    if (restricted) addRestrictedTokens(row);
    const allowed = !restricted && modeling.inSelectedProductScope(row, productScope, registeredProducts);
    const paths = (row.sourcePaths ?? []).map(normalizeRef).filter(Boolean);
    for (const path of paths) {
      if (restricted) extraRestrictedIds.add(path);
      const visible = allowed && modeling.inSelectedProductScope({ path }, productScope, registeredProducts);
      if (!visible) hiddenFiles.add(path.split('/').pop());
      rawAccess.set(path, visible && rawAccess.get(path) !== false);
    }
    if (!scopedClient || clientRedactionIncomplete) continue;
    const aliases = new Set(row.kbId ? [row.kbId] : []);
    const parts = normalizeRef(row.path).split('/');
    for (let i = 0; i < parts.length; i++) {
      const suffix = parts.slice(i).join('/');
      if (!suffix) continue;
      aliases.add(suffix);
      aliases.add(suffix.replace(/\.md$/i, ''));
    }
    for (const alias of aliases) sourceFiles.set(alias, allowed && !sourceFiles.has(alias) ? paths : null);
  }
  const visibleSourceFiles = (ref) => {
    const key = normalizeRef(ref);
    if (!key || clientRedactionIncomplete) return null;
    if (rawAccess.has(key)) return rawAccess.get(key) && !sourceFiles.has(key) ? [key] : null;
    return sourceFiles.get(key);
  };
  const citationFields = new Set(['provenanceSource', 'provenanceLocator', 'passageLocator', 'provenanceQuoteHash']);
  const hiddenCitation = (row) => {
    const source = normalizeRef(row.provenanceSource);
    if (extraRestrictedIds.has(source) || rawAccess.get(source) === false) return true;
    const locator = row.passageLocator ?? row.provenanceLocator ?? '';
    const files = visibleSourceFiles(source);
    if (scopedClient) {
      if (!files) return true;
      const selected = selectLocator(files, locator);
      if (selected.status !== 'selected') return true;
      if (selected.entry) return rawAccess.get(selected.entry) !== true;
      // Without a selector, passages can fall back to any later file if earlier files are missing.
      if (files.some(path => rawAccess.get(path) !== true)) return true;
    }
    if (!locator.includes('::')) return false;
    const file = normalizeRef(locator.split('::')[0]);
    return hiddenFiles.has(file) || rawAccess.get(file) === false || (scopedClient && file.includes('/'));
  };
  for (const res of results) {
    if (!clientRedactionIncomplete && (res.root === 'assertion' || res.root === 'kbClaim')) {
      res.rows = res.rows.map((row) => {
        for (const id of row.evidenceIds ?? []) {
          if (rawAccess.get(normalizeRef(id)) === false) extraRestrictedIds.add(id);
        }
        if (!hiddenCitation(row)) return row;
        const safe = { ...row };
        for (const key of citationFields) {
          if (scopedClient) delete safe[key];
          else if (key in safe) safe[key] = null;
        }
        return safe;
      });
    }
    const col = rootToCollection[res.root];
    if (col) {
      snap[col] = res.rows;
    } else {
      for (const row of res.rows) {
        if (modeling.isRecordRestricted(row)) {
          addRestrictedTokens(row);
        } else {
          addTokensToSet(extraVisibleNonSourceIds, row);
        }
      }
    }
  }
  const clientFilter = modeling.filterSnapshotForClient(snap, {
    selectedProduct,
    selectedProducts,
    registeredProducts,
    extraRestrictedIds,
    extraVisibleNonSourceIds,
    redactAllSources: clientRedactionIncomplete,
  });
  const filtered = clientFilter.snapshot;
  const restrictedIds = clientFilter.restrictedIds;
  clientRestrictedIds = restrictedIds;
  for (const res of results) {
    const col = rootToCollection[res.root];
    if (col) {
      res.rows = filtered[col] ?? [];
    } else {
      res.rows = res.rows
        .filter((row) => !modeling.isRecordRestricted(row))
        .map((row) => {
          const stripped = modeling.stripRestrictedReferences(row, restrictedIds);
          return clientRedactionIncomplete
            ? modeling.scrubAllSourceReferences(stripped, clientFilter.knownNonSourceIds)
            : stripped;
        });
    }
  }
  if (scopedClient) {
    const visibleIds = new Set();
    for (const { root, rows } of results) {
      if (root === 'source') continue;
      for (const row of rows) addTokensToSet(visibleIds, row);
    }
    const ownFields = new Set(`
      __typename kbId ref path notePath products sensitivity name title headline abstract summary
      kind subkind status aliases tags recordedDate artifactType confidence attestation priority horizon
      surfaceKind order optionGroup actor autonomy humanGate statement predicate severity validFrom validUntil
      decidedOn deciders observed expected ruleKind rulebook category condition action confirmationStatus
      appliesToSurfaceKinds dataType cardinality keyRole nullable transitionKind guard effect checkKind
      method graderKind metric targetBar score evalStatus latestRun verifiedCommit
    `.trim().split(/\s+/));
    for (const res of results) {
      res.rows = res.rows.map((row) => {
        const record = {};
        for (const [key, value] of Object.entries(row)) {
          if (ownFields.has(key) || (citationFields.has(key) && !clientRedactionIncomplete) || (key === 'owner' && res.root === 'kbItem')) {
            record[key] = value;
          } else if (key.endsWith('Ids') && Array.isArray(value)) {
            record[key] = value.filter((id) => visibleIds.has(id) || visibleSourceFiles(id) != null);
          }
        }
        return record;
      });
    }
  }
} else {
  for (const res of results) {
    res.rows = res.rows.map((row) => modeling.normalizeProjectSensitivity(row));
  }
}

const truncateText = (val, max = 280) => {
  if (typeof val !== 'string') return undefined;
  const trimmed = val.trim();
  if (!trimmed) return undefined;
  if (trimmed.length <= max) return trimmed;
  return `${trimmed.slice(0, max - 1).trimEnd()}…`;
};
const projectCompactHit = (res, row) => {
  const hit = {
    root: res.root,
    layer: res.layer,
    id: row.kbId ?? row.aoId ?? row.path ?? row.ref?.notePath ?? '',
    title: row.name ?? row.headline ?? row.title ?? row.statement ?? row.kbId ?? row.aoId ?? '',
    path: row.notePath ?? row.path ?? row.ref?.notePath ?? null,
  };
  const kind = row.kind ?? row.ruleKind ?? row.transitionKind ?? row.checkKind ?? row.artifactType;
  if (kind != null) hit.kind = kind;
  if (row.subkind != null) hit.subkind = row.subkind;
  if (row.headline != null && row.headline !== hit.title) hit.headline = row.headline;
  if (row.status != null) hit.status = row.status;
  else if (row.evalStatus != null) hit.status = row.evalStatus;
  if (row.confidence != null) hit.confidence = row.confidence;
  if (row.severity != null) hit.severity = row.severity;
  if (row.predicate != null) hit.predicate = row.predicate;
  if (row.optionGroup != null) hit.optionGroup = row.optionGroup;
  if (row.validFrom != null) hit.validFrom = row.validFrom;
  if (row.validUntil != null) hit.validUntil = row.validUntil;
  const stmt = truncateText(row.statement, 280);
  if (stmt !== undefined) hit.statement = stmt;
  if (row.observed != null) hit.observed = row.observed;
  if (row.expected != null) hit.expected = row.expected;
  if (typeof row.abstract === 'string' && row.abstract.trim()) hit.abstract = row.abstract.trim();
  if (Object.prototype.hasOwnProperty.call(row, 'provenanceSource')) {
    hit.provenanceSource = row.provenanceSource ?? null;
  }
  if (Object.prototype.hasOwnProperty.call(row, 'passageLocator')) {
    hit.passageLocator = row.passageLocator ?? null;
  } else if (Object.prototype.hasOwnProperty.call(row, 'provenanceLocator')) {
    hit.passageLocator = row.provenanceLocator ?? null;
  }
  if (Array.isArray(row.subjectIds)) hit.subjectIds = row.subjectIds;
  if (Array.isArray(row.objectIds)) hit.objectIds = row.objectIds;
  if (Array.isArray(row.enforcesIds) && row.enforcesIds.length > 0) hit.enforcesIds = row.enforcesIds;
  if (Array.isArray(row.products) && row.products.length > 0) hit.products = row.products;
  return hit;
};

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
    hits.push(
      verbose
        ? {
            root: res.root,
            layer: res.layer,
            id: row.kbId ?? row.aoId ?? row.path ?? row.ref?.notePath ?? '',
            title: row.name ?? row.headline ?? row.title ?? row.statement ?? row.kbId ?? row.aoId ?? '',
            path: row.notePath ?? row.path ?? row.ref?.notePath ?? null,
            record: row,
          }
        : projectCompactHit(res, row),
    );
  }
}

if (clientRedactionIncomplete) {
  if (!coverage.source) {
    coverage.source = {
      status: clientSourceLookup?.error ? 'error' : 'truncated',
      count: clientSourceLookup?.items?.length ?? 0,
      truncated: true,
      ...(clientSourceLookup?.error ? { error: clientSourceLookup.error } : {}),
    };
  } else {
    coverage.source.truncated = true;
    if (clientSourceLookup?.error && !coverage.source.error) {
      coverage.source.error = clientSourceLookup.error;
    }
  }
  if (!truncatedRoots.includes('source')) truncatedRoots.push('source');
}

// One-shot Markdown body hydration for top N Markdown hits when `rzm.files` is available.
// Defaults to `false` (0) in client audience so raw Markdown bodies cannot leak restricted
// references unless explicitly requested (and scrubbed when enabled). Suppressed completely
// when client source lookup is incomplete or raw links could cross the selected products.
const includeBodyArg = args.includeBody;
const bodyLimit =
  scopedClient || clientRedactionIncomplete || includeBodyArg === false || includeBodyArg === 0
    ? 0
    : typeof includeBodyArg === 'number' && Number.isFinite(includeBodyArg) && includeBodyArg > 0
      ? Math.min(Math.floor(includeBodyArg), 20)
      : includeBodyArg === true
        ? 6
        : audience === 'client'
          ? 0
          : 6;

const escapeRegExp = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const scrubBodyForClient = (text, restrictedSet) => {
  if (!text || !restrictedSet || restrictedSet.size === 0) return text;
  const lowerSet = new Set();
  for (const id of restrictedSet) {
    if (typeof id === 'string' && id.trim()) lowerSet.add(id.trim().toLowerCase());
  }
  let out = text.replace(/\[\[([^\]]+)\]\]/g, (match, inner) => {
    const target = String(inner).split('|')[0].split('#')[0].trim();
    if (!target) return match;
    const norm = target.replace(/\\/g, '/').replace(/^\.\//, '').replace(/^\/+/, '');
    const noExt = norm.replace(/\.md$/i, '');
    const stem = noExt.split('/').pop()?.trim() ?? '';
    if (
      restrictedSet.has(target) ||
      restrictedSet.has(norm) ||
      restrictedSet.has(noExt) ||
      (stem && restrictedSet.has(stem)) ||
      lowerSet.has(target.toLowerCase()) ||
      lowerSet.has(norm.toLowerCase()) ||
      lowerSet.has(noExt.toLowerCase()) ||
      (stem && lowerSet.has(stem.toLowerCase()))
    ) {
      return '[redacted]';
    }
    return match;
  });
  const tokens = [...restrictedSet]
    .filter((t) => typeof t === 'string' && t.trim().length >= 2)
    .map((t) => t.trim())
    .sort((a, b) => b.length - a.length);
  for (const tok of tokens) {
    const re = new RegExp(`(?<![A-Za-z0-9_-])${escapeRegExp(tok)}(?![A-Za-z0-9_-])`, 'gi');
    out = out.replace(re, '[redacted]');
  }
  return out;
};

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
        const rawContent = audience === 'client'
          ? scrubBodyForClient(entry.content, clientRestrictedIds)
          : entry.content;
        const ex = readLib.bodyExcerpt(rawContent, 700);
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
  scope: { ...scope, selectedProduct, selectedProducts, kbProducts, coverage: covered },
  projectGraphTypes,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
  ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
  coverage,
  totalHits: hits.length,
  byRootCounts,
  hits,
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 14000 });
