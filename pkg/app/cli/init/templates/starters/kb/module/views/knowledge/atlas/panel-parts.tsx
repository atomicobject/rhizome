// Pieces the Atlas field guide's panels share (panel.tsx, nbhd-panel.tsx): picks, blocks, the
// ground bar, quarters by kind, and findings with their failing citations in place.
import type { ReactNode } from "react";
import { NoteLink } from "@rhizome/kit";
import { claimCite, findingCite, type CiteProps } from "../lib/cite.ts";
import type { Counts, FindingVM } from "../vault/model.ts";
import { ground, quarters, type Quarter } from "./lens.ts";

const PROBLEM: Record<NonNullable<FindingVM["citations"][number]["problem"]>, string> = {
  missing: "cites a claim that no longer exists",
  "not-member": "cites a claim outside this",
  superseded: "cites a superseded claim",
  withdrawn: "cites a withdrawn claim",
  edited: "cites an edited claim",
  restricted: "cites a restricted claim",
};

export const n0 = (v: number) => v.toLocaleString("en-US");

export function Pick({
  onClick,
  children,
  note,
  cite,
}: {
  onClick: () => void;
  children: ReactNode;
  note?: ReactNode;
  cite?: CiteProps;
}) {
  return (
    <li {...cite}>
      <button type="button" className="atlas-pick" onClick={onClick}>
        {children}
      </button>
      {note && <span className="atlas-meta"> {note}</span>}
    </li>
  );
}

export function Block({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="atlas-block">
      <h3>{title}</h3>
      {children}
    </section>
  );
}

/** Ground conditions: the confidence mix as solid, soft and marsh ground, named as the key
 * names them. */
export function GroundBar({ byConfidence }: { byConfidence: Counts }) {
  const g = ground(byConfidence);

  if (!g.n) return null;
  const pc = (v: number) => Math.round((100 * v) / g.n);

  return (
    <Block title="Ground conditions">
      <div className="atlas-groundbar" aria-hidden="true" style={{ pointerEvents: "none" }}>
        <i className="g-v" style={{ width: `${pc(g.validated)}%` }} />
        <i className="g-h" style={{ width: `${pc(g.hypothesis)}%` }} />
        <i className="g-g" style={{ width: `${pc(g.guess)}%` }} />
      </div>
      <p className="atlas-meta">
        Solid <b>{pc(g.validated)}%</b> validated · Soft <b>{pc(g.hypothesis)}%</b> hypotheses ·
        Marsh <b>{pc(g.guess)}%</b> guesses
        {g.other ? ` · ${n0(g.other)} with other or no confidence` : ""}
      </p>
    </Block>
  );
}

export function Kinds({
  byKind,
  note,
  title = "Quarters",
  citeQuarter,
}: {
  byKind: Counts;
  note?: string;
  title?: string;
  citeQuarter?: (q: Quarter) => CiteProps | undefined;
}) {
  const qs = quarters(byKind);

  if (!qs.length) return null;

  return (
    <Block title={title}>
      {note && <p className="atlas-meta">{note}</p>}
      <dl className="atlas-kinds">
        {qs.map((q) => (
          <div key={q.id} title={q.kinds.join(", ")} {...(citeQuarter?.(q) ?? {})}>
            <dt>{q.label}</dt>
            <dd>{n0(q.count)}</dd>
          </div>
        ))}
      </dl>
    </Block>
  );
}

/** Findings with their citations by title; `place` names what a non-member citation falls
 * outside of. A withheld finding shows its notice, never its prose. */
export function Findings({
  findings,
  place = "area",
  areaId,
  citeFinding,
}: {
  findings: (FindingVM & { withheld?: boolean })[];
  place?: string;
  areaId?: string;
  citeFinding?: (f: FindingVM & { withheld?: boolean }, index: number) => CiteProps | undefined;
}) {
  if (!findings.length) return null;

  return (
    <Block title="Findings">
      <ol className="atlas-findings">
        {findings.map((f, i) => {
          const failing = Boolean(f.problem) || f.citations.some((c) => c.problem);
          const cite = citeFinding
            ? citeFinding(f, i)
            : areaId
              ? findingCite(areaId, f, i)
              : undefined;

          return (
            <li key={i} data-failing={failing || undefined} {...cite}>
              {/* Its citations follow by title, so the inline links would only repeat them. */}
              <p className={f.withheld ? "atlas-withheld" : undefined}>
                {f.text
                  .replace(/\s*\(\s*\[\[[^[\]\n]+\]\](?:\s*[,;]\s*\[\[[^[\]\n]+\]\])*\s*\)/g, "")
                  .replace(/\s*\[\[[^[\]\n]+\]\]/g, "")}
              </p>
              <p className="atlas-cites">
                {f.problem === "uncited" && <span className="atlas-problem">no citations</span>}
                {f.citations.map((c) => {
                  const redacted = f.withheld && c.problem === "restricted";

                  return (
                    <span
                      key={c.path}
                      className="atlas-cite"
                      {...(!redacted ? claimCite(c, { citationProblem: c.problem }) : {})}
                    >
                      {redacted ? (
                        c.title
                      ) : (
                        <NoteLink path={c.path} className="link-title">
                          {c.title}
                        </NoteLink>
                      )}
                      {c.problem && (
                        <span className="atlas-problem">
                          {" "}
                          {PROBLEM[c.problem]}
                          {c.problem === "not-member" ? ` ${place}` : ""}
                        </span>
                      )}
                    </span>
                  );
                })}
              </p>
            </li>
          );
        })}
      </ol>
    </Block>
  );
}
