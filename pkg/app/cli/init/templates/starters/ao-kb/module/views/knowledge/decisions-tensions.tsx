// Decisions' Tensions & conflicts tab: tensions with the conflicts and claims on each side, the
// brief that names who decides, and the requests that prepare and record the call.
import { useState } from "react";
import { NodeLink, Section, useViewParams } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { REQUESTS } from "./lib/decision-requests.ts";
import { answerers, callsFor, sidesOf } from "./lib/decisions.ts";
import type { Conflict, Tagged, Tension } from "./lib/decisions.ts";
import {
  agentPrompt,
  claimAltitude,
  isClaimOpenStatus,
  isNativeTensionOrOpportunity,
  isRestrictedSensitivityValue,
} from "./lib/modeling.ts";
import type { KbClaimRow, NativeModelSnapshotResult } from "./lib/modeling.ts";
import { Request } from "./request.tsx";
import type { Data } from "./decisions.tsx";
import {
  CallButton,
  ClaimLink,
  ClaimRow,
  ConflictMark,
  Gate,
  Linked,
  Mark,
  NOT_STATED,
  Options,
  day,
  uniq,
} from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";

// ---- Tensions & conflicts
export type Item = {
  key: string;
  title: string;
  sub: string;
  tension?: Tension;
  nativeClaim?: KbClaimRow;
  nativeOpen?: boolean;
  nativeHighRisk?: boolean;
  altitude?: "Project" | "Local";
  conflicts: Conflict[];
  slugs: string[];
  products: string[];
};

export function tensionItems(
  d: Data,
  native?: NativeModelSnapshotResult,
): { open: Item[]; settled: Item[] } {
  const headline = (slug: string) => d.claimOf(slug)?.headline ?? slug;
  const productsOf = (slugs: string[]) =>
    uniq(slugs.flatMap((s) => d.claimOf(s)?.products ?? []));
  const named = new Set(d.tensions.flatMap((t) => t.conflicts));
  const fromTension = d.tensions.map((t): Item => {
    const conflicts = d.conflicts.filter((c) => t.conflicts.includes(c.id));
    const slugs = uniq([
      ...t.slugs.map((target) => d.claimOf(target)?.path ?? target),
      ...conflicts.flatMap((c) => c.claims),
    ]);
    return {
      key: t.key,
      title: t.title,
      sub: t.text,
      tension: t,
      conflicts,
      slugs,
      products: productsOf(slugs),
    };
  });
  const fromConflict = d.conflicts
    .filter((c) => !c.open || !named.has(c.id))
    .map((c): Item => ({
      key: c.id,
      title: c.pair.map(headline).join(" vs ") || c.id,
      sub: c.fields.Rule ?? "",
      conflicts: [c],
      slugs: c.claims,
      products: productsOf(c.claims),
    }));
  const fromNative = (native?.claims ?? [])
    .filter(isNativeTensionOrOpportunity)
    .map((claim): Item => {
      const id = String(claim.aoId ?? claim.id ?? claim.notePath ?? "");
      const open = isClaimOpenStatus(claim.status);
      const sev = (claim.severity ?? "").trim().toLowerCase();
      const highRisk = open && (sev === "critical" || sev === "high");
      return {
        key: id,
        title: claim.headline || claim.title || id,
        sub: claim.statement ?? "",
        nativeClaim: claim,
        nativeOpen: open,
        nativeHighRisk: highRisk,
        altitude: claimAltitude(claim),
        conflicts: [],
        slugs: [],
        products: (claim.products ?? []).filter(Boolean),
      };
    });
  // Blocking conflicts & high-severity native risks/tensions first, then other open items.
  const rank = (i: Item) =>
    i.conflicts.some((c) => c.open && c.blocking) || i.nativeHighRisk
      ? 0
      : i.conflicts.some((c) => c.open) || i.nativeOpen
        ? 1
        : 2;
  const open = [
    ...fromTension,
    ...fromConflict.filter((i) => i.conflicts[0].open),
    ...fromNative.filter((i) => i.nativeOpen),
  ];
  return {
    open: open
      .map((item, at) => ({ item, at }))
      .sort((a, b) => rank(a.item) - rank(b.item) || a.at - b.at)
      .map((x) => x.item),
    settled: [
      ...fromConflict.filter((i) => !i.conflicts[0].open),
      ...fromNative.filter((i) => !i.nativeOpen),
    ],
  };
}

/** The question claims a tension is asked as, their model questions, and who the text names as
 * deciding. Home's Decides column reads the same. */
export function briefParts(d: Data, item: Item, expand: (name: string) => string) {
  const questions = item.slugs.flatMap((s) => {
    const c = d.claimOf(s);
    return c?.kind === "question" ? [c] : [];
  });
  const asked = questions.map((q) => q.slug);
  const modelQuestions = d.questions.filter((q) => asked.includes(q.slug));
  const who = uniq(
    answerers(
      [item.tension?.text, ...questions.map((q) => q.text), ...modelQuestions.map((q) => q.note)]
        .filter(Boolean)
        .join("\n"),
    ).map(expand),
  );
  return { questions, asked, modelQuestions, who };
}

function Sides({ k, conflicts }: { k: Shared; conflicts: Conflict[] }) {
  const column = (claims: Tagged[]) => (
    <div className="ak-d-side">
      {claims.map((c) => (
        <ClaimRow key={c.slug} k={k} slug={c.slug} tag={c.tag} />
      ))}
    </div>
  );
  return (
    <div>
      {sidesOf(conflicts).map((s) => (
        <div key={s.key} className="ak-d-sides">
          {column(s.left)}
          {column(s.right)}
        </div>
      ))}
    </div>
  );
}

function NativeBrief({ k, item }: { k: Shared; item: Item }) {
  const claim = item.nativeClaim!;
  const isNative = k.native?.isNative ?? true;
  const id = String(claim.aoId ?? claim.id ?? item.key);
  const open = item.nativeOpen !== false;
  const subkind = (claim.subkind ?? "").trim().toLowerCase();
  const typeLabel =
    subkind === "risk" || claim.kind === "risk"
      ? "Risk"
      : subkind === "opportunity"
        ? "Opportunity"
        : "Tension";
  const subjects = claim.subjectIds ?? [];
  const objects = claim.objectIds ?? [];
  const evidence = claim.evidenceIds ?? [];
  const options = claim.optionGroup
    ? (k.native?.items ?? []).filter(
        (it) =>
          (it.kind ?? "").toLowerCase() === "option" &&
          (it.subkind === claim.optionGroup ||
            (k.native?.hypothesisArena?.groups ?? []).some(
              (g) =>
                g.optionGroup === claim.optionGroup &&
                g.options.some((o) => o.id === (it.aoId ?? it.id)),
            )),
      )
    : [];

  const renderTarget = (tid: string) => {
    const rec = k.native?.byId.get(tid);
    if (rec?.ref?.notePath && rec.ref.kind) {
      return (
        <NodeLink key={tid} node={rec.ref as ViewNodeRef} className="ak-prose-link">
          {rec.name || rec.title || rec.headline || tid}
        </NodeLink>
      );
    }
    const mdPath = k.pathOf(tid);
    if (mdPath) {
      return <ClaimLink key={tid} k={k} slug={mdPath} className="ak-prose-link" />;
    }
    return (
      <span key={tid} className="ak-mrow-id">
        {tid}
      </span>
    );
  };

  return (
    <div className="ak-d-brief">
      <header>
        <h2>
          {claim.ref?.notePath && claim.ref.kind ? (
            <NodeLink node={claim.ref as ViewNodeRef} className="link-title">
              {item.title}
            </NodeLink>
          ) : (
            item.title
          )}
        </h2>
        {claim.statement && <p className="ak-d-sub">{claim.statement}</p>}
        <dl className="ak-d-kv">
          <dt>Record</dt>
          <dd className="ak-d-list">
            <span className="ak-mrow-id">{id}</span>
            <Mark
              tone={open ? (item.nativeHighRisk ? "risk" : "warning") : "success"}
              label={`${typeLabel} · ${claim.status || (open ? "open" : "resolved")}`}
            />
            {claim.severity && (
              <span className={item.nativeHighRisk ? "ak-tag ak-tag-risk" : "ak-tag"}>
                {claim.severity}
              </span>
            )}
            {item.altitude && <span className="ak-tag">{item.altitude}</span>}
            {isRestrictedSensitivityValue(claim.sensitivity) && (
              <span className="ak-tag ak-tag-risk">{claim.sensitivity}</span>
            )}
          </dd>
          {claim.provenanceSpeaker && (
            <>
              <dt>Raised by</dt>
              <dd>
                {claim.provenanceSpeaker}
                {claim.provenanceSpeakerRole && (
                  <span className="ak-d-muted"> · {claim.provenanceSpeakerRole}</span>
                )}
              </dd>
            </>
          )}
          {claim.reopeningCondition && (
            <>
              <dt>Revisit / trigger</dt>
              <dd>{claim.reopeningCondition}</dd>
            </>
          )}
          {subjects.length > 0 && (
            <>
              <dt>Affects</dt>
              <dd className="ak-d-list">{subjects.map(renderTarget)}</dd>
            </>
          )}
          {objects.length > 0 && (
            <>
              <dt>Related to</dt>
              <dd className="ak-d-list">{objects.map(renderTarget)}</dd>
            </>
          )}
          {evidence.length > 0 && (
            <>
              <dt>Evidence</dt>
              <dd className="ak-d-list">{evidence.map(renderTarget)}</dd>
            </>
          )}
        </dl>
        {open && (
          <div className="ak-d-btns ak-d-brief-btns">
            <Request
              label="Plan the approach"
              text={agentPrompt(
                isNative,
                `/ao-kb:curate Prepare options and a resolution plan for ${id} ("${item.title}").`,
                `Using the ao-kb skill (references/steer.md), help decide a concrete approach for ${id} ("${item.title}") and recommend the cheapest effective definition strategy. Write nothing until I confirm.`,
              )}
            />
            <Request
              label="Record decided approach"
              text={agentPrompt(
                isNative,
                `/ao-kb:curate Record the resolution of ${id} once I confirm the decided approach.`,
                `Using the ao-kb skill (references/steer.md), once I confirm what we decided for ${id} ("${item.title}"), record a KbClaim(kind: "decision", predicate: "resolves", objects: ["${id}"]) with deciders and reopeningCondition and mark ${id} resolved. Write nothing until I confirm.`,
              )}
            />
          </div>
        )}
      </header>
      {options.length > 0 && (
        <Section title="Competing options" count={options.length}>
          {() => (
            <ul className="ak-d-rows">
              {options.map((opt) => (
                <li key={String(opt.aoId ?? opt.id)}>
                  {renderTarget(String(opt.aoId ?? opt.id))}
                  {opt.status && <span className="ak-d-muted"> · {opt.status}</span>}
                </li>
              ))}
            </ul>
          )}
        </Section>
      )}
    </div>
  );
}

function Brief({ k, item }: { k: Shared; item: Item }) {
  if (item.nativeClaim) return <NativeBrief k={k} item={item} />;
  const { d } = k;
  const claimOf = d.claimOf;
  const { questions, asked, modelQuestions, who } = briefParts(d, item, k.expand);
  const calls = callsFor(
    d.calls,
    asked,
    item.conflicts.map((c) => c.id),
  );
  const openConflicts = item.conflicts.filter((c) => c.open);
  const settled = item.conflicts.length > 0 && !openConflicts.length;
  const inPairs = new Set(item.conflicts.flatMap((c) => c.pair));
  const questionPaths = new Set(questions.map((q) => q.path));
  const also = item.slugs.filter((s) => !inPairs.has(s) && !questionPaths.has(s));
  const gates = uniq([
    ...modelQuestions.flatMap((q) => q.gates),
    ...calls.flatMap((s) => s.touches),
  ]);
  const dependents = item.conflicts.flatMap((c) => c.dependents);
  const claims = item.slugs.map(claimOf);
  const request =
    item.conflicts.length || calls.length || who.length
      ? REQUESTS.prepareAsk({
          title: item.title,
          who,
          conflicts: openConflicts.map((c) => c.id),
          claims,
          calls,
          product: k.product,
        })
      : REQUESTS.tensionBrief({ title: item.title, claims, product: k.product });
  return (
    <div className="ak-d-brief">
      <header>
        <h2>{item.title}</h2>
        {item.tension && item.sub && <p className="ak-d-sub">{item.sub}</p>}
        <dl className="ak-d-kv">
          {!settled && (
            <>
              <dt>Who decides</dt>
              <dd>
                {who.length ? (
                  <>
                    <span className="ak-d-b">{who.join(", ")}</span>{" "}
                    <span className="ak-d-muted">
                      inferred from the question text, not a recorded field
                    </span>
                  </>
                ) : (
                  <span className="ak-d-muted">{NOT_STATED}</span>
                )}
              </dd>
            </>
          )}
          {questions.length > 0 && (
            <>
              <dt>Asked as</dt>
              <dd className="ak-d-list">
                {questions.map((q) => (
                  <ClaimLink key={q.path} k={k} slug={q.path} className="ak-prose-link" />
                ))}
              </dd>
            </>
          )}
          {item.conflicts.map((c) => (
            <Conflicted key={c.id} k={k} c={c} />
          ))}
        </dl>
        {openConflicts
          .filter((c) => c.fields.Rule)
          .map((c) => (
            <p key={c.id} className="ak-d-note">
              <span className="ak-mrow-id">{c.id}</span> Still open because: {c.fields.Rule}.
            </p>
          ))}
        {!settled && (
          <div className="ak-d-btns ak-d-brief-btns">
            <Request
              label={
                item.conflicts.length || calls.length || who.length
                  ? "Prepare the ask"
                  : "Draft a tension brief"
              }
              text={request}
            />
            {openConflicts.length > 0 && (
              <Request
                label="Record the resolution"
                text={REQUESTS.recordResolution(openConflicts, claimOf)}
              />
            )}
          </div>
        )}
      </header>
      {item.conflicts.length > 0 && <Sides k={k} conflicts={item.conflicts} />}
      {also.length > 0 && (
        <div>
          <h3 className="ak-d-h3">
            {item.conflicts.length ? "Also bears on it" : "Claims on this tension"}
          </h3>
          {also.map((s) => (
            <ClaimRow key={s} k={k} slug={s} />
          ))}
        </div>
      )}
      {!settled &&
        (calls.length ? (
          calls.map((s) => (
            <Section
              key={s.id}
              title="Options"
              count={s.options.length}
              caption={
                <>
                  Scope call: <CallButton k={k} call={s} />
                </>
              }
            >
              {() => <Options call={s} />}
            </Section>
          ))
        ) : (
          <p className="ak-empty">
            No options are modelled for this tension yet. A scope call in scope-questions.yaml would
            add them.
          </p>
        ))}
      {!settled && (
        <Section
          title="What rests on it"
          count={dependents.length + gates.length}
          caption="Claims that rest on one side, and model rows that wait for the answer."
          empty={
            dependents.length + gates.length
              ? undefined
              : "Nothing is recorded as waiting on this yet."
          }
        >
          {() => (
            <ul className="ak-d-rows">
              {dependents.map((x) => (
                <li key={`${x.slug}>${x.on}`}>
                  <ClaimLink k={k} slug={x.slug} />{" "}
                  <span className="ak-d-muted">{x.kind === "artifact" ? "cites" : "rests on"}</span>{" "}
                  <ClaimLink k={k} slug={x.on} className="ak-prose-link" />
                </li>
              ))}
              {gates.map((g) => (
                <li key={g}>
                  <Gate k={k} gate={g} />
                </li>
              ))}
            </ul>
          )}
        </Section>
      )}
    </div>
  );
}

/** One conflict entry's facts as rows of the brief's list. */
function Conflicted({ k, c }: { k: Shared; c: Conflict }) {
  return (
    <>
      <dt>Conflict</dt>
      <dd className="ak-d-list">
        <NodeLink node={c.ref as ViewNodeRef} className="ak-mrow-id">
          {c.id}
        </NodeLink>
        <ConflictMark c={c} />
        {c.fields.Detected && <span className="ak-d-muted">detected {day(c.fields.Detected)}</span>}
      </dd>
      {!c.open && c.fields.Winner && (
        <>
          <dt>Stands</dt>
          <dd>
            <ClaimLink k={k} slug={c.fields.Winner} className="ak-prose-link" />
          </dd>
        </>
      )}
      {!c.open && c.fields.Rule && (
        <>
          <dt>Rule</dt>
          <dd>{c.fields.Rule}</dd>
        </>
      )}
      {c.fields.Resolution && (
        <>
          <dt>Resolution</dt>
          <dd>
            <Linked k={k} text={c.fields.Resolution} />
          </dd>
        </>
      )}
    </>
  );
}

export function TensionsTab({ k, items }: { k: Shared; items: { open: Item[]; settled: Item[] } }) {
  const params = useViewParams();
  const selected =
    [...items.open, ...items.settled].find((i) => i.key === params.item) ??
    items.open[0] ??
    items.settled[0];
  const [showSettled, setShowSettled] = useState(false);
  const entry = (i: Item) => (
    <button
      key={i.key}
      type="button"
      className="ak-d-item"
      aria-current={i === selected}
      onClick={() => k.open("tensions", i.key)}
    >
      <span className="ak-d-item-title">{i.title}</span>
      {i.tension && i.sub && <span className="ak-d-sub ak-d-clamp">{i.sub}</span>}
      <span className="ak-d-item-marks">
        {i.nativeClaim ? (
          <>
            <Mark
              tone={i.nativeOpen ? (i.nativeHighRisk ? "risk" : "warning") : "success"}
              label={
                i.nativeClaim.subkind === "risk" || i.nativeClaim.kind === "risk"
                  ? `risk · ${i.nativeClaim.severity || (i.nativeOpen ? "open" : "resolved")}`
                  : i.nativeClaim.subkind === "opportunity"
                    ? `opportunity · ${i.nativeClaim.status || "open"}`
                    : `${i.nativeClaim.severity || "tension"} · ${i.nativeClaim.status || "open"}`
              }
            />
            {i.altitude && <span className="ak-tag">{i.altitude}</span>}
            {isRestrictedSensitivityValue(i.nativeClaim.sensitivity) && (
              <span className="ak-tag ak-tag-risk">{i.nativeClaim.sensitivity}</span>
            )}
          </>
        ) : i.conflicts.length ? (
          i.conflicts.map((c) => (
            <span key={c.id} className="ak-d-list">
              <ConflictMark c={c} />
              <span className="ak-mrow-id">{c.id}</span>
            </span>
          ))
        ) : (
          <Mark tone="neutral" label="tension, no conflict pair" />
        )}
      </span>
    </button>
  );
  if (!selected) return <p className="ak-empty">No tensions or conflicts match this product.</p>;
  return (
    <div className="ak-d-md">
      <nav aria-label="Tensions and conflicts">
        {items.open.map(entry)}
        {!items.open.length && <p className="ak-empty">Nothing is open for this product.</p>}
        {items.settled.length > 0 && (
          <details
            className="ak-d-fold"
            open={showSettled || items.settled.includes(selected)}
            onToggle={(e) => setShowSettled(e.currentTarget.open)}
          >
            <summary>
              Settled conflicts <span className="ak-d-cnt">{items.settled.length}</span>
            </summary>
            {items.settled.map(entry)}
          </details>
        )}
      </nav>
      <Brief key={selected.key} k={k} item={selected} />
    </div>
  );
}
