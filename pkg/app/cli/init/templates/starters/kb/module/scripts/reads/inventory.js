// Counts one typed KB root by the fields you name, inside the requested product scope,
// with complete paging. A thin pager and counter: it judges nothing.
// rzm agent code execute --session-id <id> --input '{"type":"Assertion","groupBy":["kind","confidence"],"kbProducts":null}' < .rhizome/modules/kb/scripts/reads/inventory.js
const args = input?.input ?? input ?? {};
const { groupBy = [], filters = [], aoClaimsFile, includeArchived = false } = args;
// A root name (`assertion`, `kbClaim`) names its type with the first letter raised.
const type = args.type ? args.type[0].toUpperCase() + args.type.slice(1) : args.type;
const kbProducts = args.kbProducts ?? args.products ?? args.aoProducts ?? null;
if (!type || !Array.isArray(groupBy)) {
  throw new Error('Pass --input \'{"type": "Assertion", "groupBy": ["kind"], "kbProducts": null}\'');
}
const { pathToFileURL } = await import('node:url');
const fs = await import('node:fs/promises');
const lib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/scope.mjs`).href);

const scope = await lib.projectionScope();
const covered = lib.coverage(scope, kbProducts);
if (covered.status === 'not covered') {
  return { refused: `Rhizome's projection does not cover ${covered.uncovered.join(', ')}.`, scope: { ...scope, coverage: covered } };
}

// Check the requested fields exist before querying, so a typo names the real fields.
const shape = await rzm.ontologyQuery({ query: `{ __type(name: ${JSON.stringify(type)}) { kind possibleTypes { name interfaces { name } } fields { name type { name kind ofType { name kind } } } } }` });
const typeMeta = shape.payload?.data?.__type;
const fields = typeMeta?.fields;
if (!fields) return { error: `No type named ${type}. Run orient.js or rzm.ontologyQuerySchema to find it.` };
const isInterface = typeMeta.kind === 'INTERFACE';
// This counter takes one concrete type. Model kinds' interfaces have no root, so name the
// concrete types instead of querying a root that does not exist.
if (isInterface && (type === 'AOKBModelRecord' || type.startsWith('AOKBModel_'))) {
  const types = (typeMeta.possibleTypes ?? []).map(t => t.name).sort();
  return { error: `${type} is an interface with no query root; count one of its types: ${types.join(', ') || '(none)'}.`, types };
}
const names = new Set(fields.map(f => f.name));
const missingFields = groupBy.filter(f => !names.has(f));
if (missingFields.length) return { error: `Unknown fields on ${type}: ${missingFields.join(', ')}`, fields: [...names].filter(n => !/^(children|workspace|neighborhood|localGraph|ref|locator)/.test(n)).sort() };
const productField = ['products', 'kbProductTags', 'aoProductTags', 'v_products'].find(name => names.has(name)) ?? null;
const isModel = type.startsWith('AOKBModel_');

const root = type[0].toLowerCase() + type.slice(1);
const needsTags = isModel && scope.kind === 'shared' && kbProducts !== null;
const REF = 'ref { notePath fragment }';
const PARENT = 'parentRef { notePath fragment typeName }';
const possibleTypes = typeMeta.possibleTypes ?? [];
const isNoteInterface = isInterface && (
  (possibleTypes.length > 0 && possibleTypes.every(t => t.interfaces?.some(i => i.name === 'NoteNode'))) ||
  type === 'KbEvidence'
);
const pathSelect = names.has('path')
  ? 'path'
  : isInterface
    ? (isNoteInterface ? '... on NoteNode { path }' : '... on Node { ref { notePath } }')
    : (needsTags ? null : 'ref { notePath }');
// An account-wide count admits every record, so it never reads the product tags.
const select = [...new Set([pathSelect, ...groupBy, kbProducts === null ? null : productField, ...(needsTags ? [REF, `workspace { ${PARENT} }`] : [])].filter(Boolean))].join(' ');
const filterArg = filters.length ? `, filters: ${JSON.stringify(filters).replace(/"(field|op|value|values)":/g, '$1:').replace(/op:"(\w+)"/g, 'op:$1')}` : '';

// groupCounts preserves scalar String groups. Lists can have repeated values, and a
// product, archive, or AO history decision can need the path of each matching row.
async function indexedCounts() {
  if (kbProducts !== null || aoClaimsFile || isInterface || isModel || !names.has('path') || filters.length) return;
  for (const key of groupBy) {
    const field = fields.find(f => f.name === key)?.type;
    const scalar = field?.kind === 'NON_NULL' ? field.ofType : field;
    if (scalar?.kind !== 'SCALAR' || scalar.name !== 'String') return;
  }
  const by = groupBy.map(key => `{field: ${JSON.stringify(key)}}`).join(', ');
  const archive = includeArchived ? '' :
    `archive: ${root}(first: 1, filters: [{field: "path", op: contains, value: "_archived/"}]) { path }`;
  const response = await rzm.ontologyQuery({ query: `{
    ${archive}
    counts: groupCounts(type: ${JSON.stringify(type)}, by: [${by}], first: 200) { total truncated groups { values count } }
  }` }).catch(() => null);
  const { data, extensions, errors } = response?.payload ?? {};
  if (!response?.ok || errors?.length || !data?.counts || data.counts.truncated !== false) return;
  if (!includeArchived && (data.archive?.length !== 0 || extensions?.typedRoots?.archive?.status !== 'complete')) return;
  const { total, groups } = data.counts;
  if (!Array.isArray(groups) || groups.reduce((n, g) => n + g.count, 0) !== total) return;
  // The pager breaks ties by first encounter, whereas groupCounts breaks them by value.
  if (new Set(groups.map(g => g.count)).size !== groups.length) return;
  const missing = Object.fromEntries(groupBy.map(f => [f, 0]));
  const counts = groups.map(({ values, count }) => {
    const key = {};
    for (const [i, field] of groupBy.entries()) {
      key[field] = values[i][0] || null;
      if (key[field] === null) missing[field] += count;
    }
    return { key, count };
  });
  return {
    type, root, groupBy,
    scope: { kind: scope.kind, kbProducts, coverage: covered, productField },
    coverage: 'complete', records: total, counted: total, archived: includeArchived ? undefined : 0,
    outOfScope: 0, missing, groups: counts, note: 'No aoClaimsFile: counts include superseded claims.',
  };
}
const indexed = await indexedCounts();
if (indexed) return indexed;

const containers = new Map();
let aoCurrent = null;
if (aoClaimsFile) {
  const aoRows = JSON.parse(await fs.readFile(aoClaimsFile, 'utf8'));
  aoCurrent = new Map(aoRows.map(r => [r.path, r.current]));
}
const status = path => {
  if (!aoCurrent) return null;
  if (!aoCurrent.has(path)) return 'notInAoRows';
  const c = aoCurrent.get(path);
  return c === true ? 'current' : c === false ? 'history' : 'unknown';
};

const groups = new Map();
const missing = Object.fromEntries(groupBy.map(f => [f, 0]));
let archived = 0, outOfScope = 0, counted = 0, membershipUnknown = 0;
const scopeProducts = scope.registeredProducts?.length ? scope.registeredProducts : scope.products;
function countRow(row) {
  const rowPath = row.path ?? row.ref?.notePath ?? row.notePath ?? '';
  const value = needsTags ? lib.modelProductTags(row, containers) : productField ? row[productField] : undefined;
  if (needsTags && value === undefined) { membershipUnknown++; return; }
  const reaches = isModel
    ? lib.modelReaches(value, scope, kbProducts)
    : lib.reaches(lib.knowledgeProductTags(rowPath, value, scopeProducts), kbProducts, { missingIsShared: true });
  if (!reaches) { outOfScope++; return; }
  if (!includeArchived && /(^|\/)_archived\//.test(rowPath)) { archived++; return; }
  counted++;
  // A list field counts the record once under each value; a missing value is its own group.
  let keys = [{}];
  for (const f of groupBy) {
    const v = row[f];
    const values = v == null || v === '' || (Array.isArray(v) && v.length === 0) ? [null] : Array.isArray(v) ? v : [v];
    if (values[0] === null) missing[f]++;
    keys = keys.flatMap(k => values.map(x => ({ ...k, [f]: x })));
  }
  const s = status(rowPath);
  for (const k of keys) {
    const id = JSON.stringify(k);
    const g = groups.get(id) ?? { key: k, count: 0, ...(aoCurrent ? { current: 0, history: 0, unknown: 0, notInAoRows: 0 } : {}) };
    g.count++;
    if (s) g[s]++;
    groups.set(id, g);
  }
}

const rows = [];
let records = 0;
let offset = 0, page;
for (;;) {
  const r = await rzm.ontologyQuery({ query: `{ r: ${root}(first: ${needsTags ? 200 : 1000}, offset: ${offset}${filterArg}) { ${select} } }` });
  if (!r.ok || r.payload?.errors?.length) return { error: r.payload?.errors ?? r.stderr, query: root };
  const batch = r.payload.data.r;
  records += batch.length;
  if (needsTags) rows.push(...batch);
  else batch.forEach(countRow);
  page = r.payload.extensions?.typedRoots?.r;
  // Follow nextOffset: a full page can report unknown_page_bound with hasMore unset.
  if (page?.nextOffset == null || page.nextOffset <= offset) break;
  offset = page.nextOffset;
}

// A single-kind read usually does not include its containers. Load only the missing parents by
// their exact refs. The Node endpoint admits 200 refs per request.
if (needsTags) {
  for (const row of rows) containers.set(lib.modelRefKey(row.ref), row);
  const attempted = new Set(containers.keys());
  let layer = rows;
  while (layer.length) {
    const missing = [...new Set(layer.map(lib.modelParent).filter(ref => ref && !attempted.has(ref)))];
    layer = [];
    for (let i = 0; i < missing.length; i += 200) {
      const refs = missing.slice(i, i + 200);
      refs.forEach(ref => attempted.add(ref));
      const r = await rzm.ontologyQuery({ query: `{ nodes(refs: ${JSON.stringify(refs)}, first: ${refs.length}) { items { node { ${REF} workspace { ${PARENT} fields { name values } } } } } }` });
      if (!r.ok || r.payload?.errors?.length) return { error: r.payload?.errors ?? r.stderr, query: 'nodes' };
      for (const item of r.payload.data.nodes.items) {
        if (!item.node) continue;
        containers.set(lib.modelRefKey(item.node.ref), item.node);
        layer.push(item.node);
      }
    }
  }
}

rows.forEach(countRow);
const sorted = [...groups.values()].sort((a, b) => b.count - a.count);
return {
  type, root, groupBy,
  scope: { kind: scope.kind, kbProducts, coverage: covered, productField, ...(membershipUnknown ? { membershipUnknown } : {}) },
  coverage: page?.status ?? 'unknown',
  records, counted, archived: includeArchived ? undefined : archived, outOfScope,
  missing,
  groups: sorted.slice(0, 200),
  groupsTruncated: sorted.length > 200 ? sorted.length : undefined,
  note: aoCurrent ? 'current/history/unknown come from AO rows; notInAoRows are archived, outside the AO --product scope, or unknown, never current.' : 'No aoClaimsFile: counts include superseded claims.',
};
