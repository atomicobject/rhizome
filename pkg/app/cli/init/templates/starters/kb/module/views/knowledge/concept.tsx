// A topic's page (SPEC-0135 US2): what it is, over its own note, where it sits in the knowledge
// base, what the KB says about it by kind, and the topics people relate it to.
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
import { Rows3 } from "lucide-react";
import { MarkdownDocument } from "@rhizome/kit/markdown";
import { PageAction, TypeMark, opening } from "./leaves.tsx";
import { objectKey } from "./lib/knowledge.ts";
import { allOf, plural } from "./lib/labels.ts";
import { noteBody } from "./lib/locators.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import { conceptScopeQuery } from "./lib/queries.ts";
import { conceptKeys, idOf, ids } from "./lib/records.ts";
import { shortDate } from "./lib/replacements.ts";
import { byKindGroup, conceptScope } from "./lib/site.ts";
import type { CitationRead, Root } from "./lib/site.ts";
import { ModelLeaf } from "./model-leaf.tsx";
import { RecordMark, attributeRow } from "./model-record.tsx";
import type { Named } from "./model-record.tsx";
import { NOTE, NotePage, NoteView, claimRow, noteRow, placeRow, topicRow } from "./note-page.tsx";
import type { NotePart } from "./note-page.tsx";
import {
  Body,
  incompleteNote,
  label,
  readCitations,
  useAreas,
  useOwnRecord,
  useSite,
} from "./site/data.tsx";

/** AO's generator markers (`<!-- kb:state start … -->`) would render as literal text. */
const stripComments = (text: string) => text.replace(/<!--[\s\S]*?-->[ \t]*\n?/g, "");

type Own = Root & { content?: string | null; headline?: string | null; aliases?: string[] | null };
type ScopeRead = {
  node: {
    linkedAssertions?: CitationRead[] | null;
    linkingAssertions?: CitationRead[] | null;
  } | null;
};

/** The members' citations: those the scope read returned, and the rest read by ref. A failed
 * scope read leaves every member to `readCitations`, so coverage reads as it would alone. */
async function readMembers(members: string[], scope: ScopeRead | undefined, signal: AbortSignal) {
  const node = scope?.node;
  const held = new Map(
    [...(node?.linkedAssertions ?? []), ...(node?.linkingAssertions ?? [])].map((r) => [r.path, r]),
  );
  const rest = await readCitations(
    members.filter((path) => !held.has(path)),
    signal,
  );
  return { ...rest, nodes: [...members.flatMap((path) => held.get(path) ?? []), ...rest.nodes] };
}

function TopicPage({ own, path }: { own: Own; path: string }) {
  const { query, site } = useSite();
  const { areas } = useAreas();
  const snap = useNativeModelSnapshot();
  // No retries: on failure the members are read by ref straight away.
  const scope = useGraphQL<ScopeRead>(conceptScopeQuery(path), undefined, { retry: false });
  const members = site?.members.get(path) ?? [];
  const related = site?.related.get(path) ?? [];
  const reads = useQuery({
    queryKey: ["kb", "concept-scope", path, members, scope.data && objectKey(scope.data)],
    enabled: !!site && !scope.isPending,
    queryFn: ({ signal }) => readMembers(members, scope.data, signal),
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (reads.data) markReady();
  }, [reads.data, markReady]);

  const title = label(own);
  const text = stripComments(noteBody(own.content ?? "")).trim();
  const words = text.replace(/^#\s.*\n+/, "").trim();
  const lead = own.headline && own.headline !== title ? own.headline : opening(text);
  const area = areas?.find((a) => a.concepts?.some((c) => c.path === path));
  const place = site && reads.data ? conceptScope(site, path, reads.data.nodes) : undefined;
  const dates = [...(place?.sources ?? [])].flatMap((s) => site?.dates.get(s)?.date ?? []).sort();
  const keys = conceptKeys(own as Named & { path: string });
  // A topic can be a data-model entity: attributes that name it as their owner.
  const attributes = snap.loading
    ? []
    : snap.attributes.filter((a) => ids(a.ownerIds).some((o) => keys.includes(o)));

  const parts: NotePart[] = [
    {
      id: "topic",
      title: "The topic",
      read: site ? sectionStatus(reads) : sectionStatus(query),
      reading: "the sources its claims cite",
      rows: [
        ...(words && words !== lead
          ? [
              noteRow("What its note says", undefined, () => (
                <Leaf kind="From the topic's note" title="What its note says" sentence>
                  <Body text={text} site={site} from={path} />
                </Leaf>
              )),
            ]
          : []),
        ...(site && place
          ? [
              placeRow({
                site,
                scope: place,
                caption: "Ringed: this topic. In scope: it and the topics its note relates it to.",
              }),
            ]
          : []),
      ],
    },
    {
      id: "attributes",
      title: "Attributes",
      rows: attributes.map((a) => {
        const row = attributeRow(snap, a);
        return {
          id: `attribute:${idOf(a)}`,
          record: { ref: a.ref, path: idOf(a), title: a.name } as Root,
          mark: <RecordMark snap={snap} record={a as Named} />,
          title: a.name || idOf(a),
          detail: row.detail,
          what: row.what,
          state: row.state,
          leaf: () => <ModelLeaf snap={snap} record={a as Named} />,
        };
      }),
    },
    ...(site
      ? byKindGroup(site, members).map((g) => ({
          id: g.id,
          title: g.label,
          rows: g.items.map((p) => claimRow(site, p)),
        }))
      : []),
    {
      id: "related",
      title: "Related topics",
      rows: site ? related.map((p) => topicRow(site, p)) : [],
    },
  ];
  const short = [
    site && incompleteNote(site),
    reads.data &&
      !reads.data.complete &&
      `Incomplete: ${plural(reads.data.unresolved.length, "claim")} did not resolve and ${plural(reads.data.errors.length, "read")} failed, so some cited sources may be missing.`,
  ].filter(Boolean);
  return (
    <NotePage
      record={own}
      name={title}
      heads={["Part", "Kind", "Confidence"]}
      first={NOTE}
      parts={parts}
      partial={short.length ? short.join(" ") : undefined}
      what="topic"
      foot={
        members.length > 0 && (
          <PageAction view="kb.assertions" params={{ concept: path }} icon={<Rows3 />}>
            {allOf(members.length, "claim")}
          </PageAction>
        )
      }
      masthead={
        <Masthead
          kind={
            <>
              <TypeMark type="Concept" /> Topic
              {own.kbId && <code className="ak-key">{own.kbId}</code>}
            </>
          }
          title={title}
          facts={[
            { label: "Area", wide: true, value: area?.title },
            { label: "Also called", wide: true, value: own.aliases?.join(", ") },
            { label: "Claims", wide: true, value: site && (members.length || "None yet") },
            {
              label: "Sources",
              wide: true,
              value:
                dates.length > 1 && dates[0] !== dates.at(-1)
                  ? `${place!.sources.size}, from ${shortDate(dates[0])} to ${shortDate(dates.at(-1))}`
                  : place && place.sources.size > 0 && place.sources.size,
            },
          ]}
        >
          {site && members.length === 0 && (
            <p>
              <b>No claim links this topic yet.</b>
            </p>
          )}
          {lead && <MarkdownDocument className="ak-claim" source={lead} />}
        </Masthead>
      }
    />
  );
}

export default function ConceptPage() {
  const context = useViewContext();
  const path = context.kind === "node" ? context.ref.notePath : "";
  const own = useOwnRecord<Own>(path, "... on Concept { content kbId name headline aliases }");
  return (
    <NoteView own={own} path={path} what="topic">
      {(node) => <TopicPage key={path} own={node} path={path} />}
    </NoteView>
  );
}
