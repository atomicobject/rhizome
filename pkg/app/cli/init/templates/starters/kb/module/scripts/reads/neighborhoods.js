// Neighborhood summaries for one dense concept (SPEC-0146 US4): each neighborhood's summary,
// cited findings and live freshness (newSince, editedMembers, retiredMembers,
// newlyRestrictedMembers, failingFindings, fresh), plus the concept's live unassigned pool, from
// the same neighborhoods-core module Atlas and neighborhoods.mjs use. Read neighborhood
// summaries first; when `fresh` is false or unassignedCount is high, read the changed or
// unassigned claims themselves. `audience: "client"` withholds team neighborhoods and any text
// written before a member became restricted. Change text with neighborhoods.mjs apply.
// rzm agent code execute --input '{"concept": "concepts/clm.md", "audience": "client"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js
// Compact by default (omits verbose per-finding `citations` arrays; passes `citationCount` and `ok`).
// Pass `"includeCitations": true` to include full per-finding `citations` objects (`target`, `path`, `headline`).
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import('node:url');
const core = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/neighborhoods-core.mjs`).href);
const { queryError } = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/reads/lib/kb-read.mjs`).href);

const gql = async (query, variables) => {
  const r = await rzm.ontologyQuery(variables ? { query, variables } : { query });
  if (r.ok && !r.payload?.errors?.length) return r.payload.data;
  let errors = r.payload?.errors;
  try { errors ??= JSON.parse(r.stderr).errors; } catch {}
  throw queryError(errors?.[0]?.message ?? r.stderr ?? 'query failed');
};

if (!args.concept) throw new Error('Pass {"concept": "concepts/<slug>.md"}; find dense concepts with reads/areas.js or the Atlas.');
const audience = args.audience === 'client' || args.audience === 'team' ? args.audience : null;
const includeCitations = args.includeCitations === true;
const city = await core.readConceptNeighborhoods(gql, args.concept, { audience, products: args.products ?? [] });
const report = core.cityReport(city, { audience, includeCitations });
if (!city.split) report.next = [`${args.concept} has no neighborhoods: read its claims directly, or ask a person to approve neighborhoods.mjs propose-split.`];
return report;
