// Where Rhizome's AO KB projection stands for one task: its product scope against the
// scope the AO call uses, whether semantic search works, which model kinds exist, and
// (with counts) how many records each root holds. It makes no readiness claim; run
// .rhizome/modules/ao-kb/scripts/check.mjs for that.
// rzm agent code execute --session-id <id> --input '{"aoProducts": null}' < .rhizome/modules/ao-kb/scripts/reads/orient.js
const args = input?.input ?? input ?? {};
const aoProducts = args.aoProducts ?? null;
if (aoProducts !== null && !Array.isArray(aoProducts)) {
  throw new Error('Pass --input \'{"aoProducts": null}\' (account-wide) or \'{"aoProducts": ["<slug>"]}\'');
}
const { pathToFileURL } = await import('node:url');
const lib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/ao-kb/scripts/reads/lib/scope.mjs`).href);

const scope = await lib.projectionScope();
const covered = lib.coverage(scope, aoProducts);
const hints = await lib.aoEnvironmentHints(scope);

const query = async text => {
  const r = await rzm.ontologyQuery({ query: text });
  return { ok: r.ok && !r.payload?.errors?.length, data: r.payload?.data, errors: r.payload?.errors, typedRoots: r.payload?.extensions?.typedRoots, stderr: r.stderr };
};

// Knowledge roots answer, and the probe says whether semantic recall is available.
const [probe, semantic, kinds, graphTypes] = await Promise.all([
  query('{ assertion(first: 1) { path } }'),
  query('{ assertion(first: 1, semantic: ["orientation probe"]) { path } }'),
  query('{ __type(name: "AOKBModelRecord") { possibleTypes { name } } }'),
  query('{ __type(name: "KbGraphRecord") { possibleTypes { name } } }'),
]);

// Generated names escape punctuation as _<hex>_ (_2d_ is "-", _5f_ is "_").
const decode = s => s.replace(/_([0-9a-f]{2})_/g, (_, h) => String.fromCharCode(parseInt(h, 16)));
const modelKinds = {};
const modelRoots = [];
for (const { name } of kinds.data?.__type?.possibleTypes ?? []) {
  const m = name.match(/^AOKBModel_(.+)_([a-z]+)$/);
  if (!m) continue;
  const kind = decode(m[1]);
  (modelKinds[kind] ??= []).push(m[2]);
  // Keep the discovered root: the compiler escapes every non-alphanumeric character.
  modelRoots.push(name[0].toLowerCase() + name.slice(1));
}

const knowledgeRoots = [
  'assertion', 'source', 'concept', 'artifact', 'mapOfContent', 'submission', 'curationDocument', 'conflictRegistry', 'conflictEntry',
  'kbItem', 'kbClaim', 'kbRule', 'kbAttribute', 'kbTransition', 'kbCheck',
];
const knownRoots = new Set(knowledgeRoots);
const projectGraphTypes = [];
const projectGraphRoots = [];
for (const { name } of graphTypes.data?.__type?.possibleTypes ?? []) {
  const rootName = name[0].toLowerCase() + name.slice(1);
  if (knownRoots.has(rootName)) continue;
  knownRoots.add(rootName);
  projectGraphTypes.push(name);
  projectGraphRoots.push(rootName);
}

let totals;
if (args.counts) {
  const count = async root => {
    let n = 0, offset = 0, status;
    for (;;) {
      const r = await query(`{ r: ${root}(first: 5000, offset: ${offset}) { __typename } }`);
      if (!r.ok) return { error: r.errors?.[0]?.message ?? r.stderr };
      n += r.data.r.length;
      const page = r.typedRoots?.r;
      status = page?.status;
      // Follow nextOffset: a full page can report unknown_page_bound with hasMore unset.
      if (page?.nextOffset == null || page.nextOffset <= offset) break;
      offset = page.nextOffset;
    }
    return { total: n, coverage: status ?? 'unknown' };
  };
  const roots = [...knowledgeRoots, ...projectGraphRoots, ...modelRoots];
  // The code-mode client queues a bounded number of calls; count a few roots at a time.
  const results = [];
  for (let i = 0; i < roots.length; i += 6) results.push(...await Promise.all(roots.slice(i, i + 6).map(count)));
  totals = Object.fromEntries(roots.map((root, i) => [root, results[i]]));
}

const next = [];
if (!probe.ok) next.push('Knowledge roots did not answer: run check.mjs and follow references/failures-and-freshness.md.');
if (covered.status !== 'covered') next.push(`Answer ${covered.uncovered.join(', ')} through AO's own reads; Rhizome covers only ${scope.kind === 'marked-product' ? scope.products[0] : 'its admitted products'}.`);
if (!semantic.ok) next.push('Semantic recall is unavailable: use text: on the same root (every word, ranked by score, combines with filters) and label recall lexical.');
if (scope.mode !== 'native' && scope.schemaVersion !== null && scope.schemaVersion < 8) next.push("AO's kb_query.py refuses this schemaVersion, so claim status is unknown; AO's migration is the way forward.");

return {
  scope: { ...scope, aoProducts, coverage: covered, aoEnvironmentHints: hints },
  knowledgeRootsAnswer: probe.ok,
  semanticSearch: semantic.ok ? 'available' : { unavailable: semantic.errors?.[0]?.message ?? semantic.stderr },
  modelKinds,
  projectGraphTypes,
  modelRootRule: 'aOKBModel_<kind, every character outside [A-Za-z0-9] as _<hex>_>_<origin>',
  totals,
  next,
};
