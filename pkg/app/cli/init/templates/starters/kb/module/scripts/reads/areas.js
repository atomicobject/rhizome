// Live area facts for one task (SPEC-0145 US3): each area's members, breakdowns, related areas,
// "since this summary" delta, failing findings and maintenance score, from the same
// areas-core module the views and areas.mjs use. Reads only the index: Area notes, grouped
// counts and the cited assertions. Pass an area path for its full facts; omit it for a
// compact ranked list. Change area text with areas.mjs apply, never by hand-editing stamps.
// rzm agent code execute --input '{"area": "areas/area-system.md"}' < .rhizome/modules/kb/scripts/reads/areas.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const core = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/areas-core.mjs`).href);
const { queryError } = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/kb-read.mjs`).href);

const gql = async (query, variables) => {
  const r = await rzm.ontologyQuery(variables ? { query, variables } : { query });
  if (r.ok && !r.payload?.errors?.length) return r.payload.data;
  let errors = r.payload?.errors;
  try { errors ??= JSON.parse(r.stderr).errors; } catch {}
  throw queryError(errors?.[0]?.message ?? r.stderr ?? 'query failed');
};

const { outline, ranked } = await core.readAreaOutline(gql);
if (!outline) return { areas: [], next: ['No Area notes yet: a person adds areas under areas/ (see the kb skill\'s areas reference).'] };

if (args.area) {
  const area = outline.areas.find((a) => a.path === args.area);
  if (!area) throw new Error(`No Area note at ${args.area}; omit "area" to list them.`);
  return { area: { ...area, badge: core.badge(area) }, score: ranked.find((r) => r.path === area.path), truncated: outline.truncated };
}

return {
  total: outline.total,
  unfiled: outline.unfiled,
  truncated: outline.truncated,
  areas: ranked.map((r) => {
    const a = outline.areas.find((x) => x.path === r.path);
    return { path: a.path, title: a.title, parent: a.parent, members: a.members, restricted: a.restricted, risks: a.risks, decisions: a.decisions, tooBig: a.tooBig, failing: a.failing, badge: core.badge(a), score: r.score, signals: r.signals };
  }),
  proposals: core.structureProposals(outline, ranked),
};
