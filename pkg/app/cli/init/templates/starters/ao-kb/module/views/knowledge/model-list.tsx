// Model record lists: the "Model records" collection under Types (every kind, by perspective)
// and each kind's own collection page (that type's rows: a kind recorded at both the account and
// a product has a type, and a page, per origin). Rows lead with the record's text.
import { useEffect } from "react";
import {
  Answer,
  Empty,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewContext,
  useViewParams,
} from "@rhizome/kit";
import {
  LENSES,
  OTHER,
  kindLabel,
  kindOrder,
  lensOf,
  unsupported,
  useModel,
} from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { manyOf, plural } from "./lib/labels.ts";
import { kindOf, rootOf } from "./lib/model.ts";
import {
  FollowUps,
  ModelLedger,
  ModelTools,
  followUpStanding,
  matches,
  rowTitle,
} from "./model-rows.tsx";
import { NoMatch, useFreshnessNote } from "./parts.tsx";
import { Count, SheetPage } from "./sheet.tsx";
import { incompleteNote } from "./site/data.tsx";

/** Bands per kind, in the perspective's order. */
export function kindBands(rows: ModelRow[]) {
  const lens = rows[0] ? lensOf(rows[0].kind) : OTHER;
  return [...new Set(rows.map((r) => r.kind))]
    .sort((a, b) => kindOrder(lens, a, b))
    .map((kind) => ({
      id: kind,
      title: manyOf(kindLabel(kind)),
      rows: rows
        .filter((r) => r.kind === kind)
        .sort((a, b) => rowTitle(a).localeCompare(rowTitle(b))),
    }));
}

/** How many of these records rest on a claim, when they can. */
export function CitesAnswer({ rows }: { rows: ModelRow[] }) {
  const able = rows.filter((r) => r.claims !== null && !r.nested && r.kind !== "follow-up");
  const bare = able.filter(unsupported).length;
  if (!able.length) return null;
  return (
    <Answer
      verdict={
        bare
          ? `${bare} of ${plural(able.length, "record")} ${bare === 1 ? "cites" : "cite"} no claim.`
          : able.length === 1
            ? "Its record cites a claim."
            : able.length === 2
              ? "Both records cite a claim."
              : `All ${able.length} records cite a claim.`
      }
    >
      {rows.length > able.length &&
        `The other ${rows.length - able.length} ${rows.length - able.length === 1 ? "is a kind" : "are kinds"} that cite none, or sit inside a record that does.`}
    </Answer>
  );
}

const words = (v: unknown) => (typeof v === "string" ? v : "");

export default function ModelList() {
  const context = useViewContext(),
    params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const model = useModel(),
    markReady = useMarkReady(),
    freshness = useFreshnessNote();
  useEffect(() => {
    if (model.data) markReady();
  }, [model.data, markReady]);
  const type = context.kind === "type" ? context.type : null;
  const kind = type ? kindOf(type) : "";
  const every = (model.data?.rows ?? []).filter((r) => !type || r.ref.typeName === type);
  const lenses = [...LENSES, OTHER].filter((l) => every.some((r) => lensOf(r.kind) === l));
  const lens = type ? undefined : (lenses.find((l) => l.id === params.tab) ?? lenses.at(0));
  const rows = lens ? every.filter((r) => lensOf(r.kind) === lens) : every;
  const find = words(params.find);
  const shown = rows.filter((r) => matches(r, find));
  const partial =
    [
      model.data &&
        incompleteNote({
          incomplete: model.data.incomplete.filter((r) => !type || r.root === rootOf(type)),
        }),
      freshness,
    ]
      .filter(Boolean)
      .join(" ") || undefined;
  const status = sectionStatus(model);
  const what = type ? kindLabel(kind) : "Model records";
  const empty = (
    <Empty
      title={
        type
          ? `No ${kindLabel(kind).toLowerCase()} is recorded yet`
          : "The model has no records yet"
      }
    >
      A record shows here once the product model under artifacts/_assets/_model/ has one.
    </Empty>
  );
  return (
    <SheetPage
      title={what}
      about="Records of the product model, in their own words, with the claims they cite."
      tabs={
        lens && {
          label: "Model record perspective",
          value: lens.id,
          options: lenses.map((l) => ({
            value: l.id,
            label: l.label,
            count: every.filter((r) => lensOf(r.kind) === l).length,
          })),
          onChange: (tab) => setViewParams({ tab, record: null, find: null }),
        }
      }
    >
      {kind === "follow-up" || lens?.id === "follow-ups" ? (
        <FollowUps
          rows={rows}
          status={status}
          partial={partial}
          answer={rows.length > 0 && <Answer verdict={followUpStanding(rows).verdict} />}
        >
          {empty}
        </FollowUps>
      ) : (
        <ModelLedger
          key={lens?.id}
          label={what}
          bands={kindBands(shown)}
          status={status}
          partial={partial}
          answer={
            rows.length > 0 && (
              <>
                {!find && <CitesAnswer rows={rows} />}
                {rows.length > 5 && (
                  <ModelTools
                    rows={rows.length}
                    find={find}
                    count={find && <Count n={shown.length} one="record" />}
                  />
                )}
              </>
            )
          }
        >
          {rows.length ? <NoMatch what="records" /> : empty}
        </ModelLedger>
      )}
    </SheetPage>
  );
}
