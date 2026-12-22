// An artifact's page (SPEC-0135 US2): its own text, then its recorded support kept apart from the
// other claims it links, support values that resolve to nothing, and where it sits.
import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Leaf,
  Masthead,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  useViewContext,
} from "@rhizome/kit";
import { FileLink } from "./parts.tsx";
import { TypeMark } from "./leaves.tsx";
import { artifactName, notWritten } from "./lib/artifact-name.ts";
import { cmp } from "./lib/kinds.ts";
import { noteBody } from "./lib/locators.ts";
import { artifactScopeQuery } from "./lib/queries.ts";
import { artifactFollowUp, artifactScope } from "./lib/site.ts";
import type { ArtifactRead, Root } from "./lib/site.ts";
import {
  NOTE,
  NotePage,
  NoteView,
  claimRow,
  noteRow,
  placeRow,
  topicRow,
  unknownRow,
} from "./note-page.tsx";
import type { NotePart } from "./note-page.tsx";
import {
  Body,
  citationsNote,
  incompleteNote,
  label,
  readCitations,
  useOwnRecord,
  useSite,
} from "./site/data.tsx";

type Own = Root & { content?: string | null; headline?: string | null; name?: string | null };

function Page({ own, path }: { own: Own; path: string }) {
  const read = useGraphQL<{ node: ArtifactRead | null }>(artifactScopeQuery(path));
  const { query, site } = useSite();
  const node = read.data?.node;
  const followUp = site && node ? artifactFollowUp(site, node) : [];
  const reads = useQuery({
    queryKey: ["ao-kb", "artifact-support", path, followUp],
    enabled: !!site && !!node,
    queryFn: ({ signal }) => readCitations(followUp, signal),
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (reads.data) markReady();
  }, [reads.data, markReady]);

  const scope = site && node ? artifactScope(site, node, reads.data?.nodes ?? []) : undefined;
  const status = site ? sectionStatus(read, reads) : sectionStatus(query);
  const title = (p: string) => {
    const r = site?.byPath.get(p);
    return r ? label(r) : p;
  };
  const sorted = (paths: string[]) =>
    [...paths].sort((a, b) => cmp(title(a), title(b)) || cmp(a, b));
  const name = artifactName(own);
  const blank = notWritten(own);
  const headline = own.headline && !blank && own.headline !== name ? own.headline : undefined;
  const text = noteBody(own.content ?? "");
  const count = scope ? scope.supported.length + scope.unresolved.length : 0;
  const parts: NotePart[] = [
    {
      id: "artifact",
      title: "The artifact",
      read: status,
      reading: "its links",
      rows: [
        noteRow(blank ? "Not written yet" : "What it says", undefined, () => (
          <Leaf
            kind="From the artifact"
            title={blank ? "Not written yet" : "What it says"}
            sentence
          >
            <Body text={text} site={site} from={path} />
          </Leaf>
        )),
        ...(site && scope && !reads.isPending
          ? [
              placeRow({
                site,
                scope: { topics: scope.topics, sources: scope.sources },
                read: status,
                caption:
                  "In scope: the topics it links, and those of the claims it links or rests on.",
              }),
            ]
          : []),
      ],
    },
    {
      id: "support",
      title: "Claims it rests on",
      rows: site && scope ? sorted(scope.supported).map((p) => claimRow(site, p)) : [],
    },
    {
      id: "unknown",
      title: "Support that matches no claim",
      rows: (scope?.unresolved ?? []).map((id, i) =>
        unknownRow(id, i, "No claim has this id or file name, or several do"),
      ),
    },
    {
      id: "links",
      title: "Other claims it refers to",
      rows: site && scope ? sorted(scope.links).map((p) => claimRow(site, p)) : [],
    },
    {
      id: "topics",
      title: "Topics",
      rows: site && scope ? sorted(scope.concepts).map((p) => topicRow(site, p)) : [],
    },
  ];
  return (
    <NotePage
      record={own}
      name={name}
      heads={["Part", "Kind", "Confidence"]}
      first={NOTE}
      parts={parts}
      partial={
        [
          site && incompleteNote(site),
          citationsNote(reads.data, "some cited sources may be missing"),
        ]
          .filter(Boolean)
          .join(" ") || undefined
      }
      what="artifact"
      masthead={
        <Masthead
          kind={
            <>
              <TypeMark type="Artifact" /> Artifact
              {own.aoId && <code className="ak-key">{own.aoId}</code>}
            </>
          }
          title={name}
          facts={[
            {
              label: "Rests on",
              value: count > 0 && `${count} ${count === 1 ? "claim" : "claims"}`,
            },
            { label: "File", wide: true, value: <FileLink path={path}>{path}</FileLink> },
          ]}
        >
          {blank ? (
            <p>
              <b>Not written yet.</b> Its file is a placeholder.
            </p>
          ) : (
            scope &&
            !read.error &&
            !count && (
              <p>
                <b>It names no supporting claim.</b>
                {scope.links.length > 0 && " It only refers to some."}
              </p>
            )
          )}
          {headline && <p>{headline}</p>}
        </Masthead>
      }
    />
  );
}

export default function ArtifactPage() {
  const context = useViewContext();
  const path = context.kind === "node" ? context.ref.notePath : "";
  const own = useOwnRecord<Own>(path, "... on Artifact { content aoId name headline }");
  return (
    <NoteView own={own} path={path} what="artifact">
      {(node) => <Page key={path} own={node} path={path} />}
    </NoteView>
  );
}
