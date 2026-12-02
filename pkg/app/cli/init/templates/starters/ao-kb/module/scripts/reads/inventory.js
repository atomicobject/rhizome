// Counts one typed AO KB root by the fields you name, inside the AO call's product scope,
// with complete paging. With AO's claim rows (kb_query.py search --type assertion --history
// --json --limit 0 > file), each count splits into current, history, and unknown by AO's
// own `current` value. A thin pager and counter: it judges nothing.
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
const shape = await rzm.ontologyQuery({ query: `{ __type(name: ${JSON.stringify(type)}) { fields { name type { kind ofType { kind } } } } }` });
const fields = shape.payload?.data?.__type?.fields;
if (!fields) return { error: `No type named ${type}. Run orient.js or rzm.ontologyQuerySchema to find it.` };
const names = new Set(fields.map(f => f.name));
const missingFields = groupBy.filter(f => !names.has(f));
if (missingFields.length) return { error: `Unknown fields on ${type}: ${missingFields.join(', ')}`, fields: [...names].filter(n => !/^(children|workspace|neighborhood|localGraph|ref|locator)/.test(n)).sort() };
const productField = names.has('products') ? 'products' : names.has('v_products') ? 'v_products' : null;
const isModel = type.startsWith('AOKBModel_');

const root = type[0].toLowerCase() + type.slice(1);
const select = [...new Set(['path', ...groupBy, productField].filter(Boolean))].join(' ');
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
let archived = 0, outOfScope = 0, counted = 0;
for (const row of rows) {
  const value = productField ? row[productField] : undefined;
  if (!(isModel ? lib.modelReaches(value, scope, aoProducts) : lib.reaches(value, aoProducts, { missingIsShared: true }))) { outOfScope++; continue; }
  if (!includeArchived && /(^|\/)_archived\//.test(row.path ?? '')) { archived++; continue; }
  counted++;
  // A list field counts the record once under each value; a missing value is its own group.
  let keys = [{}];
  for (const f of groupBy) {
    const v = row[f];
    const values = v == null || v === '' || (Array.isArray(v) && v.length === 0) ? [null] : Array.isArray(v) ? v : [v];
    if (values[0] === null) missing[f]++;
    keys = keys.flatMap(k => values.map(x => ({ ...k, [f]: x })));
  }
  const s = status(row.path);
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
  scope: { kind: scope.kind, aoProducts, coverage: covered, productField },
  coverage: page?.status ?? 'unknown',
  records: rows.length, counted, archived: includeArchived ? undefined : archived, outOfScope,
  missing,
  groups: sorted.slice(0, 200),
  groupsTruncated: sorted.length > 200 ? sorted.length : undefined,
  note: aoCurrent ? 'current/history/unknown come from AO rows; notInAoRows are archived, outside the AO --product scope, or unknown, never current.' : 'No aoClaimsFile: counts include superseded claims.',
};
