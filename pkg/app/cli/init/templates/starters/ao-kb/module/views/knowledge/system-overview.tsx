import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { BarList, MoreToggle, NodeLink, NoteLink, Section, graphql, sectionStatus } from "@rhizome/kit";
import { HORIZONS, kindLabel, incompleteModelRoots, readKinds, unsupported } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { Incomplete, ListLink, plural } from "./site/data.tsx";
import { SETTLING_FIELDS, inProduct, openQuestion, settledBy, settlement, slugOf, toModelQuestion } from "./lib/decisions.ts";
import type { Declaring } from "./lib/knowledge.ts";
import { ModelRef, modelRows } from "./delivery-parts.tsx";

// ---- Overview: what the model waits on, and what it rests on.
type Gating = {
  slug: string;
  gates: string[];
  products: string[];
  headline?: string;
  path?: string;
  /** Still waiting on an answer; a model question with no claim note is open. */
  open: boolean;
};
/** The model's open questions with the rows each holds up (`gates`), read the way Decisions does,
 * and each question claim's wording; `null` when the KB declares no question kind. */
async function readGating() {
  const [model, claims] = await Promise.all([
    readKinds<Parameters<typeof toModelQuestion>[0]>(
      ["question"],
      "title content ref { notePath fragment typeName }",
    ),
    // Every claim, not only the questions: the answers that settle a question are not questions.
    graphql<{
      assertion: ({
        path: string;
        headline?: string | null;
        title: string;
        kind?: string | null;
        status?: string | null;
      } & Declaring)[];
    }>(`
      {
        assertion(first: 5000) {
          path
          title
          headline
          kind
          status
          ${SETTLING_FIELDS}
        }
      }
    `),
  ]);
  const questions = model.rows.question;
  if (!questions) return null;
  const incomplete = [...model.incomplete, ...incompleteModelRoots(claims)];
  if (incomplete.length) return { rows: [] as Gating[], incomplete };
  const settled = settledBy(claims.assertion);
  const claimOf = new Map(
    claims.assertion.filter((c) => c.kind === "question").map((c) => [slugOf(c.path), c]),
  );
  const rows = questions.map(toModelQuestion).map((q): Gating => {
    const claim = claimOf.get(q.slug);
    return {
      slug: q.slug,
      gates: q.gates,
      products: q.products,
      headline: claim?.headline || claim?.title,
      path: claim?.path,
      open:
        !claim ||
        openQuestion({
          kind: claim.kind ?? "",
          status: claim.status ?? undefined,
          ...settlement(settled, claim.path),
        }),
    };
  });
  return { rows, incomplete };
}

const TOP = 8;
export function OverviewTab({
  rows,
  all,
  product,
  includeUntagged,
}: {
  rows: ModelRow[];
  all: ModelRow[];
  product: string;
  includeUntagged: boolean;
}) {
  const gating = useQuery({ queryKey: ["ao-kb", "system-gating"], queryFn: readGating });
  const [more, setMore] = useState(false);
  const rowOf = useMemo(() => modelRows(all), [all]);
  const waiting = (gating.data?.rows ?? [])
    .filter((q) => q.open && q.gates.length && inProduct(q.products, product, includeUntagged))
    .sort((a, b) => b.gates.length - a.gates.length || a.slug.localeCompare(b.slug));
  const held = new Set(waiting.flatMap((q) => q.gates)).size;
  const bare = rows.filter(unsupported);
  const kinds = [...new Set(bare.map((r) => r.kind))].sort();
  const byHorizon = HORIZONS.map((h) => ({ h, n: rows.filter((r) => r.horizon === h).length }));
  return (
    <>
      {gating.data && <Incomplete site={gating.data} />}
      {gating.data !== null && !gating.data?.incomplete.length && (
        <Section
          title="Questions holding up the most of the model"
          count={gating.data ? waiting.length : undefined}
          status={sectionStatus(gating)}
          what="open questions"
          caption={
            waiting.length ? (
              <>
                Open questions whose gates name model records: {plural(held, "record")} wait on an
                answer.{" "}
                <ListLink
                  view="ao-kb.decisions"
                  params={{ tab: "questions", ...(product ? { product } : {}) }}
                >
                  Open them in Decisions
                </ListLink>
              </>
            ) : undefined
          }
          empty={waiting.length ? undefined : "No open question holds up a model record."}
        >
          {() => (
            <>
              <ul className="ak-mlist">
                {waiting.slice(0, more ? undefined : TOP).map((q) => (
                  <li key={q.slug} className="ak-mrow">
                    <div className="ak-mrow-head">
                      {q.path ? (
                        <NoteLink path={q.path}>{q.headline}</NoteLink>
                      ) : (
                        <code className="ak-mrow-id">{q.slug}</code>
                      )}
                      <span className="ak-mrow-tags">
                        <span className="ak-tag">holds up {q.gates.length}</span>
                      </span>
                    </div>
                    <p className="ak-mrow-facts sm-gates">
                      {q.gates.slice(0, 4).map((g) => (
                        <ModelRef key={g} rowOf={rowOf} name={g} max={44} />
                      ))}
                      {q.gates.length > 4 && (
                        <span className="ak-mrow-label">and {q.gates.length - 4} more</span>
                      )}
                    </p>
                  </li>
                ))}
              </ul>
              <MoreToggle
                hidden={Math.max(0, waiting.length - TOP)}
                open={more}
                onToggle={() => setMore((v) => !v)}
              />
            </>
          )}
        </Section>
      )}
      {byHorizon.some((x) => x.n) && (
        <Section
          title="By horizon"
          caption="Records tagged now, near or later. Untagged records are left out."
        >
          {() => (
            <BarList
              label="Model records by horizon"
              items={byHorizon.map(({ h, n }, i) => ({ label: h, value: n, series: i + 1 }))}
            />
          )}
        </Section>
      )}
      <Section
        title="Records with no supporting claims"
        count={bare.length}
        caption="Records of kinds that cite claims whose supported_by names none. Left out: kinds with no supported_by field, and records written inside another record, such as a collection's events, which rest on their parent's claims."
        empty={bare.length ? undefined : "Every record that can cite a claim cites at least one."}
      >
        {() => (
          <>
            {kinds.map((kind) => (
              <div key={kind}>
                <h3 className="ak-subhead">{kindLabel(kind)}</h3>
                <ul className="sm-chips">
                  {bare
                    .filter((r) => r.kind === kind)
                    .map((r) => (
                      <li key={`${r.ref.notePath}#${r.ref.fragment}`}>
                        <NodeLink node={r.ref} className="link-title">
                          {r.headline ?? r.title}
                        </NodeLink>
                      </li>
                    ))}
                </ul>
              </div>
            ))}
          </>
        )}
      </Section>
    </>
  );
}
