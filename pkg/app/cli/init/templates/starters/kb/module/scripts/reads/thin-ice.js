// Full-vault deterministic Thin-Ice audit & bounded Stage 2 JudgePacket builder.
// Paginates all 6 YAML RECORD roots + Markdown assertion, concept & source spine + discovered
// Tier 2 KbGraphRecord types, applies multi-product & client-audience scope, and runs modeling-core.mjs.
// rzm agent code execute --session-id <id> --input '{"focus":"checkout invariants"}' < .rhizome/modules/kb/scripts/reads/thin-ice.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const scopeLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/scope.mjs`).href);
const readLib = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/kb-read.mjs`).href);
const grounding = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/assertion-grounding.mjs`).href);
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

const pageSize = Number.isFinite(Number(args.pageSize)) && Number(args.pageSize) > 0 ? Math.min(Math.floor(Number(args.pageSize)), 5000) : 500;
const maxPages = Number.isFinite(Number(args.maxPages)) && Number(args.maxPages) > 0 ? Math.min(Math.floor(Number(args.maxPages)), 50) : 20;
const verbose = Boolean(args.verbose);
const packetOnly = Boolean(args.packetOnly);
const maxFindings = Number.isFinite(Number(args.maxFindings)) && Number(args.maxFindings) > 0 ? Math.floor(Number(args.maxFindings)) : 50;

// Discover Tier 2 KbGraphRecord project types.
const BUILTIN_GRAPH_TYPES = new Set(['KbItem', 'KbClaim', 'KbRule', 'KbAttribute', 'KbTransition', 'KbCheck']);
const { projectGraphTypes, projectGraphSpecs } = await readLib.discoverProjectGraphTypes(rzm, BUILTIN_GRAPH_TYPES);

const ROOT_QUERIES = [
  [
    'kbItem',
    'kbId kind subkind name summary surfaceKind mode order status maturity horizon owner actor protocol direction authScheme autonomy humanGate canonicalKey lifecycleStates formalSpecRefs guidanceRefs codeRefs tags sensitivity products notePath ref { ref notePath } parentIds conceptIds handledByIds dependsOnIds enforcesIds governedByIds automatesIds carriesIds',
  ],
  [
    'kbClaim',
    'kbId kind subkind headline statement predicate status confidence attestation severity priority horizon optionGroup decidedOn deciders reopeningCondition observed expected codeRefs sensitivity products notePath ref { ref notePath } provenanceSource passageLocator provenanceQuoteHash provenanceSpeaker provenanceSpeakerRole subjectIds objectIds evidenceIds',
  ],
  [
    'kbRule',
    'kbId ruleKind title rulebook category severity condition action exception confirmationStatus appliesToSurfaceKinds sourceField targetField codeRefs sensitivity products notePath ref { ref notePath } appliesToIds sourceSystemIds targetSystemIds',
  ],
  [
    'kbAttribute',
    'kbId name summary dataType cardinality keyRole nullable sensitivity sourceSystems sourceColumns products notePath ref { ref notePath } ownerIds referencesEntityIds',
  ],
  [
    'kbTransition',
    'kbId transitionKind name guard effect sensitivity products notePath ref { ref notePath } behaviorIds fromStateIds eventIds toStateIds emittedByIds handledByIds enforcesIds',
  ],
  [
    'kbCheck',
    'kbId checkKind title method graderKind metric targetBar observed score evalStatus latestRun verifiedCommit formalSpecRef codeRefs sensitivity products notePath ref { ref notePath } subjectIds verifiesIds evidenceIds',
  ],
  [
    'assertion',
    // Only the fields the audit reads. Sources and Connections sections are read below, for the
    // assertions that decide whether a design node is grounded.
    'kbId headline kind status sensitivity products path provenanceSource provenanceLocator provenanceQuoteHash supportsRows contradictsRows frontmatterSupports frontmatterRefines frontmatterContradicts concepts { kbId path } ref { ref notePath }',
  ],
  [
    'concept',
    'kbId name headline abstract aliases tags products path ref { ref notePath }',
  ],
  [
    'source',
    'kbId title path sensitivity products locatorScheme sourceKind',
  ],
  [
    'conflictRegistry',
    'path ref { ref notePath } groups { title entries { title fields { label value } assertions { kbId path } } }',
  ],
  ...projectGraphSpecs.map((spec) => [spec.root, spec.selection]),
];

const fetched = [];
for (let i = 0; i < ROOT_QUERIES.length; i += 4) {
  fetched.push(
    ...(await Promise.all(
      ROOT_QUERIES.slice(i, i + 4).map(([root, sel]) =>
        readLib.paginateRoot(rzm, root, sel, { pageSize, maxPages }),
      ),
    )),
  );
}

const byRoot = Object.fromEntries(fetched.map((f) => [f.root, f]));

const audience = modeling.normalizeAudience(args.audience);
const clientSourceLookup =
  audience === 'client' ? readLib.classifyClientSourceLookup(byRoot.source) : null;
const clientRedactionIncomplete = Boolean(clientSourceLookup && !clientSourceLookup.complete);
const projectRecords = {};
const extraRestrictedIds = new Set();
for (const spec of projectGraphSpecs) {
  const rows = byRoot[spec.root]?.rows ?? [];
  if (audience === 'client') {
    for (const row of rows) {
      if (modeling.isRecordRestricted(row)) {
        const recId = row.kbId ?? row.aoId;
        if (typeof recId === 'string' && recId.trim()) extraRestrictedIds.add(recId.trim());
      }
    }
  }
  projectRecords[spec.root] = rows.filter(
    (row) =>
      modeling.inSelectedProductScope(row, productScope, registeredProducts) &&
      (audience !== 'client' || !modeling.isRecordRestricted(row)),
  );
}

function flattenConflictRegistries(registries) {
  const conflicts = [];
  for (const reg of registries ?? []) {
    const notePath = reg?.path ?? reg?.ref?.notePath ?? '.kb/curation/_conflicts.md';
    for (const group of reg?.groups ?? []) {
      const groupLower = String(group?.title ?? '').toLowerCase();
      for (const entry of group?.entries ?? []) {
        const fields = {};
        for (const f of entry?.fields ?? []) {
          if (!f || typeof f.label !== 'string') continue;
          fields[f.label.trim().toLowerCase()] = String(f.value ?? '').trim();
        }
        const rawState = String(fields.state ?? fields.status ?? '').trim().toLowerCase();
        const status =
          rawState ||
          (groupLower.includes('settled') || groupLower.includes('resolved') ? 'resolved' : 'open');
        const impactText = String(fields['impact override'] ?? fields.impact ?? '').trim().toLowerCase();
        const severity =
          String(fields.severity ?? '').trim().toLowerCase() ||
          (impactText.includes('blocking') ? 'high' : 'medium');
        const blocking = impactText.includes('blocking') && !impactText.includes('non-blocking');
        const title = String(entry?.title ?? '').trim();
        const idMatch = /^(cf-[A-Za-z0-9_-]+)/.exec(title);
        const id = idMatch ? idMatch[1] : title;
        const claims = [];
        for (const a of entry?.assertions ?? []) {
          if (a?.kbId) claims.push(a.kbId);
          else if (a?.aoId) claims.push(a.aoId);
          else if (a?.path) claims.push(a.path);
        }
        conflicts.push({
          id,
          kbId: id,
          title,
          status,
          severity,
          blocking,
          claims,
          notePath,
          path: notePath,
          _type: 'ConflictEntry',
        });
      }
    }
  }
  return conflicts;
}

const records = {
  selectedProduct,
  selectedProducts,
  registeredProducts,
  items: byRoot.kbItem?.rows ?? [],
  claims: byRoot.kbClaim?.rows ?? [],
  rules: byRoot.kbRule?.rows ?? [],
  attributes: byRoot.kbAttribute?.rows ?? [],
  transitions: byRoot.kbTransition?.rows ?? [],
  checks: byRoot.kbCheck?.rows ?? [],
  assertions: byRoot.assertion?.rows ?? [],
  concepts: byRoot.concept?.rows ?? [],
  sources: byRoot.source?.rows ?? [],
  conflicts: flattenConflictRegistries(byRoot.conflictRegistry?.rows ?? []),
};
const filterForClient = (snapshot) =>
  audience === 'client'
    ? modeling.filterSnapshotForClient(snapshot, {
        selectedProduct,
        selectedProducts,
        registeredProducts,
        extraRestrictedIds,
        redactAllSources: clientRedactionIncomplete,
      })
    : null;

// The records the report builders see for a set of assertion rows: redacted for the audience, then
// scoped to the selected products the way buildThinIceReport scopes them.
const audited = (assertions) => {
  const snapshot = { ...records, assertions };
  return modeling.filterSnapshotByScope(filterForClient(snapshot)?.snapshot ?? snapshot);
};
const scanned = audited(records.assertions);
await grounding.readGroundingSections(rzm, {
  res: byRoot.assertion,
  items: scanned.items,
  claims: scanned.claims,
  view: (rows) => audited(rows).assertions,
});

// After the section read, which can leave the assertion root incomplete.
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
if (clientRedactionIncomplete && !truncatedRoots.includes('source')) {
  truncatedRoots.push('source');
}

const snapshot = {
  ...records,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
};
const clientFilter = filterForClient(snapshot);
const auditSnapshot = clientFilter ? clientFilter.snapshot : snapshot;

if (clientFilter) {
  for (const spec of projectGraphSpecs) {
    projectRecords[spec.root] = (projectRecords[spec.root] ?? []).map((row) => {
      const stripped = modeling.stripRestrictedReferences(row, clientFilter.restrictedIds);
      return clientRedactionIncomplete ? modeling.scrubAllSourceReferences(stripped) : stripped;
    });
  }
}

const report = modeling.buildThinIceReport(auditSnapshot, {
  selectedProduct,
  selectedProducts,
  registeredProducts,
  sourceOrderPreserved: false,
});

// Reuse the single filtered report in client mode (passing clientFilter proves auditSnapshot was filtered).
const judgePacket = modeling.buildJudgePacket(auditSnapshot, {
  selectedProduct,
  selectedProducts,
  registeredProducts,
  thinIceReport: report,
  clientFilter,
  focus: args.focus ?? args.question ?? null,
  audience,
  sourceOrderPreserved: false,
});

const scopeMeta = { ...scope, selectedProduct, selectedProducts, kbProducts, coverage: covered };

if (packetOnly) {
  return readLib.enforceByteBudget(
    {
      judgePacket,
      coverage,
      truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
      truncatedRoots,
      ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
      scope: scopeMeta,
    },
    { maxBytes: args.maxBytes || 60000 },
  );
}

const {
  workflows,
  behaviors,
  systemMap,
  invariantCoverage,
  hypothesisArena,
  logicalDataModel,
} = report.layers;

const layerSummary = {
  workflows: {
    workflowCount: workflows.workflows.length,
    unassignedStepCount: workflows.unassignedSteps.length,
    flagCount: workflows.flags.length,
  },
  behaviors: {
    behaviorCount: behaviors.behaviors.length,
    nodeCount: behaviors.nodes.length,
    edgeCount: behaviors.edges.length,
    proofCount: behaviors.proofs.length,
    flagCount: behaviors.flags.length,
  },
  systemMap: {
    componentCount: systemMap.components.length,
    contractCount: systemMap.contracts.length,
    surfaceKinds: Object.keys(systemMap.surfaceGroups),
    flagCount: systemMap.flags.length,
  },
  invariantCoverage: {
    ...invariantCoverage.summary,
    activeSurfaces: invariantCoverage.activeSurfaces,
    flagCount: invariantCoverage.flags.length,
  },
  hypothesisArena: {
    groupCount: hypothesisArena.groups.length,
    openTensionCount: hypothesisArena.groups.reduce((sum, g) => sum + g.openTensions.length, 0),
    decisionCount: hypothesisArena.groups.reduce((sum, g) => sum + g.decisions.length, 0),
    flagCount: hypothesisArena.flags.length,
  },
  logicalDataModel: {
    entityCount: logicalDataModel.entities.length,
    foreignKeyCount: logicalDataModel.foreignKeys.length,
    ambientLinkCount: logicalDataModel.ambientLinks.length,
    multiSystemMappingCount: logicalDataModel.multiSystemMappings.length,
    flagCount: logicalDataModel.flags.length,
  },
};

const summary = {
  status: report.status,
  totalFindings: report.counts.total,
  critical: report.counts.critical,
  high: report.counts.high,
  medium: report.counts.medium,
  low: report.counts.low,
};

const compactReport = {
  status: report.status,
  summary,
  truncated: report.truncated,
  truncatedRoots: report.truncatedRoots,
  selectedProduct: report.selectedProduct,
  selectedProducts: report.selectedProducts ?? null,
  counts: report.counts,
  countsByCode: report.counts.byCode,
  layerSummary,
  totalFindings: report.findings.length,
  findingsTruncated: report.findings.length > maxFindings,
  findings: report.findings.slice(0, maxFindings),
};

const payload = {
  report: verbose
    ? { ...report, summary, countsByCode: report.counts.byCode, layerSummary, totalFindings: report.findings.length, findingsTruncated: false }
    : compactReport,
  judgePacket,
  projectGraphTypes,
  projectRecords,
  coverage,
  truncated: truncatedRoots.length > 0 || clientRedactionIncomplete,
  truncatedRoots,
  ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
  scope: scopeMeta,
};

return readLib.enforceByteBudget(payload, { maxBytes: args.maxBytes || 60000 });
