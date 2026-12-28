// The Atlas field guide: what is selected, beside its live facts. An area's summary always sits
// with index-backed counts and a "summarized on DATE, N newer claims" badge; its findings show
// failing citations in place. A city shows its counts and pages its claims on demand.
import { X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Fact, Facts, NoteLink, Section, sectionStatus } from "@rhizome/kit";
import { areaCite, claimCite, claimsCite, conceptCite, sourceCite } from "../lib/cite.ts";
import { isRestrictedSensitivityValue } from "../lib/modeling.ts";
import type {
  AreaVM,
  ClaimDotSet,
  ClaimDotVM,
  ClaimScope,
  ConceptVM,
  VaultOutline,
} from "../vault/model.ts";
import { useClaimNote, useClaimPage } from "../vault/data.ts";
import { UNMAPPED, type Atlas, type City, type Territory } from "./layout.ts";
import { glyphOf, holds, isOpen, type PerMonth, type Street } from "./claims.ts";
import { ClaimGlyph } from "./symbols.tsx";
import { Legend } from "./chrome.tsx";
import { badge, monthLabel, plural, quarterOf, shortDay, type TimeWindow } from "./lens.ts";
import { LensToggle, NeighborhoodList, NeighborhoodPanel, type NbState } from "./nbhd-panel.tsx";
import { Block, Findings, GroundBar, Kinds, Pick, n0 } from "./panel-parts.tsx";
import { isSample } from "./sample.ts";
import type { Selection } from "./view.ts";

/** Up to 41 drawn member claim paths standing in `cityId` when its real claims are loaded. */
const drawnCityClaims = (street: Street | null, cityId: string): string[] =>
  street && holds(street, cityId)
    ? (street.byCity.get(cityId) ?? [])
        .filter((mk) => !isSample(mk.dot))
        .slice(0, 41)
        .map((mk) => mk.dot.path)
    : [];

/** Claims per month dated from the claims themselves: the KB's months and each place's series. */
type Dated = { months: string[]; perMonth: Map<string, PerMonth> };

/** The line a list carries when its rows add up to more than the whole. */
function Overlap({ rows, total, what }: { rows: number[]; total: number; what: string }) {
  const sum = rows.reduce((s, v) => s + v, 0);

  return sum > total ? (
    <p className="atlas-meta">
      These add up to {n0(sum)}, not {n0(total)}: {what}
    </p>
  ) : null;
}

/** A few claims by name, picked to select them, with how many more there are. */
function Named({
  title,
  list,
  onSelect,
}: {
  title: string;
  list: ClaimDotVM[];
  onSelect: (s: Selection) => void;
}) {
  if (!list.length) return null;

  return (
    <Block title={`${title} (${n0(list.length)})`}>
      <ul className="atlas-list">
        {list.slice(0, 5).map((d) => (
          <Pick
            key={d.path}
            onClick={() => onSelect({ kind: "claim", id: d.path })}
            cite={claimCite(d)}
          >
            {d.title}
          </Pick>
        ))}
      </ul>
      {list.length > 5 && <p className="atlas-meta">and {n0(list.length - 5)} more</p>}
    </Block>
  );
}

/** Claims per month over the KB's own range, the time lens's window in ink. */
function Activity({
  perMonth,
  months,
  lens,
  owner,
  product = "",
}: {
  perMonth: { month: string; count: number }[];
  months: string[];
  lens: TimeWindow;
  owner?: { id: string; title: string };
  product?: string;
}) {
  if (months.length < 2 || !perMonth.length) return null;
  const by = new Map(perMonth.map((p) => [p.month, p.count]));
  const top = Math.max(1, ...perMonth.map((p) => p.count));
  const bw = 100 / months.length;

  return (
    <Block title="Claims per month">
      <svg
        className="atlas-activity"
        viewBox="0 0 100 24"
        preserveAspectRatio="none"
        role="img"
        aria-label={`Claims per month, ${monthLabel(months[0])} to ${monthLabel(months[months.length - 1])}`}
      >
        {months.map((m, i) => {
          const v = by.get(m) ?? 0,
            hh = (22 * v) / top;

          const inside = (!lens.from || m >= lens.from) && (!lens.to || m <= lens.to);

          return (
            <rect
              key={m}
              x={i * bw + bw * 0.1}
              y={24 - hh}
              width={bw * 0.8}
              height={hh}
              data-in={inside}
              {...(owner
                ? claimsCite(`${owner.title} — ${monthLabel(m)}`, {
                    claims: [],
                    total: v,
                    owner: owner.id,
                    values: { grouping: "month", month: m, inWindow: inside, product },
                  })
                : {})}
            />
          );
        })}
      </svg>
      <p className="atlas-meta">
        {monthLabel(months[0])} – {monthLabel(months[months.length - 1])}
      </p>
    </Block>
  );
}

/** One page of member claims at a time, fetched only when asked for. */
function ClaimList({ scope, total }: { scope: ClaimScope; total: number }) {
  const [offsets, setOffsets] = useState([0]);
  const offset = offsets[offsets.length - 1];
  const page = useClaimPage(scope, offset);

  return (
    <Section
      title="Claims"
      count={n0(page.data?.total ?? total)}
      status={sectionStatus(page)}
      what="claims"
    >
      {() =>
        page.data && (
          <>
            <ul className="atlas-claims">
              {page.data.rows.map((r) => (
                <li key={r.path} {...claimCite(r)}>
                  <NoteLink path={r.path} className="link-title">
                    {r.title}
                  </NoteLink>
                  <span className="atlas-meta">
                    {" "}
                    {[r.kind, r.confidence, shortDay(r.createdAt, new Date())]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                  {isRestrictedSensitivityValue(r.sensitivity) && (
                    <span className="ak-tag"> {r.sensitivity}</span>
                  )}
                </li>
              ))}
            </ul>
            <p className="atlas-pager">
              <span className="atlas-meta">
                {page.data.rows.length
                  ? `${n0(offset + 1)}–${n0(offset + page.data.rows.length)} of ${n0(page.data.total)}`
                  : "No claims"}
              </span>
              {offsets.length > 1 && (
                <button
                  type="button"
                  className="rz-text-button"
                  onClick={() => setOffsets(offsets.slice(0, -1))}
                >
                  Previous
                </button>
              )}
              {page.data.nextOffset !== null && (
                <button
                  type="button"
                  className="rz-text-button"
                  onClick={() => setOffsets([...offsets, page.data!.nextOffset!])}
                >
                  Next
                </button>
              )}
            </p>
          </>
        )
      }
    </Section>
  );
}

function OnDemand({ label, children }: { label: string; children: () => ReactNode }) {
  const [open, setOpen] = useState(false);

  return open ? (
    <>{children()}</>
  ) : (
    <button type="button" className="rz-text-button" onClick={() => setOpen(true)}>
      {label}
    </button>
  );
}

/** Open risks in an area: counted claim by claim with `isOpen` when its claims are loaded,
 * else the outline's count. */
const openRisksIn = (a: AreaVM, loaded: ClaimDotVM[] | null) =>
  loaded
    ? loaded.filter((d) => d.kind === "risk" && isOpen(d) && d.areaIds.includes(a.id)).length
    : a.stats.openRisks;

const subtree = (atlas: Atlas, t: Territory): Territory[] => [
  t,
  ...t.childIds.flatMap((id) => (atlas.byId.has(id) ? subtree(atlas, atlas.byId.get(id)!) : [])),
];

function AreaPanel({
  atlas,
  outline,
  street,
  t,
  a,
  lens,
  loaded,
  activity,
  onSelect,
}: {
  atlas: Atlas;
  outline: VaultOutline;
  street: Street | null;
  t: Territory;
  a: AreaVM;
  lens: TimeWindow;
  /** Every claim in this area, when loaded. */
  loaded: ClaimDotVM[] | null;
  activity: Dated | null;
  onSelect: (s: Selection) => void;
}) {
  const b = badge(a, new Date());
  const st = a.stats;
  const risks = openRisksIn(a, loaded);
  const parent = t.parentId ? atlas.byId.get(t.parentId)?.area : null;
  const inside = new Set(subtree(atlas, t).map((x) => x.id));

  const cities = atlas.cities
    .filter((c) => inside.has(c.homeId))
    .sort((x, y) => y.concept.members - x.concept.members);

  const areaById = (id: string) => outline.areas.find((x) => x.id === id);
  const title = (id: string) => areaById(id)?.title ?? id;
  const product = outline.product;

  return (
    <>
      <header className="atlas-head" {...areaCite(a, { product })}>
        <p className="atlas-kind">
          {parent ? (
            <>
              Sub-region of{" "}
              <button
                type="button"
                className="atlas-pick"
                onClick={() => onSelect({ kind: "area", id: parent.id })}
                {...areaCite(parent, { product })}
              >
                {parent.title}
              </button>
            </>
          ) : (
            "Region"
          )}
        </p>
        <h2>
          <NoteLink path={a.id} className="link-title">
            {a.title}
          </NoteLink>
        </h2>
        <p className="atlas-badge" data-stale={b.stale || undefined}>
          {b.text}
        </p>
        {a.tooBig && (
          <p className="atlas-flag" role="note">
            Too big to read as one area: {plural(st.members, "claim")} and{" "}
            {plural(
              atlas.cities.filter((c) => c.areaIds.some((id) => inside.has(id))).length,
              "concept",
            )}
            . Consider splitting it.
          </p>
        )}
      </header>
      {a.summary && <p className="atlas-summary">{a.summary}</p>}
      <Facts>
        <Fact value={n0(st.members)}>claims</Fact>
        {risks > 0 && (
          <Fact value={n0(risks)} tone="risk">
            open risks
          </Fact>
        )}
        <Fact value={n0(st.decisions)}>decisions</Fact>
        {st.restricted > 0 && <Fact value={n0(st.restricted)}>restricted</Fact>}
      </Facts>
      {a.summarizedAt && (st.newSince > 0 || st.changedCitations > 0 || st.newSources > 0) && (
        <Facts note="Since this summary">
          <Fact value={n0(st.newSince)}>new claims</Fact>
          <Fact value={n0(st.changedCitations)} tone={st.changedCitations ? "risk" : undefined}>
            cited claims changed
          </Fact>
          <Fact value={n0(st.newSources)}>new sources</Fact>
        </Facts>
      )}
      <Findings findings={a.findings} areaId={a.id} />
      <GroundBar byConfidence={st.byConfidence} />
      <Kinds
        byKind={st.byKind}
        citeQuarter={(q) =>
          claimsCite(`${a.title} — ${q.label}`, {
            claims: loaded
              ? loaded
                  .filter((d) => d.areaIds.includes(a.id) && quarterOf(d.kind) === q.id)
                  .slice(0, 41)
                  .map((d) => d.path)
              : [],
            total: q.count,
            owner: a.id,
            values: { grouping: "quarter", kinds: q.kinds, product },
          })
        }
      />
      <Activity
        perMonth={activity ? (activity.perMonth.get(a.id) ?? []) : st.perMonth}
        months={activity?.months ?? outline.months}
        lens={lens}
        owner={{ id: a.id, title: a.title }}
        product={product}
      />
      {t.childIds.length > 0 && (
        <Block title="Sub-regions">
          <ul className="atlas-list">
            {t.childIds.map((id) => {
              const k = atlas.byId.get(id)?.area;

              return k ? (
                <Pick
                  key={id}
                  onClick={() => onSelect({ kind: "area", id })}
                  note={plural(k.stats.members, "claim")}
                  cite={areaCite(k, { product, context: { parentArea: a.id } })}
                >
                  {k.title}
                </Pick>
              ) : null;
            })}
          </ul>
          <Overlap
            rows={t.childIds.map((id) => atlas.byId.get(id)?.area?.stats.members ?? 0)}
            total={st.members}
            what="a claim in several sub-regions counts in each."
          />
        </Block>
      )}
      {cities.length > 0 && (
        <Block title={`Cities (${n0(cities.length)})`}>
          <ul className="atlas-list">
            {cities.slice(0, 10).map((c) => (
              <Pick
                key={c.id}
                onClick={() => onSelect({ kind: "city", id: c.id })}
                note={plural(c.concept.members, "claim")}
                cite={conceptCite(c.concept, {
                  claims: drawnCityClaims(street, c.id),
                  product,
                })}
              >
                {c.concept.title}
              </Pick>
            ))}
          </ul>
          {cities.length > 10 && (
            <p className="atlas-meta">and {n0(cities.length - 10)} more on the map</p>
          )}
          <Overlap
            rows={cities.map((c) => c.concept.members)}
            total={st.members}
            what="a city counts every claim that names it, here or elsewhere, and a claim naming several counts in each."
          />
        </Block>
      )}
      {a.related.length > 0 && (
        <Block title="Shares claims with">
          <ul className="atlas-list">
            {a.related.slice(0, 5).map((r) => {
              const rel = areaById(r.id);

              return (
                <Pick
                  key={r.id}
                  onClick={() => onSelect({ kind: "area", id: r.id })}
                  note={plural(r.shared, "shared claim")}
                  cite={
                    rel
                      ? areaCite(rel, {
                          product,
                          context: { sharedWith: a.id, sharedClaims: r.shared },
                        })
                      : undefined
                  }
                >
                  {title(r.id)}
                </Pick>
              );
            })}
          </ul>
        </Block>
      )}
      <OnDemand
        key={`${a.id}:${outline.product}`}
        label={`List the ${plural(st.members, "claim")}`}
      >
        {() => (
          <ClaimList
            key={`${a.id}:${outline.product}`}
            scope={{ areaId: a.id, ...(outline.product ? { product: outline.product } : {}) }}
            total={st.members}
          />
        )}
      </OnDemand>
    </>
  );
}

function CityPanel({
  atlas,
  c,
  product,
  street,
  naming,
  nb,
  onSelect,
  onWalk,
}: {
  atlas: Atlas;
  c: City;
  product: string;
  street: Street | null;
  /** Every claim that names this concept, when loaded. */
  naming: ClaimDotVM[] | null;
  /** Its neighborhoods, when it has them. */
  nb: NbState | null;
  onSelect: (s: Selection) => void;
  onWalk: () => void;
}) {
  const drawn = holds(street, c.id);

  // The neighborhood quarters on its plan, when it is drawn split.
  const split =
    nb && drawn && nb.lens === "neighborhoods" ? (street!.quarters.get(c.id) ?? []) : null;

  if (nb?.pick)
    return (
      <NeighborhoodPanel nb={nb} conceptTitle={c.concept.title} drawn={split} product={product} />
    );

  const roads = (street?.roads ?? [])
    .filter((r) => r.a === c.id || r.b === c.id)
    .slice(0, 8)
    .map((r) => ({ id: r.a === c.id ? r.b : r.a, w: r.w }));

  const k: ConceptVM = c.concept;
  const count = (kind: string) => k.byKind[kind] ?? 0;

  // With its claims drawn, the quarters count what stands in this city, as its plan does; a
  // claim naming several concepts stands in only one of them.
  const here = drawn ? (street!.byCity.get(c.id) ?? []).length : 0;
  const of = (kind: string, open = false) =>
    (naming ?? []).filter((d) => d.kind === kind && (!open || isOpen(d)));
  const risks = naming ? of("risk", true).length : count("risk");
  const questions = naming ? of("question", true).length : count("question");
  const cityClaims = naming
    ? naming.slice(0, 41).map((d) => d.path)
    : drawnCityClaims(street, c.id);

  return (
    <>
      <header
        className="atlas-head"
        {...conceptCite(k, {
          claims: cityClaims,
          product,
          context: drawn ? { drawnHere: here } : {},
        })}
      >
        <p className="atlas-kind">City · concept</p>
        <h2>
          <NoteLink path={k.id} className="link-title">
            {k.title}
          </NoteLink>
        </h2>
        {k.headline && <p className="atlas-headline">{k.headline}</p>}
        {nb && <LensToggle nb={nb} />}
      </header>
      <Facts>
        <Fact value={n0(k.members)}>claims</Fact>
        {risks > 0 && (
          <Fact value={n0(risks)} tone="risk">
            {naming ? "open risks" : "risks"}
          </Fact>
        )}
        {count("decision") > 0 && <Fact value={n0(count("decision"))}>decisions</Fact>}
        {questions > 0 && (
          <Fact value={n0(questions)}>{naming ? "open questions" : "questions"}</Fact>
        )}
      </Facts>
      {drawn && here > 0 && (
        <p className="atlas-walk">
          <button type="button" className="rz-text-button" onClick={onWalk}>
            Walk the streets
          </button>
          <span className="atlas-meta">
            {" "}
            · {n0(here)} drawn here
            {k.members > here ? ` · ${n0(k.members - here)} in other cities` : ""}
          </span>
        </p>
      )}
      {nb && <NeighborhoodList nb={nb} drawn={split} product={product} />}
      <GroundBar byConfidence={k.byConfidence} />
      {naming && (
        <>
          <Named title="Decisions" list={of("decision")} onSelect={onSelect} />
          <Named title="Open questions" list={of("question", true)} onSelect={onSelect} />
          <Named
            title="Risks"
            list={[...of("risk", true), ...of("risk").filter((d) => !isOpen(d))]}
            onSelect={onSelect}
          />
        </>
      )}
      <Kinds
        title={split ? "By kind" : undefined}
        byKind={drawn ? (street!.kinds.get(c.id) ?? {}) : k.byKind}
        note={
          drawn && k.members > here
            ? `The ${n0(here)} drawn here; a claim naming several cities stands in one.`
            : undefined
        }
        citeQuarter={(q) => {
          const source = drawn
            ? (street!.byCity.get(c.id) ?? [])
                .filter((mk) => !isSample(mk.dot) && quarterOf(mk.dot.kind) === q.id)
                .slice(0, 41)
                .map((mk) => mk.dot.path)
            : naming
              ? naming
                  .filter((d) => quarterOf(d.kind) === q.id)
                  .slice(0, 41)
                  .map((d) => d.path)
              : [];

          return claimsCite(`${k.title} — ${q.label}`, {
            claims: source,
            total: q.count,
            owner: k.id,
            values: { grouping: "quarter", kinds: q.kinds, product },
          });
        }}
      />
      {roads.length > 0 && (
        <Block title="Roads to">
          <ul className="atlas-list">
            {roads.map((r) => {
              const other = atlas.cityById.get(r.id);

              return (
                <Pick
                  key={r.id}
                  onClick={() => onSelect({ kind: "city", id: r.id })}
                  note={plural(r.w, "claim names both", "claims name both")}
                  cite={
                    other
                      ? conceptCite(other.concept, {
                          claims: drawnCityClaims(street, other.id),
                          product,
                          context: { sharedWith: c.id, sharedClaims: r.w },
                        })
                      : undefined
                  }
                >
                  {other?.concept.title ?? r.id}
                </Pick>
              );
            })}
          </ul>
        </Block>
      )}
      {c.areaIds.length > 0 && (
        <Block title="Areas">
          <ul className="atlas-list">
            {c.areaIds.map((id) => {
              const area = atlas.byId.get(id)?.area;

              return (
                <Pick
                  key={id}
                  onClick={() => onSelect({ kind: "area", id })}
                  note={id === c.homeId ? "drawn here" : "also here"}
                  cite={
                    area
                      ? areaCite(area, {
                          product,
                          context: { role: id === c.homeId ? "drawn here" : "also here" },
                        })
                      : undefined
                  }
                >
                  {area?.title ?? id}
                </Pick>
              );
            })}
          </ul>
        </Block>
      )}
      <ClaimList
        key={`${k.id}:${product}`}
        scope={{ conceptId: k.id, ...(product ? { product } : {}) }}
        total={k.members}
      />
    </>
  );
}

function WorldPanel({
  atlas,
  outline,
  street,
  loaded,
  onSelect,
}: {
  atlas: Atlas;
  outline: VaultOutline;
  street: Street | null;
  /** Every claim, when loaded. */
  loaded: ClaimDotVM[] | null;
  onSelect: (s: Selection) => void;
}) {
  const tops = atlas.territories.filter((t) => t.depth === 0 && t.area);
  const subs = atlas.territories.filter((t) => t.depth > 0 && t.area).length;

  const uncharted = atlas.cities
    .filter((c) => c.homeId === UNMAPPED)
    .sort((x, y) => y.concept.members - x.concept.members);

  return (
    <>
      <header className="atlas-head">
        <p className="atlas-kind">The whole atlas</p>
        <h2>
          {plural(tops.length, "region")}
          {subs > 0 && ` · ${plural(subs, "sub-region")}`}
        </h2>
      </header>
      <Facts>
        <Fact value={n0(outline.total)}>claims</Fact>
        <Fact value={n0(outline.areas.length)}>areas</Fact>
        <Fact value={n0(outline.concepts.length)}>concepts</Fact>
        {outline.unfiled > 0 && <Fact value={n0(outline.unfiled)}>in no area</Fact>}
      </Facts>
      <GroundBar byConfidence={outline.byConfidence} />
      <Block title="Regions">
        <ul className="atlas-list">
          {tops.map((t) => {
            const risks = openRisksIn(t.area!, loaded);

            return (
              <Pick
                key={t.id}
                onClick={() => onSelect({ kind: "area", id: t.id })}
                note={`${plural(t.area!.stats.members, "claim")}${risks ? `, ${plural(risks, "open risk")}` : ""}`}
                cite={areaCite(t.area!, { product: outline.product })}
              >
                {t.area!.title}
              </Pick>
            );
          })}
        </ul>
        <Overlap
          rows={tops.map((t) => t.area!.stats.members)}
          total={outline.total}
          what="a claim in several areas counts in each."
        />
      </Block>
      {uncharted.length > 0 && (
        <Block title={`Not in any area (${n0(uncharted.length)})`}>
          <ul className="atlas-list">
            {uncharted.slice(0, 6).map((c) => (
              <Pick
                key={c.id}
                onClick={() => onSelect({ kind: "city", id: c.id })}
                note={plural(c.concept.members, "claim")}
                cite={conceptCite(c.concept, {
                  claims: drawnCityClaims(street, c.id),
                  product: outline.product,
                })}
              >
                {c.concept.title}
              </Pick>
            ))}
          </ul>
        </Block>
      )}
      <Block title="Key">
        <Legend per={street?.per ?? 1} />
      </Block>
    </>
  );
}

const FOOTING: Record<string, string> = {
  validated: "Solid ground: validated",
  hypothesis: "Soft ground: a hypothesis, not yet tested",
  guess: "Marsh: a guess",
};

function ClaimPanel({
  atlas,
  outline,
  street,
  d,
  path,
  naming,
  onSelect,
}: {
  atlas: Atlas;
  outline: VaultOutline;
  street: Street | null;
  d: ClaimDotVM | null;
  path: string;
  /** The loaded claims that name a concept, by concept; null when not loaded. */
  naming: (conceptId: string) => ClaimDotVM[] | null;
  onSelect: (s: Selection) => void;
}) {
  const note = useClaimNote(path);
  const text = note.data?.text;

  if (!d) {
    const fallbackTitle = path.replace(/\.md$/i, "").split("/").pop() ?? path;

    return (
      <>
        <header className="atlas-head" {...claimCite({ path, title: fallbackTitle })}>
          <p className="atlas-kind">Claim</p>
          <h2>
            <NoteLink path={path} className="link-title">
              {fallbackTitle}
            </NoteLink>
          </h2>
          <p className="atlas-meta">This claim is not drawn on the map in this scope.</p>
        </header>
        {text && <p className="atlas-claimtext">{text}</p>}
      </>
    );
  }

  const mark = street?.byPath.get(d.path);
  const city = mark?.cityId ? atlas.cityById.get(mark.cityId) : undefined;
  const standArea = !city && mark ? atlas.byId.get(mark.areaId)?.area : undefined;
  const source = d.sourceId ? outline.sources.find((x) => x.id === d.sourceId) : undefined;
  const g = glyphOf(d.kind);

  // Its kin are every claim of its kind that names its city, wherever each is drawn.
  const kin = (city ? (naming(city.id) ?? []) : []).filter(
    (x) => x.kind === d.kind && x.path !== d.path,
  );
  const now = new Date();
  const asOf = shortDay(note.data?.validFrom ?? source?.date ?? null, now);
  const filed = shortDay(d.createdAt, now);

  return (
    <>
      <header className="atlas-head" {...claimCite(d)}>
        <p className="atlas-kind atlas-claimkind">
          <svg width={18} height={16} aria-hidden="true" style={{ pointerEvents: "none" }}>
            <ClaimGlyph g={g} x={9} y={8} s={4.5} conf={d.confidence} open={isOpen(d)} />
          </svg>
          Claim · {d.kind ?? "no kind"}
        </p>
        <h2>
          <NoteLink path={d.path} className="link-title">
            {d.title}
          </NoteLink>
        </h2>
      </header>
      {text && text !== d.title && <p className="atlas-claimtext">{text}</p>}
      <dl className="atlas-facts">
        <dt>Footing</dt>
        <dd>{FOOTING[d.confidence ?? ""] ?? d.confidence ?? "No confidence given"}</dd>
        {d.status && (
          <>
            <dt>Status</dt>
            <dd>{d.status}</dd>
          </>
        )}
        {asOf && (
          <>
            <dt>As of</dt>
            <dd>{asOf}</dd>
          </>
        )}
        {source && (
          <>
            <dt>Heard in</dt>
            <dd {...sourceCite(source)}>
              <NoteLink path={source.id} className="link-title">
                {source.title}
              </NoteLink>
            </dd>
          </>
        )}
        <dt>Stands in</dt>
        <dd
          {...(city
            ? conceptCite(city.concept, {
                claims: drawnCityClaims(street, city.id),
                product: outline.product,
              })
            : standArea
              ? areaCite(standArea, { product: outline.product })
              : {})}
        >
          {city ? (
            <button
              type="button"
              className="atlas-pick"
              onClick={() => onSelect({ kind: "city", id: city.id })}
            >
              {city.concept.title}
            </button>
          ) : standArea ? (
            <button
              type="button"
              className="atlas-pick"
              onClick={() => onSelect({ kind: "area", id: standArea.id })}
            >
              {standArea.title}
            </button>
          ) : (
            "Not in any area"
          )}
        </dd>
        {isRestrictedSensitivityValue(d.sensitivity) && (
          <>
            <dt>Audience</dt>
            <dd>
              <span className="ak-tag">{d.sensitivity}</span>
            </dd>
          </>
        )}
        {filed && (
          <>
            <dt>Filed</dt>
            <dd>{filed}</dd>
          </>
        )}
      </dl>
      {d.conceptIds.length > 1 && (
        <Block title="Names these concepts">
          <ul className="atlas-list">
            {d.conceptIds.map((id) => {
              const cc = atlas.cityById.get(id);

              return (
                <Pick
                  key={id}
                  onClick={() => onSelect({ kind: "city", id })}
                  cite={
                    cc
                      ? conceptCite(cc.concept, {
                          claims: drawnCityClaims(street, id),
                          product: outline.product,
                        })
                      : undefined
                  }
                >
                  {cc?.concept.title ?? id}
                </Pick>
              );
            })}
          </ul>
        </Block>
      )}
      {city && (
        <Named
          title={`More ${d.kind ?? "claims"} in ${city.concept.title}`}
          list={kin}
          onSelect={onSelect}
        />
      )}
    </>
  );
}

export function AtlasPanel({
  atlas,
  outline,
  street,
  dots,
  local,
  activity,
  sel,
  lens,
  onSelect,
  onWalk,
  nb,
  mode,
  open,
  width,
  height,
  onToggle,
}: {
  atlas: Atlas;
  outline: VaultOutline;
  street: Street | null;
  dots: ClaimDotSet | null;
  /** The claims of places loaded on their own past the cap; `street.real` says which places. */
  local: ClaimDotVM[] | null;
  activity: Dated | null;
  sel: Selection;
  lens: TimeWindow;
  onSelect: (s: Selection) => void;
  onWalk: (cityId: string) => void;
  /** The focused city's neighborhoods, when it has them. */
  nb: NbState | null;
  /** A plate on the right of the map, or a bottom sheet at phone width. */
  mode: "side" | "sheet";
  /** For the sheet: raised, or lowered to its header. */
  open: boolean;
  width: number;
  height: number;
  onToggle: () => void;
}) {
  const city = sel?.kind === "city" ? atlas.cityById.get(sel.id) : undefined;
  const t = sel?.kind === "area" ? atlas.byId.get(sel.id) : undefined;

  const all = dots?.complete ? dots.dots : null;

  const loadedIn = (areaId: string) =>
    all ?? (local && street?.real?.areas.has(areaId) ? local : null);

  const naming = (conceptId: string) =>
    (all ?? (local && holds(street, conceptId) ? local : null))?.filter((d) =>
      d.conceptIds.includes(conceptId),
    ) ?? null;

  const dot =
    sel?.kind === "claim"
      ? (street?.byPath.get(sel.id)?.dot ??
        all?.find((x) => x.path === sel.id) ??
        local?.find((x) => x.path === sel.id) ??
        null)
      : null;

  const label =
    sel?.kind === "claim"
      ? (dot?.title ?? sel.id.replace(/\.md$/i, "").split("/").pop())
      : (city?.concept.title ?? t?.area?.title ?? "The whole atlas");

  return (
    <aside
      className={`atlas-plate atlas-panel atlas-panel-${mode}`}
      data-open={open || undefined}
      data-camera-ignore=""
      style={mode === "side" ? { width } : { height }}
      aria-label="Field guide"
    >
      <div className="atlas-panel-top">
        {mode === "sheet" ? (
          <button
            type="button"
            className="atlas-sheet-handle"
            aria-expanded={open}
            onClick={onToggle}
          >
            <span aria-hidden="true" className="atlas-grip" />
            <span className="atlas-sheet-title">
              Field guide<b>{label}</b>
            </span>
          </button>
        ) : (
          <>
            <span>Field guide</span>
            <button
              type="button"
              className="atlas-close"
              aria-label="Close the field guide"
              onClick={onToggle}
            >
              <X size={16} aria-hidden="true" />
            </button>
          </>
        )}
      </div>
      <div className="atlas-panel-body">
        {sel?.kind === "claim" ? (
          <ClaimPanel
            atlas={atlas}
            outline={outline}
            street={street}
            d={dot}
            path={sel.id}
            naming={naming}
            onSelect={onSelect}
          />
        ) : city ? (
          <CityPanel
            atlas={atlas}
            c={city}
            product={outline.product}
            street={street}
            naming={naming(city.id)}
            nb={nb?.city.concept === city.id ? nb : null}
            onSelect={onSelect}
            onWalk={() => onWalk(city.id)}
          />
        ) : t?.area ? (
          <AreaPanel
            key={t.id}
            atlas={atlas}
            outline={outline}
            street={street}
            t={t}
            a={t.area}
            lens={lens}
            loaded={loadedIn(t.id)}
            activity={activity}
            onSelect={onSelect}
          />
        ) : (
          <WorldPanel
            atlas={atlas}
            outline={outline}
            street={street}
            loaded={all}
            onSelect={onSelect}
          />
        )}
      </div>
    </aside>
  );
}
