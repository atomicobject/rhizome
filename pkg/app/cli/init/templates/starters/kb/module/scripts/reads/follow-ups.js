// Lists open follow-ups as overdue, upcoming and undated. Overdue is worked out here. No record stores it.
// Reads 50 rows a call. While it returns nextOffset, repeat the same input with that "offset". Groups and sorting cover one page.
// rzm agent code execute --inline --input '{"owner":"act-sam-lee"}' < .rhizome/modules/kb/scripts/reads/follow-ups.js
const args = input?.input ?? input ?? {};
const { pathToFileURL } = await import("node:url");
const load = (path) => import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/${path}`).href);
const { inSelectedProductScope, normalizeAudience } = await load("lib/modeling-core.mjs");
const { projectionScope, resolveReadScope } = await load("reads/lib/scope.mjs");
if (normalizeAudience(args.audience) === "client") throw new Error("This read returns unredacted team records.");
const today = args.today ?? new Date().toLocaleDateString("en-CA"); // local YYYY-MM-DD
const { selectedProducts, registeredProducts } = resolveReadScope(await projectionScope(), args);
const offset = args.offset ?? 0;
if (!Number.isSafeInteger(offset) || offset < 0) throw new Error("offset must be a whole number from 0. Pass the nextOffset this read returned.");
const owner = args.owner ? `, {field: "ownerIds", op: eq, value: ${JSON.stringify(args.owner)}}` : "";
const r = await rzm.ontologyQuery({ query: `{
  kbClaim(first: 50, offset: ${offset}, filters: [{field:"kind", op:eq, value:"follow-up"}, {field:"status", op:eq, value:"open"}${owner}]) {
    kbId headline status due when validFrom ownerIds subjectIds products provenanceSource passageLocator ref { notePath }
    owner { name products ref { notePath } organization { name products ref { notePath } } }
  }
}` });
if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
const coverage = r.payload.extensions?.typedRoots?.kbClaim;
const found = r.payload.extensions?.warnings;
// An index warning can name another product's record.
const warnings = selectedProducts && found?.length ? [`${found.length} index warnings withheld, since they can name other products' records. Read without kbProducts to see them.`] : found;
// A full page can have a next offset without proof of more rows.
const nextOffset = coverage?.nextOffset > offset ? coverage.nextOffset : undefined;
// Coverage counts rows before the product filter, so a page can list nothing and still not be the end.
const gap = nextOffset
  ? `More follow-ups ${coverage.hasMore ? "are" : "may be"} left to read, even when this page lists none. Repeat the same input with "offset": ${nextOffset}.`
  : coverage?.status === "complete" ? undefined : 'The index could not confirm that this page is the last. Narrow with "owner", or report the list as incomplete.';
// "today" and "this-week" are owed that day and that week's Friday.
const friday = (iso) => { const d = new Date(`${iso}T12:00:00`), day = d.getDay(); d.setDate(d.getDate() + (day === 6 ? 6 : day === 0 ? 5 : 5 - day)); return d.toLocaleDateString("en-CA"); };
const owed = (c) => c.due ?? (c.validFrom && c.when === "today" ? c.validFrom : c.validFrom && c.when === "this-week" ? friday(c.validFrom) : undefined);
const inScope = (record) => inSelectedProductScope({ notePath: record.ref?.notePath, products: record.products }, selectedProducts, registeredProducts);
// A follow-up in scope can be owned by an actor or organization of another product.
const nameOf = (record) => record && (inScope(record) ? record.name : "(another product's record)");
const open = r.payload.data.kbClaim
  .filter(inScope)
  .map((c) => ({ ...c, owedBy: owed(c) }));
const row = (c) => ({ id: c.kbId, path: c.ref.notePath, status: c.status, validFrom: c.validFrom, headline: c.headline, owner: (c.owner ?? []).map((o) => [nameOf(o), nameOf(o.organization)].filter(Boolean).join(", ")), owedBy: c.owedBy ?? c.when ?? "unspecified", inferred: !c.due && !!c.owedBy, subjects: c.subjectIds, source: c.provenanceSource, locator: c.passageLocator });
return {
  today, coverage, warnings, gap, nextOffset,
  overdue: open.filter((c) => c.owedBy && c.owedBy < today).map(row),
  upcoming: open.filter((c) => c.owedBy && c.owedBy >= today).sort((a, b) => a.owedBy.localeCompare(b.owedBy)).map(row),
  undated: open.filter((c) => !c.owedBy).map(row),
};
