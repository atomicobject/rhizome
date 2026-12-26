# Rare Inquiry Recipes

Start with [inquire](inquire.md). Open this page only for one of these needs.

## Read what a stale Neighborhood summary misses

Use this one call for altitude 3 of [Area and Neighborhood reads](inquire.md#7-area-and-neighborhood-reads). The read scripts share `neighborhoods-core.mjs`, so an inline script can load the same live city and return only the leaves you need, with selected passages. Adapt the Concept, neighborhood titles and paragraph terms to the question. Leave `want` empty for stale neighborhoods only.

```bash
rzm agent code execute <<'JS'
const { pathToFileURL } = await import("node:url");
const core = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/neighborhoods-core.mjs`).href);
const gql = async (query) => {
  const r = await rzm.ontologyQuery({ query });
  if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
  return r.payload.data;
};
const concept = "concepts/clm.md", audience = "internal";
const want = new Set();
const city = await core.readConceptNeighborhoods(gql, concept, { audience });
const byPath = new Map(city.rows.map((r) => [r.path, r]));
const later = (t, s) => t && (!s || Date.parse(t) > Date.parse(s));
const pick = [];
for (const n of city.neighborhoods) {
  const zoom = want.size ? want.has(n.title) : !n.fresh;
  if (!zoom) continue;
  for (const p of n.memberPaths) {
    const r = byPath.get(p);
    if (!r) continue;
    if (want.size || n.membershipStale || n.failingFindings > 0 || n.clientWithheld || later(r.createdAt, n.summarizedAt) || later(r.updatedAt, n.summarizedAt)) {
      pick.push({ neighborhood: n.title, ...r });
    }
  }
}
for (const r of city.unassigned) pick.push({ neighborhood: null, ...r });
const eligible = pick.filter(r => audience !== "client" || !core.isRestricted(r));
const shown = [...new Map(eligible.map(r => [r.path, r])).values()].slice(0, 12);
const files = shown.length ? await rzm.files({ inputs: shown.map((r) => r.path), includeContent: true, dedupe: false, budgetChars: 9000 }) : null;
if (files && !files.ok) return files;
const entries = files?.payload?.files ?? [];
const body = new Map(entries.map(f => {
  const parts = f.content?.replace(/^---[\s\S]*?---\n/, "").trimEnd().split(/\r?\n\s*\r?\n/);
  const excerpts = parts?.filter((p, i) => i === 0 || i === parts.length - 1 || /intake|alert|pending|blocked|supersed|contradict/i.test(p));
  return [f.path, { excerpts, clipped: excerpts?.length < parts?.length }];
}));
return {
  concept, unassignedCount: city.unassignedCount,
  leaves: shown.map((r) => ({ neighborhood: r.neighborhood, kbId: r.kbId, path: r.path, kind: r.kind, confidence: r.confidence, headline: r.headline, ...body.get(r.path) })),
  omitted: pick.length - shown.length,
  missing: shown.map(r => r.path).filter(path => !body.has(path)),
  warnings: files?.payload?.warnings, remaining: files?.payload?.remaining,
  omissions: entries.filter(f => f.contentTruncated || f.contentOmittedReason || f.content == null)
    .map(({ path, contentTruncated, contentOmittedReason }) => ({ path, contentTruncated, contentOmittedReason })),
  truncatedFiles: (files?.payload?.remaining ?? 0) + (files?.payload?.files ?? []).filter((f) => f.contentTruncated || f.contentOmittedReason).length,
};
JS
```

Disclose missing paths, omissions, `omitted` (withheld, repeated or beyond the 12-leaf cap) and `truncatedFiles`.

## See the graph around one record

Inside a larger query, `neighborhood(direction: BOTH, first: 15) { truncated edges { direction relation target { notePath typeName } } }` or `localGraph(nodeLimit: 40, edgeLimit: 80)` adds the topology. `localGraph` edges name their ends as plain IDs, not as nested `target { notePath }`.

```graphql
query RecordNeighborhood {
  kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-intake-gap" }], first: 1) {
    kbId headline predicate status
    neighborhood(direction: BOTH, first: 50) {
      truncated
      nodes {
        __typename
        ... on KbEndpoint { kbId }
        ... on Node { title ref { ref notePath } }
      }
      edges {
        direction
        relation
        source { notePath typeName }
        target { notePath typeName }
      }
    }
    localGraph(nodeLimit: 40, edgeLimit: 80) {
      truncated
      nodes { id nodeKind typeName notePath title }
      edges { source target kind relation }
    }
  }
}
```

## Save an inquiry as an Artifact

When authorized to save synthesis, store it as a Markdown `Artifact` under `artifacts/inquiries/<slug>.md`:

```yaml
---
id: art-inq-<slug>
name: "<Descriptive title>"
headline: "<One-line takeaway>"
artifactType: inquiry
status: draft
products: [<slug-or-star>]
---
```

Include a **Scope & Coverage** block (product scope, recall mode, truncation state), separate **Authored Evidence** from **Computed Checks** and **Open Gaps**, and cite exact `kbId`s and verified `passageLocator`s. Use `references/model.md` for a new sourced claim and `references/curate.md` for supersession. Validate the changed records and repeat the inquiry to check the evidence path.
