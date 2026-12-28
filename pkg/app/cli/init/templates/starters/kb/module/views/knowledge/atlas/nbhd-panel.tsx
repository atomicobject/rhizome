// A dense city's neighborhoods in the Atlas field guide (SPEC-0146 US4): the lazy city-scoped
// read, the Neighborhoods | By kind lens, the list in the city panel, and one neighborhood's own
// panel. Counts here cover every eligible member; "drawn here" counts only the claims that
// stand in this city, since a claim naming several concepts is drawn in one of them.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Fact, Facts, NoteLink, Segmented, graphql } from "@rhizome/kit";
import { claimCite, claimsCite } from "../lib/cite.ts";
import { isRestrictedSensitivityValue } from "../lib/modeling.ts";
// @ts-ignore -- plain browser-safe .mjs module shared with Node scripts
import { readConceptNeighborhoods } from "../lib/neighborhoods-core.mjs";
import type { Part } from "./claims.ts";
import { plural, quarterOf, shortDay } from "./lens.ts";
import {
  TOO_BIG,
  UNASSIGNED,
  badgeText,
  membersOf,
  nbView,
  type CityLens,
  type CityNb,
  type MemberRow,
} from "./neighborhoods.ts";
import { Block, Findings, GroundBar, Kinds, n0 } from "./panel-parts.tsx";

/** One concept's neighborhoods, read when its city is focused; null when it has none or the
 * vault has no Neighborhood notes, so the city keeps its kind quarters. */
export function useCityNeighborhoods(conceptId: string, product: string) {
  return useQuery<CityNb | null>({
    queryKey: ["kb-atlas-neighborhoods", conceptId, product],
    enabled: !!conceptId,
    staleTime: 60_000,
    queryFn: async () => {
      try {
        const city: CityNb = await readConceptNeighborhoods(graphql, conceptId, {
          products: product ? [product] : [],
        });

        return city.split ? city : null;
      } catch {
        // No Neighborhood type in this vault's ontology, or no note for the concept.
        return null;
      }
    },
  });
}

/** The city panel's neighborhood state: its read, the lens, and the neighborhood picked. */
export type NbState = {
  city: CityNb;
  lens: CityLens;
  /** The city's claims are sampled, so its marks stand by kind whatever the lens. */
  forced: boolean;
  /** The neighborhood shown (an id, or UNASSIGNED), else "". */
  pick: string;
  onPick: (id: string | null) => void;
  onLens: (lens: CityLens) => void;
};

const LENSES = [
  { value: "neighborhoods", label: "Neighborhoods" },
  { value: "kind", label: "By kind" },
] as const;

/** Neighborhoods | By kind. A sampled city stands its marks by kind, so it only says so. */
export function LensToggle({ nb }: { nb: NbState }) {
  return nb.forced ? (
    <p className="atlas-meta">
      Its claims are sampled, so marks stand by kind. The neighborhoods below count every claim.
    </p>
  ) : (
    <Segmented<CityLens>
      label="Quarters"
      showLabel
      className="atlas-quarters"
      value={nb.lens}
      options={LENSES}
      onChange={nb.onLens}
    />
  );
}

/** The city's neighborhoods in sector order, then its unassigned claims. `drawn` are the
 * quarters on its plan, when it is drawn split. */
export function NeighborhoodList({
  nb,
  drawn,
  product = "",
}: {
  nb: NbState;
  drawn: Part[] | null;
  product?: string;
}) {
  const { city } = nb;
  const here = (id: string) => drawn?.find((q) => q.id === id)?.count ?? 0;

  return (
    <Block title={`Neighborhoods (${n0(city.neighborhoods.length)})`}>
      <ul className="atlas-list atlas-nbhds">
        {city.neighborhoods.map((n) => (
          <li
            key={n.id}
            {...claimsCite(n.title, {
              claims: n.memberPaths.slice(0, 41),
              total: n.memberCount,
              owner: city.concept,
              values: {
                grouping: "neighborhood",
                neighborhoodPath: n.path,
                ...(drawn ? { drawnHere: here(n.id) } : {}),
                claimsByKind: n.kinds,
                tooBig: n.tooBig || undefined,
                fresh: n.fresh,
                product,
              },
            })}
          >
            <button type="button" className="atlas-pick" onClick={() => nb.onPick(n.id)}>
              {n.title}
            </button>
            <span className="atlas-meta">
              {" "}
              {plural(n.memberCount, "claim")}
              {drawn && here(n.id) !== n.memberCount ? `, ${n0(here(n.id))} drawn here` : ""}
            </span>
            {n.tooBig && <span className="ak-tag">too big</span>}
            <span
              className="atlas-nbhd-badge"
              data-stale={!n.fresh || undefined}
              data-withheld={n.clientWithheld || undefined}
            >
              {badgeText(n)}
            </span>
          </li>
        ))}
        {city.unassignedCount > 0 && (
          <li
            {...claimsCite("Unassigned", {
              claims: city.unassigned.slice(0, 41).map((r) => r.path),
              total: city.unassignedCount,
              owner: city.concept,
              values: { grouping: "unassigned neighborhood", product },
            })}
          >
            <button type="button" className="atlas-pick" onClick={() => nb.onPick(UNASSIGNED)}>
              Unassigned
            </button>
            <span className="atlas-meta"> {plural(city.unassignedCount, "claim")}</span>
          </li>
        )}
      </ul>
      <p className="atlas-meta">
        {plural(city.eligibleCount, "eligible claim")}. Each neighborhood counts all its members; a
        claim naming several cities is drawn in one.
      </p>
    </Block>
  );
}

const PAGE = 20;

/** Member claims a page at a time, from the city read already in hand. */
function Members({ rows }: { rows: MemberRow[] }) {
  const [at, setAt] = useState(0);
  const now = new Date();

  if (!rows.length) return null;

  return (
    <Block title={`Claims (${n0(rows.length)})`}>
      <ul className="atlas-claims">
        {rows.slice(at, at + PAGE).map((r) => {
          const title = r.headline ?? r.path.replace(/\.md$/i, "").split("/").pop() ?? r.path;

          return (
            <li
              key={r.path}
              {...claimCite({
                path: r.path,
                title,
                kind: r.kind,
                confidence: r.confidence,
                createdAt: r.createdAt,
                sensitivity: r.sensitivity,
              })}
            >
              <NoteLink path={r.path} className="link-title">
                {title}
              </NoteLink>
              <span className="atlas-meta">
                {" "}
                {[r.kind, r.confidence, shortDay(r.createdAt, now)].filter(Boolean).join(" · ")}
              </span>
              {isRestrictedSensitivityValue(r.sensitivity) && (
                <span className="ak-tag"> {r.sensitivity}</span>
              )}
            </li>
          );
        })}
      </ul>
      {rows.length > PAGE && (
        <p className="atlas-pager">
          <span className="atlas-meta">
            {n0(at + 1)}–{n0(Math.min(at + PAGE, rows.length))} of {n0(rows.length)}
          </span>
          {at > 0 && (
            <button type="button" className="rz-text-button" onClick={() => setAt(at - PAGE)}>
              Previous
            </button>
          )}
          {at + PAGE < rows.length && (
            <button type="button" className="rz-text-button" onClick={() => setAt(at + PAGE)}>
              Next
            </button>
          )}
        </p>
      )}
    </Block>
  );
}

/** One neighborhood (or the concept's unassigned claims): its summary or the withheld notice,
 * the freshness badge, cited findings, live counts over all its members, and its claims. */
export function NeighborhoodPanel({
  nb,
  conceptTitle,
  drawn,
  product = "",
}: {
  nb: NbState;
  conceptTitle: string;
  drawn: Part[] | null;
  product?: string;
}) {
  const back = (
    <button type="button" className="atlas-pick" onClick={() => nb.onPick(null)}>
      {conceptTitle}
    </button>
  );

  if (nb.pick === UNASSIGNED)
    return (
      <>
        <header
          className="atlas-head"
          {...claimsCite("Unassigned claims", {
            claims: nb.city.unassigned.slice(0, 41).map((r) => r.path),
            total: nb.city.unassignedCount,
            owner: nb.city.concept,
            values: { grouping: "unassigned neighborhood", concept: conceptTitle, product },
          })}
        >
          <p className="atlas-kind">{back} · unassigned</p>
          <h2>Unassigned claims</h2>
          <p className="atlas-meta">
            Eligible claims of this concept in none of its neighborhoods. A person files them into
            one, or approves a new neighborhood.
          </p>
        </header>
        <Members key={UNASSIGNED} rows={nb.city.unassigned} />
      </>
    );

  const n = nb.city.neighborhoods.find((x) => x.id === nb.pick);

  if (!n)
    return (
      <header className="atlas-head">
        <p className="atlas-kind">{back}</p>
        <p className="atlas-meta">This neighborhood is no longer part of the city.</p>
      </header>
    );

  const v = nbView(n);
  const here = drawn ? (drawn.find((q) => q.id === n.id)?.count ?? 0) : null;
  const rows = membersOf(nb.city, n.id);

  return (
    <>
      <header
        className="atlas-head"
        {...claimsCite(n.title, {
          claims: n.memberPaths.slice(0, 41),
          total: n.memberCount,
          owner: nb.city.concept,
          values: {
            grouping: "neighborhood",
            neighborhoodPath: n.path,
            concept: conceptTitle,
            ...(here !== null ? { drawnHere: here } : {}),
            claimsByKind: n.kinds,
            restricted: n.restrictedCount || undefined,
            failingFindings: n.failingFindings || undefined,
            fresh: n.fresh,
            product,
          },
        })}
      >
        <p className="atlas-kind">{back} · neighborhood</p>
        <h2>
          <NoteLink path={n.path} className="link-title">
            {n.title}
          </NoteLink>
        </h2>
        <p className="atlas-badge" data-stale={v.stale || undefined}>
          {v.badge}
        </p>
        {n.tooBig && (
          <p className="atlas-flag" role="note">
            Too big to read as one neighborhood: {plural(n.memberCount, "claim")}, more than{" "}
            {TOO_BIG}.
          </p>
        )}
      </header>
      {v.summary && (
        <p className={`atlas-summary${v.withheld ? " atlas-withheld" : ""}`}>{v.summary}</p>
      )}
      <Facts>
        <Fact value={n0(n.memberCount)}>claims</Fact>
        {here !== null && <Fact value={n0(here)}>drawn here</Fact>}
        {n.restrictedCount > 0 && <Fact value={n0(n.restrictedCount)}>restricted</Fact>}
        {n.failingFindings > 0 && (
          <Fact value={n0(n.failingFindings)} tone="risk">
            failing findings
          </Fact>
        )}
      </Facts>
      {here !== null && here < n.memberCount && (
        <p className="atlas-meta">
          {n0(n.memberCount - here)} of its claims also name another city and are drawn there. The
          counts below cover all {n0(n.memberCount)}.
        </p>
      )}
      <Findings
        findings={v.findings}
        place="neighborhood"
        citeFinding={(f, i) => {
          const safeCitations = f.citations.filter(
            (c) => !(f.withheld && c.problem === "restricted"),
          );

          return claimsCite(f.text, {
            claims: safeCitations.map((c) => c.path),
            total: f.citations.length,
            owner: nb.city.concept,
            values: {
              type: "neighborhood finding",
              neighborhood: n.title,
              neighborhoodPath: n.path,
              finding: i + 1,
              citationProblems: Object.fromEntries(
                safeCitations.flatMap((c) => (c.problem ? [[c.path, c.problem]] : [])),
              ),
              product,
            },
          });
        }}
      />
      <GroundBar byConfidence={n.confidence} />
      <Kinds
        byKind={n.kinds}
        title="By kind"
        citeQuarter={(q) =>
          claimsCite(`${n.title} — ${q.label}`, {
            claims: rows
              .filter((r) => quarterOf(r.kind) === q.id)
              .slice(0, 41)
              .map((r) => r.path),
            total: q.count,
            owner: nb.city.concept,
            values: {
              grouping: "quarter",
              neighborhood: n.title,
              neighborhoodPath: n.path,
              kinds: q.kinds,
              product,
            },
          })
        }
      />
      <Members key={n.id} rows={rows} />
    </>
  );
}
