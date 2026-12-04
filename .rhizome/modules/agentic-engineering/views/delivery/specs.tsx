// Specs (SPEC-0143 US4): the whole contract as an atlas and a ledger, the ready stories no effort
// has frozen, and feature areas when the repository has any.
import { useEffect } from "react";
import { Section, sectionStatus, useGraphQL, useMarkReady } from "@rhizome/kit";
import { readyBySpec } from "./lib/model.mjs";
import { openEffort } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import { AtlasTab } from "./atlas.tsx";
import { LedgerTab } from "./ledger.tsx";
import {
  About,
  AreaHeader,
  AreaTabs,
  Notices,
  Page,
  RecordLink,
  RowRequest,
  StoryLink,
  VIEW,
  ViewLink,
  idInTitle,
  plural,
  useTab,
} from "./parts.tsx";

type Area = {
  id: string;
  title: string;
  summary?: string | null;
  owner?: string | null;
  specs: { id: string }[];
  ref: { notePath: string };
};
const AREAS = `query AgenticEngineeringAreas { featureArea(first: 500) { id title summary owner specs { id } ref { notePath } } }`;

const readyRows = (ctx: Context) => readyBySpec(ctx);

function NextTab({ ctx }: { ctx: Context }) {
  const groups = readyRows(ctx);
  if (!groups.length)
    return <p className="aed-cap">No story is authored ready and waiting for an effort.</p>;
  return (
    <>
      <p className="aed-cap">
        Ready stories no effort has frozen, by spec.
        <About>
          Stories authored ready that no open or delivered effort has frozen; archived and
          superseded specs are left out. Opening an effort freezes them as its scope, and its plan
          waits for your approval.
        </About>
      </p>
      {groups.map(({ spec, stories }) => (
        <section key={spec.id} className="aed-group" aria-label={spec.title}>
          <h3 className="aed-group-head">
            <RecordLink path={spec.path}>{spec.title}</RecordLink>
            <span className="aed-id">{spec.id}</span>
            <span className="aed-row-end">
              <RowRequest
                shown
                text={openEffort(
                  stories.map((s: { id: string; title: string; path: string }) => ({
                    id: s.id,
                    title: s.title,
                    path: s.path,
                  })),
                  { id: spec.id, title: spec.title, path: spec.path },
                )}
                label={
                  stories.length === 1
                    ? "Open an effort for it"
                    : `Open an effort for these ${stories.length}`
                }
              />
            </span>
          </h3>
          <ul className="aed-rows">
            {stories.map((s: { id: string; title: string }) => (
              <li key={s.id} className="aed-row-head">
                <StoryLink
                  story={{ id: s.id, path: spec.path }}
                  specKind={spec.kind}
                  className="aed-title"
                >
                  {s.title}
                </StoryLink>
                {!idInTitle(s.id, s.title) && <span className="aed-id">{s.id}</span>}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </>
  );
}

function AreasTab({ areas, ctx }: { areas: Area[]; ctx: Context }) {
  return (
    <ul className="aed-rows">
      {areas.map((a) => {
        const specs = a.specs.map((s) => ctx.specsById.get(s.id)).filter(Boolean);
        return (
          <li key={a.id}>
            <div className="aed-row-head">
              <RecordLink path={a.ref.notePath}>{a.title}</RecordLink>
              <span className="aed-id">{a.id}</span>
              {a.owner && <span className="aed-row-end aed-muted">{a.owner}</span>}
            </div>
            {a.summary && <p className="aed-sub">{a.summary}</p>}
            <p className="aed-row-meta">
              {specs.length
                ? specs.map((s) => (
                    <RecordLink key={s!.id} path={s!.path} className="aed-pl">
                      {s!.id}
                    </RecordLink>
                  ))
                : "No specs name this area."}
            </p>
          </li>
        );
      })}
    </ul>
  );
}

export default function SpecsArea() {
  const { ctx, query, notices } = useDelivery({ live: true, history: true });
  const areas = useGraphQL<{ featureArea?: Area[] }>(AREAS, undefined, { partial: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const ready = ctx ? readyRows(ctx).reduce((n, g) => n + g.stories.length, 0) : 0;
  const areaList = areas.data?.featureArea ?? [];
  const specs = ctx?.portfolio.specs.length ?? 0;
  const tabs = [
    { value: "atlas", label: "Atlas", count: specs },
    { value: "ledger", label: "Ledger", count: specs },
    { value: "next", label: "Next", count: ready },
    { value: "areas", label: "Areas", count: areaList.length },
  ].filter((t) => t.value !== "areas" || t.count > 0);
  const tab = useTab(tabs);
  return (
    <Page>
      <AreaHeader title="Specs">
        {ctx && (
          <>
            {plural(specs, "spec")} hold {plural(ctx.portfolio.stories.length, "story", "stories")};{" "}
            <ViewLink view={VIEW.specs} params={{ tab: "next" }}>
              {ready} ready
            </ViewLink>{" "}
            wait for an effort.
          </>
        )}
      </AreaHeader>
      {specs > 0 && <AreaTabs label="Specs" tabs={tabs} value={tab} />}
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Specs" status={sectionStatus(query)} what="specs">
          {() => null}
        </Section>
      ) : !specs ? (
        <p className="aed-cap">
          No specs yet. Specs live under docs/specs; Home has a request to write the first one.
        </p>
      ) : tab === "atlas" ? (
        <AtlasTab ctx={ctx} />
      ) : tab === "ledger" ? (
        <LedgerTab ctx={ctx} />
      ) : tab === "next" ? (
        <NextTab ctx={ctx} />
      ) : (
        <AreasTab areas={areaList} ctx={ctx} />
      )}
    </Page>
  );
}
