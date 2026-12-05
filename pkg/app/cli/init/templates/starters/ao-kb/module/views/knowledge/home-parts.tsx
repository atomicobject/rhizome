// Home's shared counting rules, and its two widest sections: the open tensions with their states,
// and the products side by side.
import { useMemo } from "react";
import { Section } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { lensOf } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { isOpenFollowUpStatus } from "./lib/model.ts";
import { fullNames, inProduct, loggedClaimPaths, openQuestion, productLabel } from "./lib/decisions.ts";
import type { Conflict } from "./lib/decisions.ts";
import { ListLink, RecordTitle } from "./site/data.tsx";
import { briefParts, tensionItems } from "./decisions-tensions.tsx";
import type { Data } from "./decisions.tsx";
import { Mark } from "./delivery-parts.tsx";
import { useProductLabels } from "./area-tabs.tsx";
import {
  claimAltitude,
  isClaimOpenStatus,
  isNativeTensionOrOpportunity,
  isRestrictedSensitivityValue,
} from "./lib/modeling.ts";
import type { NativeModelSnapshotResult } from "./lib/modeling.ts";

export const phaseLabel = (phase?: string) => phase?.replace(/^\d+_/, "").replace(/-/g, " ") || "—";
export const dateOf = (value?: string) => value?.split(" — ")[0] || "—";
export const detailOf = (value?: string) => value?.split(" — ").slice(1).join(" — ");
export const isFollowUp = (r: ModelRow) => r.kind === "follow-up";
// The counting rule every area shares: model records are every product model record but follow-ups.
// System shows all but the scope lens (system.tsx), and Definition & delivery shows the scope records.
export const isScope = (r: ModelRow) => lensOf(r.kind).id === "scope";
export const inSystem = (r: ModelRow) => !isFollowUp(r) && !isScope(r);
export const isOpen = (r: ModelRow) => isOpenFollowUpStatus(r.status);
export const isOverdue = (r: ModelRow) => r.facts.some((f) => f.tone === "risk");
/** Decision claims that no decisions.md entry links, as the Decisions log tab counts them. */
export const unloggedOf = (d: Data) => {
  const logged = loggedClaimPaths(d.log ?? [], d.claimOf);
  return d.claims.filter((c) => c.kind === "decision" && !logged.has(c.path));
};

const SETTLED: Record<string, string> = {
  "auto-superseded": "settled by rule",
  "resolved-team": "settled by the team",
  "closed-edge-removed": "closed",
};
const ConflictState = ({ c }: { c: Conflict }) =>
  c.open ? (
    <Mark
      tone={c.blocking ? "risk" : "warning"}
      label={c.blocking ? "open, blocking" : "open, sideline"}
    />
  ) : (
    <Mark tone="success" label={SETTLED[c.state] ?? c.state.replace(/-/g, " ")} />
  );

export function Tensions({
  site,
  d,
  native,
}: {
  site: Site;
  d: Data;
  native?: NativeModelSnapshotResult;
}) {
  const expand = useMemo(() => fullNames(d.claims), [d]);
  const items = useMemo(() => {
    const all = tensionItems(d, native);
    return new Map([...all.open, ...all.settled].map((i) => [i.key, i]));
  }, [d, native]);
  const conflictOf = new Map(d.conflicts.map((c) => [c.id, c]));
  const nativeOpen = (native?.claims ?? []).filter(
    (c) => isNativeTensionOrOpportunity(c) && isClaimOpenStatus(c.status),
  );
  const totalCount = d.tensions.length + nativeOpen.length;
  return (
    <Section
      title="Open tensions"
      count={totalCount}
      caption={
        nativeOpen.length > 0 && d.tensions.length === 0
          ? "Open risks, tensions, and opportunities from model/. Each opens its brief in Decisions."
          : "The ones that most need a decision, from phase-state.md. Each opens its brief in Decisions."
      }
      empty={totalCount ? undefined : "No open tensions recorded."}
    >
      {() => (
        <table className="ak-htable ak-htable-fixed ak-tensions-table">
          <colgroup>
            <col className="ak-col-tension" />
            <col />
            <col className="ak-col-decides" />
            <col className="ak-col-conflicts" />
          </colgroup>
          <thead>
            <tr>
              <th>Tension</th>
              <th>The sides</th>
              <th>Decides</th>
              <th>{nativeOpen.length > 0 && d.tensions.length === 0 ? "State" : "Conflicts"}</th>
            </tr>
          </thead>
          <tbody>
            {d.tensions.map((t) => {
              const item = items.get(t.key);
              const who = item ? briefParts(d, item, expand).who : [];
              return (
                <tr key={t.key}>
                  <td className="ak-tension-name">
                    <ListLink
                      view="ao-kb.decisions"
                      params={{ item: t.key }}
                      className="link-title"
                    >
                      {t.title}
                    </ListLink>
                  </td>
                  <td>
                    {t.text && <span>{t.text}</span>}
                    {t.slugs.length > 0 && (
                      <span className="ak-tension-claims">
                        {t.slugs.map((slug) => {
                          const path = d.claimOf(slug)?.path;
                          return path ? (
                            <RecordTitle
                              key={slug}
                              site={site}
                              path={path}
                              className="ak-prose-link"
                            />
                          ) : (
                            <span key={slug} className="ak-mrow-id">
                              {slug}
                            </span>
                          );
                        })}
                      </span>
                    )}
                  </td>
                  <td>
                    {who.length ? (
                      <>
                        {who.join(", ")} <span className="ak-mrow-label">(inferred)</span>
                      </>
                    ) : (
                      <span className="ak-mrow-label">Not stated</span>
                    )}
                  </td>
                  <td>
                    {t.conflicts.length ? (
                      t.conflicts.map((id) => {
                        const c = conflictOf.get(id);
                        return (
                          <div key={id} className="ak-tension-cf">
                            <span className="ak-mrow-id">{id}</span>{" "}
                            {c ? (
                              <ConflictState c={c} />
                            ) : (
                              <span className="ak-mrow-label">not in the registry</span>
                            )}
                          </div>
                        );
                      })
                    ) : (
                      <span className="ak-mrow-label">none recorded</span>
                    )}
                  </td>
                </tr>
              );
            })}
            {nativeOpen.map((c) => {
              const id = String(c.aoId ?? c.id ?? c.notePath ?? "");
              const sev = (c.severity ?? "").trim().toLowerCase();
              const highRisk = sev === "critical" || sev === "high";
              const altitude = claimAltitude(c);
              return (
                <tr key={`native:${id}`}>
                  <td className="ak-tension-name">
                    <ListLink
                      view="ao-kb.decisions"
                      params={{ item: id }}
                      className="link-title"
                    >
                      {c.headline || c.title || id}
                    </ListLink>
                  </td>
                  <td>{c.statement || <span className="ak-mrow-label">{id}</span>}</td>
                  <td>
                    {c.deciders?.length ? (
                      c.deciders.join(", ")
                    ) : c.provenanceSpeaker ? (
                      <>
                        {c.provenanceSpeaker} <span className="ak-mrow-label">(raised by)</span>
                      </>
                    ) : (
                      <span className="ak-mrow-label">Not stated</span>
                    )}
                  </td>
                  <td>
                    <div className="ak-tension-cf">
                      <Mark
                        tone={highRisk ? "risk" : "warning"}
                        label={`${c.subkind || c.kind || "tension"} · ${c.severity || "open"}`}
                      />{" "}
                      <span className="ak-tag">{altitude}</span>
                      {isRestrictedSensitivityValue(c.sensitivity) && (
                        <>
                          {" "}
                          <span className="ak-tag ak-tag-risk">{c.sensitivity}</span>
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </Section>
  );
}

const CONFIDENCE = ["validated", "hypothesis", "guess"] as const;

export function Products({ d, model }: { d: Data; model: ModelRow[] }) {
  const labels = useProductLabels();
  const products = [
    ...new Set(d.claims.flatMap((c) => c.products).filter((p) => p !== "*")),
  ].sort();
  if (products.length < 2) return null;
  const records = model.filter((r) => !isFollowUp(r));
  const followUpsTagged = model.some((r) => isFollowUp(r) && r.products.length);
  return (
    <Section
      title="Products"
      count={products.length}
      caption="Each product's claims by confidence, its model and its open questions. Model records split as the areas show them: System's perspectives, and the scope records in Definition & delivery. Claims and records tagged for every product count in each. Products mature at different rates."
    >
      {() => (
        <>
          <table className="ak-htable">
            <thead>
              <tr>
                <th>Product</th>
                <th className="ak-num">Claims</th>
                <th>Confidence</th>
                <th className="ak-num">Model records</th>
                <th className="ak-num">Open questions</th>
                {followUpsTagged && <th className="ak-num">Open follow-ups</th>}
              </tr>
            </thead>
            <tbody>
              {products.map((p) => {
                const claims = d.claims.filter((c) => inProduct(c.products, p));
                const counts = CONFIDENCE.map(
                  (c) => claims.filter((a) => a.confidence === c).length,
                );
                const own = records.filter((r) => inProduct(r.products, p));
                const system = own.filter(inSystem).length;
                const scope = own.filter(isScope).length;
                const questions = claims.filter(openQuestion).length;
                const followUps = model.filter(
                  (r) => isFollowUp(r) && isOpen(r) && inProduct(r.products, p),
                ).length;
                return (
                  <tr key={p}>
                    <td className="ak-nowrap">{productLabel(labels, p)}</td>
                    <td className="ak-num">
                      <ListLink view="ao-kb.assertions" params={{ product: p }}>
                        {claims.length}
                      </ListLink>
                    </td>
                    <td>
                      <span
                        className="ak-stack"
                        role="img"
                        aria-label={CONFIDENCE.map((c, i) => `${counts[i]} ${c}`).join(", ")}
                      >
                        {CONFIDENCE.map((c, i) => (
                          <span
                            key={c}
                            style={{ flexGrow: counts[i], background: `var(--series-${i + 1})` }}
                            title={`${counts[i]} ${c}`}
                          />
                        ))}
                      </span>
                      <span className="ak-mrow-label"> {counts[0]} validated</span>
                    </td>
                    <td className="ak-num ak-nowrap">
                      {own.length ? (
                        <>
                          <ListLink view="ao-kb.system" params={{ product: p }}>
                            {system} in System
                          </ListLink>
                          {scope > 0 && (
                            <>
                              {" · "}
                              <ListLink view="ao-kb.delivery" params={{ product: p }}>
                                {scope} scope
                              </ListLink>
                            </>
                          )}
                        </>
                      ) : (
                        <span className="ak-mrow-label">no model yet</span>
                      )}
                    </td>
                    <td className="ak-num">
                      <ListLink view="ao-kb.decisions" params={{ tab: "questions", product: p }}>
                        {questions}
                      </ListLink>
                    </td>
                    {followUpsTagged && <td className="ak-num">{followUps}</td>}
                  </tr>
                );
              })}
            </tbody>
          </table>
          <p className="ak-swatches" aria-hidden="true">
            {CONFIDENCE.map((c, i) => (
              <span key={c}>
                <i style={{ background: `var(--series-${i + 1})` }} />
                {c}
              </span>
            ))}
          </p>
        </>
      )}
    </Section>
  );
}
