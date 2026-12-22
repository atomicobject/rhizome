// A claim's page: the claim itself and whether it still holds, over where it comes from, what
// disputes it, what it connects to, and what relies on it. Its sources show as soon as the claim
// is read; each part that names another record follows when the relationships are.
import { useEffect } from "react";
import type { ReactNode } from "react";
import {
  Flag,
  Leaf,
  Mark,
  Masthead,
  NodeLink,
  Section,
  embedded,
  sectionStatus,
  useMarkReady,
  useViewContext,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import { ListTree, Scale } from "lucide-react";
import { inlineState, useCitationStates } from "./citations.tsx";
import type { CitationStateRow } from "./citations.tsx";
import {
  useBindingFreshness,
  useModelBindings,
  useModelCiters,
  useSavedAnalysis,
} from "./data.tsx";
import { touches, useFollowUps } from "./follow-ups.tsx";
import {
  Cited,
  KindMark,
  LeafLink,
  PageLink,
  SourceLeaf,
  TypeMark,
  afterTitle,
  opening,
} from "./leaves.tsx";
import { byOwed } from "./lib/follow-ups.ts";
import { KIND_GROUPS, NO_KIND, groupOf } from "./lib/kinds.ts";
import { unlink } from "./lib/delivery.ts";
import {
  badges,
  claimText,
  conflictField,
  conflictImpact,
  conflictPair,
  dateNumber,
  isPositional,
  name,
  physicalSourceLine,
  POSITIONAL,
} from "./lib/knowledge.ts";
import type { Assertion, Conflict, RecordLink } from "./lib/knowledge.ts";
import { plural, sentence, words } from "./lib/labels.ts";
import type { PassageResult } from "./lib/locators.ts";
import { syncCompare } from "./lib/model.ts";
import { noteRef } from "./lib/queries.ts";
import type { AssertionScope } from "./lib/record-scope.ts";
import { collapseContradictions } from "./lib/relations.ts";
import {
  laterThan,
  pairParams,
  replacements,
  replacementsOf,
  shortDate,
} from "./lib/replacements.ts";
import { savedAssertion } from "./lib/saved-analysis.ts";
import type { Root, Site } from "./lib/site.ts";
import {
  FieldsLeaf,
  ModelRecordLeaf,
  NoteLeaf,
  NotePage,
  NoteView,
  OWN,
  followRow,
  noteRow,
} from "./note-page.tsx";
import type { NotePart, NoteRow } from "./note-page.tsx";
import { DateValue, FileLink, today } from "./parts.tsx";
import { ClaimProse, LinkedText } from "./prose.tsx";
import {
  useAssertionEvidence,
  useAssertionScope,
  useEvidencePassages,
  useUniverse,
} from "./record-data.tsx";
import { useOwnRecord, usePlainNote, useSite } from "./site/data.tsx";

type Own = Assertion & { legacyKind?: string | null; memberConcepts?: RecordLink[] | null };
const OWN_FIELDS = `... on Assertion {
    content kbId headline kind legacyKind confidence workspace { capabilities { readOnlyReason } }
    memberConcepts {
      ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }
      path kbId title headline name
    }
  }`;

// ---- Where it comes from

const lines = (p: Extract<PassageResult, { status: "resolved" }>) =>
  p.startLine === p.endLine ? `Line ${p.startLine}` : `Lines ${p.startLine} to ${p.endLine}`;

/** Why a citation shows no words. */
function noWords(p: PassageResult) {
  switch (p.status) {
    case "resolved":
      return undefined;
    case "document-only":
      return "No passage is recorded, so the claim cites the whole document.";
    case "unsupported":
      return p.scheme === "timestamp"
        ? "It points at a time in a recording, which cannot be shown here."
        : `It points into the source with a ${p.scheme} locator, which cannot be shown here.`;
    case "malformed":
      return "The place it records cannot be read, so no words are shown in its stead.";
    case "unresolved":
      return p.reason === "unknown source"
        ? "The source it names was not found, or its name matches several."
        : `The place it records was not found: ${p.reason}.`;
    default:
      return "The source's text could not be read, so no words are shown in its stead.";
  }
}

function CitationLeaf({ row, claim, site }: { row: CitationStateRow; claim: string; site?: Site }) {
  const { citation: c, passage: p } = row;
  const why = noWords(p);
  const at =
    p.status === "resolved" ? physicalSourceLine(c.source, p.path, p.startLine) : undefined;
  const words = (
    <Section title={c.origin ? "The words it cites" : "The words it also cites"}>
      <ul className="ak-cited">
        <Cited row={row} claim={claim} site={site} />
      </ul>
      {p.status === "resolved" ? (
        <p className="ak-note">
          {c.chosenBy === "first Sources link" &&
            "The claim records no origin, so its first source stands for it. "}
          Rhizome does not check the words against their recorded hash.{" "}
          <FileLink path={p.path} line={at}>
            Open the file at line {at}
          </FileLink>
        </p>
      ) : (
        <p className="ak-note">
          {why}
          {c.locator && (
            <>
              {" "}
              It records <code className="ak-key">{c.locator}</code>.
            </>
          )}
        </p>
      )}
    </Section>
  );
  return c.source && site ? (
    <SourceLeaf source={(site.byPath.get(c.source.path) ?? c.source) as Root} site={site}>
      {words}
    </SourceLeaf>
  ) : (
    <Leaf
      kind={
        <>
          <TypeMark type="Source" /> Source
        </>
      }
      title={c.source ? name(c.source) : unlink(c.raw) || "Source not recorded"}
      sentence={!c.source}
    >
      {words}
    </Leaf>
  );
}

function citationRow(row: CitationStateRow, i: number, claim: string, site?: Site): NoteRow {
  const { citation: c, passage: p } = row;
  const lost = row.state === "unresolved" || p.status === "malformed";
  const date = c.source && site?.dates.get(c.source.path)?.date;
  return {
    id: `citation:${i}`,
    record: c.source,
    mark: <TypeMark type="Source" />,
    title: c.source ? (
      name(c.source)
    ) : (
      <span className="ak-key">{unlink(c.raw) || "Source not recorded"}</span>
    ),
    detail: p.status === "resolved" ? lines(p) : inlineState(row),
    what: c.origin ? "Origin" : "Also cited",
    state: lost ? (
      <Flag tone="risk" label={noWords(p) ?? "The cited source was not found"}>
        Not found
      </Flag>
    ) : (
      date && shortDate(date)
    ),
    leaf: () => <CitationLeaf row={row} claim={claim} site={site} />,
  };
}

// ---- What disputes it

function RegistryEntry({ c, scope }: { c: Conflict; scope: AssertionScope }) {
  const { graph } = scope;
  return (
    <Section
      title={c.title.split(":")[0]}
      caption="From the conflict registry. People write how it was settled; a script writes the rest, and Rhizome picks no winner."
      controls={<NodeLink node={c.ref as ViewNodeRef}>Open the entry</NodeLink>}
    >
      <dl className="ak-saved">
        {c.fields.map((f, i) => (
          <div key={i}>
            <dt>{f.label.replace(/\*|:$/g, "")}</dt>
            <dd>
              {f.value.trim() === "—" || !f.value.trim() ? (
                <span className="ak-none">Not recorded</span>
              ) : f.label === "Winner" && !f.value.includes("[[") && graph.resolve(f.value) ? (
                <LinkedText text={`[[${f.value}]]`} graph={graph} />
              ) : /^\d{4}-\d\d-\d\d$/.test(f.value) ? (
                <DateValue value={f.value} />
              ) : (
                <LinkedText
                  text={/^[a-z]+$/.test(f.value) ? sentence(f.value) : f.value}
                  graph={graph}
                />
              )}
            </dd>
          </div>
        ))}
      </dl>
    </Section>
  );
}

const isBlocking = (c: Conflict) =>
  conflictField(c, "State")?.trim() === "open" &&
  conflictImpact(c)?.trim().toLowerCase() === "blocking";
function disputes(a: Assertion, scope: AssertionScope) {
  const { data, graph } = scope;
  const registry = data.conflictRegistry
    .flatMap((r) => r.groups.flatMap((g) => g.entries))
    .map((c) => ({ c, pair: conflictPair(c, graph.resolve) }))
    .filter(({ pair }) => pair.includes(a.path));
  const others = new Set([
    ...graph.edges.flatMap((e) =>
      e.rel !== "contradicts" ? [] : e.from === a.path ? [e.to] : e.to === a.path ? [e.from] : [],
    ),
    ...registry.flatMap(({ pair }) => pair).filter((p) => p !== a.path),
  ]);
  const held = (entries: Conflict[]) => {
    const blocking = entries.find(isBlocking);
    const [c] = blocking ? [blocking] : entries;
    const state = c && sentence(conflictField(c, "State") || "State not recorded");
    return blocking ? (
      <Flag tone="risk" label="The registry marks it open and blocking">
        Blocking
      </Flag>
    ) : (
      state
    );
  };
  const rows: NoteRow[] = [...others].map((path) => {
    const claim = data.assertion.find((v) => v.path === path);
    const entries = registry.filter(({ pair }) => pair.includes(path)).map(({ c }) => c);
    return {
      id: `dispute:${path}`,
      record: claim,
      mark: <KindMark kind={claim?.kind} />,
      title: claim ? name(claim) : path,
      detail: entries.length
        ? entries.map((c) => c.title.split(":")[0]).join(", ")
        : "Not in the conflict registry, so it is not an open dispute",
      what: "Contradicts it",
      state: held(entries),
      leaf: () => (
        <NoteLeaf path={path}>
          {entries.map((c) => (
            <RegistryEntry key={c.title} c={c} scope={scope} />
          ))}
        </NoteLeaf>
      ),
    };
  });
  // An entry whose other claim resolves to nothing still names this one.
  for (const { c } of registry.filter(({ pair }) => pair.every((p) => p === a.path)))
    rows.push({
      id: `entry:${c.title}`,
      mark: <Scale size={14} className="ak-faint" />,
      title: c.title,
      detail: "The other claim it names was not found",
      what: "Conflict",
      state: held([c]),
      leaf: () => (
        <Leaf kind="Conflict" title={c.title} sentence>
          <RegistryEntry c={c} scope={scope} />
        </Leaf>
      ),
    });
  return { rows, blocking: registry.filter(({ c }) => isBlocking(c)).length };
}

// ---- What it connects to

/** A relation read from either end. */
const RELATION: Record<string, [string, string]> = {
  supports: ["It supports", "Supports it"],
  refines: ["It refines", "Refines it"],
  "depends-on": ["It depends on", "Depends on it"],
  resolves: ["It resolves", "Resolves it"],
  grounds: ["It grounds", "Grounds it"],
  "traces-to": ["It traces to", "Traces to it"],
  "relates-to": ["Related", "Related"],
  duplicate: ["It duplicates", "Duplicates it"],
  "actor-of": ["It acts in", "Acts in it"],
};
function connections(a: Assertion, { data, graph }: AssertionScope): NoteRow[] {
  const claims = new Map(data.assertion.map((v) => [v.path, v]));
  // One row for each claim, however many ways the two connect.
  const ways = new Map<Assertion, string[]>();
  for (const { edge: e } of collapseContradictions(
    graph.edges.filter(
      (e) =>
        claims.has(e.from) &&
        claims.has(e.to) &&
        (e.from === a.path || e.to === a.path) &&
        !["supersedes", "contradicts"].includes(e.rel),
    ),
  )) {
    const out = e.from === a.path;
    const other = claims.get(out ? e.to : e.from)!;
    const way =
      RELATION[e.rel]?.[out ? 0 : 1] ?? (out ? `It ${words(e.rel)}` : `${sentence(e.rel)} it`);
    const known = ways.get(other) ?? [];
    if (!known.includes(way)) ways.set(other, [...known, way]);
  }
  return [...ways].map(([other, [first, ...rest]]) => {
    const how = [first, ...rest.map((w) => w[0].toLowerCase() + w.slice(1))].join(", ");
    return {
      id: `connected:${other.path}`,
      record: other,
      mark: <KindMark kind={other.kind} />,
      title: name(other),
      detail: how,
      what: other.kind && sentence(other.kind),
      state: other.confidence && sentence(other.confidence),
      leaf: () => (
        <NoteLeaf path={other.path}>
          {rest.length > 0 && (
            <Section title="How they connect">
              <p>{how}.</p>
            </Section>
          )}
        </NoteLeaf>
      ),
    };
  });
}

/** Every claim in the chain of replacements this one belongs to, newest first. */
function history(a: Assertion, { data, graph }: AssertionScope) {
  const all = replacements(data.assertion, graph.edges);
  const chain = new Map<string, Assertion>();
  for (let grew = true; grew;) {
    grew = false;
    for (const { current, replaced } of all) {
      const known = (p: string) => p === a.path || chain.has(p);
      for (const [here, there] of [
        [current, replaced],
        [replaced, current],
      ])
        if (known(here.path) && !known(there.path)) {
          chain.set(there.path, there);
          grew = true;
        }
    }
  }
  const mine = replacementsOf(a.path, all);
  const later = laterThan(a.path, all);
  const head = later.at(-1)?.current;
  const newer = new Set(later.map((r) => r.current.path));
  const rows = [...chain.values()]
    .sort(
      (x, y) =>
        Number(newer.has(y.path)) - Number(newer.has(x.path)) ||
        (y.validFrom ?? "").localeCompare(x.validFrom ?? ""),
    )
    .map((c): NoteRow => {
      const pair = mine.find((r) => r.current.path === c.path || r.replaced.path === c.path);
      const what = !pair
        ? newer.has(c.path)
          ? "Later"
          : "Earlier"
        : pair.current.path === c.path
          ? "Replaced it"
          : "Replaced by it";
      return {
        id: `history:${c.path}`,
        record: c,
        mark: <KindMark kind={c.kind} />,
        title: name(c),
        detail: head?.path === c.path ? "Holds the position now" : undefined,
        what,
        state: c.validFrom && shortDate(c.validFrom),
        leaf: () => (
          <NoteLeaf path={c.path}>
            {pair && (
              <Section title="Against this claim">
                <p>
                  <PageLink view="kb.assertions" params={{ ...pairParams(pair), mode: "compare" }}>
                    Compare the two side by side
                  </PageLink>
                </p>
              </Section>
            )}
          </NoteLeaf>
        ),
      };
    });
  const replacedBy = mine.find((r) => r.replaced.path === a.path)?.current;
  return { rows, replacedBy, head: head?.path === replacedBy?.path ? undefined : head };
}

// ---- What relies on it

function useCiters(a: Assertion | undefined, scope: AssertionScope | undefined) {
  const bindings = useModelBindings();
  const ready = !!bindings.data?.ready;
  const model = useModelCiters(a?.path ?? "", ready && !!a);
  const freshness = useBindingFreshness();
  const rows: NoteRow[] = [];
  const changed = (synced: string | null | undefined, later: boolean) =>
    later ? (
      <Flag
        tone="warning"
        label={`The claim was updated after this was synced ${shortDate(synced)}`}
      >
        Out of date
      </Flag>
    ) : (
      synced && Number.isFinite(dateNumber(synced)) && `Synced ${shortDate(synced)}`
    );
  if (a && scope)
    for (const e of scope.graph.edges) {
      if (e.to !== a.path || !["references", "supported-by-claim", "cites"].includes(e.rel))
        continue;
      const record = scope.graph.all.find((r) => r.path === e.from);
      if (!record) continue;
      const artifact = scope.data.artifact.find((r) => r.path === e.from);
      const synced = artifact?.graphSyncedAt;
      rows.push({
        id: `${e.rel}:${e.from}`,
        record,
        mark: record.ref.typeName === "Assertion" ? <KindMark /> : <TypeMark type="Artifact" />,
        title: name(record),
        what:
          e.rel === "supported-by-claim"
            ? "Rests on it"
            : e.rel === "references"
              ? "Refers to it"
              : "Cites it",
        state: changed(synced, dateNumber(a.updatedAt) > dateNumber(synced)),
        leaf: () => <NoteLeaf path={record.path} />,
      });
    }
  if (a)
    for (const r of model.data?.records ?? []) {
      const synced = model.data?.files.find((f) => f.notePath === r.ref.notePath)?.synced;
      const kind = model.data?.specs[r.typeName]?.label ?? sentence(r.typeName);
      rows.push({
        id: `model:${r.key}`,
        record: { ref: r.ref, path: r.key, title: r.title, kbId: r.aoValue } as Root,
        mark: <Mark kind="type" label={kind} />,
        title: r.title,
        detail: (
          <>
            {kind} {r.aoValue && <code className="ak-key">{r.aoValue}</code>}
            {isPositional(r.ref) && ` ${POSITIONAL}`}
          </>
        ),
        what: "Rests on it",
        state: changed(synced, syncCompare(a.updatedAt, synced) === "later"),
        leaf: () => (
          <ModelRecordLeaf
            id={r.aoValue ?? r.key}
            title={r.title}
            record={{ kbId: r.aoValue, name: r.title, ref: r.ref } as never}
          />
        ),
      });
    }
  return {
    rows,
    read: ready ? sectionStatus(bindings, model, freshness) : sectionStatus(bindings),
    notes: [
      ready && freshness.data && freshness.data.state !== "ready" && freshness.data.notice,
      model.data?.truncated && "More model records cite this claim than one read returns.",
    ].filter((n): n is string => !!n),
  };
}

// ---- The record itself

function useSaved(a: Assertion | undefined, plain: (text: string) => string) {
  const query = useSavedAnalysis();
  const saved =
    a && !query.isPending
      ? savedAssertion(query.data, a.kbId || "", a.updatedAt || undefined)
      : undefined;
  if (!saved || saved.status !== "available")
    return {
      fact:
        saved &&
        (saved.status === "unavailable"
          ? "There is no saved analysis to read"
          : "Not in the last saved analysis"),
    };
  const row: NoteRow = {
    id: "assessment",
    mark: <Scale size={14} className="ak-faint" />,
    title: "Saved assessment",
    detail: plain(saved.basis),
    what: "Analysis",
    state: saved.mayBeStale ? (
      <Flag tone="warning" label="The claim was updated after the analysis">
        May be stale
      </Flag>
    ) : (
      sentence(saved.band)
    ),
    leaf: () => (
      <Leaf
        kind="From the last analysis"
        title={sentence(saved.band)}
        sentence
        lead={plain(saved.basis)}
        facts={[
          { label: "As of", value: saved.asOf && <DateValue value={saved.asOf} /> },
          { label: "Built", value: saved.generatedAt && <DateValue value={saved.generatedAt} /> },
          { label: "Built by", value: saved.builder },
          { label: "Saved in", value: <code className="ak-key">.kb/index/kb-weights.json</code> },
          {
            label: "Since then",
            value: saved.mayBeStale && "The claim was updated after this was worked out",
          },
        ]}
      />
    ),
  };
  return { row };
}

function fieldsRow(own: Own, a: Assertion | undefined, title: string, savedFact?: string): NoteRow {
  const direct = ["decision", "fact", "need", "rule"].includes(own.kind || "");
  const reviewed = [a?.reviewedBy, a?.reviewedAt && shortDate(a.reviewedAt)]
    .filter(Boolean)
    .join(", ");
  const facts: LeafFact[] = [
    { label: "Id", value: own.kbId ?? "Not recorded" },
    { label: "File", value: <FileLink path={own.path}>{own.path}</FileLink> },
    {
      label: "Kind",
      value: `${own.kind ? sentence(own.kind) : NO_KIND}, one of ${KIND_GROUPS.find((g) => g.id === groupOf(own.kind))!.label.toLowerCase()}`,
    },
    {
      label: "Also recorded as",
      value: own.legacyKind && own.legacyKind !== own.kind && own.legacyKind,
    },
    ...(a
      ? [
          {
            label: "Attestation",
            value: sentence(a.attestation) || `${direct ? "Direct" : "Inferred"}, by default`,
          },
          { label: "Status", value: sentence(a.status) },
          { label: "Speaker", value: a.provenanceSpeaker ?? a.speaker },
          { label: "Speaker's role", value: sentence(a.provenanceSpeakerRole ?? a.speakerRole) },
          { label: "Extracted by", value: a.provenanceExtractedBy ?? a.extractedBy },
          { label: "Reviewed", value: reviewed || "Not yet" },
          { label: "Updated", value: a.updatedAt && <DateValue value={a.updatedAt} /> },
          { label: "Demo rows against it", value: a.contradictsRows?.join(", ") },
          { label: "Demo rows for it", value: a.supportsRows?.join(", ") },
          {
            label: "Connections",
            value: a.connectionsSection && (
              <NodeLink node={a.connectionsSection.ref as ViewNodeRef}>
                As its author wrote them
              </NodeLink>
            ),
          },
        ]
      : []),
    { label: "Saved assessment", value: savedFact },
  ];
  return {
    id: "fields",
    mark: <ListTree size={14} className="ak-faint" />,
    title: "Everything recorded",
    detail: "Its id, its file, who said it and who reviewed it",
    leaf: () => <FieldsLeaf title={title} facts={facts} />,
  };
}

// ---- The page

/** A claim longer than this is read on the leaf, and the masthead has its opening. */
const LONG = 520;

function ClaimPage({ own, path }: { own: Own; path: string }) {
  const evidence = useAssertionEvidence(path);
  const universe = useUniverse();
  const related = useAssertionScope(evidence.data);
  const { site } = useSite();
  const passages = useEvidencePassages(evidence.data);
  const states = useCitationStates(evidence.data, universe);
  const followUps = useFollowUps();
  const { scope } = related;
  const a = evidence.data?.a;
  const citers = useCiters(a, scope);
  const saved = useSaved(a, usePlainNote(site));
  const settled = !!scope || evidence.data === null;
  const markReady = useMarkReady();
  useEffect(() => {
    if (settled) markReady();
  }, [settled, markReady]);

  const title = own.headline || own.title;
  const text = afterTitle(claimText(own), title);
  const long = text.length > LONG;
  // Links in the claim resolve from the inventory; relationship edges follow.
  const graph = scope?.graph ?? universe.universe?.graph;
  // A citation's row waits only for its passage; whether its source links back can follow.
  const cited: CitationStateRow[] =
    states.rows ??
    (passages.data ?? []).map((p) => ({
      ...p,
      at: undefined,
      state: !p.citation.source
        ? "unresolved"
        : p.citation.locator
          ? p.passage.status === "resolved"
            ? "passage"
            : "locator"
          : "not-linked",
    }));
  const past = a && scope ? history(a, scope) : undefined;
  const against = a && scope ? disputes(a, scope) : undefined;
  const expired = a && graph ? badges(a, graph.edges, today()).includes("Expired") : false;
  const rel = sectionStatus(...related.queries);
  const follow = (followUps.list ?? [])
    .filter(touches((l) => l.ref?.notePath === path))
    .sort(byOwed(followUps.today));
  const corroborating = (scope?.graph.edges ?? []).filter(
    (e) => e.from === path && e.rel === "corroborated-by",
  );

  const parts: NotePart[] = [
    ...(long
      ? [
          {
            id: "text",
            title: "The claim",
            rows: [
              noteRow("The claim in full", undefined, () => (
                <Leaf kind="The claim in full" title={title} sentence>
                  <Section title="As written">
                    <ClaimProse text={text} graph={graph} />
                  </Section>
                </Leaf>
              )),
            ],
          },
        ]
      : []),
    {
      id: "sources",
      title: "Where it comes from",
      read: evidence.data ? sectionStatus(passages) : sectionStatus(evidence),
      reading: "its sources",
      rows:
        passages.data && !cited.length
          ? [
              {
                id: "no-source",
                mark: <TypeMark type="Source" />,
                title: "No source is recorded",
                detail: "Nothing says where the claim came from",
                leaf: () => (
                  <Leaf title="No source is recorded" sentence>
                    <p className="ak-note">
                      The claim names no source and has no Sources section, so nothing here can back
                      it up.
                    </p>
                  </Leaf>
                ),
              },
            ]
          : cited.map((row, i) => citationRow(row, i, path, site)),
    },
    {
      id: "corroborated",
      title: "Backed up by",
      rows: corroborating.map((e) => {
        const source = scope?.data.source.find((s) => s.path === e.to);
        return {
          id: `corroborated:${e.to}`,
          record: source,
          mark: <TypeMark type="Source" />,
          title: source ? name(source) : e.to,
          detail: "Agrees with it. The claim keeps its own source and speaker",
          what: "Corroborates",
          leaf: () => <NoteLeaf path={e.to} />,
        };
      }),
    },
    { id: "disputes", title: "What disputes it", rows: against?.rows ?? [] },
    {
      id: "follow-ups",
      title: "Follow-ups",
      rows: follow.map((f) => followRow(f, followUps.today)),
    },
    {
      id: "connections",
      title: "Connected claims",
      read: evidence.data ? rel : undefined,
      reading: "what it connects to",
      rows: a && scope ? connections(a, scope) : [],
    },
    {
      id: "cited-by",
      title: "What relies on it",
      read: citers.read,
      reading: "what cites it",
      rows: citers.rows,
    },
    { id: "history", title: "History", rows: past?.rows ?? [] },
    {
      id: OWN,
      title: "The record itself",
      rows: [...(saved.row ? [saved.row] : []), fieldsRow(own, a, title, saved.fact)],
    },
  ];
  const incomplete = scope?.incomplete ?? evidence.data?.incomplete ?? [];
  const notes = [
    incomplete.length > 0 &&
      `Incomplete: not every ${incomplete.join(", ")} record was read, so relationships may be missing.`,
    ...citers.notes,
  ].filter(Boolean);
  const verdict: ReactNode = past?.replacedBy ? (
    <p>
      <b>No longer the current position.</b> Replaced by{" "}
      <LeafLink record={past.replacedBy as Root} />
      {past.replacedBy.validFrom && ` from ${shortDate(past.replacedBy.validFrom)}`}.
      {past.head && (
        <>
          {" "}
          That was replaced in turn: <LeafLink record={past.head as Root} /> holds the position now.
        </>
      )}
    </p>
  ) : expired ? (
    <p>
      <b>Expired.</b> It held until {shortDate(a?.validUntil)}.
    </p>
  ) : a?.status === "superseded" ? (
    <p>
      <b>Superseded.</b> {scope && "No record says what replaced it."}
    </p>
  ) : against?.blocking ? (
    <p>
      <b>Disputed.</b> {plural(against.blocking, "blocking conflict")} on it{" "}
      {against.blocking === 1 ? "is" : "are"} still open.
    </p>
  ) : null;
  const topics = own.memberConcepts?.slice().sort((x, y) => (name(x) < name(y) ? -1 : 1));
  const priority = a?.priority && a.priority !== "unset" ? a.priority : undefined;
  return (
    <NotePage
      record={own as Root}
      name={title}
      heads={["Part", "What it is", "How it stands"]}
      first={long ? undefined : "citation:0"}
      settling={!long && (evidence.data === undefined || passages.isPending) && !evidence.error}
      parts={parts}
      partial={notes.length ? notes.join(" ") : undefined}
      what="claim"
      masthead={
        <Masthead
          kind={
            <>
              <KindMark kind={own.kind} /> {own.kind ? sentence(own.kind) : NO_KIND}
              {own.kbId && <code className="ak-key">{own.kbId}</code>}
            </>
          }
          title={title}
          sentence
          facts={[
            { label: "Confidence", value: own.confidence && sentence(own.confidence) },
            { label: "Said by", value: a && (a.provenanceSpeaker ?? a.speaker) },
            {
              label: "Topics",
              wide: true,
              value:
                topics &&
                (topics.length ? (
                  <ul className="ak-names">
                    {topics.map((c) => (
                      <li key={c.path}>
                        <LeafLink record={c as Root} />
                      </li>
                    ))}
                  </ul>
                ) : (
                  "In no topic yet"
                )),
            },
            { label: "Holds from", value: a?.validFrom && <DateValue value={a.validFrom} /> },
            { label: "Holds until", value: a?.validUntil && <DateValue value={a.validUntil} /> },
            {
              label: "Status",
              value:
                a?.status && !["active", "superseded"].includes(a.status) && sentence(a.status),
            },
            { label: "Priority", value: priority && sentence(priority) },
            { label: "Horizon", value: a?.horizon && sentence(a.horizon) },
            { label: "Updated", value: a?.updatedAt && <DateValue value={a.updatedAt} /> },
          ]}
        >
          {verdict}
          {text && (
            <ClaimProse
              text={long ? opening(own.content) || `${text.slice(0, LONG)}…` : text}
              graph={graph}
            />
          )}
          {/* The reader shows the server's reason above the pane; a standalone page shows it here. */}
          {!embedded && own.workspace?.capabilities.readOnlyReason && (
            <p className="ak-note">{own.workspace.capabilities.readOnlyReason}</p>
          )}
        </Masthead>
      }
    />
  );
}

export default function AssertionPage() {
  const context = useViewContext();
  const path = context.kind === "node" ? context.ref.notePath : "";
  const own = useOwnRecord<Own>(noteRef(path), OWN_FIELDS);
  const read =
    own.data?.node?.ref.typeName === "Assertion"
      ? own
      : { ...own, data: own.data && { node: null } };
  return (
    <NoteView own={read} path={path} what="claim">
      {(node) => <ClaimPage key={path} own={node} path={path} />}
    </NoteView>
  );
}
