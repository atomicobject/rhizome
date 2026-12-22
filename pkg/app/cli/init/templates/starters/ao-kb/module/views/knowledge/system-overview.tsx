// System's Overview: what the model waits on, then what it rests on no claim for.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Answer, Empty, graphql, sectionStatus } from "@rhizome/kit";
import {
  SETTLING_FIELDS,
  inProduct,
  openQuestion,
  settledBy,
  settlement,
  slugOf,
  toModelQuestion,
} from "./lib/decisions.ts";
import { refKey } from "./lib/knowledge.ts";
import type { Declaring, Ref } from "./lib/knowledge.ts";
import { plural } from "./lib/labels.ts";
import { HORIZONS, incompleteModelRoots, inWords, readKinds, unsupported } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { PageLink } from "./leaves.tsx";
import { kindBands } from "./model-list.tsx";
import { ModelLedger } from "./model-rows.tsx";
import { incompleteNote } from "./site/data.tsx";

type Gating = {
  slug: string;
  ref: Ref;
  gates: string[];
  products: string[];
  headline?: string;
  /** Still waiting on an answer; a model question with no claim note is open. */
  open: boolean;
};
/** The model's open questions with the records each holds up (`gates`), read the way Decisions
 * does, and each question claim's wording; `null` when the KB declares no question kind. */
async function readGating() {
  const [model, claims] = await Promise.all([
    readKinds<Parameters<typeof toModelQuestion>[0] & { ref: Ref }>(
      ["question"],
      "title content ref { notePath fragment typeName kind nodeId structuralFingerprint: structural }",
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
  const rows = questions.map((raw): Gating => {
    const q = toModelQuestion(raw);
    const claim = claimOf.get(q.slug);
    return {
      slug: q.slug,
      ref: raw.ref,
      gates: q.gates,
      products: q.products,
      // Its own words where the model has them; without any, its title is only the claim it asks about.
      headline: raw.title === q.slug ? claim?.headline || claim?.title : raw.title,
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

export function OverviewTab({
  rows,
  all,
  product,
  includeUntagged,
  tools,
  partial,
  foot,
}: {
  rows: ModelRow[];
  all: ModelRow[];
  product: string;
  includeUntagged: boolean;
  tools: ReactNode;
  partial?: string;
  foot?: ReactNode;
}) {
  const gating = useQuery({ queryKey: ["ao-kb", "system-gating"], queryFn: readGating });
  const rowOf = new Map(all.map((r) => [refKey(r.ref), r]));
  const waiting = (gating.data?.rows ?? [])
    .filter((q) => q.open && q.gates.length && inProduct(q.products, product, includeUntagged))
    .sort((a, b) => b.gates.length - a.gates.length || a.slug.localeCompare(b.slug));
  const held = new Set(waiting.flatMap((q) => q.gates)).size;
  const bare = rows.filter(unsupported);
  // The questions are read on their own, so what they cannot say is left unsaid.
  const known = gating.isSuccess && !gating.data?.incomplete.length;
  const whole = known && !partial;
  const notes = [
    partial,
    gating.error && `The open questions could not be read: ${gating.error.message}`,
    gating.data && incompleteNote(gating.data),
  ].filter(Boolean);
  const uncited = bare.length
    ? `${plural(bare.length, "record")} that could cite a claim ${bare.length === 1 ? "cites" : "cite"} none.`
    : !partial && "Every record that can cite a claim cites at least one.";
  const due = HORIZONS.flatMap((h) => {
    const n = rows.filter((r) => r.horizon === h).length;
    return n ? `${n} for ${h}` : [];
  });
  const gates = new Map(waiting.map((q) => [refKey(q.ref), q.gates.length]));
  return (
    <ModelLedger
      label="What the model waits on"
      last={waiting.length ? { label: "Holds up", of: (r) => gates.get(refKey(r.ref)) } : undefined}
      status={gating.isPending ? sectionStatus(gating) : { status: "ready" }}
      partial={notes.join(" ") || undefined}
      onRetry={gating.error ? () => void gating.refetch() : undefined}
      bands={[
        {
          id: "waiting",
          title: "Questions holding up the model",
          rows: waiting.map((q): ModelRow => {
            const row = rowOf.get(refKey(q.ref));
            return {
              kind: "question",
              title: q.slug,
              products: q.products,
              nested: false,
              ...row,
              ref: q.ref,
              headline:
                q.headline ??
                (row?.headline && row.headline !== inWords(row.title)
                  ? row.headline
                  : `Question ${q.slug}`),
              facts: [],
              summary: undefined,
              claims: null,
            };
          }),
        },
        ...kindBands(bare).map((b) => ({ ...b, under: "Records that cite no claim" })),
      ]}
      answer={
        <>
          {known && (
            <Answer
              verdict={
                waiting.length
                  ? `${plural(waiting.length, "open question")} ${waiting.length === 1 ? "holds" : "hold"} up ${plural(held, "record")}.`
                  : "No open question holds up a model record."
              }
              action={
                waiting.length > 0 && (
                  <PageLink
                    view="ao-kb.decisions"
                    params={{ tab: "questions", ...(product ? { product } : {}) }}
                  >
                    See them in Decisions
                  </PageLink>
                )
              }
            >
              {uncited}
            </Answer>
          )}
          {!known && !gating.isPending && uncited && <Answer verdict={uncited} />}
          {tools}
        </>
      }
      foot={
        <span>
          {due.length > 0 && <>Placed in time: {due.join(", ")}. </>}
          {foot}
        </span>
      }
    >
      <Empty title={whole ? "Nothing holds the model up" : "Nothing found in what was read"}>
        {whole
          ? "Every record that can cite a claim cites at least one, and no open question gates a record."
          : "Not every question and record was read, so something may still hold the model up."}
      </Empty>
    </ModelLedger>
  );
}
