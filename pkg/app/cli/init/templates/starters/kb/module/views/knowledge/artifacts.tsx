// Artifacts (SPEC-0135 R2a): every artifact, by folder, from the orientation query.
import { Fragment, useEffect } from "react";
import {
  Band,
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { folderCounts, folderOf } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import { artifactCite } from "./lib/cite.ts";
import { artifactName, folderNote, notWritten } from "./lib/artifact-name.ts";
import { ClearFilters, NoMatch } from "./parts.tsx";
import { ArtifactLeaf } from "./leaves.tsx";
import { Count, Find, Pick, SheetPage, Tools } from "./sheet.tsx";
import { folderName, incompleteNote, useSite } from "./site/data.tsx";

const text = (v: unknown) => (typeof v === "string" ? v : "");

export default function Artifacts() {
  const { query, site } = useSite(),
    params = useViewParams(),
    { setViewParams } = usePageNavigation(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site) markReady();
  }, [site, markReady]);
  const folder = text(params.recordFolder),
    find = text(params.find);
  const all = (site?.artifacts ?? []).filter((a) => !folderNote(a));
  const rows = all
    .filter(
      (a) =>
        (!folder || folderOf(a.path) === folder) &&
        `${artifactName(a)} ${a.kbId ?? ""}`
          .toLocaleLowerCase()
          .includes(find.toLocaleLowerCase().trim()),
    )
    .sort(
      (a, b) =>
        cmp(folderOf(a.path), folderOf(b.path)) ||
        cmp(artifactName(a), artifactName(b)) ||
        cmp(a.path, b.path),
    );
  const folders = folderCounts(rows.map((a) => a.path));
  const selection = useLedgerSelection({ ids: rows.map((a) => a.path), param: "record" });
  const open = rows.find((a) => a.path === selection.selected);
  const blank = rows.filter(notWritten).length;
  return (
    <SheetPage
      title="Artifacts"
      about="What the KB is written up into: each deliverable, by folder, with the claims that support it."
    >
      <Ledger
        label="Artifacts"
        what="artifacts"
        status={sectionStatus(query)}
        partial={site && incompleteNote(site)}
        markWidth={0}
        selection={selection}
        columns={[{ label: "Artifact" }, { label: blank ? "State" : "", width: "minmax(0, 0.24fr)" }]}
        answer={
          <Tools>
            <Find
              value={find}
              placeholder="Find artifacts"
              onChange={(v) => setViewParams({ find: v || null })}
            />
            <Pick
              label="Artifact folder"
              clear="the folder filter"
              all="All folders"
              value={folder}
              shown={folderName(folder)}
              options={folderCounts(all.map((a) => a.path)).map((f) => ({
                value: f.folder,
                label: folderName(f.folder),
                count: f.count,
              }))}
              onChange={(v) => setViewParams({ recordFolder: v })}
            />
            {(find || folder) && <ClearFilters />}
            {site && <Count n={rows.length} one="artifact" />}
          </Tools>
        }
        leaf={open && <ArtifactLeaf key={open.path} artifact={open} site={site!} />}
      >
        {rows.map((a, i) => {
          const at = folderOf(a.path);
          return (
            <Fragment key={a.path}>
              {(i === 0 || at !== folderOf(rows[i - 1].path)) && (
                <Band
                  title={folderName(at)}
                  count={folders.find((f) => f.folder === at)?.count}
                />
              )}
              <Row
                id={a.path}
                node={a.ref as Parameters<typeof Row>[0]["node"]}
                view="kb.artifact"
                title={artifactName(a)}
                {...artifactCite(a.path, artifactName(a))}
              >
                {notWritten(a) ? <span className="ak-none">Not written yet</span> : null}
              </Row>
            </Fragment>
          );
        })}
        {site &&
          rows.length === 0 &&
          (all.length ? (
            <NoMatch what="artifacts" />
          ) : (
            <Empty title="No artifacts yet">
              Ask Rhizome chat to draft a PRD, a service plan or a brief from the claims. It is
              listed here once it is saved.
            </Empty>
          ))}
      </Ledger>
    </SheetPage>
  );
}
