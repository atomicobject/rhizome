// The side panel for the focused circle: the whole KB, an area (summary, live stats, badge,
// findings), a concept or kind group (counts and a paged claim list), a claim (its full read), an
// area's other claims, Unfiled, or a fold. Also the key: claim health with counts, or kind groups.
import { useState } from "react";
import { BarList, Count, Fact, Facts, NoteLink, SectionBody, sectionStatus } from "@rhizome/kit";
import { KIND_GROUPS, groupOf, type GroupId } from "../lib/kinds.ts";
import { plural } from "../lib/labels.ts";
import { useClaimPage } from "../vault/data.ts";
import type { AreaVM, ClaimScope, Counts, FindingVM, VaultOutline } from "../vault/model.ts";
import { useClaimText } from "./stage.tsx";
import { HEALTH, displayHome, kindTitle, type Health, type StructNode } from "./tree.ts";

const SERIES: Record<GroupId, number> = { statements: 1, intent: 2, risks: 3, other: 4 };

function CountBars({ counts, label, kinds }: { counts: Counts; label: string; kinds?: boolean }) {
  const items = Object.entries(counts)
    .filter(([, n]) => n > 0)
    .sort(([a, x], [b, y]) => y - x || (a < b ? -1 : 1))
    .map(([key, value]) => ({
      key,
      label: kinds ? kindTitle(key) : key ? key[0].toUpperCase() + key.slice(1) : "Not recorded",
      value,
      series: kinds ? SERIES[groupOf(key || null)] : 5,
    }));

  if (!items.length) return null;

  return (
    <div className="ks-block">
      <h3>{label}</h3>
      <BarList items={items} label={label} />
    </div>
  );
}

const day = (iso: string) => {
  const d = new Date(iso);

  return Number.isNaN(d.getTime())
    ? iso
    : d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
};

/** Whether the area's text is current: when it was summarized and what arrived since. */
export function SummaryBadge({ area }: { area: AreaVM }) {
  if (!area.summarizedAt) return <span className="ks-badge">Not summarized yet</span>;
  const newer = area.stats.newSince;

  return (
    <span className="ks-badge" data-stale={newer > 0 || undefined}>
      Summarized {day(area.summarizedAt)},{" "}
      {newer ? plural(newer, "newer claim") : "no newer claims"}
    </span>
  );
}

const PROBLEM: Record<NonNullable<FindingVM["citations"][number]["problem"]>, string> = {
  missing: "missing",
  "not-member": "not in this area",
  superseded: "superseded",
  withdrawn: "withdrawn",
  edited: "edited since",
  restricted: "restricted",
};

function Findings({ findings }: { findings: FindingVM[] }) {
  if (!findings.length) return null;

  return (
    <div className="ks-block">
      <h3>Findings</h3>
      <ul className="ks-findings">
        {findings.map((f, i) => (
          <li key={i}>
            <p>{f.text}</p>
            {f.citations.length > 0 && (
              <ul className="ks-cites">
                {f.citations.map((c) => (
                  <li key={c.path} data-problem={c.problem}>
                    <NoteLink path={c.path} className="link-title">
                      {c.title}
                    </NoteLink>
                    {c.problem && <span className="ks-problem">{PROBLEM[c.problem]}</span>}
                  </li>
                ))}
              </ul>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function AreaPanel({ area }: { area: AreaVM }) {
  const s = area.stats;

  return (
    <>
      <div className="ks-badges">
        <SummaryBadge area={area} />
        {area.tooBig && (
          <span className="ks-badge" data-tone="risk">
            Too big to read as one area
          </span>
        )}
      </div>
      {area.summary ? <p className="ks-summary">{area.summary}</p> : null}
      <Facts>
        <Fact value={s.members.toLocaleString()}>claims</Fact>
        <Fact value={s.openRisks} tone={s.openRisks ? "risk" : undefined}>
          open risks
        </Fact>
        <Fact value={s.decisions}>decisions</Fact>
        {s.restricted > 0 && <Fact value={s.restricted}>restricted</Fact>}
      </Facts>
      {area.summarizedAt && (s.newSince || s.changedCitations || s.newSources) ? (
        <p className="ks-muted">
          Since the summary: {plural(s.newSince, "new claim")},{" "}
          {plural(s.changedCitations, "changed citation")}, {plural(s.newSources, "new source")}.
        </p>
      ) : null}
      <Findings findings={area.findings} />
      <CountBars counts={s.byKind} label="By kind" kinds />
      <CountBars counts={s.byConfidence} label="By confidence" />
    </>
  );
}

function ClaimList({ scope, total }: { scope: ClaimScope; total: number }) {
  const [offset, setOffset] = useState(0);
  const page = useClaimPage(scope, offset);
  const rows = page.data?.rows ?? [];

  return (
    <div className="ks-block">
      <h3>
        Claims <Count>{(page.data?.total ?? total).toLocaleString()}</Count>
      </h3>
      <SectionBody
        status={sectionStatus(page)}
        what="claims"
        empty={rows.length ? undefined : "No claims."}
      >
        {() => (
          <>
            <ul className="ks-claims">
              {rows.map((r) => (
                <li key={r.path}>
                  <NoteLink path={r.path} className="link-title">
                    {r.title}
                  </NoteLink>
                  <span className="ks-muted">
                    {[r.kind && kindTitle(r.kind), r.confidence, r.createdAt?.slice(0, 10)]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                </li>
              ))}
            </ul>
            {(offset > 0 || page.data?.nextOffset != null) && (
              <div className="ks-pager">
                <button
                  type="button"
                  className="rz-text-button"
                  disabled={offset === 0}
                  onClick={() => setOffset(Math.max(0, offset - Math.max(rows.length, 1)))}
                >
                  Previous
                </button>
                <span className="ks-muted">
                  {offset + 1}–{offset + rows.length} of{" "}
                  {(page.data?.total ?? total).toLocaleString()}
                </span>
                <button
                  type="button"
                  className="rz-text-button"
                  disabled={page.data?.nextOffset == null}
                  onClick={() => page.data?.nextOffset != null && setOffset(page.data.nextOffset)}
                >
                  Next
                </button>
              </div>
            )}
          </>
        )}
      </SectionBody>
    </div>
  );
}

const KIND_LABEL: Record<StructNode["kind"], string> = {
  root: "Knowledge base",
  area: "Area",
  concept: "Concept",
  kind: "Kind",
  rest: "Area remainder",
  unfiled: "Unfiled",
  more: "Folded",
  claim: "Claim",
};

/** The eyebrow naming what a circle is. */
export const kindLabel = (n: StructNode) => KIND_LABEL[n.kind];

/**
 * The key: with dots, each health's rule and how many claims inside the focus have it, as a
 * filter; past the cap, the kind groups the circles are coloured by.
 */
export function Key({
  focus,
  outline,
  spot,
  onSpot,
  cap,
}: {
  focus: StructNode;
  outline: VaultOutline;
  spot: Health | null;
  onSpot: (h: Health | null) => void;
  cap: number;
}) {
  const scope = focus.kind === "claim" ? focus.parent! : focus;

  if (scope.tally) {
    const tally = scope.tally;

    return (
      <div className="ks-key" aria-label="Claim health">
        <div className="ks-key-head">
          <h3>Health{scope.parent ? ` in ${scope.title}` : ""}</h3>
          {spot && (
            <button type="button" className="rz-text-button" onClick={() => onSpot(null)}>
              Show all
            </button>
          )}
        </div>
        <ul>
          {HEALTH.map((h) => (
            <li key={h.id}>
              <button
                type="button"
                data-health={h.id}
                aria-pressed={spot === h.id}
                data-off={(spot && spot !== h.id) || undefined}
                title={h.rule}
                onClick={() => onSpot(spot === h.id ? null : h.id)}
              >
                <span className="ks-swatch" aria-hidden="true" />
                <span className="ks-key-name">
                  {h.label}
                  <small>{h.rule}</small>
                </span>
                <b>{tally[h.id].toLocaleString()}</b>
              </button>
            </li>
          ))}
        </ul>
        <p className="ks-muted ks-key-rule">
          Risks are open risks; contradicted claims and questions are contested; the rest follow
          their recorded confidence.
        </p>
      </div>
    );
  }

  const byKind =
    scope.area?.stats.byKind ?? scope.concept?.byKind ?? (scope.parent ? null : outline.byKind);
  const groups = new Map<GroupId, number>();

  for (const [kind, n] of Object.entries(byKind ?? {}))
    groups.set(groupOf(kind || null), (groups.get(groupOf(kind || null)) ?? 0) + n);

  return (
    <div className="ks-key" aria-label="Kind groups">
      <div className="ks-key-head">
        <h3>Kind groups</h3>
      </div>
      <ul>
        {KIND_GROUPS.map((g) => (
          <li key={g.id}>
            <span className="ks-key-row" data-group={g.id}>
              <span className="ks-swatch" aria-hidden="true" />
              <span className="ks-key-name">{g.label}</span>
              {byKind && <b>{(groups.get(g.id) ?? 0).toLocaleString()}</b>}
            </span>
          </li>
        ))}
      </ul>
      <p className="ks-muted">
        Over {cap.toLocaleString()} claims in scope, so circles count claims by kind instead of
        drawing each one.
      </p>
    </div>
  );
}

const HEALTH_LABEL = new Map(HEALTH.map((h) => [h.id, h.label]));

/** A claim's full read: its standing, its authored text, and where it sits. */
function ClaimPanel({
  node,
  outline,
  nodes,
  onFocus,
}: {
  node: StructNode;
  outline: VaultOutline;
  nodes: Map<string, StructNode>;
  onFocus: (node: StructNode) => void;
}) {
  const c = node.claim!;
  const text = useClaimText(c.path);
  const source = c.sourceId ? outline.sources.find((s) => s.id === c.sourceId) : undefined;
  const jump = (ids: string[]) => ids.flatMap((id) => (nodes.get(id) ? [nodes.get(id)!] : []));

  return (
    <>
      <div className="ks-badges">
        <span className="ks-badge" data-health={node.health}>
          {HEALTH_LABEL.get(node.health!)}
        </span>
        {c.kind && <span className="ks-badge">{kindTitle(c.kind)}</span>}
        {c.confidence && <span className="ks-badge">{c.confidence}</span>}
        {c.createdAt && <span className="ks-badge">{c.createdAt.slice(0, 10)}</span>}
      </div>
      {text.data ? <p className="ks-summary">{text.data}</p> : null}
      <Hops label="Concepts" list={jump(c.conceptIds)} onFocus={onFocus} />
      <Hops label="Areas" list={jump(c.areaIds)} onFocus={onFocus} />
      {source && (
        <p className="ks-muted">
          Source:{" "}
          <NoteLink path={source.id} className="link-title">
            {source.title}
          </NoteLink>
          {source.date ? `, ${source.date}` : ""}
        </p>
      )}
    </>
  );
}

/** Areas sharing members with this one, strongest first: the relations a containment view hides. */
function Related({
  area,
  nodes,
  onFocus,
}: {
  area: AreaVM;
  nodes: Map<string, StructNode>;
  onFocus: (node: StructNode) => void;
}) {
  const list = area.related.filter((r) => nodes.has(r.id)).slice(0, 8);

  if (!list.length) return null;

  return (
    <div className="ks-block">
      <h3>Shares claims with</h3>
      <ul className="ks-folded">
        {list.map((r) => (
          <li key={r.id}>
            <button
              type="button"
              className="rz-text-button"
              onClick={() => onFocus(nodes.get(r.id)!)}
            >
              {nodes.get(r.id)!.title}
            </button>{" "}
            <Count>{plural(r.shared, "claim")}</Count>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Hops({
  label,
  list,
  onFocus,
}: {
  label: string;
  list: StructNode[];
  onFocus: (node: StructNode) => void;
}) {
  if (!list.length) return null;

  return (
    <p className="ks-muted">
      {label}:{" "}
      {list.map((n, i) => (
        <span key={n.id}>
          {i > 0 && ", "}
          <button type="button" className="rz-text-button" onClick={() => onFocus(n)}>
            {n.title}
          </button>
        </span>
      ))}
    </p>
  );
}

export function Panel({
  node,
  outline,
  nodes,
  onFocus,
}: {
  node: StructNode;
  outline: VaultOutline;
  nodes: Map<string, StructNode>;
  onFocus: (node: StructNode) => void;
}) {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const owner = node.parent?.area ?? node.parent?.concept;

  return (
    <aside className="ks-panel" aria-label={`${KIND_LABEL[node.kind]}: ${node.title}`}>
      <p className="ks-eyebrow">{KIND_LABEL[node.kind]}</p>
      <h2>
        {node.area || node.concept ? (
          <NoteLink path={node.id} className="link-title">
            {node.title}
          </NoteLink>
        ) : (node.kind === "kind" || node.kind === "rest") && owner ? (
          `${node.title} in ${owner.title}`
        ) : (
          node.title
        )}
      </h2>

      {node.kind === "root" && (
        <>
          <Facts>
            <Fact value={outline.total.toLocaleString()}>claims</Fact>
            <Fact value={outline.areas.length}>areas</Fact>
            <Fact value={outline.concepts.length}>concepts</Fact>
            <Fact value={outline.sources.length}>sources</Fact>
          </Facts>
          {outline.unfiled > 0 && (
            <p className="ks-muted">Unfiled: {plural(outline.unfiled, "claim")} in no area.</p>
          )}
          <CountBars counts={outline.byKind} label="By kind" kinds />
          <CountBars counts={outline.byConfidence} label="By confidence" />
        </>
      )}

      {node.area && (
        <>
          <AreaPanel area={node.area} />
          <Related area={node.area} nodes={nodes} onFocus={onFocus} />
        </>
      )}

      {node.claim && <ClaimPanel node={node} outline={outline} nodes={nodes} onFocus={onFocus} />}

      {node.concept && (
        <>
          {node.concept.headline && <p className="ks-summary">{node.concept.headline}</p>}
          <Facts>
            <Fact value={node.concept.members.toLocaleString()}>claims</Fact>
          </Facts>
          <AlsoIn
            ids={node.concept.areaIds.filter((id) => id !== displayHome(node.concept!, areas)?.id)}
            areas={areas}
            nodes={nodes}
            onFocus={onFocus}
          />
          <CountBars counts={node.concept.byKind} label="By kind" kinds />
          <CountBars counts={node.concept.byConfidence} label="By confidence" />
          <ClaimList
            key={node.id}
            scope={{ conceptId: node.concept.id }}
            total={node.concept.members}
          />
        </>
      )}

      {node.kind === "kind" && node.scope && (
        <ClaimList key={node.id} scope={node.scope} total={node.count} />
      )}

      {node.kind === "rest" && node.parent?.area && node.tally && (
        <p className="ks-muted">
          {plural(node.count, "claim")} in {node.parent.area.title} belong to no concept, so they
          sit here, one dot each
          {node.parent.area.domains.length
            ? `; the area's domain tags are ${node.parent.area.domains.join(", ")}`
            : ""}
          .
        </p>
      )}

      {node.kind === "rest" && node.parent?.area && !node.tally && (
        <p className="ks-muted">
          At least {plural(node.count, "claim")} in {node.parent.area.title} sit under no concept or
          child area drawn inside it. They carry one of its domain tags
          {node.parent.area.domains.length ? ` (${node.parent.area.domains.join(", ")})` : ""}, or
          belong to a concept drawn in another area.
        </p>
      )}

      {node.kind === "unfiled" && (
        <p className="ks-muted">
          {plural(node.count, "claim")} in no area
          {node.children.length
            ? `, and ${plural(node.children.length, "concept")} no area links`
            : ""}
          .
        </p>
      )}

      {node.kind === "more" && (
        <ul className="ks-folded">
          {node.children.map((c) => (
            <li key={c.id}>
              <button type="button" className="rz-text-button" onClick={() => onFocus(c)}>
                {c.title}
              </button>{" "}
              {c.kind !== "more" && <Count>{c.count.toLocaleString()}</Count>}
            </li>
          ))}
        </ul>
      )}
    </aside>
  );
}

function AlsoIn({
  ids,
  areas,
  nodes,
  onFocus,
}: {
  ids: string[];
  areas: Map<string, AreaVM>;
  nodes: Map<string, StructNode>;
  onFocus: (node: StructNode) => void;
}) {
  const shown = ids.filter((id) => areas.has(id));

  if (!shown.length) return null;

  return (
    <p className="ks-muted">
      Also in{" "}
      {shown.map((id, i) => (
        <span key={id}>
          {i > 0 && ", "}
          <button
            type="button"
            className="rz-text-button"
            onClick={() => nodes.get(id) && onFocus(nodes.get(id)!)}
          >
            {areas.get(id)!.title}
          </button>
        </span>
      ))}
      .
    </p>
  );
}
