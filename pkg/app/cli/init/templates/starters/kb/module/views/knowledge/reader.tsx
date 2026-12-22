// Home: every topic the KB keeps, filed under its area, with the open topic's claims beside it.
import { useEffect } from "react";
import {
  Answer,
  useMarkReady,
  useViewActive,
  useViewLocation,
  useViewParams,
  workspaceViewHref,
} from "@rhizome/kit";
import { GROUP } from "./lib/contexts.ts";
import { DateValue } from "./parts.tsx";
import { LeafLink, PageLink } from "./leaves.tsx";
import { SheetPage } from "./sheet.tsx";
import { plural, useSite } from "./site/data.tsx";
import { useDirectory } from "./site/directory.ts";
import { TopicLedger } from "./topics.tsx";
import { useHomeHeader } from "./home-header.ts";

export default function Reader() {
  const { params, tabId } = useViewLocation();
  const active = useViewActive();
  // Decision check has these params; Home names its own search `topic`.
  const legacy = "find" in params || "concept" in params;
  useEffect(() => {
    if (!active || !legacy) return;
    // The old Home omitted the presentation ID. Pushing a new URL traps Back on this redirect.
    const workspace = tabId ? window.parent : window;
    workspace.location.replace(workspaceViewHref("kb.home", GROUP, params));
  }, [active, legacy, params, tabId]);

  return legacy ? null : <AreaReader />;
}

function AreaReader() {
  const read = useSite();
  const { site, query } = read;
  const { topic } = useViewParams();
  const { searchRef, ...header } = useHomeHeader<HTMLInputElement>();
  const areas = useDirectory(site, typeof topic === "string" ? topic : "");
  const reading = query.isPending || areas.areas.query.isPending;
  const ready = useMarkReady();
  useEffect(() => {
    if (!reading) ready();
  }, [reading, ready]);
  const newest = site?.dated.at(-1);
  const filed = areas.groups.filter((g) => g.area).length;

  return (
    <SheetPage title="Knowledge Base" {...header}>
      <TopicLedger
        read={read}
        areas={areas}
        findParam="topic"
        searchRef={searchRef}
        answer={
          site &&
          site.assertions.length > 0 && (
            <Answer
              verdict={`${plural(site.assertions.length, "claim")} from ${plural(site.sources.length, "source")}.`}
            >
              They cover {plural(site.concepts.length, "topic")}
              {filed > 0 && ` in ${plural(filed, "area")}`}.
              {newest && (
                <>
                  {" "}
                  The latest source is <LeafLink record={site.byPath.get(newest)!} />, from{" "}
                  <DateValue value={site.dates.get(newest)!.date} short />.
                </>
              )}
            </Answer>
          )
        }
        links={
          filed > 0 && (
            <>
              <PageLink view="kb.explore" params={{ mode: "boards" }}>
                All boards
              </PageLink>
              <PageLink view="kb.explore" params={{ mode: "atlas" }}>
                Full Atlas
              </PageLink>
            </>
          )
        }
      />
    </SheetPage>
  );
}
