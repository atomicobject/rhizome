// How the product model's records connect: for each kind, which declared reference values
// resolve, which point at nothing, which name another product's record in a shared projection
// (out of scope), which records no other kind references (by source kind and field), and which
// records cite neither a claim nor a decision. Read-only; model edits go through AO's
// system-model workflow.
// rzm agent code execute --session-id <id> --input '{"kbProducts": null, "kinds": ["screen","flow"]}' < .rhizome/modules/kb/scripts/reads/model-links.js
// With "record": "<notePath>#<fragment>" it returns that record's links in and out instead.
const args = input?.input ?? input ?? {};
const kbProducts = args.kbProducts ?? args.products ?? args.aoProducts ?? null;
const wanted = args.kinds ?? null;
const cap = args.limit ?? 50;
const { pathToFileURL } = await import('node:url');
const lib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/scope.mjs`).href);

const scope = await lib.projectionScope();
const covered = lib.coverage(scope, kbProducts);
if (covered.status === 'not covered') {
  return { refused: `Rhizome's projection does not cover ${covered.uncovered.join(', ')}.`, scope: { ...scope, coverage: covered } };
}

// Generated names escape punctuation as _<hex>_ (_2d_ is "-", _5f_ is "_").
const decode = s => s.replace(/_([0-9a-f]{2})_/g, (_, h) => String.fromCharCode(parseInt(h, 16)));
const types = await rzm.ontologyQuery({ query: '{ __type(name: "AOKBModelRecord") { possibleTypes { name } } }' });
const concrete = (types.payload?.data?.__type?.possibleTypes ?? [])
  .map(t => ({ type: t.name, m: t.name.match(/^AOKBModel_(.+)_([a-z]+)$/) }))
  .filter(t => t.m)
  .map(t => ({ type: t.type, kind: decode(t.m[1]), origin: t.m[2], root: t.type[0].toLowerCase() + t.type.slice(1) }));
if (!concrete.length) return { error: 'No legacy compiled model types found; standalone kb vaults use model/**/*.yaml (kbItem/kbClaim/kbRule/kbAttribute/kbTransition/kbCheck) — use inquire.js or thin-ice.js instead.' };

const needsTags = scope.kind === 'shared' && kbProducts !== null;
const parent = needsTags ? 'parentRef { notePath fragment typeName }' : '';
const full = `ref { notePath fragment } workspace { ${parent} fields { name values links { value resolved ref { notePath fragment typeName } } } }`;
// Count incoming occurrences across kinds. Reverse edges alone can collapse duplicate
// links. Only the focus needs authored values unless scope depends on product tags.
let focus;
if (args.record) {
  const r = await rzm.ontologyQuery({ query: `{ node(ref: ${JSON.stringify(args.record)}) {
    __typename title ... on AOKBModelRecord { aoValue } ${full}
  } }` }).catch(() => null);
  const node = r?.payload?.data?.node;
  if (r?.ok && !r.payload.errors?.length && node?.ref && lib.modelRefKey(node.ref) === args.record &&
      concrete.some(t => t.type === node.__typename)) focus = node;
}
const select = focus
  ? `ref { notePath fragment } workspace { ${parent} fields { name ${needsTags ? 'values' : ''} links { resolved ref { notePath fragment typeName } } } }`
  : `title aoValue ${full}`;
const records = [];
const coverage = {};
const readType = async t => {
  let offset = 0;
  for (;;) {
    const r = await rzm.ontologyQuery({ query: `{ r: ${t.root}(first: 200, offset: ${offset}) { ${select} } }` }, { timeoutMs: 120000 });
    if (!r.ok || r.payload?.errors?.length) { coverage[t.type] = { error: r.payload?.errors?.[0]?.message ?? r.stderr }; return; }
    for (const rec of r.payload.data.r) {
      const detail = focus && t.type === focus.__typename && lib.modelRefKey(rec.ref) === args.record ? focus : rec;
      records.push({ ...detail, kind: t.kind, origin: t.origin });
    }
    const page = r.payload.extensions?.typedRoots?.r;
    coverage[t.type] = page?.status ?? 'unknown';
    if (page?.nextOffset == null || page.nextOffset <= offset) return;
    offset = page.nextOffset;
  }
};
for (let i = 0; i < concrete.length; i += 6) await Promise.all(concrete.slice(i, i + 6).map(readType));

const keyOf = lib.modelRefKey;
const fieldValues = (rec, name) => rec.workspace?.fields?.find(f => f.name === name)?.values ?? [];
const kindOfType = new Map(concrete.map(t => [t.type, t.kind]));

const loaded = new Map(records.map(r => [keyOf(r.ref), r]));
const tags = needsTags ? new Map(records.map(r => [keyOf(r.ref), lib.modelProductTags(r, loaded)])) : new Map();
const unknown = needsTags ? records.filter(r => tags.get(keyOf(r.ref)) === undefined).length : 0;
const scoped = records.filter(rec => lib.modelReaches(tags.get(keyOf(rec.ref)), scope, kbProducts));
const byKey = new Map(scoped.map(r => [keyOf(r.ref), r]));
// A shared projection loads every product's rows, so a link can resolve to a row outside the
// scope. It keeps its authored value but neither resolves nor counts as broken. A scoped read
// knows a model target's product only from its row; when that row was never read (its kind's
// read failed or stopped short, see `coverage`), the link names neither the target's path nor its type.
const placement = l => {
  if (!l.resolved || !l.ref || byKey.has(keyOf(l.ref))) return 'in';
  if (tags.get(keyOf(l.ref))) return 'outOfScope';
  return !needsTags || !l.ref.typeName?.startsWith('AOKBModel_') ? 'in' : 'membershipUnknown';
};

// Incoming references: target record -> set of "sourceKind.field".
const incoming = new Map();
for (const rec of scoped) {
  for (const f of rec.workspace?.fields ?? []) {
    for (const l of f.links ?? []) {
      if (!l.resolved || !l.ref?.typeName?.startsWith('AOKBModel_') || placement(l) !== 'in') continue;
      const k = keyOf(l.ref);
      if (args.record && k !== args.record) continue;
      const via = `${rec.kind}.${f.name}`;
      (incoming.get(k) ?? incoming.set(k, new Map()).get(k)).set(via, (incoming.get(k)?.get(via) ?? 0) + 1);
    }
  }
}

const label = rec => ({ record: keyOf(rec.ref), title: rec.title, id: rec.aoValue ?? undefined });

if (args.record) {
  const rec = byKey.get(args.record);
  if (!rec) {
    if (needsTags && loaded.has(args.record) && tags.get(args.record) === undefined) {
      return { record: args.record, found: 'unknown', reason: 'The containing model record could not be read to check product membership.', coverage };
    }
    // A miss proves absence only when every kind was read completely.
    const incomplete = Object.entries(coverage).filter(([, c]) => c !== 'complete').map(([type]) => type);
    return incomplete.length
      ? { record: args.record, found: 'unknown', reason: `Not found, but these kinds were not read completely: ${incomplete.join(', ')}.`, coverage }
      : { error: `No model record ${args.record} in scope.`, coverage };
  }
  return {
    ...label(rec), kind: rec.kind, origin: rec.origin,
    out: (rec.workspace?.fields ?? []).filter(f => f.links?.length).map(f => ({ field: f.name, links: f.links.map(l => placement(l) !== 'in' ? { value: l.value, [placement(l)]: true } : { value: l.value, resolved: l.resolved, to: l.ref ? keyOf(l.ref) : null, type: l.ref?.typeName }) })),
    in: Object.fromEntries(incoming.get(args.record) ?? []),
    decision: fieldValues(rec, 'v_decision'),
    coverage,
  };
}

// Which source kind and field can point at each target kind (from resolved links seen).
const pointsAt = new Map();
for (const rec of scoped) for (const f of rec.workspace?.fields ?? []) for (const l of f.links ?? []) {
  if (!l.resolved || !l.ref?.typeName?.startsWith('AOKBModel_') || placement(l) !== 'in') continue;
  const target = kindOfType.get(l.ref.typeName);
  (pointsAt.get(target) ?? pointsAt.set(target, new Set()).get(target)).add(`${rec.kind}.${f.name}`);
}

const kinds = [...new Set(scoped.map(r => r.kind))].filter(k => !wanted || wanted.includes(k)).sort();
const report = kinds.map(kind => {
  const recs = scoped.filter(r => r.kind === kind);
  const fields = {};
  const unresolved = [];
  let claimBacked = 0, decisionOnly = 0, positional = 0;
  const neither = [];
  for (const rec of recs) {
    if (!/^record:v1:/.test(rec.ref.fragment ?? '')) positional++;
    let claim = false;
    for (const f of rec.workspace?.fields ?? []) {
      for (const l of f.links ?? []) {
        const s = (fields[f.name] ??= { resolved: 0, unresolved: 0, outOfScope: 0, membershipUnknown: 0 });
        if (placement(l) !== 'in') s[placement(l)]++;
        else if (l.resolved) { s.resolved++; if (l.ref?.typeName === 'Assertion') claim = true; }
        else { s.unresolved++; unresolved.push({ ...label(rec), field: f.name, value: l.value }); }
      }
    }
    const decision = fieldValues(rec, 'v_decision').some(v => v);
    if (claim) claimBacked++;
    else if (decision) decisionOnly++;
    else neither.push(label(rec));
  }
  const notReferencedBy = {};
  for (const via of pointsAt.get(kind) ?? []) {
    const missingFrom = recs.filter(r => !incoming.get(keyOf(r.ref))?.has(via)).map(label);
    notReferencedBy[via] = { total: missingFrom.length, first: missingFrom.slice(0, cap) };
  }
  return {
    kind, origins: [...new Set(recs.map(r => r.origin))], records: recs.length,
    fields,
    unresolved: { total: unresolved.length, first: unresolved.slice(0, cap) },
    evidence: { claimBacked, decisionOnly, neither: { total: neither.length, first: neither.slice(0, cap) } },
    notReferencedBy,
    positional,
  };
});

return {
  scope: { kind: scope.kind, kbProducts, coverage: covered, rowsOutOfScope: records.length - scoped.length - unknown, ...(unknown ? { rowsMembershipUnknown: unknown } : {}) },
  coverage,
  kinds: report,
  note: 'Evidence buckets come from resolved links to Assertion records and the v_decision field; AO\'s own unmodelled and metamodel checks stay authoritative.',
};
