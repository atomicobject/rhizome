// Definition & delivery's Readiness tab: what each phase needs before the project moves on, the
// phase it is in first, and how well the claims behind each phase are established.
import { Fragment, useState } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Leaf,
  Ledger,
  Mark,
  Row,
  Section,
  useLedgerSelection,
} from "@rhizome/kit";
import { ListChecks } from "lucide-react";
import { inProduct } from "./lib/decisions.ts";
import { CONFIDENCES, REQUESTS, coverage, day, phaseLabel, phaseSlug } from "./lib/delivery.ts";
import type { Phase, Tracked } from "./lib/delivery.ts";
import { plural, sentence } from "./lib/labels.ts";
import type { Data, K } from "./delivery-parts.tsx";
import { DateValue } from "./parts.tsx";
import { Tools } from "./sheet.tsx";

const MET = /^(met|locked|validated)/i;
const isMet = (t?: Tracked) => MET.test(t?.status ?? "");
const PARTLY = /^(partial|in progress|started)/i;

/** The current phase from phase-state.md, and its exit criteria met out of those phases.md lists. */
export function standing(d: Data) {
  const current = d.state?.phase ? phaseSlug(d.state.phase) : undefined;
  const now = d.phases.find((p) => p.slug === current);
  const met = now ? now.locks.filter((l) => isMet(d.tracked.get(l.slug))).length : 0;
  return { current, now, met };
}

/** What one phase needs: its criteria, or the sentences it closes with when it lists none. */
const needsOf = (p: Phase) =>
  p.locks.length
    ? p.locks.map((c) => ({
        id: `${p.slug}:${c.slug}`,
        title: c.description,
        slug: c.slug,
        needs: c.needs,
      }))
    : p.exit.map((title, i) => ({ id: `${p.slug}:exit:${i}`, title, slug: "", needs: "" }));

const TrackedMark = ({ t }: { t?: Tracked }) => (
  <Mark
    kind="commitment"
    fill={isMet(t) ? "done" : PARTLY.test(t?.status ?? "") ? "half" : "ring"}
    label={t ? sentence(t.status) || "Tracked" : "Not tracked"}
  />
);

export function ReadinessTab({ k }: { k: K }) {
  const { d, product } = k;
  const { current, now, met } = standing(d);
  const next = now && d.phases[d.phases.indexOf(now) + 1];
  // The phase the project is in is open; the others are what it has done and what comes after.
  const [toggled, setToggled] = useState<Record<string, boolean>>({});
  const openOf = (p: Phase) => toggled[p.slug] ?? (p === now || (!now && p === d.phases[0]));
  const selection = useLedgerSelection({
    ids: d.phases.filter(openOf).flatMap((p) => needsOf(p).map((c) => c.id)),
    param: "item",
  });
  const phase = d.phases.find((p) => needsOf(p).some((c) => c.id === selection.selected));
  const selected = phase && needsOf(phase).find((c) => c.id === selection.selected);
  const untracked = now ? now.locks.filter((l) => !d.tracked.has(l.slug)).length : 0;
  const exit = d.state?.exit;
  const differs = now && exit && (exit.met !== met || exit.of !== now.locks.length);
  const check = now && (
    <Ask
      text={REQUESTS.readiness(now.slug, next?.slug, product)}
      label="Check readiness"
      icon={<ListChecks />}
      shortcut={null}
      end={false}
    />
  );
  return (
    <Ledger
      label="Exit criteria"
      what="the exit criteria"
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Exit criterion" },
        { label: "Needs at least", width: "120px", narrow: "hide" },
        { label: "State", width: "116px" },
      ]}
      answer={
        <>
          <Answer
            mark={
              now && (
                <Mark
                  kind="commitment"
                  fill={met === now.locks.length ? "done" : met ? "half" : "ring"}
                  label={phaseLabel(now.slug)}
                />
              )
            }
            verdict={
              now
                ? now.locks.length
                  ? `${met} of ${now.locks.length} ${phaseLabel(now.slug)} exit ${now.locks.length === 1 ? "criterion is" : "criteria are"} met.`
                  : `The project is in ${phaseLabel(now.slug)}, which lists no exit criteria.`
                : current
                  ? `The project is in ${phaseLabel(current)}.`
                  : "The knowledge base does not say which phase the project is in."
            }
            after={
              [
                untracked > 0 &&
                  untracked === now?.locks.length &&
                  "No claim is linked to any of them yet.",
                untracked > 0 &&
                  untracked !== now?.locks.length &&
                  `${untracked} ${untracked === 1 ? "is" : "are"} not tracked yet.`,
                differs && `phase-state.md says ${exit.met} of ${exit.of}.`,
              ]
                .filter(Boolean)
                .join(" ") || undefined
            }
            action={check}
          >
            <PhaseStrip k={k} current={current} />
          </Answer>
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      foot={
        d.state && (
          <span>
            {d.state.entered && (
              <>
                In this phase since <DateValue value={d.state.entered} />.{" "}
              </>
            )}
            {d.state.iterations &&
              `${plural(Number(d.state.iterations) || 0, "iteration")} completed. `}
            {d.state.lastIngestion && (
              <>
                Sources were last added{" "}
                <DateValue value={day(d.state.lastIngestion) ?? d.state.lastIngestion} />.
              </>
            )}
          </span>
        )
      }
      leaf={
        selected &&
        phase && (
          <Leaf
            key={selected.id}
            kind={
              <>
                <TrackedMark t={d.tracked.get(selected.slug)} /> Exit criterion
                {selected.slug && <code className="ak-key">{selected.slug}</code>}
              </>
            }
            aside={phaseLabel(phase.slug)}
            title={selected.title}
            sentence
            facts={criterionFacts(selected, d.tracked.get(selected.slug))}
            actions={
              <Ask
                text={REQUESTS.readiness(
                  phase.slug,
                  d.phases[d.phases.indexOf(phase) + 1]?.slug,
                  product,
                )}
                label="Check readiness"
              />
            }
          >
            {phase.question && (
              <Section title={`What ${phaseLabel(phase.slug)} asks`}>
                <p>{phase.question}</p>
              </Section>
            )}
            {phase.exit.length > 0 && phase.locks.length > 0 && (
              <Section title={phase.exitTitle || "Moves on when"}>
                <ul>
                  {phase.exit.map((line) => (
                    <li key={line}>{line}</li>
                  ))}
                </ul>
              </Section>
            )}
          </Leaf>
        )
      }
    >
      {d.phases.map((p) => {
        const open = openOf(p);
        const needs = needsOf(p);
        const done = p.locks.filter((l) => isMet(d.tracked.get(l.slug))).length;
        return (
          <Fragment key={p.slug}>
            <Band
              title={phaseLabel(p.slug)}
              count={p.locks.length ? `${done} of ${p.locks.length}` : needs.length}
              note={p === now ? "the phase the project is in" : undefined}
              open={open}
              onToggle={() => setToggled({ ...toggled, [p.slug]: !open })}
            />
            {open &&
              needs.map((c) => {
                const t = d.tracked.get(c.slug);
                return (
                  <Row key={c.id} id={c.id} mark={<TrackedMark t={t} />} title={c.title} wrap>
                    {sentence(c.needs)}
                    {c.slug && (t ? sentence(t.status) || "Tracked" : "Not tracked")}
                  </Row>
                );
              })}
          </Fragment>
        );
      })}
      {!d.phases.length && (
        <Empty title="No phases are recorded">
          The exit criteria of each phase show here once .kb/config/phases.md lists them.
        </Empty>
      )}
    </Ledger>
  );
}

const criterionFacts = (c: { needs: string; slug: string }, t?: Tracked) => [
  { label: "Needs at least", value: sentence(c.needs) },
  {
    label: "State",
    value: c.slug && (t ? sentence(t.status) || "Tracked" : "Not tracked in phase-detail.md"),
  },
  { label: "Confidence", value: sentence(t?.confidence) },
  { label: "Sources", value: t?.sources },
];

/** The claims that bear on each phase, split by how well each is established. */
function PhaseStrip({ k, current }: { k: K; current?: string }) {
  const rows = coverage(
    k.d.claims.filter((c) => inProduct(c.products, k.product)),
    k.d.phases.map((p) => p.slug),
  );
  const max = Math.max(...rows.map((r) => r.total), 1);
  if (!rows.some((r) => r.total)) return null;
  return (
    <figure className="ak-phases">
      <figcaption>
        Claims behind each phase
        {CONFIDENCES.map((c) => (
          <span key={c}>
            <i data-confidence={c} /> {c === "hypothesis" ? "Hypothesis" : sentence(c)}
          </span>
        ))}
      </figcaption>
      <ol>
        {rows.map((r) => (
          <li key={r.phase} data-current={r.phase === current || undefined}>
            <b>{phaseLabel(r.phase)}</b>
            <span
              role="img"
              aria-label={CONFIDENCES.map((c) => `${r.by[c]} ${c}`).join(", ")}
              title={CONFIDENCES.map((c) => `${r.by[c]} ${c}`).join(", ")}
            >
              <span style={{ width: `${(r.total / max) * 100}%` }}>
                {CONFIDENCES.filter((c) => r.by[c]).map((c) => (
                  <i key={c} data-confidence={c} style={{ flexGrow: r.by[c] }} />
                ))}
              </span>
            </span>
            <span>
              {r.total
                ? `${r.total}, ${Math.round((r.by.validated / r.total) * 100)}% validated`
                : "No claims"}
            </span>
          </li>
        ))}
      </ol>
    </figure>
  );
}
