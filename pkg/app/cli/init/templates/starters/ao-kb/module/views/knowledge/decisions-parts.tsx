// The pieces every Decisions tab shares: what a tab knows, and the small marks, links and rows
// it draws claims, gates and scope calls with.
import type { ReactNode } from "react";
import { StatusMark } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import type { ModelRow } from "./lib/lenses.ts";
import type { Claim, Conflict, ScopeCall } from "./lib/decisions.ts";
import type { NativeModelSnapshotResult } from "./lib/modeling.ts";
import { RecordTitle } from "./site/data.tsx";
import { ModelRef } from "./delivery-parts.tsx";
import type { Data } from "./decisions.tsx";

export const LOG = "decisions.md";
export const NOT_STATED = "Not stated";
export const uniq = <T,>(xs: T[]) => [...new Set(xs)];

/** What every tab shares: the data, the product filter, and how names resolve to records. */
export type Shared = {
  site: Site;
  d: Data;
  product: string;
  rowOf: Map<string, ModelRow>;
  /** A wikilink target or file stem to the record's path. */
  pathOf: (target: string) => string | undefined;
  expand: (name: string) => string;
  open: (tab: string, item?: string) => void;
  native?: NativeModelSnapshotResult;
};

// ---- Small pieces
type Tone = "neutral" | "progress" | "success" | "warning" | "risk" | "muted";
export const Mark = ({ tone, label }: { tone: Tone; label: string }) => (
  <StatusMark value={label} values={[{ name: label, label, tone }]} />
);
const CONFIDENCE = [
  { name: "validated", label: "validated", tone: "success" },
  { name: "hypothesis", label: "hypothesis", tone: "progress" },
  { name: "guess", label: "guess", tone: "warning" },
];
export const Confidence = ({ value }: { value: string }) =>
  value ? <StatusMark value={value} values={CONFIDENCE} /> : <span>confidence not recorded</span>;

const SETTLED: Record<string, string> = {
  "auto-superseded": "settled by rule",
  "resolved-team": "settled by the team",
  "closed-edge-removed": "closed, not a conflict",
};
export const ConflictMark = ({ c }: { c: Conflict }) =>
  c.open ? (
    <Mark
      tone={c.blocking ? "risk" : "warning"}
      label={c.blocking ? "open, blocking" : "open, sideline"}
    />
  ) : (
    <Mark
      tone={c.state === "closed-edge-removed" ? "muted" : "success"}
      label={SETTLED[c.state] ?? c.state.replace(/-/g, " ")}
    />
  );

const ATTESTATION: Record<string, string> = { direct: "stated directly" };
export const day = (date?: string) => {
  const d = date && new Date(`${date.slice(0, 10)}T00:00:00`);
  if (!d || Number.isNaN(d.getTime())) return date ?? "";
  return d.toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    ...(d.getFullYear() === new Date().getFullYear() ? {} : { year: "numeric" }),
  });
};

/** Text with its `[[target|label]]` links opened as the records they name. */
export function Linked({ k, text }: { k: Shared; text: string }) {
  const parts: ReactNode[] = [];
  let at = 0;
  for (const m of text.matchAll(/\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|([^\]]+))?\]\]/g)) {
    parts.push(text.slice(at, m.index));
    const path = k.pathOf(m[1].trim());
    parts.push(
      path ? (
        <RecordTitle key={m.index} site={k.site} path={path} className="ak-prose-link">
          {m[2]}
        </RecordTitle>
      ) : (
        <span key={m.index}>{m[2] ?? m[1]}</span>
      ),
    );
    at = m.index! + m[0].length;
  }
  parts.push(text.slice(at));
  return <>{parts}</>;
}

export const ClaimLink = ({
  k,
  slug,
  className,
}: {
  k: Shared;
  slug: string;
  className?: string;
}) => {
  const path = k.d.claimOf(slug)?.path ?? k.pathOf(slug);
  return path ? (
    <RecordTitle site={k.site} path={path} className={className} />
  ) : (
    <span className="ak-mrow-id">{slug}</span>
  );
};

/** Who said a claim: the named speaker with their side, else the side alone. */
const saidBy = (c: Claim) =>
  c.speaker
    ? `${c.speaker}${c.role ? ` (${c.role})` : ""}`
    : c.role
      ? `${c.role}, no speaker named`
      : "speaker not recorded";

/** A claim with who said it, when, how sure the KB is, and its source. */
export function ClaimRow({ k, slug, tag }: { k: Shared; slug: string; tag?: string }) {
  const claim = k.d.claimOf(slug);
  if (!claim) return <div className="ak-d-claim ak-mrow-id">{slug}</div>;
  const source = claim.source && k.pathOf(claim.source);
  return (
    <div className="ak-d-claim">
      <RecordTitle site={k.site} path={claim.path} />
      <div className="ak-d-claim-meta">
        <Confidence value={claim.confidence} />
        {claim.kind && <span>{claim.kind}</span>}
        {claim.attestation && <span>{ATTESTATION[claim.attestation] ?? claim.attestation}</span>}
        <span>{[saidBy(claim), day(claim.date)].filter(Boolean).join(", ")}</span>
        {tag && <span className="ak-mrow-id">{tag}</span>}
      </div>
      {claim.source && (
        <span className="ak-d-src">
          From{" "}
          {source ? (
            <RecordTitle site={k.site} path={source} className="ak-prose-link" />
          ) : (
            <span className="ak-mrow-id">{claim.source}</span>
          )}
        </span>
      )}
    </div>
  );
}

/** A model row a question or scope call names as `kind:id`, linked when the model has it. */
export const Gate = ({ k, gate }: { k: Shared; gate: string }) => (
  <ModelRef rowOf={k.rowOf} name={gate} max={72} />
);
export function Gates({ k, gates, max = 4 }: { k: Shared; gates: string[]; max?: number }) {
  if (!gates.length) return <span className="ak-d-muted">Nothing in the model</span>;
  return (
    <span className="ak-d-gates">
      {gates.slice(0, max).map((g) => (
        <Gate key={g} k={k} gate={g} />
      ))}
      {gates.length > max && <span className="ak-d-muted">and {gates.length - max} more</span>}
    </span>
  );
}

export function Options({ call }: { call: ScopeCall }) {
  return (
    <ol className="ak-d-opts">
      {call.options.map((o) => (
        <li key={o.id}>
          <span>
            {o.t} <span className="ak-mrow-id">{o.id}</span>
          </span>
          {o.id === call.suggest && <span className="ak-tag">the model suggests</span>}
        </li>
      ))}
    </ol>
  );
}
/** A scope call by its question, opened on the Scope calls tab. */
export const CallButton = ({ k, call, clamp }: { k: Shared; call: ScopeCall; clamp?: boolean }) => (
  <button
    type="button"
    className="ak-d-linkbtn"
    title={clamp ? call.q : undefined}
    onClick={() => k.open("scope", call.id)}
  >
    {clamp ? <span className="ak-d-clamp">{call.q}</span> : call.q}
  </button>
);
export const CallMark = ({ call }: { call: ScopeCall }) =>
  call.decision ? (
    <Mark tone="success" label={`decided: ${call.decision}`} />
  ) : call.contested || call.conflicts.length ? (
    <Mark
      tone="risk"
      label={[call.contested ? "contested" : "open conflict", ...call.conflicts].join(" · ")}
    />
  ) : (
    <Mark tone="neutral" label="open" />
  );
