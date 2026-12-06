// Data hooks for the vault views: adapt the one outline read (lib/outline.ts, SPEC-0145 US3)
// to the view model the four views render, and page claims on demand.
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { graphql } from "@rhizome/kit";
import {
  areaMembership,
  createSourceResolver,
  readClaimDots,
  readClaims,
  readDrawnCounts,
  readOutline,
  type Outline,
} from "../lib/outline.ts";
import { claimBody, plain } from "../lib/decisions.ts";
import { readVaultText } from "../lib/passage.ts";
import type {
  AreaVM,
  ClaimDetailVM,
  ClaimDotSet,
  ClaimPage,
  ClaimScope,
  ConceptVM,
  DotScope,
  DrawnClass,
  DrawnCounts,
  FindingVM,
  SourceVM,
  VaultOutline,
} from "./model.ts";

const PROBLEMS: Record<string, FindingVM["citations"][number]["problem"]> = {
  unresolved: "missing",
  "not-member": "not-member",
  superseded: "superseded",
  withdrawn: "withdrawn",
  edited: "edited",
  restricted: "restricted",
};

const isoDate = (s: string | null) =>
  s && /^\d{4}-\d{2}-\d{2}/.test(s) && !Number.isNaN(Date.parse(s.slice(0, 10)))
    ? s.slice(0, 10)
    : null;

/** Week counts (keyed by the Monday) rolled up to `YYYY-MM`, ascending. */
const monthly = (weeks: Record<string, number>) => {
  const out = new Map<string, number>();
  for (const [week, n] of Object.entries(weeks))
    out.set(week.slice(0, 7), (out.get(week.slice(0, 7)) ?? 0) + n);
  return [...out].sort().map(([month, count]) => ({ month, count }));
};

/** Pure adapter from the outline read to the view model; exported for tests. */
export function toVaultOutline(o: Outline): VaultOutline {
  const months = new Set<string>();
  const areas: AreaVM[] = o.areas.map((a) => {
    const perMonth = new Map<string, number>();
    for (const [start, n] of Object.entries(a.periods)) {
      if (!start) continue;
      const m = start.slice(0, 7);
      months.add(m);
      perMonth.set(m, (perMonth.get(m) ?? 0) + n);
    }
    const changed = new Set([
      ...(a.since?.edited ?? []),
      ...(a.since?.superseded ?? []),
      ...(a.since?.withdrawn ?? []),
    ]);
    return {
      id: a.path,
      title: a.title,
      parentId: a.parent,
      depth: a.depth,
      childIds: a.children,
      conceptIds: a.concepts,
      domains: a.domains,
      products: a.products,
      summary: a.summary,
      summarizedAt: a.summarizedAt,
      findings: a.findings.map((f) => ({
        text: f.text,
        citations: f.citations.map((c) => {
          const problem = f.problems.find((p) => p.target === c.target);
          return {
            path: c.path ?? c.target,
            title: c.headline ?? c.target,
            ...(problem && PROBLEMS[problem.reason] ? { problem: PROBLEMS[problem.reason] } : {}),
          };
        }),
      })),
      stats: {
        members: a.members,
        byKind: a.kinds,
        byConfidence: a.confidence,
        perMonth: [...perMonth].sort().map(([month, count]) => ({ month, count })),
        openRisks: a.risks,
        decisions: a.decisions,
        restricted: a.restricted,
        newSince: a.since?.claims ?? 0,
        changedCitations: changed.size,
        newSources: a.since?.sources ?? 0,
        byKindConfidence: a.kindConfidence,
        decisionsPerWeek: Object.entries(a.decisionWeeks).map(([week, count]) => ({ week, count })),
        decisionsPerMonth: monthly(a.decisionWeeks),
        perWeek: Object.entries(a.weeks).map(([week, count]) => ({ week, count })),
        home: a.home,
        homePerWeek: Object.entries(a.homeWeeks).map(([week, count]) => ({ week, count })),
      },
      related: a.related.map((r) => ({ id: r.path, shared: r.shared })),
      tooBig: a.tooBig,
      ...(a.pin && a.depth === 0 ? { pin: a.pin } : {}),
    };
  });
  const concepts: ConceptVM[] = o.concepts.map((c) => ({
    id: c.path,
    title: c.name ?? c.title,
    headline: c.headline,
    members: c.members,
    byKind: c.kinds,
    byConfidence: c.confidence,
    areaIds: c.areas,
  }));
  const sources: SourceVM[] = o.sources.map((s) => ({
    id: s.path,
    ...(s.kbId ? { kbId: s.kbId } : {}),
    refs: s.refs,
    title: s.name ?? s.title,
    headline: s.headline,
    kind: s.sourceKind ?? s.kind,
    // Many briefs carry their date only in the file name (`2026-10-29-...`).
    date: isoDate(s.recordedDate) ?? isoDate(s.path.split("/").pop() ?? null),
    claims: s.claims,
    byArea: s.areas,
    byHome: s.homes,
    decisions: s.kinds.decision ?? 0,
    risks: s.kinds.risk ?? 0,
  }));
  return {
    areas,
    concepts,
    sources,
    total: o.total,
    unfiled: o.unfiled,
    byKind: o.kinds,
    byConfidence: o.confidence,
    months: [...months].sort(),
    products: o.products,
    product: o.product,
  };
}

export function useVaultOutline(product: string) {
  return useQuery<VaultOutline>({
    queryKey: ["kb-vault-outline", product],
    queryFn: async () => toVaultOutline(await readOutline({ product })),
  });
}

export function useClaimPage(scope: ClaimScope | null, offset: number) {
  const client = useQueryClient();
  return useQuery<ClaimPage>({
    queryKey: ["kb-vault-claims", scope, offset],
    enabled: scope !== null,
    queryFn: async () => {
      const s = scope!;
      const match = {
        kind: s.kind,
        confidence: s.confidence,
        month: s.month,
        week: s.week,
        product: s.product,
      };
      const product = s.product ?? "";
      const cached = client.getQueryData<VaultOutline>(["kb-vault-outline", product]);
      const tree = cached ?? toVaultOutline(await readOutline({ product }));
      const target = s.conceptId
        ? { concept: s.conceptId }
        : s.sourceId
          ? { source: sourceKeys(tree.sources, s.sourceId) }
          : {
              area: s.areaId!,
              outline: {
                areas: tree.areas.map((a) => ({
                  path: a.id,
                  children: a.childIds,
                  concepts: a.conceptIds,
                  domains: a.domains,
                })),
              } as never,
            };
      const page = await readClaims(target, { offset, match });
      return {
        rows: page.rows.map((r) => ({
          path: r.path,
          title: r.headline ?? r.path,
          kind: r.kind,
          confidence: r.confidence,
          createdAt: r.createdAt,
          sensitivity: r.sensitivity,
        })),
        total: page.total,
        nextOffset: page.nextOffset,
      };
    },
  });
}

/** Default cap for drawing individual claims; past it views fall back to grouped counts. */
export const DOT_CAP = 5000;

function sourceKeys(sources: SourceVM[], sourceId: string): string[] {
  const match = sources.find((src) => src.id === sourceId);
  if (match?.refs?.length) return match.refs;
  const resolver = createSourceResolver(sources);
  return match ? resolver.refsFor(match) : resolver.refsFor({ id: sourceId });
}

/** Resolves a claim's provenanceSource against pre-resolved full-inventory `refs` when present
 * (so product filtering never disambiguates an ambiguous stem), falling back to `createSourceResolver`
 * for test outlines without `refs`. */
export function resolveOutlineSource(sources: SourceVM[]) {
  if (!sources.length || !sources.every((s) => Array.isArray(s.refs))) {
    return createSourceResolver(sources).resolve;
  }
  const strip = (raw: string) =>
    String(raw)
      .trim()
      .replace(/^\[\[|\]\]$/g, "")
      .split("|")[0]
      .split("#")[0]
      .trim();
  const exact = new Map<string, string>();
  const ci = new Map<string, Set<string>>();
  for (const src of sources) {
    const kbId = src.kbId?.trim() ?? "";
    for (const ref of src.refs!) {
      exact.set(ref, src.id);
      const norm = strip(ref);
      if (norm) {
        if (!exact.has(norm)) exact.set(norm, src.id);
        if (norm !== kbId) {
          const low = norm.toLowerCase();
          let set = ci.get(low);
          if (!set) ci.set(low, (set = new Set()));
          set.add(src.id);
        }
      }
    }
  }
  return (raw: string | null | undefined): string | null => {
    if (!raw) return null;
    const hit = exact.get(raw) ?? exact.get(strip(raw));
    if (hit) return hit;
    const set = ci.get(strip(raw).toLowerCase());
    return set && set.size === 1 ? [...set][0] : null;
  };
}

/** Individual claims for a scope, placed in their areas, or `complete: false` past `cap`. */
export function useClaimDots(
  outline: VaultOutline | undefined,
  scope: DotScope | null,
  cap = DOT_CAP,
) {
  return useQuery<ClaimDotSet>({
    queryKey: ["kb-vault-dots", outline?.product ?? "", scope, cap],
    enabled: !!outline && scope !== null,
    staleTime: 60_000,
    queryFn: async () => {
      const o = outline!;
      const s = scope!;
      if (s === "all" && o.total > cap) return { dots: [], total: o.total, complete: false };
      const areas = o.areas.map((a) => ({
        path: a.id,
        id: a.id,
        parent: a.parentId,
        children: a.childIds,
        concepts: a.conceptIds,
        domains: a.domains,
      }));
      const target =
        s === "all"
          ? "all"
          : "areaId" in s
            ? { area: s.areaId, outline: { areas } as never }
            : "conceptId" in s
              ? { concept: s.conceptId }
              : { source: sourceKeys(o.sources, s.sourceId) };
      const read = await readClaimDots(target, { cap, product: o.product });
      const member = areaMembership(areas);
      const resolveSource = resolveOutlineSource(o.sources);
      return {
        total: read.total,
        complete: read.complete,
        dots: read.dots.map((d) => {
          const m = member(d.concepts, d.tags);
          return {
            path: d.path,
            title: d.headline ?? d.path,
            kind: d.kind,
            confidence: d.confidence,
            createdAt: d.createdAt,
            sensitivity: d.sensitivity,
            status: d.status ?? null,
            sourceId: resolveSource(d.provenanceSource),
            conceptIds: d.concepts,
            tags: d.tags,
            products: d.products,
            areaIds: [...m.areas].sort(),
            homeId: m.home,
            contested: d.contested,
          };
        }),
      };
    },
  });
}

/** Claims counted by where a pack draws them (`classes`, in order), for a view past the dot cap. */
export function useDrawnCounts(outline: VaultOutline | undefined, classes: DrawnClass[] | null) {
  return useQuery<DrawnCounts>({
    queryKey: ["kb-vault-drawn", outline?.product ?? "", classes],
    enabled: !!outline && classes !== null,
    staleTime: 60_000,
    queryFn: async () => {
      const read = await readDrawnCounts(classes!, outline!.product);
      return {
        rows: read.rows,
        truncated: read.truncated,
        contested: read.contested.map((d) => ({
          kind: d.kind,
          confidence: d.confidence,
          status: d.status ?? null,
          conceptIds: d.concepts,
          tags: d.tags,
        })),
      };
    },
  });
}

/** One claim's validity date and the claims it contradicts or is contradicted by, read on focus. */
export function useClaimDetail(path: string | undefined) {
  return useQuery<ClaimDetailVM>({
    queryKey: ["kb-vault-claim-detail", path],
    enabled: !!path,
    staleTime: 60_000,
    queryFn: async () => {
      const ref = "{ path }";
      const data = await graphql<{
        t: {
          validFrom: string | null;
          connectionsSection: {
            contradicts: { path: string }[] | null;
            contradictedBy: { path: string }[] | null;
          } | null;
          contradictedBy: { notePath: string }[] | null;
        }[];
      }>(`{ t: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify([path])}}], first: 1) { validFrom connectionsSection { contradicts ${ref} contradictedBy ${ref} } contradictedBy { notePath } } }`);
      const row = data.t[0];
      const links = [
        ...(row?.connectionsSection?.contradicts ?? []).map((l) => l.path),
        ...(row?.connectionsSection?.contradictedBy ?? []).map((l) => l.path),
        ...(row?.contradictedBy ?? []).map((l) => l.notePath),
      ];
      return {
        validFrom: isoDate(row?.validFrom ?? null),
        contradicts: [...new Set(links.filter((p) => p && p !== path))].sort(),
      };
    },
  });
}

/** One claim's note, read on demand: its authored text, and the date it holds from
 * (`validFrom` in its frontmatter), which the claim-dots read does not carry. */
export function useClaimNote(path: string | undefined) {
  return useQuery({
    queryKey: ["kb-vault-claim-note", path],
    enabled: !!path,
    staleTime: 60_000,
    queryFn: async () => {
      const raw = (await readVaultText(path!)) ?? "";
      const front = raw.match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? "";
      const valid = front.match(/^validFrom:\s*["']?([^"'\s]+)/m)?.[1] ?? null;

      return { text: plain(claimBody(raw).text), validFrom: isoDate(valid) };
    },
  });
}
