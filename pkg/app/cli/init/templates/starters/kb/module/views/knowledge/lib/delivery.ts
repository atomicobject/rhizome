/** The Definition & delivery area's records and rules: scope model rows by horizon, the scope
 * source's in and out lists, phase standing and exit criteria, expected deliverables against the
 * artifacts that exist, and the requests each tab hands an agent. Pure and kit-free, so
 * `node --experimental-strip-types` can import it; the view does the reads. */
import { noteBody } from "./locators.ts";
import { productsOf } from "./model.ts";

export const uniq = <T>(xs: T[]) => [...new Set(xs)];
const wikilinks = (text: string) =>
  [...text.matchAll(/\[\[([^\]|#]+)/g)].map((m) => m[1].trim().split("/").pop()!);
const unlink = (text: string) =>
  text.replace(/\[\[[^\]|]+\|([^\]]+)\]\]/g, "$1").replace(/\[\[([^\]]+)\]\]/g, "$1");
const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
/** `project-brief` → `Project brief`. */
export const titled = (slug: string) =>
  slug.charAt(0).toUpperCase() + slug.slice(1).replace(/[-_]/g, " ");
const absent = (v?: string) => !v || /^(none|—|-|n\/a)$/i.test(v.trim());

// ---- Scope: model rows of the kinds that say what is being built and when.
export const SCOPE_KINDS = [
  "goal",
  "capability",
  "feature",
  "requirement",
  "constraint",
  "quality",
  "indicator",
  "release",
  "effort",
  "bet",
];
/** Kinds whose references the tab follows, so their rows are read with resolved links. */
export const LINKED_KINDS = ["feature", "requirement", "constraint"];

export type Link = { value: string; ref?: unknown };
export type ScopeRow = {
  kind: string;
  id: string;
  title: string;
  ref: unknown;
  /** Authored fields by their YAML name: `statement`, `horizon`, `gated_by`... */
  v: Record<string, unknown>;
  /** References the index resolved, by field name. */
  links: Record<string, Link[]>;
  products: string[];
  /** Claims in supported_by, or null for a kind with no such field. */
  claims: number | null;
};
type RawRow = Record<string, unknown> & {
  title: string;
  aoValue?: string | null;
  ref: unknown;
  workspace?: {
    fields: { name: string; links: { value: string; resolved: boolean; ref?: unknown }[] }[];
  } | null;
};
/** `v_gated_5f_by` → `gated_by`. */
const fieldName = (graphqlName: string) =>
  graphqlName.slice(2).replace(/_5f_/g, "_").replace(/_2d_/g, "-");
export function toScopeRow(kind: string, raw: RawRow): ScopeRow {
  const v: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(raw))
    if (key.startsWith("v_")) v[fieldName(key)] = value;
  const links: Record<string, Link[]> = {};
  for (const f of raw.workspace?.fields ?? [])
    if (f.links.length)
      links[fieldName(f.name)] = f.links.map((l) => ({
        value: l.value,
        ref: l.resolved ? l.ref : undefined,
      }));
  return {
    kind,
    id: raw.aoValue ?? (typeof v.code === "string" ? v.code : undefined) ?? raw.title,
    title: raw.title,
    ref: raw.ref,
    v,
    links,
    products: productsOf(raw.aoProductTags ?? v.products, raw.ref as Parameters<typeof productsOf>[1]),
    claims:
      "supported_by" in v ? (Array.isArray(v.supported_by) ? v.supported_by.length : 0) : null,
  };
}
export const str = (r: ScopeRow, field: string) => {
  const value = r.v[field];
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
};
/** What a row is called in a list: its name or text, never a bare identifier when it has words. */
export const rowLabel = (r: ScopeRow) =>
  str(r, "name") ?? str(r, "t") ?? str(r, "statement") ?? str(r, "metric") ?? r.title;

export type Placed = { row: ScopeRow; own: boolean };
export type Lane = { capability?: ScopeRow; cells: Record<string, Placed[]> };
export const NO_HORIZON = "unset";
/** One lane per capability with its features placed by horizon. A feature with no horizon of its
 * own takes its capability's; with neither, it lands in `unset`. Features naming no known
 * capability share a last lane. */
export function horizonGrid(
  capabilities: ScopeRow[],
  features: ScopeRow[],
  horizons: string[],
): Lane[] {
  const order = (h?: string) => (h && horizons.includes(h) ? horizons.indexOf(h) : horizons.length);
  const lanes = [...capabilities]
    .sort(
      (a, b) =>
        order(str(a, "horizon")) - order(str(b, "horizon")) ||
        rowLabel(a).localeCompare(rowLabel(b)),
    )
    .map((capability): Lane => ({ capability, cells: {} }));
  const byId = new Map(lanes.map((l) => [l.capability!.id, l]));
  const loose: Lane = { cells: {} };
  for (const row of features) {
    const lane =
      byId.get(row.links.capability?.[0]?.value ?? str(row, "capability") ?? "") ?? loose;
    const own = str(row, "horizon");
    const h = own ?? (lane.capability && str(lane.capability, "horizon")) ?? NO_HORIZON;
    (lane.cells[h] ??= []).push({ row, own: !!own });
  }
  return Object.keys(loose.cells).length ? [...lanes, loose] : lanes;
}

// ---- The scope source: one section of a source note, each bullet ending in the claim that records it.
export type ScopeBullet = {
  label?: string;
  text: string;
  claims: string[];
  out: boolean;
  items: string[];
};
export function parseScopeSource(content: string, section: string): ScopeBullet[] {
  const body = noteBody(content);
  const lines =
    body.match(
      new RegExp(`^## ${escapeRe(section)}\\s*\\n([\\s\\S]*?)(?=^## |$(?![\\s\\S]))`, "m"),
    )?.[1] ?? "";
  return [...lines.matchAll(/^- (.+)$/gm)].map(([, line]) => {
    const said = unlink(line.replace(/\s*→\s*(?:\[\[[^\]]+\]\][,;\s]*)+$/, "")).trim();
    const colon = said.indexOf(": ");
    const label = colon > 0 && colon < 40 ? said.slice(0, colon) : undefined;
    const text = label ? said.slice(colon + 2) : said;
    const out = /^not included\b/i.test(said);
    return {
      label,
      text,
      claims: uniq(wikilinks(line)),
      out,
      items: out
        ? text
            .replace(/\.$/, "")
            .split(/,\s*/)
            .map((s) => s.charAt(0).toUpperCase() + s.slice(1))
        : [],
    };
  });
}

// ---- Phase standing, from the three phase files Rhizome does not index.
/** `cross-phase` → `Cross-phase`. */
export const phaseLabel = (slug: string) => slug.charAt(0).toUpperCase() + slug.slice(1);
/** `00_Orient` → `orient`. */
export const phaseSlug = (name: string) => name.trim().toLowerCase().replace(/^\d+_/, "");
export type PhaseState = {
  phase?: string;
  entered?: string;
  iterations?: string;
  lastIngestion?: string;
  lastCuration?: string;
  lastBriefing?: string;
  lastBriefingTrack?: string;
  /** The "N of M exit criteria met" line, as the file states it. */
  exit?: { met: number; of: number };
  next?: string;
};
export function parsePhaseState(text: string): PhaseState {
  const field = (name: string) => {
    const value = text.match(new RegExp(`^\\*\\*${name}\\*\\*:\\s*(.+)$`, "m"))?.[1].trim();
    return absent(value) ? undefined : value;
  };
  const exit = text.match(/\*\*(\d+) of (\d+) exit criteria met\.?\*\*/);
  const next = text.match(/^## Next Briefing\s*\n([\s\S]*?)(?=^## |^---|$(?![\s\S]))/m)?.[1];
  return {
    phase: field("phase"),
    entered: field("entered"),
    iterations: field("iterations_completed"),
    lastIngestion: field("last_ingestion"),
    lastCuration: field("last_curation"),
    lastBriefing: field("last_briefing"),
    lastBriefingTrack: field("last_briefing_track"),
    exit: exit ? { met: Number(exit[1]), of: Number(exit[2]) } : undefined,
    next:
      next
        ?.replace(/<!--[\s\S]*?-->/g, "")
        .replace(/^_|_$/gm, "")
        .replace(/\s+/g, " ")
        .trim() || undefined,
  };
}

export type Criterion = { slug: string; needs: string; description: string };
export type Phase = {
  slug: string;
  question?: string;
  uncertainty?: string;
  exitTitle?: string;
  exit: string[];
  locks: Criterion[];
};
/** phases.md: one `## slug` section per phase, with its lock table and exit criteria bullets. */
export function parsePhases(text: string): Phase[] {
  const body = noteBody(text);
  const heads = [...body.matchAll(/^## (.+)$/gm)];
  return heads.flatMap((m, i) => {
    const chunk = body.slice(m.index! + m[0].length, heads[i + 1]?.index ?? body.length);
    const exit = chunk.match(
      /^### Exit Criteria\s*[—–-]\s*(.+)\n([\s\S]*?)(?=^### |^---|$(?![\s\S]))/m,
    );
    if (!exit) return [];
    const locks =
      chunk.match(/^### Assertions This Phase Locks\s*\n([\s\S]*?)(?=^### |$(?![\s\S]))/m)?.[1] ??
      "";
    return [
      {
        slug: phaseSlug(m[1]),
        question: chunk.match(/^\*\*Question\*\*:\s*(.+)$/m)?.[1].trim(),
        uncertainty: chunk.match(/^\*\*Uncertainty\*\*:\s*(.+)$/m)?.[1].trim(),
        exitTitle: exit[1].trim(),
        exit: [...exit[2].matchAll(/^- (.+)$/gm)].map((b) => b[1].trim()),
        locks: [...locks.matchAll(/^\|\s*`([^`]+)`\s*\|\s*([^|]+?)\s*\|\s*([^|]+?)\s*\|/gm)].map(
          (r) => ({
            slug: r[1],
            needs: r[2],
            description: r[3],
          }),
        ),
      },
    ];
  });
}

export type Tracked = { status: string; confidence?: string; sources?: string };
/** phase-detail.md's Exit Criteria Coverage rows, by criterion slug. The format example sits in a
 * code fence and never counts. */
export function parseCoverage(text: string): Map<string, Tracked> {
  const section = (
    noteBody(text).match(/^## Exit Criteria Coverage\s*\n([\s\S]*?)(?=^## |$(?![\s\S]))/m)?.[1] ??
    ""
  )
    .replace(/```[\s\S]*?```/g, "")
    .replace(/<!--[\s\S]*?-->/g, "");
  return new Map(
    [
      ...section.matchAll(/^\|\s*`([^`]+)`\s*\|\s*([^|]*?)\s*\|\s*([^|]*?)\s*\|\s*([^|]*?)\s*\|/gm),
    ].map((r) => [
      r[1],
      {
        status: r[2],
        confidence: absent(r[3]) ? undefined : r[3],
        sources: absent(r[4]) ? undefined : r[4],
      },
    ]),
  );
}

export type ClaimStat = {
  phase?: string | null;
  confidence?: string | null;
  products?: string[] | null;
};
export const CONFIDENCES = ["validated", "hypothesis", "guess"];
/** Claims per phase and confidence, in the order the phases file lists phases; others follow. */
export function coverage(claims: ClaimStat[], phases: string[]) {
  const slugs = uniq([
    ...phases,
    ...claims
      .map((c) => c.phase ?? "")
      .filter(Boolean)
      .sort(),
  ]);
  return slugs
    .map((phase) => {
      const own = claims.filter((c) => c.phase === phase);
      const by = Object.fromEntries(
        CONFIDENCES.map((c) => [c, own.filter((a) => a.confidence === c).length]),
      );
      return { phase, total: own.length, by };
    })
    .filter((row) => row.total || phases.includes(row.phase));
}

// ---- Deliverables: what each phase expects against the artifacts that exist.
export type Expected = { phase: string; items: string[][] };
/** expected-artifacts.yaml: `phase: [name, other|alternative]` lines under `expected_artifacts:`. */
export function parseExpected(text: string): Expected[] {
  const block = (text.split(/^expected_artifacts:\s*$/m)[1] ?? "").split(/^\S/m)[0];
  return [...block.matchAll(/^\s+([\w-]+):\s*\[([^\]]*)\]/gm)].map((m) => ({
    phase: m[1],
    items: m[2]
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean)
      .map((s) => s.split("|").map((a) => a.trim())),
  }));
}

export type Art = {
  path: string;
  ref: unknown;
  name?: string | null;
  headline?: string | null;
  status?: string | null;
  layer?: string | null;
  artifactType?: string | null;
  graphSyncedAt?: string | null;
  products: string[];
  placeholder: boolean;
  claimRefs: number;
  sourceRefs: number;
};
export type Sync = "none" | "never" | "stale" | "current";
export type Deliverable = {
  name: string;
  label: string;
  expected: boolean;
  artifact?: Art;
  state: "unknown" | "missing" | "placeholder" | "present";
  sync: Sync;
};
const stem = (path: string) => path.split("/").pop()!.replace(/\.md$/, "");
const day = (stamp?: string | null) => stamp?.match(/\d{4}-\d{2}-\d{2}/)?.[0];
/** Expected deliverables per phase, then artifacts in that phase the list does not expect. An
 * artifact is stale when the graph took in sources after its last sync. */
export function deliverables(expected: Expected[], arts: Art[], lastIngestion?: string, artifactsComplete = true) {
  const used = new Set<Art>();
  const ingested = day(lastIngestion);
  const row = (name: string, isExpected: boolean, artifact?: Art): Deliverable => {
    const synced = day(artifact?.graphSyncedAt);
    return {
      name,
      label: artifact?.name || titled(name),
      expected: isExpected,
      artifact,
      state: !artifact
        ? artifactsComplete ? "missing" : "unknown"
        : artifact.placeholder ? "placeholder" : "present",
      sync: !artifact
        ? "none"
        : !synced
          ? "never"
          : ingested && synced < ingested
            ? "stale"
            : "current",
    };
  };
  const groups = expected.map(({ phase, items }) => ({
    phase,
    rows: items.map((alternatives) => {
      const artifact = arts.find(
        (a) => alternatives.includes(a.artifactType ?? "") || alternatives.includes(stem(a.path)),
      );
      if (artifact) used.add(artifact);
      return row(alternatives[0], true, artifact);
    }),
  }));
  for (const a of arts) {
    if (used.has(a) || !a.layer) continue;
    let group = groups.find((g) => g.phase === a.layer);
    if (!group) groups.push((group = { phase: a.layer, rows: [] }));
    group.rows.push(row(a.artifactType ?? stem(a.path), false, a));
  }
  return groups;
}

// The prompt whose `artifactType` frontmatter names each deliverable, in .kb/prompts/.
const PROMPT: Record<string, string> = {
  "project-brief": "generate-project-brief",
  personas: "generate-persona",
  "business-drivers": "generate-business-drivers",
  "ecosystem-map": "generate-ecosystem-map",
  "competitive-landscape": "generate-competitive-landscape",
  "vision-and-strategy": "generate-vision-and-strategy",
  "journey-maps": "generate-journey-map",
  features: "draft-features",
  architecture: "generate-architecture",
  "data-model": "generate-data-model",
  "stack-rationale": "generate-stack-rationale",
  "design-system": "generate-design-system",
  "scaffold-spec": "generate-scaffold-spec",
  glossary: "generate-glossary",
  risks: "generate-risks",
  "outstanding-items": "generate-outstanding-questions",
};
// Deliverables the system-model skill builds from the product model (site-pages.yaml: render: model).
const FROM_MODEL = ["status-catalog", "lifecycle", "screen-map", "flows-by-user"];
/** Who writes a deliverable, as the Written by column names it. */
export const writer = (name: string) =>
  PROMPT[name] ??
  (FROM_MODEL.includes(name)
    ? "system-model skill"
    : name === "prototype"
      ? "definition skill"
      : "generate skill");

// ---- Briefings an agent writes from the graph.
export const BRIEFINGS = [
  {
    type: "definition-briefing",
    label: "Definition briefing",
    ask: "definition briefing",
    audience: "Definition Track: what to learn next",
  },
  {
    type: "iteration-plan",
    label: "Iteration plan",
    ask: "iteration plan",
    audience: "Implementation Track: what to build next",
  },
  {
    type: "iteration-review",
    label: "Iteration review",
    ask: "iteration review",
    audience: "Client stakeholders: what the last iteration showed",
  },
  {
    type: "meeting-prep",
    label: "Meeting prep",
    ask: "prep for the client meeting",
    audience: "The next client session: which questions to bring",
  },
];
export const OTHER_BRIEFS = [
  {
    type: "phase-readiness",
    label: "Phase readiness",
    audience: "Can the project move to the next phase",
  },
  {
    type: "tension-brief",
    label: "Tension brief",
    audience: "Conflicts across viability, feasibility, usability and delivery",
  },
  {
    type: "definition-readiness-brief",
    label: "Definition readiness brief",
    audience: "Whether a feature area is ready to specify",
  },
  {
    type: "play-classification",
    label: "Play classification",
    audience: "Which play fits a feature area",
  },
];

// ---- Requests for an agent. The view writes nothing; each names the exact files and records.
const forProduct = (product: string) => (product ? `, product ${product}` : "");
export const REQUESTS = {
  generate(d: Deliverable, phase: string, product: string) {
    const where = d.artifact ? ` Replace the placeholder at ${d.artifact.path}.` : "";
    if (FROM_MODEL.includes(d.name))
      return `Using the kb skill (references/model.md), regenerate the model notes and build the ${d.label.toLowerCase()} (${d.name}) from the graph model in model/${forProduct(product)}.${where}`;
    if (d.name === "prototype")
      return `Using the kb skill (references/brief.md), outline the prototype from the graph model${forProduct(product)}.`;
    const prompt = PROMPT[d.name];
    return `Using the kb skill (references/brief.md), generate ${d.label.toLowerCase()} (${d.name}, ${phase} phase)${prompt ? ` using the ${prompt} prompt` : ""}${forProduct(product)}.${where} Cite the claims it rests on.`;
  },
  syncArtifact: (d: Deliverable) =>
    `Using the kb skill (references/curate.md), bring ${d.artifact!.path} back in step with the assertion graph: list the claims added or changed since it last synced and update the artifact.`,
  readiness: (phase: string, next: string | undefined, product: string) =>
    `Using the kb skill (references/brief.md), assess phase readiness: can the project move from ${phaseLabel(phase)}${next ? ` to ${phaseLabel(next)}` : ""}${forProduct(product)}? ` +
    `Link claims to each ${phaseLabel(phase)} exit criterion in .kb/config/phase-detail.md, and report met, partial or unmet for each, by product.`,
  briefing: (ask: string, product: string) =>
    `Using the kb skill (references/brief.md), prepare a ${ask}${forProduct(product)}.`,
  brief: (label: string, product: string) =>
    `Using the kb skill (references/brief.md), prepare a ${label.toLowerCase()}${forProduct(product)}.`,
  triage: (ids: string[], open: number) =>
    `Using the kb skill (references/curate.md), go through the open follow-ups (${open} open). ` +
    (ids.length
      ? `Start with these ${ids.length} that are overdue or due today: ${ids.join(", ")}. `
      : "") +
    "For each, check later sources for whether it was done, and propose done, keep or drop with the evidence. Write nothing until I confirm.",
  ownerLists: () =>
    "Using the kb skill (references/brief.md), for each owner with open follow-ups, draft a short message listing their open follow-ups, overdue first, with the source each came from. Do not send anything.",
};
