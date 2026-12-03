// Artifacts (SPEC-0135 R2a): every artifact, by folder, from the orientation query.
import { useEffect } from "react";
import { SectionBody, sectionStatus, useMarkReady, useViewParams } from "@rhizome/kit";
import { folderCounts, folderOf } from "./lib/site.ts";
import type { Site } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import { FolderFilter, Incomplete, ListHead, RecordTitle, useSite } from "./site/data.tsx";
import { artifactName, folderNote, notWritten } from "./lib/artifact-name.ts";
import "./knowledge.css";

function ArtifactsBody({ site, folder }: { site: Site; folder: string }) {
  const deliverables = site.artifacts.filter((a) => !folderNote(a));
  const rows = deliverables
    .filter((a) => !folder || folderOf(a.path) === folder)
    .sort((a, b) => cmp(artifactName(a), artifactName(b)) || cmp(a.path, b.path));
  return (
    <>
      <ListHead
        title="Artifacts"
        count={rows.length}
        about="Deliverables the KB records, by artifact folder."
      />
      <Incomplete site={site} />
      <FolderFilter
        view="ao-kb.artifacts"
        label="Artifact folder"
        folders={folderCounts(deliverables.map((a) => a.path))}
        current={folder}
      />
      {rows.length ? (
        <ul className="ak-rows">
          {rows.map((a) => (
            <li key={a.path}>
              <span>
                <RecordTitle site={site} path={a.path}>
                  {artifactName(a)}
                </RecordTitle>
                {notWritten(a) && <span className="ak-status">Placeholder</span>}
              </span>
              <span className="ak-path">{a.path}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="ak-empty">No artifact {folder ? "in this folder" : "recorded"}.</p>
      )}
    </>
  );
}

export default function Artifacts() {
  const { query, site } = useSite(),
    params = useViewParams(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site) markReady();
  }, [site, markReady]);
  const folder = typeof params.recordFolder === "string" ? params.recordFolder : "";
  return (
    <main className="ak-page ak-site">
      <SectionBody status={sectionStatus(query)} what="artifacts">
        {() => site && <ArtifactsBody site={site} folder={folder} />}
      </SectionBody>
    </main>
  );
}
