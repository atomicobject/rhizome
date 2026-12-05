import { plain } from "./decisions.ts";
import type { Claim, Conflict, QuestionRow, ScopeCall } from "./decisions.ts";
import { productsOf } from "./model.ts";

// ---- A decision log entry drafted from one decision claim. Only what the claim says is filled;
// the rest is left as a named gap for a person to supply.
export type Draft = {
  heading: string;
  why: string;
  rejected?: string;
  revisitIf?: string;
  saidBy: string;
};
const sentences = (text: string) => plain(text).split(/(?<=[.?!])\s+/);
export function draftEntry(claim: Claim): Draft {
  const all = sentences(claim.text ?? "");
  const said = [claim.speaker, claim.role && `(${claim.role})`, claim.date && `on ${claim.date}`]
    .filter(Boolean)
    .join(" ");
  return {
    heading: `## ${claim.date ?? "YYYY-MM-DD"} — ${claim.headline}`,
    why: `${plain((claim.text ?? "").split(/\n\s*\n/)[0]) || claim.headline} [[${claim.path}]]`,
    rejected: all.find((s) =>
      /\b(rejected|ruled out|instead of|rather than|declined|turned down)\b/i.test(s),
    ),
    revisitIf:
      all.map((s) => s.match(/\brevisit(?:ed)? (?:if|when) ([^.;]+)/i)?.[1]).find(Boolean) ??
      all.find((s) => /\b(reopen|revisit)\b/i.test(s)),
    saidBy: said || "not recorded",
  };
}
export const draftText = (d: Draft) =>
  [
    d.heading,
    "",
    `**Why:** ${d.why}`,
    `**Rejected:** ${d.rejected ?? "[not stated in the claim]"}`,
    `**Revisit if:** ${d.revisitIf ?? "[not stated in the claim]"}`,
    "**Confirmed by:** [name] on [YYYY-MM-DD]",
  ].join("\n");

// ---- Requests for an agent. The view writes nothing; each names the exact records to act on.
const forProduct = (product: string) => (product ? `, product ${product}` : "");
const paths = (claims: (Claim | undefined)[]) =>
  claims.flatMap((c) => (c ? [c.path] : [])).join(", ");

export const REQUESTS = {
  prepareAsk(o: {
    title: string;
    who: string[];
    conflicts: string[];
    claims: (Claim | undefined)[];
    calls: ScopeCall[];
    product: string;
  }) {
    const ask = o.who.length
      ? `ask ${o.who.join(", ")}`
      : "find who decides (the KB does not name them) and ask them";
    const ids = [...o.calls.map((s) => s.id), ...o.conflicts];
    return [
      `Using the kb skill (references/brief.md), prep for the stakeholder meeting: ${ask} to settle "${o.title}"${ids.length ? ` (${ids.join(", ")})` : ""}${forProduct(o.product)}.`,
      o.claims.length ? `Claims: ${paths(o.claims)}.` : "",
      ...o.calls.map((s) => `Options for ${s.id}: ${s.options.map((x) => x.id).join(", ")}.`),
      "Show what each side or option moves in the model and what rests on the answer.",
    ]
      .filter(Boolean)
      .join(" ");
  },
  tensionBrief: (o: { title: string; claims: (Claim | undefined)[]; product: string }) =>
    `Using the kb skill (references/steer.md), prepare a tension brief for "${o.title}"${forProduct(o.product)}. Claims: ${paths(o.claims)}. Find the claims on each side and name who should decide.`,
  recordResolution: (conflicts: Conflict[], claimOf: (slug: string) => Claim | undefined) =>
    `Using the kb skill (references/steer.md), record the resolution of ${conflicts.map((c) => c.id).join(" and ")} in .kb/curation/_conflicts.md once I tell you which side won. ` +
    conflicts.map((c) => `${c.id}: ${paths(c.pair.map(claimOf))}.`).join(" ") +
    " Set State to resolved-team, set Winner and write a Resolution line. Change nothing until I name the winner.",
  agenda(rows: QuestionRow[], product: string) {
    const who = [...new Set(rows.flatMap((r) => r.who))];
    return [
      `Using the kb skill (references/brief.md), prep for the stakeholder meeting: draft an agenda${who.length ? ` for ${who.join(", ")}` : ""}${forProduct(product)}.`,
      `Cover these ${rows.length} open questions, ranked by the model rows each holds up, with the current working belief for each:`,
      ...rows.map(
        (r) => `- ${r.claim.path}${r.gates.length ? ` (holds up ${r.gates.join(", ")})` : ""}`,
      ),
    ].join("\n");
  },
  scopeAsk: (s: ScopeCall, product: string) =>
    `Using the kb skill (references/steer.md), prep for the stakeholder meeting on scope call ${s.id}${forProduct(product || s.products.join(", "))}. Options: ${s.options.map((o) => o.id).join(", ")}. ` +
    `List what each option moves in the model${s.touches.length ? ` (${s.touches.join(", ")})` : ""} and who decides.`,
  scopeRecord: (s: ScopeCall, product: string) => {
    const source = (s.ref as Parameters<typeof productsOf>[1])?.notePath ??
      "model/scope-questions.yaml";
    const [owner] = productsOf(null, { notePath: source });
    const log = owner ? `products/${owner}/decisions.md` : "decisions.md";
    const scope = owner || product || s.products.filter((name) => name !== "*").join(", ");
    return `Using the kb skill (references/steer.md), record the answer to scope call ${s.id}${forProduct(scope)} once I tell you which option was chosen (${s.options.map((o) => o.id).join(", ")}). ` +
      `Update ${source}${s.touches.length ? ` and the rows it touches (${s.touches.join(", ")})` : ""}, and propose an entry for ${log}. Append nothing to ${log} until I confirm.`;
  },
  logDraft: (claim: Claim, logPath: string) =>
    `Using the kb skill (references/curate.md), propose an entry for ${logPath} from ${claim.path}${forProduct(claim.products.filter((p) => p !== "*").join(", "))}.` +
    (claim.connections.length
      ? ` Use its linked claims for Why and Rejected: ${claim.connections.map((c) => `${c.slug} (${c.relation})`).join(", ")}.`
      : "") +
    ` Tell me what Revisit if should be and who should confirm. Append nothing to ${logPath} until I confirm.`,
  logAppend: (claim: Claim, entry: string, logPath: string) =>
    `Using the kb skill (references/curate.md), append this entry to ${logPath}, newest first, for ${claim.path}. Fill each bracketed gap with me first, and do not append without a Confirmed by name.\n\n${entry}`,
};
