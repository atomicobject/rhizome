// Shared bounded-payload, pagination, and Markdown excerpt helpers for KB code-mode reads.

export function serializedByteLength(value) {
  return Buffer.byteLength(JSON.stringify(value), 'utf8');
}

export function stripFrontmatter(text) {
  return String(text ?? '')
    .replace(/^\uFEFF/, '')
    .replace(/\r\n?/g, '\n')
    .replace(/^---\n(?:[\s\S]*?\n)?---(?:\n|$)/, '')
    .replace(/^(?:[ \t]*\n)+/, '');
}

export function bodyExcerpt(text, maxChars = 700) {
  const cleaned = stripFrontmatter(text)
    .replace(/\n{3,}/g, '\n\n')
    .trim();
  if (!cleaned) return '';
  if (cleaned.length <= maxChars) return cleaned;
  const slice = cleaned.slice(0, Math.max(0, maxChars - 1)).trimEnd();
  return `${slice}…`;
}

/**
 * Paginates a typed GraphQL root via `nextOffset`, marking `unknown_candidate_bound`
 * and unresolved full pages as truncated.
 */
export async function paginateRoot(rzm, root, selection, { pageSize = 500, maxPages = 20, filterArg = '' } = {}) {
  const rawPageSize = Number(pageSize);
  const rawMaxPages = Number(maxPages);
  const safePageSize = Number.isFinite(rawPageSize) ? Math.floor(rawPageSize) : 0;
  const safeMaxPages = Number.isFinite(rawMaxPages) ? Math.floor(rawMaxPages) : 0;
  if (safePageSize < 1 || safeMaxPages < 1) {
    return { root, rows: [], status: 'error', truncated: true, error: 'invalid pagination limit' };
  }
  const rows = [];
  let offset = 0;
  let status = 'complete';
  let truncated = false;
  let error = null;

  for (let page = 0; page < safeMaxPages; page++) {
    const queryArgs = `first: ${safePageSize}, offset: ${offset}${filterArg ? `, ${filterArg}` : ''}`;
    let r;
    try {
      r = await rzm.ontologyQuery({ query: `{ r: ${root}(${queryArgs}) { ${selection} } }` });
    } catch (err) {
      error = err instanceof Error ? err.message : String(err ?? 'query failed');
      status = 'error';
      truncated = true;
      break;
    }
    if (!r?.ok || r.payload?.errors?.length) {
      error = r?.payload?.errors?.[0]?.message ?? r?.stderr ?? 'query failed';
      status = 'error';
      truncated = true;
      break;
    }
    const batch = r.payload?.data?.r ?? [];
    rows.push(...batch);
    const meta = r.payload?.extensions?.typedRoots?.r;
    status = meta?.status ?? (batch.length < safePageSize ? 'complete' : 'unknown');
    if (meta?.status === 'unknown_candidate_bound' || meta?.status === 'truncated' || meta?.truncated === true) {
      truncated = true;
    }
    if (meta?.nextOffset != null && meta.nextOffset > offset) {
      offset = meta.nextOffset;
      if (page === safeMaxPages - 1) truncated = true;
      continue;
    }
    if (
      meta?.hasMore === true ||
      meta?.hasNextPage === true ||
      (meta?.status && meta.status !== 'complete' && batch.length >= safePageSize)
    ) {
      truncated = true;
    }
    break;
  }

  return { root, rows, status, truncated, error };
}

// The engine's answers when the vault has no note embedding provider. They fail every root
// alike, unlike a root that rejects `semantic:` or a provider call that fails once.
const SEMANTIC_UNAVAILABLE_RE = /embeddings not enabled|semantic search is unavailable|no (?:note )?embedding provider available/i;

/** Whether a semantic query failed because the vault has no embedding provider at all. */
export function isSemanticUnavailable(message) {
  return SEMANTIC_UNAVAILABLE_RE.test(String(message ?? ''));
}

/** What a read says instead of that engine message. It is a setting, not a failure. */
export const WORDS_ONLY = 'meaning search is off here, so results match words only';

const SOURCE_ROOT_MISSING_RE =
  /(?:cannot query field\s+(?:["']source["']|source\b)\s+on\s+type\s+(?:["']query["']|query\b)|unknown\s+(?:root|query\s+field)\s+(?:["']source["']|source\b))/i;

/**
 * Classifies a paginated `source` root result for fail-closed client redaction.
 * Only an absent `source` root in schema or a complete, non-truncated, error-free read
 * counts as `complete: true`.
 */
export function classifyClientSourceLookup(res) {
  if (!res || typeof res !== 'object') {
    return {
      items: [],
      complete: false,
      truncated: true,
      error: 'source lookup missing',
      schemaMissing: false,
    };
  }
  const errMsg = typeof res.error === 'string' && res.error.trim() ? res.error.trim() : null;
  if (errMsg && SOURCE_ROOT_MISSING_RE.test(errMsg)) {
    return {
      items: [],
      complete: true,
      truncated: false,
      error: null,
      schemaMissing: true,
    };
  }
  const items = Array.isArray(res.rows) ? res.rows : Array.isArray(res.items) ? res.items : [];
  const truncated = Boolean(res.truncated || errMsg);
  const complete = !errMsg && !truncated;
  return {
    items,
    complete,
    truncated,
    error: errMsg,
    schemaMissing: false,
  };
}

/**
 * Paginates the `source` root for client-audience sensitivity lookup and reports
 * whether the lookup was complete so callers can fail closed if truncated or errored.
 */
export async function fetchClientSources(
  rzm,
  {
    selection = 'kbId path sensitivity products',
    includeUnclassified = false,
    pageSize = 200,
    maxPages = 50,
  } = {},
) {
  // Missing sensitivity cannot be restricted. Keep the policy and normalization in modeling-core.
  const res = await paginateRoot(rzm, 'source', selection, {
    pageSize, maxPages, filterArg: includeUnclassified ? '' : 'filters: [{field: "sensitivity", op: exists}]',
  });
  return classifyClientSourceLookup(res);
}

/**
 * Discovers Tier 2 project-local KbGraphRecord types and inspects whether they declare
 * `sensitivity` or `products` (defaulting to selecting `sensitivity` when introspection omits `fields`).
 */
export async function discoverProjectGraphTypes(rzm, builtinTypes) {
  const r = await rzm.ontologyQuery({
    query: '{ __type(name: "KbGraphRecord") { possibleTypes { name fields { name } } } }',
  });
  const types = [];
  const specs = [];
  for (const entry of r.payload?.data?.__type?.possibleTypes ?? []) {
    const name = entry?.name;
    if (!name || builtinTypes.has(name)) continue;
    types.push(name);
    const root = name[0].toLowerCase() + name.slice(1);
    const fieldNames = Array.isArray(entry.fields)
      ? new Set(entry.fields.map((f) => f?.name).filter(Boolean))
      : null;
    const hasSensitivity = !fieldNames || fieldNames.has('sensitivity');
    const fields = ['__typename', 'kbId', 'title'];
    if (hasSensitivity) fields.push('sensitivity');
    if (fieldNames?.has('products')) fields.push('products');
    fields.push('ref { ref notePath }');
    specs.push({ name, root, hasSensitivity, selection: fields.join(' ') });
  }
  return { projectGraphTypes: types, projectGraphSpecs: specs };
}

const TRIM_STRING_KEYS = new Set(['bodyExcerpt', 'abstract', 'statement', 'summary', 'condition', 'action', 'effect', 'guard', 'message']);
const DROP_EMBEDDED_KEYS = new Set(['item', 'record', 'rule', 'transition']);

function trimStringsInPlace(node, maxLen, dropBodyExcerpt) {
  if (!node || typeof node !== 'object') return;
  if (Array.isArray(node)) {
    for (const el of node) trimStringsInPlace(el, maxLen, dropBodyExcerpt);
    return;
  }
  for (const [k, v] of Object.entries(node)) {
    if (dropBodyExcerpt && k === 'bodyExcerpt') {
      delete node[k];
      continue;
    }
    if (typeof v === 'string' && TRIM_STRING_KEYS.has(k) && v.length > maxLen) {
      node[k] = `${v.slice(0, Math.max(0, maxLen - 1)).trimEnd()}…`;
    } else if (v && typeof v === 'object') {
      trimStringsInPlace(v, maxLen, dropBodyExcerpt);
    }
  }
}

function stripEmbeddedRecordsInPlace(node) {
  if (!node || typeof node !== 'object') return;
  if (Array.isArray(node)) {
    for (const el of node) stripEmbeddedRecordsInPlace(el);
    return;
  }
  for (const [k, v] of Object.entries(node)) {
    if (DROP_EMBEDDED_KEYS.has(k) && v && typeof v === 'object' && !Array.isArray(v)) {
      // Preserve ID/title/kind/status/path if parent lacks them, drop bulky embedded object.
      const keep = {};
      for (const f of ['kbId', 'aoId', 'id', 'kind', 'ruleKind', 'checkKind', 'name', 'title', 'headline', 'status', 'severity', 'notePath', 'path']) {
        if (v[f] !== undefined && v[f] !== null) keep[f] = v[f];
      }
      node[k] = keep;
    } else if (v && typeof v === 'object') {
      stripEmbeddedRecordsInPlace(v);
    }
  }
}

function collectTrimmableArrays(root) {
  const targets = [];
  const skipKeys = new Set(['byteBudget', 'truncatedRoots', 'projectGraphTypes', 'activeSurfaces', 'products', 'registeredProducts', 'markedProductRoots', 'kbProducts', 'aoProducts', 'selectedProducts']);
  const visit = (obj, path) => {
    if (!obj || typeof obj !== 'object') return;
    if (Array.isArray(obj)) return;
    for (const [k, v] of Object.entries(obj)) {
      if (skipKeys.has(k)) continue;
      const nextPath = path ? `${path}.${k}` : k;
      if (Array.isArray(v)) {
        if (v.length > 0) targets.push({ parent: obj, key: k, path: nextPath, arr: v });
      } else if (v && typeof v === 'object') {
        visit(v, nextPath);
      }
    }
  };
  visit(root, '');
  return targets;
}

function syncJudgePacketTruncation(root, trimmedArrays, packetContentModified = false) {
  const pkt =
    root?.judgePacket && typeof root.judgePacket === 'object'
      ? root.judgePacket
      : root?.meta?.bounds && root?.epistemicContract
        ? root
        : null;
  if (!pkt || !pkt.meta || typeof pkt.meta !== 'object') return;
  const prefix = pkt === root ? '' : 'judgePacket.';
  const bounds = pkt.meta.bounds && typeof pkt.meta.bounds === 'object' ? pkt.meta.bounds : null;
  const syncBound = (key, arr) => {
    if (!bounds || !bounds[key] || !Array.isArray(arr)) return;
    const total = Number.isFinite(Number(bounds[key].total)) ? Number(bounds[key].total) : arr.length;
    bounds[key].included = arr.length;
    bounds[key].truncated = arr.length < total;
  };
  syncBound('findings', pkt.deterministicAudit?.findings);
  syncBound('items', pkt.authoredSummary?.items);
  syncBound('claims', pkt.authoredSummary?.claims);
  syncBound('rules', pkt.authoredSummary?.rules);
  syncBound('checks', pkt.authoredSummary?.checks);
  syncBound('hypothesisGroups', pkt.coverageSummary?.hypothesisGroups);

  const anyPacketArrayTrimmed = Object.keys(trimmedArrays).some((p) =>
    prefix ? p.startsWith(prefix) : true,
  );
  const anyBoundTruncated = bounds ? Object.values(bounds).some((b) => Boolean(b?.truncated)) : false;
  if (packetContentModified || anyPacketArrayTrimmed || anyBoundTruncated) {
    pkt.meta.packetTruncated = true;
    if (pkt.epistemicContract && typeof pkt.epistemicContract === 'object') {
      pkt.epistemicContract.discloseTruncation = true;
    }
  }
}

function getJudgePacket(root) {
  if (root?.judgePacket && typeof root.judgePacket === 'object') return root.judgePacket;
  if (root?.meta?.bounds && root?.epistemicContract) return root;
  return null;
}

function judgePacketContentSignature(pkt) {
  if (!pkt) return null;
  return JSON.stringify({
    deterministicAudit: pkt.deterministicAudit,
    coverageSummary: pkt.coverageSummary,
    authoredSummary: pkt.authoredSummary,
  });
}

function syncFinalBytes(obj) {
  let prev = -1;
  obj.byteBudget.finalBytes = 0;
  for (let i = 0; i < 6; i++) {
    const len = serializedByteLength(obj);
    if (len === prev) return len;
    obj.byteBudget.finalBytes = len;
    prev = len;
  }
  return serializedByteLength(obj);
}

/**
 * Soft serialized byte-budget guard. Preserves counts, IDs, scope, and coverage while trimming
 * bulky excerpts, embedded raw records, and large arrays if serialized JSON exceeds `maxBytes`.
 * Always accounts for `outputTruncated`, `narrowingHint`, and `byteBudget` metadata in the
 * measured byte length so `byteBudget.finalBytes` matches the exact returned JSON byte length.
 */
export function enforceByteBudget(payload, { maxBytes = 60000, hint = null } = {}) {
  const budget = Number.isFinite(Number(maxBytes)) && Number(maxBytes) > 0 ? Math.floor(Number(maxBytes)) : 60000;
  const originalBytes = serializedByteLength(payload);
  if (originalBytes <= budget) return payload;

  const trimmed = structuredClone(payload);
  const originalPacketSig = judgePacketContentSignature(getJudgePacket(trimmed));
  const trimmedArrays = {};
  const narrowingHint =
    hint ??
    'Output exceeded byte budget and was trimmed. Narrow scope with roots, product/kbProducts, workflowId/behaviorId, severity/ruleKind, packetOnly: true, includeBody: false, or a smaller limit.';

  const updateMetadataAndMeasure = ({ includeHint = true, budgetBelowMinimum = false } = {}) => {
    const currentPacketSig = judgePacketContentSignature(getJudgePacket(trimmed));
    const packetContentModified = Boolean(originalPacketSig && currentPacketSig !== originalPacketSig);
    syncJudgePacketTruncation(trimmed, trimmedArrays, packetContentModified);
    trimmed.outputTruncated = true;
    if (includeHint) {
      trimmed.narrowingHint = narrowingHint;
    } else {
      delete trimmed.narrowingHint;
    }
    trimmed.byteBudget = {
      maxBytes: budget,
      originalBytes,
      finalBytes: 0,
      ...(budgetBelowMinimum ? { budgetBelowMinimum: true } : {}),
      ...(Object.keys(trimmedArrays).length > 0 ? { trimmedArrays } : {}),
    };
    return syncFinalBytes(trimmed);
  };

  // Stage 1: shorten bulky text fields, keeping counts & IDs intact.
  trimStringsInPlace(trimmed, 300, false);
  if (updateMetadataAndMeasure() > budget) {
    trimStringsInPlace(trimmed, 180, true);
  }

  // Stage 2: compact nested embedded record objects (`item`, `record`, `rule`, `transition`).
  if (updateMetadataAndMeasure() > budget) {
    stripEmbeddedRecordsInPlace(trimmed);
  }

  // Stage 3: iteratively trim largest non-metadata arrays while preserving totals.
  let guard = 0;
  while (updateMetadataAndMeasure() > budget && guard < 60) {
    guard++;
    const candidates = collectTrimmableArrays(trimmed)
      .map((c) => ({ ...c, bytes: serializedByteLength(c.arr) }))
      .filter((c) => c.arr.length > 0)
      .sort((a, b) => b.bytes - a.bytes);
    if (candidates.length === 0) break;
    const largest = candidates[0];
    const before = largest.arr.length;
    const nextLen = before > 1 ? Math.floor(before / 2) : 0;
    if (trimmedArrays[largest.path] === undefined) {
      trimmedArrays[largest.path] = { originalCount: before, keptCount: nextLen };
    } else {
      trimmedArrays[largest.path].keptCount = nextLen;
    }
    largest.parent[largest.key] = largest.arr.slice(0, nextLen);
  }

  // Stage 4: if still above budget after emptying trimmable arrays, drop optional narrowingHint
  // and mark budgetBelowMinimum if even the irreducible envelope exceeds maxBytes.
  if (updateMetadataAndMeasure({ includeHint: true }) > budget) {
    const withoutHintBytes = updateMetadataAndMeasure({ includeHint: false });
    if (withoutHintBytes > budget) {
      updateMetadataAndMeasure({ includeHint: false, budgetBelowMinimum: true });
    }
  }

  return trimmed;
}

// GraphQL errors that mean this rzm or this vault's schema predates the kb starter's reads.
// GroupClassInput is built into Rhizome itself, so only an older binary lacks it; a missing
// kb field can also mean the kb schema is not installed or indexed in this vault yet.
const BINARY_SKEW = /Unknown type "GroupClassInput"/;
const SCHEMA_SKEW = [/Cannot query field "neighborhood"/, /Cannot query field "products" on type "Area"/];
const UPGRADE = 'Check the version with rzm --version, then upgrade with rzm update, run through Rhizome Dev, or invoke the repository\'s pinned ./scripts/rzm or .rhizome/bin/<os>-<arch>/rzm instead of an older rzm on PATH.';

/** Adds remediation to a schema version-skew GraphQL error; other messages pass through unchanged. */
export function explainQueryError(message) {
  const text = String(message ?? 'query failed').trimEnd();
  const join = /[.!?]$/.test(text) ? ' ' : '. ';
  if (BINARY_SKEW.test(text)) {
    return `${text}${join}The rzm that ran this script is older than this repository's kb starter. ${UPGRADE}`;
  }
  if (SCHEMA_SKEW.some((pattern) => pattern.test(text))) {
    return `${text}${join}Either this vault's kb schema is not installed or indexed yet (run rzm init with the kb starter, then rzm index), or the rzm that ran this script is older than this repository's kb starter. ${UPGRADE}`;
  }
  return text;
}

/** The Error a code-mode read throws for a failed query; versionSkew marks an explained skew error. */
export function queryError(message) {
  const explained = explainQueryError(message);
  return Object.assign(new Error(explained), { versionSkew: explained !== String(message ?? 'query failed').trimEnd() });
}
