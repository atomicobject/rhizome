// What the Overview says first: how much the scope holds, and what is wrong.
import { Answer, openIssues, useValidationSummaries, validationScopeKey } from "@rhizome/kit";

import { lower, plural } from "./briefing-parts.tsx";
import { fmt } from "./overview-parts.tsx";
import type { ScopeModel, TypeNode } from "./scope.ts";
import type { useScopeModel } from "./scope-load.ts";

const GLOBAL = [{ kind: "global" as const }];

/** "and none has a problem.", or how many there are, or that nobody knows. */
function Problems({
  count,
  failed = false,
  only,
}: {
  count: number | undefined;
  failed?: boolean;
  /** The one type that has them all, whose problems open alone. */
  only?: TypeNode;
}) {
  if (failed) return <>and their problems could not be read.</>;

  if (count === undefined) return null;

  if (count === 0) return <>and none has a problem.</>;

  return (
    <>
      with{" "}
      <button
        type="button"
        className="rz-text-button"
        onClick={() => openIssues(only && { kind: "type", key: only.id })}
      >
        {fmt(count)} {plural(count, "problem", "problems")}
      </button>
      .
    </>
  );
}

/** On a narrow page the leaf, and the map in it, is over the list instead of beside it. */
const openMap = (onMap: (() => void) | null) =>
  onMap && (
    <p className="ov-open-map">
      <button type="button" className="rz-text-button" onClick={onMap}>
        Open the map
      </button>
    </p>
  );

export function WorkspaceAnswer({
  facts,
  onMap,
}: {
  facts: NonNullable<ReturnType<typeof useScopeModel>["facts"]>;
  onMap: (() => void) | null;
}) {
  const validation = useValidationSummaries(GLOBAL);
  const issues = validation.summaries.get(validationScopeKey(GLOBAL[0]))?.issueCount;
  const { totalNotes: total, typedNotes: typed, ambiguousNotes: ambiguous } = facts;
  const known = issues !== undefined || validation.error !== null;
  const end = known ? "," : ".";

  if (total === 0) return null;

  return (
    <Answer
      verdict={
        typed === 0
          ? `None of the ${fmt(total)} notes has a type yet${end}`
          : typed === total
            ? `All ${fmt(total)} notes have a type${end}`
            : `${fmt(typed)} of ${fmt(total)} notes have a type${end}`
      }
      after={
        <>
          {ambiguous > 0 && (
            <p className="ov-after">
              {fmt(ambiguous)} more {plural(ambiguous, "matches", "match")} two types and{" "}
              {plural(ambiguous, "counts", "count")} as neither.{" "}
              <button type="button" className="rz-text-button" onClick={() => openIssues()}>
                Show {plural(ambiguous, "it", "them")}
              </button>
            </p>
          )}
          {openMap(onMap)}
        </>
      }
    >
      <Problems count={issues} failed={validation.error !== null} />
    </Answer>
  );
}

export function GroupAnswer({ model, onMap }: { model: ScopeModel; onMap: (() => void) | null }) {
  const { count, issueCount } = model.totals;
  const held = [...model.types.values()].filter((node) => node.count > 0);
  const troubled = held.filter((node) => node.issueCount > 0);

  if (count === 0)
    return <Answer verdict="Nothing here yet.">No note has one of these types.</Answer>;

  return (
    <Answer
      verdict={
        held.length === 1
          ? `${fmt(count)} ${lower(count === 1 ? held[0].one : held[0].label)},`
          : `${fmt(count)} notes of ${held.length} types,`
      }
      after={openMap(onMap)}
    >
      <Problems count={issueCount} only={troubled.length === 1 ? troubled[0] : undefined} />
    </Answer>
  );
}
