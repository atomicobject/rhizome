// Model record lists: the "Model records" collection under Types (every kind, by perspective)
// and each kind's own collection page (that type's rows: a kind recorded at both the account and
// a product has a type, and a page, per origin). Rows lead with the record's text.
import { useEffect } from "react";
import {
  SectionBody,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewContext,
  useViewParams,
} from "@rhizome/kit";
import { LENSES, OTHER, kindLabel, lensOf, useModel } from "./lib/lenses.ts";
import { kindOf, rootOf } from "./lib/model.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { AreaTabs } from "./area-tabs.tsx";
import { FollowUps, LensTab, Row } from "./model-rows.tsx";
import { Incomplete } from "./site/data.tsx";
import { ModelFreshness } from "./parts.tsx";
import "./knowledge.css";
import "./areas.css";

function KindList({ kind, rows }: { kind: string; rows: ModelRow[] }) {
  if (kind === "follow-up") return <FollowUps rows={rows} />;
  if (!rows.length)
    return <p className="ak-empty">No {kindLabel(kind).toLowerCase()} records yet.</p>;
  return (
    <ul className="ak-mlist">
      {rows.map((r) => (
        <Row key={`${r.ref.notePath}#${r.ref.fragment}`} row={r} />
      ))}
    </ul>
  );
}

function AllKinds({ rows }: { rows: ModelRow[] }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const lenses = [...LENSES, OTHER].filter((l) => rows.some((r) => lensOf(r.kind) === l));
  const tab = lenses.some((l) => l.id === params.tab) ? (params.tab as string) : lenses[0]?.id;
  const lens = lenses.find((l) => l.id === tab);
  return (
    <>
      <AreaTabs
        label="Model record perspective"
        value={tab ?? ""}
        onChange={(value) => setViewParams({ tab: value })}
        options={lenses.map((l) => ({
          value: l.id,
          label: l.label,
          count: rows.filter((r) => lensOf(r.kind) === l).length,
        }))}
      />
      {lens && <LensTab lens={lens} rows={rows.filter((r) => lensOf(r.kind) === lens)} />}
    </>
  );
}

export default function ModelList() {
  const context = useViewContext();
  const model = useModel(),
    markReady = useMarkReady();
  useEffect(() => {
    if (model.data) markReady();
  }, [model.data, markReady]);
  const type = context.kind === "type" ? context.type : null;
  return (
    <main className="ak-page ak-site">
      <ModelFreshness className="ak-incomplete" />
      {model.data && (
        <Incomplete
          site={{
            incomplete: model.data.incomplete.filter((r) => !type || r.root === rootOf(type)),
          }}
        />
      )}
      <SectionBody status={sectionStatus(model)} what="the model records">
        {() =>
          model.data &&
          (type ? (
            <KindList
              kind={kindOf(type)}
              rows={model.data.rows.filter((r) => r.ref.typeName === type)}
            />
          ) : (
            <AllKinds rows={model.data.rows} />
          ))
        }
      </SectionBody>
    </main>
  );
}
