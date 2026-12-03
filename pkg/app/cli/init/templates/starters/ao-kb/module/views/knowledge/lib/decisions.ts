/** The Decisions area's records and rules: tensions from phase-state.md, conflict entries, question
 * and decision claims, the model's open questions and scope calls, and the decision log. Pure and
 * kit-free, so `node --experimental-strip-types` can import it; the view does the reads. */
import { noteBody } from "./locators.ts";
import { productsOf } from "./model.ts";
import { canonicalEdges, makeResolver } from "./relations.ts";
import { conflictImpact, declaredConnections } from "./knowledge.ts";
import type { Declaring } from "./knowledge.ts";

export type Claim = {
  path: string;
  aoId?: string | null;
  slug: string;
  headline: string;
  kind: string;
  confidence: string;
  products: string[];
  attestation?: string;
  source?: string;
  speaker?: string;
  role?: string;
  date?: string;
  /** AO's authored status; a withdrawn question is `retracted`. */
  status?: string;
  resolved: boolean;
  superseded: boolean;
  /** The claim's own prose, read only for questions and decisions. */
  text?: string;
  /** `relation:: [[slug]]` lines of the claim's Connections section. */
  connections: { relation: string; slug: string }[];
  /** Slugs of the claims that answer this one, and of the newer claims that replace it. */
  resolvedBy: string[];
  supersededBy: string[];
};
export type Conflict = {
  id: string;
  ref: unknown;
  /** Resolved note paths, or the authored targets when they cannot be resolved. */
  pair: string[];
  /** Resolved paths of every claim the entry links. */
  claims: string[];
  state: string;
  open: boolean;
  blocking: boolean;
  dependents: { slug: string; on: string; kind?: "artifact" }[];
  fields: Record<string, string>;
};
export type Tension = {
  key: string;
  title: string;
  text: string;
  slugs: string[];
  conflicts: string[];
};
export type ModelQuestion = {
  slug: string;
  gates: string[];
  note?: string;
  products: string[];
  ref: unknown;
};
export type ScopeCall = {
  id: string;
  section: string;
  q: string;
  why?: string;
  note?: string;
  options: { id: string; t: string }[];
  suggest?: string;
  touches: string[];
  settles: string[];
  gatedBy?: string;
  contested: boolean;
  decision?: string;
  conflicts: string[];
  supportedBy: string[];
  products: string[];
  ref: unknown;
};
export type LogEntry = {
  date: string;
  title: string;
  why?: string;
  rejected?: string;
  revisitIf?: string;
  confirmedBy?: string;
  slugs: string[];
};

const uniq = <T>(xs: T[]) => [...new Set(xs)];
const strings = (v: unknown): string[] =>
  Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
const string = (v: unknown) => (typeof v === "string" && v.trim() ? v.trim() : undefined);
const linkTargets = (text: string) =>
  [...text.matchAll(/\[\[([^\]|#]+)/g)].map((m) => m[1].trim());
const links = (text: string) => linkTargets(text).map((target) => target.split("/").pop()!);
const cfIds = (text: string) => uniq(text.match(/\bcf-\d+\b/g) ?? []);

export const slugOf = (path: string) => path.split("#")[0].split("/").pop()!.replace(/\.md$/, "");

/** Canonical paths and AO ids identify claims even when their file stems repeat. */
export function indexClaims(claims: Claim[]) {
  const byPath = new Map(claims.map((claim) => [claim.path, claim]));
  const resolve = makeResolver(
    claims.map((claim) => ({ key: claim.path, notePath: claim.path, aoId: claim.aoId })),
  );
  return (target: string) => {
    if (target.includes("/")) return byPath.get(target) ?? byPath.get(`${target}.md`);
    return byPath.get(resolve(target) ?? "");
  };
}
/** Match the compiler's owned knowledge folders using registered product names. */
export function knowledgeProductOwner(path: string, knownProducts: readonly string[]) {
  const [root, folder, child, ...rest] = path.split("/");
  if (!folder || !child || !["assertions", "sources", "concepts", "artifacts"].includes(root)) return;
  if (knownProducts.includes(folder)) return folder;
  if (root === "artifacts" && rest.length && !folder.startsWith("_") && knownProducts.includes(child))
    return child;
}

/** A knowledge note's product tags. A missing `products` is shared (the compiler admits it for
 * every product), so it reads as `*`. GraphQL returns a missing list as `[]`, and product mode never
 * admits a note whose `products` is an explicit `[]`, so an empty list here means shared too. */
export function knowledgeProducts(
  products: string[] | string | null | undefined,
  path = "",
  knownProducts: readonly string[] = [],
): string[] {
  const owner = knowledgeProductOwner(path, knownProducts);
  if (owner) return [owner];
  return products == null || products === "" || (Array.isArray(products) && !products.length)
    ? ["*"]
    : Array.isArray(products)
      ? products
      : [products];
}
/** A record tagged `*` belongs to every product. */
export const inProduct = (products: string[] | undefined, product: string, includeUntagged = false) =>
  !product ||
  !!products?.includes(product) ||
  !!products?.includes("*") ||
  (includeUntagged && products?.length === 0);

// ---- What settles a claim. Attention reads an answered or replaced question from every authored
// declaration, in either direction: canonical Connections bullets (`resolves::`, `supersedes::`),
// their declared inverses on the question itself (`resolved-by::`, `addressed-by::`,
// `superseded-by::`) and map-shaped frontmatter connections. Decisions, Home and System read the
// same way here; the index's `resolvedByCount` sees only incoming `resolves::` bullets.
/** The claim fields a query selects for `settledBy`. */
export const SETTLING_FIELDS = [
  "aoId",
  "connectionsSection { workspace { fields { name values } } }",
  "frontmatter",
].join(" ");
export type Settled = { resolvedBy: string[]; supersededBy: string[] };
/** Each claim's answerers and successors by slug, keyed by path; a claim nothing settles is
 * absent. */
export function settledBy(claims: Declaring[]): Map<string, Settled> {
  const resolve = makeResolver(
    claims.map((c) => ({ key: c.path, aoId: c.aoId, notePath: c.path })),
  );
  const { edges } = canonicalEdges(declaredConnections(claims, resolve));
  const out = new Map<string, Settled>();
  for (const e of edges) {
    if (e.rel !== "resolves" && e.rel !== "supersedes") continue;
    const s = out.get(e.to) ?? { resolvedBy: [], supersededBy: [] };
    (e.rel === "resolves" ? s.resolvedBy : s.supersededBy).push(slugOf(e.from));
    out.set(e.to, s);
  }
  return out;
}
/** One claim's settlement flags and slugs from a `settledBy` map. */
export function settlement(settled: Map<string, Settled>, path: string) {
  const s = settled.get(path) ?? { resolvedBy: [], supersededBy: [] };
  return { ...s, resolved: s.resolvedBy.length > 0, superseded: s.supersededBy.length > 0 };
}
/** A question still waiting on an answer: not answered, not replaced by a newer question, and not
 * withdrawn or superseded in the claim's authored status. */
export const openQuestion = (c: Pick<Claim, "kind" | "status" | "resolved" | "superseded">) =>
  c.kind === "question" &&
  !c.resolved &&
  !c.superseded &&
  !["retracted", "superseded"].includes(c.status?.trim().toLowerCase() ?? "");

/** A claim note's prose and Connections lines, from its raw content (frontmatter included). */
export function claimBody(content: string) {
  const body = noteBody(content);
  const text = body.split(/^## /m)[0].trim();
  const section = body.match(/^## Connections\s*\n([\s\S]*?)(?=^## |$(?![\s\S]))/m)?.[1] ?? "";
  const connections = [...section.matchAll(/^- ([a-z-]+)::\s*\[\[([^\]|#]+)/gm)].map((m) => ({
    relation: m[1],
    slug: m[2].trim().split("/").pop()!,
  }));
  return { text, connections };
}

/** Wikilinks flattened to their labels, and bare `([[slug]])` citations dropped, for plain text. */
export const plain = (text: string) =>
  text
    .replace(/\s*\(\[\[[^\]|]+\]\](?:,\s*\[\[[^\]|]+\]\])*\)/g, "")
    .replace(/\[\[[^\]|]+\|([^\]]+)\]\]/g, "$1")
    .replace(/\[\[([^\]]+)\]\]/g, "$1")
    .replace(/\s+/g, " ")
    .trim();

/** The "## Open Tensions" bullets of phase-state.md. A bullet's trailing list of links is its
 * claims; `cf-NNN` anywhere in it names the conflict entries it covers. */
export function parseTensions(text: string): Tension[] {
  const section = text.match(/^## Open Tensions\s*\n([\s\S]*?)(?=^---|^## |(?![\s\S]))/m)?.[1] ?? "";
  return [...section.matchAll(/^- (.+)$/gm)].map(([, line], i) => {
    const said = line.replace(/\s*\((?:[^()]*\[\[[^\]]+\]\][^()]*)+\)/g, "").trim();
    const colon = said.indexOf(": ");
    const title = colon > 0 ? said.slice(0, colon) : said;
    return {
      key: `t${i + 1}`,
      title,
      text: colon > 0 ? said.slice(colon + 2) : "",
      slugs: uniq(linkTargets(line)),
      conflicts: cfIds(line),
    };
  });
}

type RawConflict = {
  title: string;
  ref: unknown;
  assertions: { path: string }[];
  fields: { label: string; value: string }[];
};
export function toConflict(raw: RawConflict, claimOf?: ReturnType<typeof indexClaims>): Conflict {
  const fields = Object.fromEntries(
    raw.fields.map((f) => [f.label, f.value === "—" ? "" : f.value]),
  );
  const state = fields.State || "open";
  const pair = linkTargets(fields.Assertions ?? "").map((target) => ({
    target,
    path: claimOf?.(target)?.path,
  }));
  return {
    id: raw.title.match(/^cf-\d+/)?.[0] ?? raw.title,
    ref: raw.ref,
    pair: pair.map(({ path, target }) => path ?? target),
    claims: uniq([
      ...raw.assertions.map((a) => a.path),
      ...pair.flatMap(({ path }) => path ? [path] : []),
    ]),
    state,
    open: state.startsWith("open"),
    blocking: conflictImpact(raw) === "blocking",
    dependents: [
      // AO records model dependents as "X rests on Y" and artifact dependents as "X cites Y".
      ...(fields["Dependent reasons"] ?? "").matchAll(/([\w-]+) (rests on|cites) ([\w-]+)/g),
    ].map((m) => ({
      slug: m[1],
      on: m[3],
      ...(m[2] === "cites" ? { kind: "artifact" as const } : {}),
    })),
    fields,
  };
}
/** Open before settled, blocking before sideline, then by id. */
export const conflictOrder = (a: Conflict, b: Conflict) =>
  Number(b.open) - Number(a.open) ||
  Number(b.blocking) - Number(a.blocking) ||
  a.id.localeCompare(b.id);

type RawRecord = { title: string; content?: string | null; ref: unknown };
const record = (raw: RawRecord): Record<string, unknown> => {
  try {
    const value: unknown = JSON.parse(raw.content ?? "null");
    return value && typeof value === "object" ? (value as Record<string, unknown>) : {};
  } catch {
    return {};
  }
};
export function toModelQuestion(raw: RawRecord): ModelQuestion {
  const r = record(raw);
  return {
    slug: string(r.q) ?? raw.title,
    gates: strings(r.gates),
    note: string(r.note),
    products: productsOf(r.products, raw.ref as Parameters<typeof productsOf>[1]),
    ref: raw.ref,
  };
}
export function toScopeCall(raw: RawRecord): ScopeCall {
  const r = record(raw);
  const note = string(r.note);
  return {
    id: string(r.id) ?? raw.title,
    section: string(r.section) ?? "Other",
    q: string(r.q) ?? raw.title,
    why: string(r.why),
    note,
    options: (Array.isArray(r.options) ? r.options : []).flatMap((o) =>
      o && typeof o === "object" && "id" in o && "t" in o
        ? [{ id: String(o.id), t: String(o.t) }]
        : [],
    ),
    suggest: string(r.suggest),
    touches: uniq([...strings(r.touches), ...strings(r.governs)]),
    settles: strings(r.settles),
    gatedBy: string(r.gated_by),
    contested: r.agreement === "contested",
    decision: string(r.decision) ?? string(r.settled),
    conflicts: cfIds(note ?? ""),
    supportedBy: strings(r.supported_by),
    products: productsOf(r.products, raw.ref as Parameters<typeof productsOf>[1]),
    ref: raw.ref,
  };
}

/** Entries are top-level `## YYYY-MM-DD — Title` headings. The format note's example sits in a
 * blockquote, so it never matches. */
export function parseLog(text: string): LogEntry[] {
  const body = noteBody(text);
  const heads = [...body.matchAll(/^## (\d{4}-\d{2}-\d{2}) [—–-] (.+)$/gm)];
  return heads.map((m, i) => {
    const chunk = body.slice(m.index! + m[0].length, heads[i + 1]?.index ?? body.length);
    const field = (name: string) =>
      chunk
        .match(
          new RegExp(
            `\\*\\*${name}:\\*\\*\\s*([\\s\\S]*?)(?=\\n\\*\\*[A-Z][^*\\n]*:\\*\\*|$(?![\\s\\S]))`,
          ),
        )?.[1]
        .trim() || undefined;
    return {
      date: m[1],
      title: m[2].trim(),
      why: field("Why"),
      rejected: field("Rejected"),
      revisitIf: field("Revisit if"),
      confirmedBy: field("Confirmed by"),
      slugs: uniq(links(chunk)),
    };
  });
}

// ---- Who can answer. No field records it, so only an explicit phrase counts: "For Ana and
// Ben", "(For Ops IT; needed for Phase 1.)", "Dana decides, with Ana", "held open for Dana".
const NAME = "[A-Z][a-z]+(?: [A-Z][A-Za-z]+)?";
const NOT_A_PARTY = /^(example|instance|now|each|every|this|that|these|those|a|an|all)\b/i;
export function answerers(text: string): string[] {
  const phrases: string[] = [];
  for (const m of text.matchAll(/(?:^|[.?!(]\s*)For ([^.;:)\n]{2,60})[.;)]/gm))
    if (!NOT_A_PARTY.test(m[1])) phrases.push(m[1]);
  for (const m of text.matchAll(new RegExp(`\\b(${NAME}) decides(?:,? with ([^,.;\\n]+))?`, "g")))
    phrases.push(m[1], m[2] ?? "");
  for (const m of text.matchAll(new RegExp(`held open for (${NAME})`, "g"))) phrases.push(m[1]);
  // "Alex Rivera to be asked", "Ops IT to be asked": a person, or a team named in capitals.
  for (const m of text.matchAll(/\b((?:[A-Z][A-Za-z]* ){0,2}[A-Z][A-Za-z]*) to be asked\b/g))
    phrases.push(m[1]);
  return uniq(
    phrases
      .flatMap((p) => p.split(/,| and | or | with /))
      .map((p) => p.trim().replace(/^the /i, ""))
      .filter(Boolean)
      .map((p) => p[0].toUpperCase() + p.slice(1)),
  );
}
// ---- Model references written `kind:id`, as questions gate and scope calls and constraints name
// them. A few kinds go by a shorter name there; `field:collection.field` names a field, not a record.
const KIND_ALIAS: Record<string, string> = { auth: "auth-scheme" };
export type ModelToken = { key: string; kind: string; id: string; field?: string };
/** `auth:partner-sign-in` → the `auth-scheme:partner-sign-in` row's key; `field:budget_lines.amount`
 * → the `collection:budget_lines` row's key and the field `amount`. */
export function modelToken(token: string): ModelToken {
  const at = token.indexOf(":");
  const kind = at > 0 ? token.slice(0, at) : "";
  const id = at > 0 ? token.slice(at + 1) : token;
  if (kind === "field" && id.includes(".")) {
    const [collection, ...rest] = id.split(".");
    return { key: `collection:${collection}`, kind: "field", id, field: rest.join(".") };
  }
  const real = KIND_ALIAS[kind] ?? kind;
  return { key: `${real}:${id}`, kind: real, id };
}
/** A row whose title is only its identifier reads as words: `draft-to-scheduled` → `draft → scheduled`. */
export function readableId(kind: string, id: string) {
  const to = kind === "transition" ? id.match(/^(.+?)-to-(.+)$/) : null;
  return to ? `${to[1].replace(/_/g, " ")} → ${to[2].replace(/_/g, " ")}` : id;
}

// ---- Product labels: the registry table in .kb/config/products.md, `| \`slug\` | Label | ... |`.
export function parseProducts(text: string): Map<string, string> {
  return new Map(
    [...text.matchAll(/^\|\s*`([a-z0-9-]+)`\s*\|\s*([^|]+?)\s*\|/gm)].map((m) => [m[1], m[2]]),
  );
}
/** A product's label from the registry, else its slug title-cased. */
export const productLabel = (labels: Map<string, string> | undefined, slug: string) =>
  labels?.get(slug) ??
  slug
    .split("-")
    .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
    .join(" ");

/** A first name becomes a full name only when exactly one known speaker carries it. */
export function fullNames(claims: Iterable<Claim>) {
  const byFirst = new Map<string, Set<string>>();
  for (const c of claims) {
    // A person's name only: "Finance (reported by Alex Rivera)" is not one.
    if (!c.speaker || !/^[A-Z][\w'’-]+(?: [A-Z][\w'’-]+)+$/.test(c.speaker)) continue;
    const first = c.speaker.split(" ")[0];
    byFirst.set(first, (byFirst.get(first) ?? new Set()).add(c.speaker));
  }
  return (name: string) => {
    const full = byFirst.get(name);
    return full?.size === 1 ? [...full][0] : name;
  };
}

export type QuestionRow = {
  claim: Claim;
  model?: ModelQuestion;
  gates: string[];
  calls: ScopeCall[];
  /** People or roles the question's own text or its model note names; empty when not stated. */
  who: string[];
};
export function questionRows(
  claims: Claim[],
  questions: ModelQuestion[],
  calls: ScopeCall[],
  expand: (name: string) => string,
): QuestionRow[] {
  const modelOf = new Map(questions.map((q) => [q.slug, q]));
  return claims
    .filter((c) => c.kind === "question")
    .map((claim) => {
      const model = modelOf.get(claim.slug);
      return {
        claim,
        model,
        gates: model?.gates ?? [],
        calls: calls.filter((s) => s.settles.includes(claim.slug) || s.gatedBy === claim.slug),
        who: uniq(answerers(`${claim.text ?? ""}\n${model?.note ?? ""}`).map(expand)),
      };
    })
    .sort(
      (a, b) =>
        b.gates.length - a.gates.length ||
        (b.claim.date ?? "").localeCompare(a.claim.date ?? "") ||
        a.claim.slug.localeCompare(b.claim.slug),
    );
}

export type Tagged = { slug: string; tag?: string };
/** The two columns of a brief. Conflicts that share one claim read as that claim against the
 * others; otherwise each conflict is its own pair. */
export function sidesOf(conflicts: Conflict[]): { key: string; left: Tagged[]; right: Tagged[] }[] {
  const pairs = conflicts.filter((c) => c.pair.length === 2);
  const common =
    pairs.length > 1
      ? pairs[0].pair.find((s) => pairs.every((c) => c.pair.includes(s)))
      : undefined;
  if (common)
    return [
      {
        key: "shared",
        left: [{ slug: common }],
        right: pairs.map((c) => ({ slug: c.pair.find((s) => s !== common)!, tag: c.id })),
      },
    ];
  return pairs.map((c) => ({
    key: c.id,
    left: [{ slug: c.pair[0] }],
    right: [{ slug: c.pair[1] }],
  }));
}

/** Scope calls that would settle a tension: they name its conflict, or settle or wait on one of
 * its question claims. */
export const callsFor = (calls: ScopeCall[], slugs: string[], conflicts: string[]) =>
  calls.filter(
    (s) =>
      s.conflicts.some((id) => conflicts.includes(id)) ||
      s.settles.some((q) => slugs.includes(q)) ||
      (s.gatedBy !== undefined && slugs.includes(s.gatedBy)),
  );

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
    why: `${plain((claim.text ?? "").split(/\n\s*\n/)[0]) || claim.headline} [[${claim.slug}]]`,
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
      `/ao-kb:process prep for the client meeting: ${ask} to settle "${o.title}"${ids.length ? ` (${ids.join(", ")})` : ""}${forProduct(o.product)}.`,
      o.claims.length ? `Claims: ${paths(o.claims)}.` : "",
      ...o.calls.map((s) => `Options for ${s.id}: ${s.options.map((x) => x.id).join(", ")}.`),
      "Show what each side or option moves in the model and what rests on the answer.",
    ]
      .filter(Boolean)
      .join(" ");
  },
  tensionBrief: (o: { title: string; claims: (Claim | undefined)[]; product: string }) =>
    `/ao-kb:generate tension brief for "${o.title}"${forProduct(o.product)}. Claims: ${paths(o.claims)}. Find the claims on each side and name who should decide.`,
  recordResolution: (conflicts: Conflict[], claimOf: (slug: string) => Claim | undefined) =>
    `/ao-kb:curate record the resolution of ${conflicts.map((c) => c.id).join(" and ")} in .kb/curation/_conflicts.md once I tell you which side won. ` +
    conflicts.map((c) => `${c.id}: ${paths(c.pair.map(claimOf))}.`).join(" ") +
    " Set State to resolved-team, set Winner and write a Resolution line. Change nothing until I name the winner.",
  agenda(rows: QuestionRow[], product: string) {
    const who = uniq(rows.flatMap((r) => r.who));
    return [
      `/ao-kb:process prep for the client meeting: draft an agenda${who.length ? ` for ${who.join(", ")}` : ""}${forProduct(product)}.`,
      `Cover these ${rows.length} open questions, ranked by the model rows each holds up, with the current working belief for each:`,
      ...rows.map(
        (r) => `- ${r.claim.path}${r.gates.length ? ` (holds up ${r.gates.join(", ")})` : ""}`,
      ),
    ].join("\n");
  },
  scopeAsk: (s: ScopeCall, product: string) =>
    `/ao-kb:process prep for the client meeting: scope call ${s.id}${forProduct(product || s.products.join(", "))}. Options: ${s.options.map((o) => o.id).join(", ")}. ` +
    `List what each option moves in the model${s.touches.length ? ` (${s.touches.join(", ")})` : ""} and who decides.`,
  scopeRecord: (s: ScopeCall, product: string) => {
    const source = (s.ref as Parameters<typeof productsOf>[1])?.notePath ??
      "artifacts/_assets/_model/scope-questions.yaml";
    const [owner] = productsOf(null, { notePath: source });
    const log = owner ? `products/${owner}/decisions.md` : "decisions.md";
    const scope = owner || product || s.products.filter((name) => name !== "*").join(", ");
    return `/ao-kb:curate record the answer to scope call ${s.id}${forProduct(scope)} once I tell you which option was chosen (${s.options.map((o) => o.id).join(", ")}). ` +
      `Update ${source}${s.touches.length ? ` and the rows it touches (${s.touches.join(", ")})` : ""}, and propose an entry for ${log}. Append nothing to ${log} until I confirm.`;
  },
  logDraft: (claim: Claim, logPath: string) =>
    `/ao-kb:curate propose an entry for ${logPath} from ${claim.path}${forProduct(claim.products.filter((p) => p !== "*").join(", "))}.` +
    (claim.connections.length
      ? ` Use its linked claims for Why and Rejected: ${claim.connections.map((c) => `${c.slug} (${c.relation})`).join(", ")}.`
      : "") +
    ` Tell me what Revisit if should be and who on the client's side should confirm. Append nothing to ${logPath} until I confirm.`,
  logAppend: (claim: Claim, entry: string, logPath: string) =>
    `/ao-kb:curate append this entry to ${logPath}, newest first, for ${claim.path}. Fill each bracketed gap with me first, and do not append without a Confirmed by name.\n\n${entry}`,
};
