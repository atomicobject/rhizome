// Counts one typed AO KB root by the fields you name, inside the AO call's product scope,
// with complete paging. With AO's claim rows (kb_query.py search --type assertion --history
// --json --limit 0 > file), each count splits into current, history, and unknown by AO's
// own `current` value. A thin pager and counter: it judges nothing. Pass a concrete type or its
// root; a model kind's interface (`AOKBModel_flow`) has no root, and the script names the types that do.
// rzm agent code execute --session-id <id> --input '{"type":"Assertion","groupBy":["kind","confidence"],"aoProducts":null,"aoClaimsFile":"/tmp/ao-claims.json"}' < .rhizome/modules/ao-kb/scripts/reads/inventory.js
const args = input?.input ?? input ?? {};
const { groupBy = [], filters = [], aoClaimsFile, includeArchived = false } = args;
// A root name (`assertion`, `aOKBModel_flow_single`) names its type with the first letter raised.
const type = args.type ? args.type[0].toUpperCase() + args.type.slice(1) : args.type;
const aoProducts = args.aoProducts ?? null;
if (!type || !Array.isArray(groupBy)) {
  throw new Error('Pass --input \'{"type": "Assertion", "groupBy": ["kind"], "aoProducts": null}\'');
}
const { pathToFileURL } = await import('node:url');
const fs = await import('node:fs/promises');
const lib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/reads/lib/scope.mjs`).href);

const scope = await lib.projectionScope();
const covered = lib.coverage(scope, aoProducts);
if (covered.status === 'not covered') {
  return { refused: `Rhizome's projection does not cover ${covered.uncovered.join(', ')}; count through AO's reads.`, scope: { ...scope, coverage: covered } };
}

// Check the requested fields exist before querying, so a typo names the real fields.
const shape = await rzm.ontologyQuery({ query: `{ __type(name: ${JSON.stringify(type)}) { kind possibleTypes { name interfaces { name } } fields { name type { kind ofType { kind } } } } }` });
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
const productField = ['aoProductTags', 'products', 'v_products'].find(name => names.has(name)) ?? null;
const isModel = type.startsWith('AOKBModel_');

const root = type[0].toLowerCase() + type.slice(1);
const needsTags = isModel && scope.kind === 'shared' && aoProducts !== null;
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
const select = [...new Set([pathSelect, ...groupBy, productField, ...(needsTags ? [REF, `workspace { ${PARENT} }`] : [])].filter(Boolean))].join(' ');
const filterArg = filters.length ? `, filters: ${JSON.stringify(filters).replace(/"(field|op|value|values)":/g, '$1:').replace(/op:"(\w+)"/g, 'op:$1')}` : '';

const rows = [];
let offset = 0, page;
for (;;) {
  const r = await rzm.ontologyQuery({ query: `{ r: ${root}(first: 5000, offset: ${offset}${filterArg}) { ${select} } }` });
  if (!r.ok || r.payload?.errors?.length) return { error: r.payload?.errors ?? r.stderr, query: root };
  rows.push(...r.payload.data.r);
  page = r.payload.extensions?.typedRoots?.r;
  // Follow nextOffset: a full page can report unknown_page_bound with hasMore unset.
  if (page?.nextOffset == null || page.nextOffset <= offset) break;
  offset = page.nextOffset;
}

// A single-kind read usually does not include its containers. Load only the missing parents by
// their exact refs. The Node endpoint admits 200 refs per request.
const containers = new Map();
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
for (const row of rows) {
  const rowPath = row.path ?? row.ref?.notePath ?? row.notePath ?? '';
  const value = needsTags ? lib.modelProductTags(row, containers) : productField ? row[productField] : undefined;
  if (needsTags && value === undefined) { membershipUnknown++; continue; }
  const reaches = isModel
    ? lib.modelReaches(value, scope, aoProducts)
    : lib.reaches(lib.knowledgeProductTags(rowPath, value, scopeProducts), aoProducts, { missingIsShared: true });
  if (!reaches) { outOfScope++; continue; }
  if (!includeArchived && /(^|\/)_archived\//.test(rowPath)) { archived++; continue; }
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

const sorted = [...groups.values()].sort((a, b) => b.count - a.count);
return {
  type, root, groupBy,
  scope: { kind: scope.kind, aoProducts, coverage: covered, productField, ...(membershipUnknown ? { membershipUnknown } : {}) },
  coverage: page?.status ?? 'unknown',
  records: rows.length, counted, archived: includeArchived ? undefined : archived, outOfScope,
  missing,
  groups: sorted.slice(0, 200),
  groupsTruncated: sorted.length > 200 ? sorted.length : undefined,
  note: aoCurrent ? 'current/history/unknown come from AO rows; notInAoRows are archived, outside the AO --product scope, or unknown, never current.' : 'No aoClaimsFile: counts include superseded claims.',
};
