// Full-vault deterministic Thin-Ice audit & bounded Stage 2 JudgePacket builder.
// Paginates all 6 YAML RECORD roots + Markdown assertion & concept spine + discovered
// Tier 2 KbGraphRecord types, applies inSelectedProductScope, and runs modeling-core.mjs.
// rzm agent code execute --session-id <id> --input '{"focus":"checkout invariants"}' < .rhizome/modules/ao-kb/scripts/reads/thin-ice.js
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

const pageSize = Number.isFinite(Number(args.pageSize)) && Number(args.pageSize) > 0 ? Math.min(Number(args.pageSize), 5000) : 500;
const maxPages = Number.isFinite(Number(args.maxPages)) && Number(args.maxPages) > 0 ? Math.min(Number(args.maxPages), 50) : 20;

async function paginateRoot(root, selection) {
  const rows = [];
  let offset = 0;
  let status = 'complete';
  let truncated = false;
  let error = null;

  for (let page = 0; page < maxPages; page++) {
    const r = await rzm.ontologyQuery({ query: `{ r: ${root}(first: ${pageSize}, offset: ${offset}) { ${selection} } }` });
    if (!r.ok || r.payload?.errors?.length) {
      error = r.payload?.errors?.[0]?.message ?? r.stderr ?? 'query failed';
      status = 'error';
      truncated = true;
      break;
    }
    const batch = r.payload?.data?.r ?? [];
    rows.push(...batch);
    const meta = r.payload?.extensions?.typedRoots?.r;
    status = meta?.status ?? (batch.length < pageSize ? 'complete' : 'unknown');
    // Follow nextOffset: a full page can report unknown_page_bound with hasMore unset.
    if (meta?.nextOffset != null && meta.nextOffset > offset) {
      offset = meta.nextOffset;
      if (page === maxPages - 1) truncated = true;
      continue;
    }
    if (meta?.hasMore === true || (meta?.status && meta.status !== 'complete' && batch.length >= pageSize)) {
      truncated = true;
    }
    break;
  }

  return { root, rows, status, truncated, error };
}

// Discover Tier 2 KbGraphRecord project types.
const BUILTIN_GRAPH_TYPES = new Set(['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck']);
const graphTypeProbe = await rzm.ontologyQuery({ query: '{ __type(name: "KbGraphRecord") { possibleTypes { name } } }' });
const projectGraphTypes = [];
const projectGraphRoots = [];
for (const { name } of graphTypeProbe.payload?.data?.__type?.possibleTypes ?? []) {
  if (BUILTIN_GRAPH_TYPES.has(name)) continue;
  projectGraphTypes.push(name);
  projectGraphRoots.push(name[0].toLowerCase() + name.slice(1));
}

const ROOT_QUERIES = [
  [
    'kbItem',
    'aoId kind subkind name summary surfaceKind mode order status maturity horizon owner actor protocol direction authScheme autonomy humanGate canonicalKey lifecycleStates formalSpecRefs guidanceRefs codeRefs tags sensitivity products notePath ref { ref notePath } parentIds conceptIds handledByIds dependsOnIds enforcesIds governedByIds automatesIds carriesIds',
  ],
  [
    'kbClaim',
    'aoId kind subkind headline statement predicate status confidence attestation severity priority horizon optionGroup decidedOn deciders reopeningCondition observed expected codeRefs sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash provenanceSpeaker provenanceSpeakerRole subjectIds objectIds evidenceIds',
  ],
  [
    'kbRule',
    'aoId ruleKind title rulebook category severity condition action exception confirmationStatus appliesToSurfaceKinds sourceField targetField codeRefs sensitivity products notePath ref { ref notePath } appliesToIds sourceSystemIds targetSystemIds',
  ],
  [
    'kbAttribute',
    'aoId name summary dataType cardinality keyRole nullable sensitivity sourceSystems sourceColumns products notePath ref { ref notePath } ownerIds referencesEntityIds',
  ],
  [
    'kbTransition',
    'aoId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
  ],
  [
    'kbCheck',
    'aoId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef codeRefs sensitivity products notePath ref { ref notePath } subjectIds verifiesIds evidenceIds',
  ],
  [
    'assertion',
    'aoId headline abstract kind confidence attestation status priority horizon products path provenanceSource provenanceLocator provenanceQuoteHash ref { ref notePath }',
  ],
  [
    'concept',
    'aoId name headline abstract aliases tags products path ref { ref notePath }',
  ],
  ...projectGraphRoots.map((root) => [root, '__typename aoId title ref { ref notePath }']),
];

const fetched = [];
for (let i = 0; i < ROOT_QUERIES.length; i += 4) {
  fetched.push(
    ...(await Promise.all(ROOT_QUERIES.slice(i, i + 4).map(([root, sel]) => paginateRoot(root, sel)))),
  );
}

const byRoot = Object.fromEntries(fetched.map((f) => [f.root, f]));
const coverage = {};
const truncatedRoots = [];
for (const f of fetched) {
  coverage[f.root] = {
    status: f.status,
    count: f.rows.length,
    truncated: f.truncated,
    ...(f.error ? { error: f.error } : {}),
  };
  if (f.truncated) truncatedRoots.push(f.root);
}

const projectRecords = {};
for (const root of projectGraphRoots) {
  const rows = byRoot[root]?.rows ?? [];
  projectRecords[root] = rows.filter((row) =>
    modeling.inSelectedProductScope(row, selectedProduct, registeredProducts),
  );
}

const snapshot = {
  selectedProduct,
  registeredProducts,
  items: byRoot.kbItem?.rows ?? [],
  claims: byRoot.kbClaim?.rows ?? [],
  rules: byRoot.kbRule?.rows ?? [],
  attributes: byRoot.kbAttribute?.rows ?? [],
  transitions: byRoot.kbTransition?.rows ?? [],
  checks: byRoot.kbCheck?.rows ?? [],
  assertions: byRoot.assertion?.rows ?? [],
  concepts: byRoot.concept?.rows ?? [],
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
};

const report = modeling.buildThinIceReport(snapshot, {
  selectedProduct,
  registeredProducts,
});

const judgePacket = modeling.buildJudgePacket(snapshot, {
  selectedProduct,
  registeredProducts,
  thinIceReport: report,
  focus: args.focus ?? args.question ?? null,
});

return {
  report,
  judgePacket,
  projectGraphTypes,
  projectRecords,
  coverage,
  truncated: truncatedRoots.length > 0,
  truncatedRoots,
  scope: { ...scope, selectedProduct, aoProducts, coverage: covered },
};
