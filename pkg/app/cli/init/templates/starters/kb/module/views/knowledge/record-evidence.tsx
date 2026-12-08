// A model claim as evidence: who said it, what it says, and the source passage it cites with the
// cited lines highlighted. Passages come from lib/passage.ts, the same reader assertion pages use.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { NodeLink, graphql } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Lines } from "./evidence.tsx";
import { readPassage, readVaultText } from "./lib/passage.ts";
import { makeResolver } from "./lib/relations.ts";
import { TEXT_FILE_EXT } from "./lib/locators.ts";
import type { SourceText } from "./lib/locators.ts";
import { noteBody } from "./lib/locators.ts";
import type { KbClaimRow } from "./lib/modeling.ts";
import { Icon, RecLink } from "./record-ui.tsx";
import { sentence } from "./lib/labels.ts";

type Source = {
  ref: ViewNodeRef;
  path: string;
  kbId?: string | null;
  title?: string | null;
  name?: string | null;
  frontmatter?: Record<string, unknown> | null;
  sourcePaths?: string[] | null;
  locatorScheme?: string | null;
};

const SOURCES = `{ source(first: 5000) { ref { notePath kind fragment nodeId typeName } path kbId title name frontmatter sourcePaths locatorScheme } }`;

function useSources() {
  return useQuery({
    queryKey: ["kb", "record-sources"],
    queryFn: async () => (await graphql<{ source: Source[] }>(SOURCES)).source,
    staleTime: 60_000,
  });
}

/** The source note a claim's provenance names, or the raw file when it names one directly. */
function resolveSource(sources: Source[], raw: string) {
  const path = makeResolver(sources.map((s) => ({ key: s.path, kbId: s.kbId, notePath: s.path })))(raw);
  const note = sources.find((s) => s.path === path);
  if (note) return { note };
  const direct = sources.find((s) => {
    const p = s.frontmatter?.path;
    return (Array.isArray(p) ? p : [p]).includes(raw) || s.sourcePaths?.includes(raw);
  });
  return { note: direct, rawPath: TEXT_FILE_EXT.test(raw) ? raw : undefined };
}

function usePassage(claim: KbClaimRow, sources: Source[] | undefined) {
  const raw = claim.provenanceSource ?? "";
  const locator = claim.passageLocator ?? "";
  return useQuery({
    queryKey: ["kb", "record-passage", raw, locator],
    enabled: !!sources && !!raw,
    queryFn: async () => {
      const { note, rawPath } = resolveSource(sources ?? [], raw);
      let text: SourceText | undefined;
      if (note) {
        const p = note.frontmatter?.path;
        const paths = Array.isArray(p) ? p.map(String) : typeof p === "string" ? [p] : (note.sourcePaths ?? []);
        const content = await readVaultText(note.path).catch(() => undefined);
        text = { path: note.path, paths: rawPath && !paths.includes(rawPath) ? [rawPath, ...paths] : paths, body: noteBody(content ?? ""), scheme: note.locatorScheme || undefined };
      } else if (rawPath) text = { path: rawPath, paths: [rawPath], body: "" };
      const passage = await readPassage(text, locator || undefined, raw);
      return { note, passage };
    },
  });
}

const sourceName = (s: Source) => String(s.frontmatter?.headline || s.title || s.name || s.path.split("/").pop());

/** One claim with its cited passage; `bare` shows only the source and passage. `label` names the
 * source link where the page has a better name for it than the note's headline. */
export function ClaimCard({ claim, bare = false, label }: { claim: KbClaimRow; bare?: boolean; label?: ReactNode }) {
  const sources = useSources();
  const passage = usePassage(claim, sources.data);
  const p = passage.data?.passage;
  const note = passage.data?.note;
  const role = claim.provenanceSpeakerRole ? `, as ${claim.provenanceSpeakerRole === "stakeholder" ? "the client" : claim.provenanceSpeakerRole === "end-user" ? "a user" : `the ${claim.provenanceSpeakerRole}`}` : "";
  return (
    <article className={bare ? "rp-card rp-card-bare" : "rp-card"}>
      {!bare && (
      <div className="rp-card-meta">
        <span className="rp-kind rp-kind-claim">{sentence(claim.kind === "assertion" ? "claim" : claim.kind) || "Claim"}</span>
        {claim.confidence && <span>{sentence(claim.confidence)}</span>}
        {claim.provenanceSpeaker && (
          <span>
            {claim.provenanceSpeaker}
            {role}
          </span>
        )}
      </div>
      )}
      {!bare && (
        <h3 className="rp-card-title">
          <RecLink record={claim} className="rp-title-link" />
        </h3>
      )}
      {!bare && claim.statement && claim.statement !== claim.headline && <p className="rp-card-text">{claim.statement}</p>}
      {claim.provenanceSource && (
        <div className="rp-card-source">
          <Icon name="file" />
          <span>
            {note ? (
              <NodeLink node={note.ref} className="rp-link">
                {label ?? sourceName(note)}
              </NodeLink>
            ) : (
              <span>{claim.provenanceSource}</span>
            )}
            {p?.status === "resolved" && (
              <span className="rp-m">{p.startLine === p.endLine ? `Line ${p.startLine}` : `Lines ${p.startLine} to ${p.endLine}`}</span>
            )}
          </span>
        </div>
      )}
      {p?.status === "resolved" ? (
        <Lines passage={p} />
      ) : passage.isPending && claim.provenanceSource ? (
        <p className="rp-muted rp-small">Reading the cited passage…</p>
      ) : p && p.status !== "document-only" ? (
        <p className="rp-muted rp-small">The cited passage could not be shown ({claim.passageLocator || "no locator"}).</p>
      ) : null}
    </article>
  );
}
