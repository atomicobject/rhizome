import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import test from "node:test";

// Stub @rhizome/kit and @tanstack/react-query so Node can exercise the real outline.ts and
// vault/data.ts modules directly without a bundler.
const state = {
  graphql: async () => {
    throw new Error("graphql stub not configured");
  },
  coverage: new WeakMap(),
};

globalThis.__kbOutlineTestKit = state;

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier === "@rhizome/kit") return { url: "mock:rhizome-kit", shortCircuit: true };
    if (specifier === "@tanstack/react-query") return { url: "mock:react-query", shortCircuit: true };
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (url === "mock:rhizome-kit") {
      return {
        format: "module",
        shortCircuit: true,
        source: `
          export const graphql = (...args) => globalThis.__kbOutlineTestKit.graphql(...args);
          export const typedRootCoverage = (data) => globalThis.__kbOutlineTestKit.coverage.get(data);
        `,
      };
    }
    if (url === "mock:react-query") {
      return {
        format: "module",
        shortCircuit: true,
        source: `
          export const useQuery = (opts) => opts;
          export const useQueryClient = () => ({});
        `,
      };
    }
    return nextLoad(url, context);
  },
});

const { createSourceResolver, readClaimDots, readClaims, readOutline } = await import(
  "../../templates/starters/kb/module/views/knowledge/lib/outline.ts"
);
const { toVaultOutline } = await import(
  "../../templates/starters/kb/module/views/knowledge/vault/data.ts"
);

const emptyCounts = () => ({ total: 0, truncated: false, groups: [] });
const ga = (label, count, ...extra) => ({
  values: [label ? [label] : [], ...extra.map((v) => (v === null ? [] : [v]))],
  count,
});
const withCoverage = (data, cov) => {
  if (cov) state.coverage.set(data, cov);
  return data;
};

test("readOutline scopes Areas, Concepts, Sources, cited assertions, and areaVariables to selected product plus shared records (S1)", async () => {
  const seenVariables = [];
  state.graphql = async (q, vars) => {
    if (q.includes("concept(first:")) {
      return {
        area: [
          {
            path: "areas/shared.md",
            kbId: "area-shared",
            title: "Shared Area",
            parent: null,
            concepts: [{ path: "concepts/shared.md" }, { path: "concepts/beta-only.md" }],
            domains: [],
            products: null,
            content: "## Summary\n\nShared overview.\n\n## Findings\n\n- Shared fact ([[assertions/a-shared]]).\n- Beta fact ([[assertions/a-beta]]).\n",
            findingsSection: {
              citedAssertions: [
                { path: "assertions/a-shared.md" },
                { path: "assertions/a-beta.md" },
              ],
            },
          },
          {
            path: "areas/alpha.md",
            kbId: "area-alpha",
            title: "Alpha Area",
            parent: { path: "areas/shared.md" },
            concepts: [{ path: "concepts/alpha.md" }],
            domains: [],
            products: ["alpha"],
            content: "## Summary\n\nAlpha overview.\n",
            findingsSection: { citedAssertions: [] },
          },
          {
            path: "areas/beta.md",
            kbId: "area-beta",
            title: "Beta Secret Area",
            parent: null,
            concepts: [{ path: "concepts/beta-only.md" }],
            domains: [],
            products: ["beta"],
            content: "## Summary\n\nBeta confidential roadmap.\n",
            findingsSection: { citedAssertions: [] },
          },
        ],
        concept: [
          { path: "concepts/shared.md", kbId: "c-s", title: "Shared Concept", name: "Shared Concept", headline: null, products: [] },
          { path: "concepts/alpha.md", kbId: "c-a", title: "Alpha Concept", name: "Alpha Concept", headline: null, products: ["alpha"] },
          { path: "concepts/beta-only.md", kbId: "c-b", title: "Beta Secret Concept", name: "Beta Secret Concept", headline: null, products: ["beta"] },
        ],
      };
    }
    if (q.includes("src: source(")) {
      return withCoverage(
        {
          src: [
            { path: "sources/shared-brief.md", kbId: "s-shared", title: "Shared Brief", name: null, headline: null, kind: "brief", sourceKind: null, recordedDate: "2026-11-01", products: null },
            { path: "sources/alpha-call.md", kbId: "s-alpha", title: "Alpha Call", name: null, headline: null, kind: "meeting", sourceKind: null, recordedDate: "2026-11-02", products: ["alpha"] },
            { path: "sources/beta-secret.md", kbId: "s-beta", title: "Beta Secret Deck", name: null, headline: null, kind: "deck", sourceKind: null, recordedDate: "2026-11-03", products: ["beta"] },
          ],
        },
        { src: { status: "complete" } },
      );
    }
    if (q.includes("groupCounts")) {
      seenVariables.push(vars);
      return {
        scope: { total: 2, truncated: false, groups: [{ values: [["fact"], ["validated"], ["alpha"]], count: 2 }] },
        pairs: { total: 2, truncated: false, groups: [{ values: [["areas/shared.md"], ["areas/shared.md"], ["alpha"]], count: 2 }] },
        direct: { total: 2, truncated: false, groups: [{ values: [["areas/shared.md"], ["alpha"]], count: 2 }] },
        kindConfidence: { total: 2, truncated: false, groups: [{ values: [["areas/shared.md"], ["fact"], ["validated"], ["alpha"]], count: 2 }] },
        sensitivity: emptyCounts(),
        periods: emptyCounts(),
        riskStatus: { total: 1, truncated: false, groups: [{ values: [["areas/shared.md"], ["closed"], ["alpha"]], count: 1 }] },
        byConcept: emptyCounts(),
        bySource: emptyCounts(),
        bySourceKind: emptyCounts(),
        bySourceArea: emptyCounts(),
        bySourceHome: emptyCounts(),
        products: { total: 2, truncated: false, groups: [{ values: [["alpha"]], count: 1 }, { values: [["beta"]], count: 1 }] },
        decisionWeeks: emptyCounts(),
        weeks: emptyCounts(),
        homeWeeks: emptyCounts(),
      };
    }
    if (q.includes("cited: assertion(")) {
      return {
        cited: [
          { path: "assertions/a-shared.md", headline: "Shared headline", products: null, memberConcepts: [{ path: "concepts/shared.md" }], tags: [] },
          { path: "assertions/a-beta.md", headline: "Beta confidential headline", products: ["beta"], memberConcepts: [{ path: "concepts/beta-only.md" }], tags: [] },
        ],
      };
    }
    if (q.includes("resolve(ref:")) {
      const out = {};
      for (const [, alias, ref] of q.matchAll(/(r\d+): resolve\(ref: "([^"]+)"\)/g)) {
        out[alias] = { found: true, path: ref, resolvedType: "Assertion" };
      }
      return out;
    }
    throw new Error(`unexpected query: ${q}`);
  };

  const outline = await readOutline({ product: "alpha" });
  assert.deepEqual(
    outline.areas.map((a) => a.path),
    ["areas/shared.md", "areas/alpha.md"],
    "beta-only area excluded",
  );
  assert.deepEqual(
    outline.areas.find((a) => a.path === "areas/shared.md").concepts,
    ["concepts/shared.md"],
    "beta-only concept stripped from shared area",
  );
  assert.deepEqual(
    outline.concepts.map((c) => c.path),
    ["concepts/shared.md", "concepts/alpha.md"],
    "beta-only concept excluded",
  );
  assert.deepEqual(
    outline.sources.map((s) => s.path),
    ["sources/shared-brief.md", "sources/alpha-call.md"],
    "beta-only source excluded",
  );
  assert.deepEqual(outline.products, ["alpha", "beta"]);
  assert.equal(outline.areas.find((a) => a.path === "areas/shared.md").risks, 0, "closed risk excluded (S8)");
  assert.deepEqual(
    seenVariables[0].areas.map((c) => c.label),
    ["areas/alpha.md", "areas/shared.md"],
    "areaVariables built only from scoped areas",
  );

  const vm = toVaultOutline(outline);
  assert.deepEqual(vm.areas.find((a) => a.id === "areas/alpha.md").products, ["alpha"]);
  const serialized = JSON.stringify(vm);
  assert.ok(!serialized.includes("Beta Secret Area"));
  assert.ok(!serialized.includes("Beta confidential roadmap"));
  assert.ok(!serialized.includes("Beta Secret Concept"));
  assert.ok(!serialized.includes("Beta Secret Deck"));
  assert.ok(!serialized.includes("Beta confidential headline"));
});

test("outline, claim reads, and source resolver unify kbId and filename stem claims under one source (S7)", async () => {
  const sourceRow = {
    path: "sources/2026-11-20-interview.md",
    kbId: "s-int-1",
    title: "Interview",
    name: "Interview",
    headline: null,
    kind: "meeting",
    sourceKind: null,
    recordedDate: "2026-11-20",
    products: null,
  };
  const seenSourceFilterQueries = [];
  state.graphql = async (q) => {
    if (q.includes("concept(first:")) {
      return {
        area: [
          {
            path: "areas/system.md",
            kbId: "area-system",
            title: "System",
            parent: null,
            concepts: [],
            domains: ["domain/system"],
            products: null,
            content: "",
            findingsSection: { citedAssertions: [] },
          },
        ],
        concept: [],
      };
    }
    if (q.includes("src: source(")) {
      return withCoverage({ src: [sourceRow] }, { src: { status: "complete" } });
    }
    if (q.includes("groupCounts")) {
      return {
        scope: { total: 5, truncated: false, groups: [{ values: [["decision"], ["validated"]], count: 5 }] },
        pairs: { total: 5, truncated: false, groups: [ga("areas/system.md", 5, "areas/system.md")] },
        direct: { total: 5, truncated: false, groups: [ga("areas/system.md", 5)] },
        kindConfidence: emptyCounts(),
        sensitivity: emptyCounts(),
        periods: emptyCounts(),
        riskStatus: emptyCounts(),
        byConcept: emptyCounts(),
        // 3 claims cite kbId "s-int-1", 2 claims cite filename stem "2026-11-20-interview".
        bySource: {
          total: 5,
          truncated: false,
          groups: [
            { values: [["s-int-1"]], count: 3 },
            { values: [["2026-11-20-interview"]], count: 2 },
          ],
        },
        bySourceKind: {
          total: 5,
          truncated: false,
          groups: [
            { values: [["s-int-1"], ["decision"]], count: 3 },
            { values: [["2026-11-20-interview"], ["risk"]], count: 2 },
          ],
        },
        bySourceArea: {
          total: 5,
          truncated: false,
          groups: [
            { values: [["s-int-1"], ["areas/system.md"]], count: 3 },
            { values: [["2026-11-20-interview"], ["areas/system.md"]], count: 2 },
          ],
        },
        bySourceHome: {
          total: 5,
          truncated: false,
          groups: [
            { values: [["s-int-1"], ["areas/system.md"]], count: 3 },
            { values: [["2026-11-20-interview"], ["areas/system.md"]], count: 2 },
          ],
        },
        products: emptyCounts(),
        decisionWeeks: emptyCounts(),
        weeks: emptyCounts(),
        homeWeeks: emptyCounts(),
      };
    }
    if (q.includes('field: "provenanceSource"')) {
      seenSourceFilterQueries.push(q);
      const values = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      assert.ok(values.includes("s-int-1") && values.includes("2026-11-20-interview"));
      return withCoverage(
        {
          t: [
            { path: "assertions/a-1.md", createdAt: "2026-11-20T00:00:00Z", kind: "decision", confidence: "validated", products: null },
            { path: "assertions/a-2.md", createdAt: "2026-11-21T00:00:00Z", kind: "risk", confidence: "validated", products: null },
          ],
        },
        { t: { status: "complete" } },
      );
    }
    if (q.includes('r: assertion(filters: [{field: "path"')) {
      return {
        r: [
          { path: "assertions/a-1.md", kbId: "a-1", headline: "By kbId", kind: "decision", confidence: "validated", createdAt: "2026-11-20T00:00:00Z", updatedAt: null, sensitivity: null, provenanceSource: "s-int-1" },
          { path: "assertions/a-2.md", kbId: "a-2", headline: "By stem", kind: "risk", confidence: "validated", createdAt: "2026-11-21T00:00:00Z", updatedAt: null, sensitivity: null, provenanceSource: "2026-11-20-interview" },
        ],
      };
    }
    throw new Error(`unexpected query: ${q}`);
  };

  const outline = await readOutline();
  const src = outline.sources[0];
  assert.equal(src.claims, 5, "combines kbId and stem claim counts");
  assert.deepEqual(src.kinds, { decision: 3, risk: 2 });
  assert.deepEqual(src.areas, { "areas/system.md": 5 });
  assert.deepEqual(src.homes, { "areas/system.md": 5 });
  assert.ok(src.refs.includes("s-int-1") && src.refs.includes("2026-11-20-interview"));

  const vm = toVaultOutline(outline);
  assert.equal(vm.sources[0].kbId, "s-int-1");
  assert.deepEqual(vm.sources[0].refs, src.refs);

  const page = await readClaims({ source: vm.sources[0].refs });
  assert.equal(page.total, 2);
  assert.equal(seenSourceFilterQueries.length, 1);

  const resolver = createSourceResolver([
    { id: "sources/a/shared-name.md", kbId: "s-a" },
    { id: "sources/b/shared-name.md", kbId: "s-b" },
    { id: "sources/unique.md", kbId: "s-u" },
  ]);
  assert.equal(resolver.resolve("s-a"), "sources/a/shared-name.md");
  assert.equal(resolver.resolve("sources/b/shared-name"), "sources/b/shared-name.md");
  assert.equal(resolver.resolve("shared-name"), null, "ambiguous bare stem rejected");
  assert.equal(resolver.resolve("sources/missing/unique"), null, "explicit missing path never falls back to stem");
  assert.equal(resolver.resolve("unique"), "sources/unique.md");
  assert.equal(resolver.resolve("s-u"), "sources/unique.md");
});

test("readClaimDots pages domain-tagged areas past 5,000 and marks 5,001 incomplete (S4)", async () => {
  const scope = {
    area: "areas/system.md",
    outline: {
      areas: [{ path: "areas/system.md", children: [], concepts: [], domains: ["domain/system"] }],
    },
  };
  for (const total of [5000, 5001]) {
    const allRows = Array.from({ length: total }, (_, i) => ({
      path: `assertions/a-${String(i).padStart(5, "0")}.md`,
      createdAt: "2026-11-01T00:00:00Z",
      kind: "fact",
      confidence: "validated",
      products: null,
      tags: ["domain/system"],
    }));
    const tagQueries = [];
    state.graphql = async (q) => {
      if (q.includes('t: assertion(filters: [{field: "tags"')) {
        tagQueries.push(q);
        assert.ok(!q.includes("property:"), "must use indexed tag filter, not property selector");
        const first = Number(/first: (\d+)/.exec(q)[1]);
        const offset = Number(/offset: (\d+)/.exec(q)[1]);
        const slice = allRows.slice(offset, offset + first);
        const hasMore = offset + slice.length < allRows.length;
        return withCoverage(
          { t: slice },
          { t: { status: hasMore ? "capped" : "complete", ...(hasMore ? { nextOffset: offset + slice.length } : {}) } },
        );
      }
      if (q.includes('t: assertion(filters: [{field: "path"')) {
        const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
        return {
          t: paths.map((p) => ({
            path: p,
            headline: p,
            kind: "fact",
            confidence: "validated",
            createdAt: "2026-11-01T00:00:00Z",
            sensitivity: null,
            status: null,
            provenanceSource: null,
            tags: ["domain/system"],
            products: null,
            memberConcepts: [],
            connectionsSection: null,
            contradictedBy: [],
          })),
        };
      }
      throw new Error(`unexpected query: ${q.slice(0, 100)}`);
    };

    const result = await readClaimDots(scope, { cap: 5000 });
    assert.equal(result.total, total, `total at ${total}`);
    assert.equal(result.complete, total <= 5000, `complete at ${total}`);
    assert.equal(result.dots.length, Math.min(total, 5000));
    assert.equal(tagQueries.length, total === 5000 ? 1 : 2, `paged requests at ${total}`);
  }
});

test("readOutline drops out-of-product area concepts beyond page 1 and resolves sources against full inventory (S1, S7, S9)", async () => {
  const seenVariables = [];
  state.graphql = async (q, vars) => {
    if (q.includes("concept(first:")) {
      if (q.includes("offset:")) {
        return withCoverage(
          {
            concept: [
              { path: "concepts/beta-page2.md", kbId: "c-b2", title: "Beta Page 2", name: "Beta Page 2", headline: null, products: ["beta"] },
            ],
          },
          { concept: { status: "complete" } },
        );
      }
      return withCoverage(
        {
          area: [
            {
              path: "areas/shared.md",
              kbId: "area-shared",
              title: "Shared",
              parent: null,
              concepts: [
                { path: "concepts/shared.md", products: null },
                { path: "concepts/beta-page2.md", products: ["beta"] },
                { path: "concepts/beta-unlisted.md", products: ["beta"] },
              ],
              domains: [],
              products: null,
              content: "",
              findingsSection: { citedAssertions: [] },
            },
          ],
          concept: [
            { path: "concepts/shared.md", kbId: "c-s", title: "Shared", name: "Shared", headline: null, products: null },
          ],
        },
        { concept: { status: "capped", nextOffset: 5000 } },
      );
    }
    if (q.includes("src: source(")) {
      return withCoverage(
        {
          src: [
            // Two sources in different products share bare stem "notes".
            { path: "sources/alpha/notes.md", kbId: "s-alpha", title: "Alpha Notes", name: null, headline: null, kind: "brief", sourceKind: null, recordedDate: null, products: ["alpha"] },
            { path: "sources/beta/notes.md", kbId: "s-beta", title: "Beta Notes", name: null, headline: null, kind: "brief", sourceKind: null, recordedDate: null, products: ["beta"] },
            // One source's kbId equals another source's filename stem with different case ("interview" vs "Interview.md").
            { path: "sources/alpha/owner.md", kbId: "interview", title: "Owner", name: null, headline: null, kind: "brief", sourceKind: null, recordedDate: null, products: ["alpha"] },
            { path: "sources/alpha/Interview.md", kbId: "s-int", title: "Stem Collide", name: null, headline: null, kind: "brief", sourceKind: null, recordedDate: null, products: ["alpha"] },
            // A source absent from counts.bySource, referenced by bare filename "weekly.md" in dots (S11).
            { path: "sources/alpha/weekly.md", kbId: "s-weekly", title: "Weekly", name: null, headline: null, kind: "brief", sourceKind: null, recordedDate: null, products: ["alpha"] },
          ],
        },
        { src: { status: "complete" } },
      );
    }
    if (q.includes("groupCounts")) {
      seenVariables.push(vars);
      return {
        scope: emptyCounts(),
        pairs: emptyCounts(),
        direct: emptyCounts(),
        kindConfidence: emptyCounts(),
        sensitivity: emptyCounts(),
        periods: emptyCounts(),
        riskStatus: emptyCounts(),
        byConcept: emptyCounts(),
        bySource: {
          total: 3,
          truncated: false,
          groups: [
            { values: [["notes"], ["alpha"]], count: 1 },
            { values: [["interview"], ["alpha"]], count: 1 },
            { values: [["Interview"], ["alpha"]], count: 1 },
          ],
        },
        bySourceKind: emptyCounts(),
        bySourceArea: emptyCounts(),
        bySourceHome: emptyCounts(),
        products: { total: 2, truncated: false, groups: [{ values: [["alpha"]], count: 1 }, { values: [["beta"]], count: 1 }] },
        decisionWeeks: emptyCounts(),
        weeks: emptyCounts(),
        homeWeeks: emptyCounts(),
      };
    }
    throw new Error(`unexpected query: ${q}`);
  };

  const outline = await readOutline({ product: "alpha" });
  assert.deepEqual(
    outline.areas[0].concepts,
    ["concepts/shared.md"],
    "out-of-product concepts beyond page 1 are excluded from scoped areas",
  );
  assert.deepEqual(
    seenVariables[0].areas[0].values,
    ["concepts/shared.md"],
    "areaVariables exclude out-of-product concepts beyond page 1",
  );

  // S7: hiding sources/beta/notes.md must NOT let ambiguous stem "notes" resolve to sources/alpha/notes.md.
  const alphaNotes = outline.sources.find((s) => s.path === "sources/alpha/notes.md");
  assert.equal(alphaNotes.claims, 0);
  assert.ok(!alphaNotes.refs.includes("notes"));
  const vm = toVaultOutline(outline);
  assert.equal(vm.resolveSource("notes"), null, "dot join keeps hidden-product stem ambiguous");
  assert.equal(vm.resolveSource("s-alpha"), "sources/alpha/notes.md");

  // S11: bare filename "weekly.md" resolves independently of grouped results.
  assert.equal(vm.resolveSource("weekly.md"), "sources/alpha/weekly.md");

  // S9: when owner's kbId is "interview" and collide's file is "Interview.md", each owns its own spelling
  // and drill-downs verify provenanceSource against the full resolver despite case-insensitive SQL filters.
  const owner = vm.sources.find((s) => s.id === "sources/alpha/owner.md");
  const collide = vm.sources.find((s) => s.id === "sources/alpha/Interview.md");
  assert.equal(owner.claims, 1);
  assert.equal(collide.claims, 1);
  assert.equal(vm.resolveSource("interview"), "sources/alpha/owner.md");
  assert.equal(vm.resolveSource("Interview"), "sources/alpha/Interview.md");

  // Simulate case-insensitive indexed provenanceSource filter returning both rows for either drill-down.
  state.graphql = async (q) => {
    if (q.includes('field: "provenanceSource"')) {
      return withCoverage(
        {
          t: [
            { path: "assertions/a-owner.md", createdAt: "2026-11-02T00:00:00Z", kind: "fact", confidence: "validated", products: ["alpha"], tags: [], provenanceSource: "interview" },
            { path: "assertions/a-stem.md", createdAt: "2026-11-01T00:00:00Z", kind: "fact", confidence: "validated", products: ["alpha"], tags: [], provenanceSource: "Interview" },
          ],
        },
        { t: { status: "complete" } },
      );
    }
    if (q.includes('r: assertion(filters: [{field: "path"')) {
      const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      return {
        r: paths.map((p) => ({
          path: p,
          kbId: p,
          headline: p,
          kind: "fact",
          confidence: "validated",
          createdAt: "2026-11-02T00:00:00Z",
          updatedAt: null,
          sensitivity: null,
          provenanceSource: p === "assertions/a-owner.md" ? "interview" : "Interview",
        })),
      };
    }
    throw new Error(`unexpected query: ${q}`);
  };
  const ownerClaims = await readClaims({ source: owner.refs, sourcePath: owner.id, resolveSource: vm.resolveSource });
  const collideClaims = await readClaims({ source: collide.refs, sourcePath: collide.id, resolveSource: vm.resolveSource });
  assert.deepEqual(ownerClaims.rows.map((r) => r.path), ["assertions/a-owner.md"]);
  assert.deepEqual(collideClaims.rows.map((r) => r.path), ["assertions/a-stem.md"]);
});

test("readClaims filters case-mismatched domain tags returned by indexed tag queries (S10)", async () => {
  const scope = {
    area: "areas/system.md",
    outline: {
      areas: [{ path: "areas/system.md", children: [], concepts: [], domains: ["domain/system"] }],
    },
  };
  state.graphql = async (q) => {
    if (q.includes('t: assertion(filters: [{field: "tags"')) {
      return withCoverage(
        {
          t: [
            { path: "assertions/exact.md", createdAt: "2026-11-02T00:00:00Z", kind: "fact", confidence: "validated", products: null, tags: ["domain/system"] },
            { path: "assertions/wrong-case.md", createdAt: "2026-11-01T00:00:00Z", kind: "fact", confidence: "validated", products: null, tags: ["Domain/System"] },
          ],
        },
        { t: { status: "complete" } },
      );
    }
    if (q.includes('r: assertion(filters: [{field: "path"')) {
      const paths = JSON.parse(/values: (\[[^\]]*\])/.exec(q)[1]);
      return {
        r: paths.map((p) => ({
          path: p,
          kbId: p,
          headline: p,
          kind: "fact",
          confidence: "validated",
          createdAt: "2026-11-02T00:00:00Z",
          updatedAt: null,
          sensitivity: null,
          provenanceSource: null,
        })),
      };
    }
    throw new Error(`unexpected query: ${q}`);
  };
  const page = await readClaims(scope);
  assert.deepEqual(page.rows.map((r) => r.path), ["assertions/exact.md"]);
});

test("toVaultOutline preserves uncited finding failures (Greptile G3)", async () => {
  const { findingProblems } = await import(
    "../../templates/starters/kb/module/views/knowledge/boards/model.ts"
  );
  const vm = toVaultOutline({
    areas: [
      {
        path: "areas/system.md",
        id: "area-system",
        title: "System",
        parent: null,
        depth: 0,
        children: [],
        concepts: [],
        domains: [],
        products: [],
        audience: "client",
        pin: null,
        summary: "Summary.",
        summarizedAt: "2026-11-15T00:00:00Z",
        rewrittenAt: null,
        patches: 0,
        members: 1,
        direct: 1,
        restricted: 0,
        kinds: {},
        confidence: {},
        periods: {},
        risks: 0,
        decisions: 0,
        related: [],
        tooBig: false,
        since: null,
        findings: [
          { text: "Uncited claim.", ok: false, problems: [{ target: null, reason: "uncited" }], citations: [] },
        ],
        failing: 1,
        kindConfidence: {},
        decisionWeeks: {},
        weeks: {},
        home: 1,
        homeWeeks: {},
      },
    ],
    roots: ["areas/system.md"],
    concepts: [],
    sources: [],
    sourcesComplete: true,
    total: 1,
    unfiled: 0,
    truncated: [],
    layout: new Map(),
    empty: false,
    kinds: {},
    confidence: {},
    products: [],
    product: "",
    resolveSource: () => null,
  });
  assert.equal(vm.areas[0].findings[0].problem, "uncited");
  assert.deepEqual(findingProblems(vm.areas[0].findings[0]), ["has no citations"]);
});
