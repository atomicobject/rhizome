// Scope & horizons: capabilities with their features placed in now, near or later, each beside
// the question or scope call it waits on; what the scope source puts in and out; open scope
// calls; then the detail underneath: goals and measures, constraints, qualities, requirements.
import { useState } from "react";
import { Dash, MoreToggle, NodeLink, Section } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { refKey } from "./lib/knowledge.ts";
import { HORIZONS, kindLabel, lensOf } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { inProduct, knowledgeProducts } from "./lib/decisions.ts";
import type { ScopeCall } from "./lib/decisions.ts";
import { NO_HORIZON, SCOPE_KINDS, horizonGrid, rowLabel, str, titled } from "./lib/delivery.ts";
import type { Lane, ScopeRow } from "./lib/delivery.ts";
import { RecordTitle, plural } from "./site/data.tsx";
import { CallLink, ClaimLink, Mark, ModelRef, day, rowName } from "./delivery-parts.tsx";
import type { K } from "./delivery-parts.tsx";

// A model row's title: ink, with the teal hover of a record title.
const RowLink = ({ row, className = "link-title" }: { row: ScopeRow; className?: string }) => (
  <NodeLink node={row.ref as ViewNodeRef} className={className}>
    {rowLabel(row)}
  </NodeLink>
);
const NoClaims = ({ row }: { row: ScopeRow }) =>
  row.claims === 0 ? <span className="ak-d-risk"> · no claims</span> : null;
const horizonName = (h: string) => (h === NO_HORIZON ? "No horizon" : titled(h));
const DETAILED_SCOPE_KINDS = new Set([
  "capability",
  "feature",
  "goal",
  "indicator",
  "constraint",
  "quality",
  "requirement",
]);

// ---- Capabilities by horizon. Under ~800px "Waits on" moves from its own column to beneath each
// capability (delivery.css), so both are rendered and the stylesheet shows one.
function WaitsOn({ k, questions, calls }: { k: K; questions: string[]; calls: ScopeCall[] }) {
  if (!questions.length && !calls.length) return <Dash />;
  return (
    <div className="ak-dl-wait">
      {questions.map((q) => (
        <span key={q}>
          <span className="ak-d-muted">Question </span>
          <ClaimLink k={k} slug={q} />
        </span>
      ))}
      {calls.map((s) => (
        <span key={s.id}>
          <span className="ak-d-muted">Scope call </span>
          <CallLink id={s.id}>{s.q}</CallLink>
        </span>
      ))}
    </div>
  );
}

function Grid({ k, lanes, calls }: { k: K; lanes: Lane[]; calls: ScopeCall[] }) {
  // Any other horizon a feature holds, such as never, gets a column so nothing placed goes unseen.
  const placed = new Set(lanes.flatMap((l) => Object.keys(l.cells)));
  const others = [...placed].filter((h) => !HORIZONS.includes(h) && h !== NO_HORIZON).sort();
  const columns = [...HORIZONS, ...others, ...(placed.has(NO_HORIZON) ? [NO_HORIZON] : [])];
  // A narrow page leaves out the horizons nothing is placed in.
  const empty = (h: string) =>
    lanes.every((l) => !l.cells[h]?.length) ? "ak-dl-emptycol" : undefined;
  return (
    <table className="ak-dl-hgrid">
      <thead>
        <tr>
          <th style={{ width: "23%" }}>Capability</th>
          {columns.map((h) => (
            <th key={h} className={empty(h)}>
              {horizonName(h)}
            </th>
          ))}
          <th className="ak-dl-waitcol" style={{ width: "21%" }}>
            Waits on
          </th>
        </tr>
      </thead>
      <tbody>
        {lanes.map((lane) => {
          const cap = lane.capability;
          const features = Object.values(lane.cells)
            .flat()
            .map((p) => p.row);
          const names = [
            ...(cap ? [`capability:${cap.id}`] : []),
            ...features.map((f) => `feature:${f.id}`),
          ];
          const questions = [
            ...new Set([cap, ...features].flatMap((r) => (r && str(r, "gated_by")) || [])),
          ];
          const touching = calls.filter(
            (s) =>
              !s.decision &&
              (s.touches.some((t) => names.includes(t)) ||
                (s.gatedBy && questions.includes(s.gatedBy))),
          );
          return (
            <tr key={cap?.id ?? "none"}>
              <td>
                {cap ? (
                  <>
                    <div className="ak-dl-cap">
                      <RowLink row={cap} />
                      {str(cap, "horizon") && (
                        <span className={`ak-tag ak-h-${str(cap, "horizon")}`}>
                          {str(cap, "horizon")}
                        </span>
                      )}
                      {str(cap, "agreement") === "contested" && (
                        <Mark tone="risk" label="contested" />
                      )}
                    </div>
                    {str(cap, "statement") && (
                      <span className="ak-d-sub ak-d-clamp">{str(cap, "statement")}</span>
                    )}
                    <span className="ak-dl-id">{cap.id}</span>
                    <NoClaims row={cap} />
                  </>
                ) : (
                  <span className="ak-d-muted">Features naming no capability</span>
                )}
                {(questions.length > 0 || touching.length > 0) && (
                  <div className="ak-dl-waitunder">
                    <span className="ak-d-muted">Waits on</span>
                    <WaitsOn k={k} questions={questions} calls={touching} />
                  </div>
                )}
              </td>
              {columns.map((h) => (
                <td key={h} className={empty(h)}>
                  {(lane.cells[h] ?? []).map(({ row, own }) => (
                    <span
                      key={row.id}
                      className="ak-dl-feat"
                      title={
                        own
                          ? "Horizon set on the feature"
                          : cap
                            ? "Takes its capability's horizon"
                            : undefined
                      }
                    >
                      <RowLink row={row} />
                      <NoClaims row={row} />
                    </span>
                  ))}
                </td>
              ))}
              <td className="ak-dl-waitcol">
                <WaitsOn k={k} questions={questions} calls={touching} />
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

// ---- What the scope source puts in and out
function SourceScope({ k }: { k: K }) {
  const { d, product } = k;
  const productsOf = new Map(
    d.claims.map((c) => [
      c.path.split("/").pop()!.replace(/\.md$/, ""),
      knowledgeProducts(c.products),
    ]),
  );
  const bullets = (d.source?.bullets ?? []).filter(
    (b) =>
      !b.claims.length || b.claims.some((slug) => inProduct(productsOf.get(slug) ?? [], product)),
  );
  const cited = new Set(bullets.flatMap((b) => b.claims));
  const never = d.claims
    .filter((c) => c.horizon === "never" && inProduct(knowledgeProducts(c.products), product))
    .filter((c) => !cited.has(c.path.split("/").pop()!.replace(/\.md$/, "")));
  const into = bullets.filter((b) => !b.out),
    out = bullets.filter((b) => b.out);
  const from = d.source && (
    <>
      From <RecordTitle site={k.site} path={d.source.path} className="ak-prose-link" />
      {d.source.date && `, dated ${day(d.source.date)}`}.
    </>
  );
  const claimsOf = (slugs: string[]) =>
    slugs.length > 0 && (
      <span className="ak-d-sub ak-d-list">
        Claim
        {slugs.map((slug) => (
          <ClaimLink key={slug} k={k} slug={slug} />
        ))}
      </span>
    );
  const outCount = out.reduce((n, b) => n + b.items.length, 0) + never.length;
  if (!d.source && !never.length) return null;
  return (
    <div className="ak-dl-cols">
      {d.source && (
        <Section
          title="In the scope of record"
          count={into.length}
          caption={<>{from} Each line ends in the claim that records it.</>}
          empty={into.length ? undefined : "The source lists nothing for this product."}
        >
          {() => (
            <ul className="ak-dl-plain">
              {into.map((b) => (
                <li key={b.text}>
                  {b.label && <span className="ak-d-b">{b.label}: </span>}
                  {b.text}
                  {claimsOf(b.claims)}
                </li>
              ))}
            </ul>
          )}
        </Section>
      )}
      <Section
        title="Not included"
        count={outCount}
        caption={
          d.source
            ? "What the same source leaves out, and any claim a source places at horizon never."
            : "Claims a source places at horizon never."
        }
        empty={outCount ? undefined : "Nothing is recorded as out of scope for this product."}
      >
        {() => (
          <ul className="ak-dl-plain">
            {out.flatMap((b) => [
              ...b.items.map((item) => <li key={item}>{item}</li>),
              <li key={`${b.text}:claims`}>{claimsOf(b.claims)}</li>,
            ])}
            {never.map((c) => (
              <li key={c.path}>
                <RecordTitle site={k.site} path={c.path} />
              </li>
            ))}
          </ul>
        )}
      </Section>
    </div>
  );
}

// ---- Open scope calls
function Calls({ k, calls }: { k: K; calls: ScopeCall[] }) {
  // Contested calls first, then open ones.
  const rank = (s: ScopeCall) => (s.contested || s.conflicts.length ? 0 : 1);
  const open = [...calls].sort((a, b) => rank(a) - rank(b) || a.id.localeCompare(b.id));
  if (!open.length) return null;
  return (
    <Section
      title="Open scope calls"
      count={open.length}
      caption="Each is a choice of scope not yet made. Options and the request to prepare the ask are in Decisions."
    >
      {() => (
        <table className="ak-d-table">
          <thead>
            <tr>
              <th style={{ width: "44%" }}>Scope call</th>
              <th>Touches</th>
              <th>State</th>
            </tr>
          </thead>
          <tbody>
            {open.map((s) => (
              <tr key={s.id}>
                <td>
                  <CallLink id={s.id}>{s.q}</CallLink>
                  <span className="ak-d-sub">
                    {s.section} · {plural(s.options.length, "option")}
                    {s.suggest && ` · the model suggests ${s.suggest}`}
                  </span>
                </td>
                <td>
                  {s.touches.length ? (
                    <span className="ak-d-gates">
                      {s.touches.slice(0, 4).map((t) => (
                        <ModelRef key={t} rowOf={k.rowOf} name={t} />
                      ))}
                      {s.touches.length > 4 && (
                        <span className="ak-d-muted">and {s.touches.length - 4} more</span>
                      )}
                    </span>
                  ) : (
                    <Dash />
                  )}
                </td>
                <td className="ak-d-nowrap">
                  {rank(s) === 0 ? (
                    <Mark
                      tone="risk"
                      label={[s.contested ? "contested" : "open conflict", ...s.conflicts].join(
                        " · ",
                      )}
                    />
                  ) : (
                    <Mark tone="neutral" label="open" />
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  );
}

// ---- The detail underneath
function Goals({ goals, indicators }: { goals: ScopeRow[]; indicators: ScopeRow[] }) {
  if (!goals.length && !indicators.length) return null;
  const measures = (list: ScopeRow[]) =>
    list.map((i) => (
      <dl key={i.id} className="ak-d-kv">
        <dt>Measure</dt>
        <dd>
          <RowLink row={i} className="ak-prose-link" />
          <span className="ak-d-sub">
            {[
              str(i, "kind"),
              str(i, "direction") && `direction ${str(i, "direction")}`,
              str(i, "baseline") && `baseline ${str(i, "baseline")}`,
              str(i, "threshold") && `target ${str(i, "threshold")}`,
              str(i, "cadence"),
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
        </dd>
      </dl>
    ));
  const loose = indicators.filter((i) => !goals.some((g) => g.id === str(i, "goal")));
  return (
    <Section
      title="Goals and measures"
      count={goals.length}
      caption="Each goal with the indicators that name it."
    >
      {() => (
        <ul className="ak-d-rows">
          {goals.map((g) => (
            <li key={g.id}>
              <div className="ak-d-rh">
                <RowLink row={g} />
                <span className="ak-d-muted">
                  {g.claims ? plural(g.claims, "claim") : ""}
                  <NoClaims row={g} />
                </span>
              </div>
              {measures(indicators.filter((i) => str(i, "goal") === g.id))}
            </li>
          ))}
          {loose.length > 0 && <li>{measures(loose)}</li>}
        </ul>
      )}
    </Section>
  );
}

/** The records a constraint governs, by title; fields read as "amount on Budget lines". */
function Governs({ k, row }: { k: K; row: ScopeRow }) {
  const names = Array.isArray(row.v.governs)
    ? (row.v.governs as unknown[]).filter((v): v is string => typeof v === "string")
    : [];
  if (!names.length) return <Dash />;
  return (
    <span className="ak-d-gates">
      {names.slice(0, 4).map((name) => (
        <ModelRef key={name} rowOf={k.rowOf} name={name} max={48} />
      ))}
      {names.length > 4 && <span className="ak-d-muted">and {names.length - 4} more</span>}
    </span>
  );
}

function Constraints({ k, rows }: { k: K; rows: ScopeRow[] }) {
  if (!rows.length) return null;
  const sorted = [...rows].sort(
    (a, b) =>
      (str(a, "kind") ?? "").localeCompare(str(b, "kind") ?? "") || a.id.localeCompare(b.id),
  );
  return (
    <Section
      title="Constraints"
      count={rows.length}
      caption="Limits the build has to respect, and the records each one governs."
    >
      {() => (
        <table className="ak-d-table">
          <thead>
            <tr>
              <th style={{ width: "50%" }}>Constraint</th>
              <th>Kind</th>
              <th>Governs</th>
            </tr>
          </thead>
          <tbody>
            {sorted.map((r) => (
              <tr key={r.id}>
                <td>
                  <RowLink row={r} />
                  <NoClaims row={r} />
                </td>
                <td>{str(r, "kind") ?? <Dash />}</td>
                <td>
                  <Governs k={k} row={r} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  );
}

function Qualities({ rows }: { rows: ScopeRow[] }) {
  if (!rows.length) return null;
  return (
    <Section
      title="Qualities"
      count={rows.length}
      caption="How well it has to work, and how that is measured."
    >
      {() => (
        <ul className="ak-d-rows">
          {rows.map((r) => (
            <li key={r.id}>
              <div className="ak-d-rh">
                <RowLink row={r} />
                <span className="ak-d-muted">
                  {[str(r, "attribute"), str(r, "horizon")].filter(Boolean).join(" · ")}
                </span>
              </div>
              {str(r, "statement") && <span className="ak-d-sub">{str(r, "statement")}</span>}
              {str(r, "measure") && (
                <span className="ak-d-sub">Measured by: {str(r, "measure")}</span>
              )}
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

const FIRST = 8;
function Requirements({ k, rows }: { k: K; rows: ScopeRow[] }) {
  const [all, setAll] = useState(false);
  if (!rows.length) return null;
  const order = (r: ScopeRow) => {
    const i = HORIZONS.indexOf(str(r, "horizon") ?? "");
    return i < 0 ? HORIZONS.length : i;
  };
  // Requirements waiting on a question first, then by horizon.
  const sorted = [...rows].sort(
    (a, b) =>
      Number(!str(a, "gated_by")) - Number(!str(b, "gated_by")) ||
      order(a) - order(b) ||
      a.id.localeCompare(b.id),
  );
  const waiting = rows.filter((r) => str(r, "gated_by")).length;
  return (
    <Section
      title="Requirements"
      count={rows.length}
      caption={`${waiting} wait on an open question and are listed first. A requirement with no horizon has none set in the model.`}
    >
      {() => (
        <>
          <table className="ak-d-table">
            <thead>
              <tr>
                <th>ID</th>
                <th style={{ width: "52%" }}>Requirement</th>
                <th>Area</th>
                <th>Horizon</th>
                <th>Waits on</th>
              </tr>
            </thead>
            <tbody>
              {(all ? sorted : sorted.slice(0, FIRST)).map((r) => (
                <tr key={r.id}>
                  <td className="ak-d-nowrap">
                    <NodeLink node={r.ref as ViewNodeRef} className="link-title">
                      {r.id}
                    </NodeLink>
                  </td>
                  <td>
                    {str(r, "statement")}
                    <NoClaims row={r} />
                  </td>
                  <td>{str(r, "area") ?? <Dash />}</td>
                  <td>{str(r, "horizon") ?? <Dash />}</td>
                  <td>
                    {str(r, "gated_by") ? <ClaimLink k={k} slug={str(r, "gated_by")!} /> : <Dash />}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <MoreToggle
            hidden={Math.max(0, sorted.length - FIRST)}
            open={all}
            onToggle={() => setAll(!all)}
          />
        </>
      )}
    </Section>
  );
}

export function ScopeTab({ k, model }: { k: K; model: ModelRow[] }) {
  const of = (kind: string) =>
    (k.d.scope[kind] ?? []).filter(
      (row) =>
        inProduct(row.products, k.product) ||
        (row.products.length === 0 && !("products" in row.v)),
    );
  const openCalls = k.d.calls.filter(
    (call) => !call.decision && inProduct(call.products, k.product),
  );
  const openCallRefs = new Set(openCalls.map((call) => refKey(call.ref as ModelRow["ref"])));
  const other = model.filter(
    (row) =>
      lensOf(row.kind).id === "scope" &&
      !DETAILED_SCOPE_KINDS.has(row.kind) &&
      !openCallRefs.has(refKey(row.ref)) &&
      inProduct(row.products, k.product),
  );
  const capabilities = of("capability"),
    features = of("feature");
  const lanes = horizonGrid(capabilities, features, HORIZONS);
  const none = SCOPE_KINDS.filter((kind) => !(k.d.scope[kind] ?? []).length);
  return (
    <>
      <Section
        title="Capabilities by horizon"
        count={capabilities.length}
        caption={`${plural(capabilities.length, "capability", "capabilities")} down the side and ${plural(features.length, "feature")} placed in now, near or later. A feature with no horizon of its own sits in its capability's column.`}
        empty={
          lanes.length
            ? undefined
            : k.product
              ? `No capabilities or features are modelled for ${k.product} yet, so its scope is the source's wording below.`
              : "No capabilities or features are modelled yet."
        }
      >
        {() => <Grid k={k} lanes={lanes} calls={openCalls} />}
      </Section>
      <SourceScope k={k} />
      <Calls k={k} calls={openCalls} />
      <Goals goals={of("goal")} indicators={of("indicator")} />
      <Constraints k={k} rows={of("constraint")} />
      <Qualities rows={of("quality")} />
      <Requirements k={k} rows={of("requirement")} />
      {other.length > 0 && (
        <Section title="Other scope records" count={other.length}>
          <ul>
            {other.map((row) => (
              <li key={refKey(row.ref)}>
                <NodeLink node={row.ref as ViewNodeRef}>{rowName(row)}</NodeLink>{" "}
                <span className="ak-d-muted">{kindLabel(row.kind)}</span>
              </li>
            ))}
          </ul>
        </Section>
      )}
      {none.length > 0 && (
        <p className="ak-empty">
          Nothing modelled yet: {none.map((kind) => kind.replace(/y$/, "ie") + "s").join(", ")}.
        </p>
      )}
    </>
  );
}
