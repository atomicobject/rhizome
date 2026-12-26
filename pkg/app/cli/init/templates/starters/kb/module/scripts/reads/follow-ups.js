// Lists open follow-ups as overdue, upcoming and undated. Overdue is worked out here. No record stores it.
// rzm agent code execute --inline --input '{"owner":"act-sam-lee"}' < .rhizome/modules/kb/scripts/reads/follow-ups.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import("node:url");
const { normalizeAudience } = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/modeling-core.mjs`).href);
if (normalizeAudience(args.audience) === "client") throw new Error("This read returns unredacted team records.");
const today = args.today ?? new Date().toLocaleDateString("en-CA"); // local YYYY-MM-DD
const products = [args.kbProducts ?? args.product ?? []].flat();
const owner = args.owner ? `, {field: "ownerIds", op: eq, value: ${JSON.stringify(args.owner)}}` : "";
const r = await rzm.ontologyQuery({ query: `{
  kbClaim(first: 50, filters: [{field:"kind", op:eq, value:"follow-up"}, {field:"status", op:eq, value:"open"}${owner}]) {
    kbId headline status due when validFrom ownerIds subjectIds products provenanceSource passageLocator ref { notePath }
    owner { name organization { name } }
  }
}` });
if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
const coverage = r.payload.extensions?.typedRoots?.kbClaim;
const warnings = r.payload.extensions?.warnings;
const gap = coverage?.status === "complete" ? undefined : "Page or narrow before listing all follow-ups";
// A record under products/<slug>/model/ belongs to that product; "today" and "this-week" are owed
// that day and that week's Friday.
const scope = (c) => { const m = /^products\/([^/]+)\/model\//.exec(c.ref?.notePath ?? ""); return m ? [m[1]] : (c.products ?? []); };
const friday = (iso) => { const d = new Date(`${iso}T12:00:00`), day = d.getDay(); d.setDate(d.getDate() + (day === 6 ? 6 : day === 0 ? 5 : 5 - day)); return d.toLocaleDateString("en-CA"); };
const owed = (c) => c.due ?? (c.validFrom && c.when === "today" ? c.validFrom : c.validFrom && c.when === "this-week" ? friday(c.validFrom) : undefined);
const open = r.payload.data.kbClaim
  .filter((c) => !products.length || scope(c).some((p) => p === "*" || products.includes(p)))
  .map((c) => ({ ...c, owedBy: owed(c) }));
const row = (c) => ({ id: c.kbId, path: c.ref.notePath, status: c.status, validFrom: c.validFrom, headline: c.headline, owner: (c.owner ?? []).map((o) => [o.name, o.organization?.name].filter(Boolean).join(", ")), owedBy: c.owedBy ?? c.when ?? "unspecified", inferred: !c.due && !!c.owedBy, subjects: c.subjectIds, source: c.provenanceSource, locator: c.passageLocator });
return {
  today, coverage, warnings, gap,
  overdue: open.filter((c) => c.owedBy && c.owedBy < today).map(row),
  upcoming: open.filter((c) => c.owedBy && c.owedBy >= today).sort((a, b) => a.owedBy.localeCompare(b.owedBy)).map(row),
  undated: open.filter((c) => !c.owedBy).map(row),
};
