// Trace: one record in the middle, what it rests on to the left and what rests on it to the right,
// or the same relationships as a list. Without a record to start from, it lists the ones to choose.
import { contextOf } from "./lib/contexts.ts";
import {
  Band,
  DisclosureIcon,
  Empty,
  Ledger,
  NodeLink,
  Row,
  Section,
  Segmented,
  graphql,
  sectionStatus,
  setViewParams,
  useGraphQL,
  useViewParams,
  workspaceViewHref,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useQuery } from "@tanstack/react-query";
import { Fragment, useState } from "react";
import type { ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import {
  DIRECTORY_QUERY,
  NATIVE_DIRECTORY_QUERY,
  createReader,
  directory,
  type DirectoryData,
  type NativeDirectoryData,
} from "./trace/data.ts";
import { Graph, Legend } from "./trace/graph.tsx";
import { readTypeSpecs, useModelBindings } from "./data.tsx";
import { plural } from "./lib/labels.ts";
import { NoMatch, useFreshnessNote } from "./parts.tsx";
import { Count, Find, PageHead, Rule, Tools } from "./sheet.tsx";
import { depth, label, queryBudget } from "./trace/model.ts";
import type { Record as KnowledgeRecord, Stop } from "./trace/model.ts";
import { Links, RecordMark } from "./trace/links.tsx";
import { traverse } from "./trace/traverse.ts";
import "./trace/style.css";

const HOPS = [1, 2, 3].map((n) => ({
  value: String(n),
  label: String(n),
  description: `${n} ${n === 1 ? "hop" : "hops"}`,
}));
const KNOWLEDGE = ["Assertion", "Source", "Concept", "Artifact"];
const NATIVE_GRAPH = new Set([
  "KbItem",
  "KbClaim",
  "KbRule",
  "KbAttribute",
  "KbTransition",
  "KbCheck",
]);
/** The picker's groups, and the bands of the list a trace starts from. */
const TYPES: [string, (type: string) => boolean][] = [
  ["Claims", (t) => t === "Assertion"],
  ["Sources", (t) => t === "Source"],
  ["Topics", (t) => t === "Concept"],
  ["Artifacts", (t) => t === "Artifact"],
  ["Graph model", (t) => NATIVE_GRAPH.has(t)],
  ["Product model", (t) => !KNOWLEDGE.includes(t) && !NATIVE_GRAPH.has(t)],
];
const grouped = (records: KnowledgeRecord[]) =>
  TYPES.map(([title, holds]) => ({
    title,
    rows: records.filter((r) => holds(r.__typename)),
  })).filter((g) => g.rows.length);

const TITLE = "Trace";
const ABOUT = "What a record rests on, and what rests on it, one step at a time.";
const focusQuery = (model: boolean) => `query TraceFocus($ref: String!) {
  node(ref: $ref) {
    __typename path title ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }
    ... on Assertion { kbId headline }
    ... on Source { kbId headline name }
    ... on Concept { kbId headline name }
    ... on Artifact { kbId headline name }
    ... on KbItem { kbId name }
    ... on KbClaim { kbId headline }
    ... on KbRule { kbId }
    ... on KbAttribute { kbId name }
    ... on KbTransition { kbId name }
    ... on KbCheck { kbId }
    ${model ? "... on AOKBModelRecord { aoValue }" : ""}
  }
}`;
function TraceBody({
  records: listedRecords,
  capped,
  configuration,
  model,
  nativeGraph,
}: {
  records: KnowledgeRecord[];
  capped: boolean;
  configuration: ViewModuleProps["configuration"];
  model: boolean;
  nativeGraph: boolean;
}) {
  const params = useViewParams();
  const focusPath = typeof params.focus === "string" && params.focus ? params.focus : undefined;
  const listedFocus = listedRecords.find((r) => r.path === focusPath);
  const lookup = useGraphQL<{
    node:
      | (Omit<KnowledgeRecord, "kbId"> & { kbId?: string | null; aoValue?: string | null })
      | null;
  }>(focusQuery(model), { ref: focusPath ?? "" }, { enabled: !!focusPath && !listedFocus });
  const found = lookup.data?.node;
  const extra: KnowledgeRecord | undefined =
    found &&
    found.path === focusPath &&
    (KNOWLEDGE.includes(found.__typename) ||
      NATIVE_GRAPH.has(found.__typename) ||
      found.aoValue !== undefined)
      ? { ...found, kbId: found.kbId ?? found.aoValue ?? null }
      : undefined;
  const records = extra && !listedFocus ? [...listedRecords, extra] : listedRecords;
  const focus = listedFocus ?? extra;
  const up = depth(params.up),
    down = depth(params.down);
  const mentions = params.mentions !== false;
  const expanded = new Set(
    typeof params.expand === "string"
      ? params.expand.split(",").filter((key) => /^(f|[ud][1-3])$/.test(key))
      : [],
  );
  const budget = queryBudget(configuration?.queryBudget);
  const [active, setActive] = useState<string | null>(null);
  const result = useQuery({
    queryKey: ["kb-trace", records, focusPath, up, down, mentions, budget, model, nativeGraph],
    enabled: !!focus,
    queryFn: async () => {
      if (!focus) throw new Error("Choose a record to trace.");
      const reader = createReader(graphql, records, budget, model, nativeGraph);
      const trace = await traverse(focus, { up, down, mentions, budget }, reader.read);
      if (capped)
        trace.stop ??= {
          direction: "the requested scope",
          hop: 0,
          reason: "field",
          detail:
            "The reference directory reached its 200-identities-per-type ceiling; relationships outside that directory may be unavailable.",
        };
      const reached = [...trace.nodes.values()].map((n) => n.record);
      const [specs, history] = await Promise.all([
        readTypeSpecs(
          reached.flatMap((r) =>
            KNOWLEDGE.includes(r.__typename) || NATIVE_GRAPH.has(r.__typename)
              ? []
              : [r.__typename],
          ),
        ),
        reader.extraction(focus.path),
      ]);
      for (const r of reached) r.kind = specs[r.__typename]?.label;
      const source = reader.cache.get(focus.path);
      return {
        trace,
        history,
        connectionsRef:
          source?.__typename === "Assertion" ? source.connectionsSection?.ref : undefined,
        extractionTotal:
          source?.__typename === "Source" ? (source.extractedAssertionIds?.length ?? 0) : 0,
      };
    },
  });
  const refocus = (path: string) => {
    setActive(null);
    setViewParams({ focus: path, expand: "" });
  };
  const expand = (key: string) => {
    if (expanded.has(key)) expanded.delete(key);
    else expanded.add(key);
    setViewParams({ expand: [...expanded].join(",") });
  };
  const trace = result.data?.trace;
  const freshness = useFreshnessNote();
  const list = params.rows === true;
  const href = workspaceViewHref("kb.trace", contextOf("kb.trace"), {
    focus: focusPath ?? "",
    up,
    down,
    expand: [...expanded].join(","),
    rows: list,
    mentions,
  });
  const tools = (
    <Tools>
      <span className="ak-pick ao-trace-picker">
        <select
          aria-label="Trace focus"
          value={focusPath ?? ""}
          onChange={(event) => refocus(event.target.value)}
        >
          {!focus && <option value={focusPath ?? ""}>{focusPath || "Choose a record"}</option>}
          {grouped(records).map((group) => (
            <optgroup label={group.title} key={group.title}>
              {group.rows.map((r) => (
                <option key={r.path} value={r.path}>
                  {label(r)}
                </option>
              ))}
            </optgroup>
          ))}
        </select>
        <ChevronDown size={14} aria-hidden />
      </span>
      <Segmented
        showLabel
        label="Upstream"
        value={String(up)}
        options={HOPS}
        onChange={(value) => setViewParams({ up: Number(value), expand: "" })}
      />
      <Segmented
        showLabel
        label="Downstream"
        value={String(down)}
        options={HOPS}
        onChange={(value) => setViewParams({ down: Number(value), expand: "" })}
      />
      <label className="ao-trace-mentions">
        <input
          type="checkbox"
          checked={mentions}
          onChange={(event) => setViewParams({ mentions: event.target.checked })}
        />
        Topic mentions
      </label>
      {trace && (
        <span className="ak-tools-end" role="status">
          {plural(trace.nodes.size, "record")}, {plural(trace.edges.length, "relationship")}
        </span>
      )}
    </Tools>
  );
  const notes = [
    capped &&
      "The record menu holds the first 200 of each type, so a link to a record past those may stay unresolved.",
    model && freshness,
    trace?.stop && stopped(trace.stop, budget),
  ].filter((note) => typeof note === "string");
  const page = (children: ReactNode, tabs = false) => (
    <main className="ak-sheet ao-trace">
      <PageHead
        title={TITLE}
        about={ABOUT}
        tabs={
          tabs
            ? {
                label: "Trace as",
                value: list ? "links" : "map",
                options: [
                  { value: "map", label: "Map" },
                  { value: "links", label: "Links", count: trace?.edges.length },
                ],
                onChange: (value) => setViewParams({ rows: value === "links" }),
              }
            : undefined
        }
      />
      {children}
    </main>
  );
  const chooser = (
    <Chooser records={records} capped={capped} onFocus={refocus} missing={focusPath} />
  );
  if (!focusPath) return page(chooser);
  if (!focus && !lookup.isPending && !lookup.error) return page(chooser);
  if (!focus)
    return page(
      <div className="ak-document">
        {tools}
        <Section title="Find the record" status={sectionStatus(lookup)} what="the record" />
      </div>,
    );
  const link = (
    <a className="ak-foot-end" href={href}>
      Link to this trace
    </a>
  );
  if (!trace)
    return page(
      <div className="ak-document">
        {tools}
        <Section title="Relationship navigation" status={sectionStatus(result)} what="the trace" />
      </div>,
      true,
    );
  if (list)
    return page(
      <>
        {tools}
        <Links
          trace={trace}
          records={[...records, ...[...trace.nodes.values()].map((n) => n.record)]}
          extraction={focus.__typename === "Source" ? (result.data?.history ?? []) : []}
          total={result.data?.extractionTotal ?? 0}
          partial={notes.length > 0 && notes.join(" ")}
          foot={link}
          onFocus={refocus}
        />
      </>,
      true,
    );
  return page(
    <>
      {tools}
      {notes.map((note) => (
        <Rule key={note} alert>
          {note}
        </Rule>
      ))}
      <section className="ao-trace-room" aria-label="Relationship navigation">
        <Graph
          trace={trace}
          up={up}
          down={down}
          expanded={expanded}
          onExpand={expand}
          onFocus={refocus}
          active={active}
          onActive={setActive}
        />
        <details className="ao-trace-details">
          <summary>
            <DisclosureIcon open={false} />
            What this trace can and cannot show
            {trace.diagnostics.length > 0 && ` · ${plural(trace.diagnostics.length, "diagnostic")}`}
          </summary>
          <p>
            A line joins a record to the one it was reached from, and its arrow points the way the
            link was written. A column shows six records until you ask for the rest. A trace reads
            at most {budget} records.
          </p>
          <p>
            Only links the model knows a direction for are followed. The others are at the end of
            the Links tab, and any in the record’s own Connections section stay there.
          </p>
          {result.data?.connectionsRef && (
            <NodeLink node={result.data.connectionsRef}>
              Open this record’s Connections section
            </NodeLink>
          )}
          {trace.diagnostics.length > 0 && (
            <ul>
              {trace.diagnostics.map((message) => (
                <li key={message}>{message}</li>
              ))}
            </ul>
          )}
        </details>
      </section>
      <div className="ao-trace-foot">
        <Legend />
        {link}
      </div>
    </>,
    true,
  );
}

/** Why a trace is not whole, in one sentence. */
const stopped = (stop: Stop, budget: number) => {
  const where = `${stop.direction}${stop.hop === 0 || stop.direction === "related records" ? "" : ` hop ${stop.hop}`}`;
  return `${
    stop.reason === "budget"
      ? `Incomplete: the query stopped at its ${budget}-record budget while reading ${where}.`
      : `Incomplete: a bounded relationship read stopped while reading ${where}. ${stop.detail}`
  } Counts cover only what was read. Trace fewer hops, or start from a closer record.`;
};

/** Where a trace starts when no link names a record. */
function Chooser({
  records,
  capped,
  missing,
  onFocus,
}: {
  records: KnowledgeRecord[];
  capped: boolean;
  /** The path a link asked for, when no record has it. */
  missing?: string;
  onFocus: (path: string) => void;
}) {
  const { find: raw } = useViewParams();
  const find = typeof raw === "string" ? raw : "";
  const text = find.trim().toLocaleLowerCase();
  const rows = text
    ? records.filter((r) =>
        `${label(r)} ${r.headline ?? ""} ${r.kbId ?? ""}`.toLocaleLowerCase().includes(text),
      )
    : records;
  return (
    <Ledger
      label="Records to trace"
      columns={[{ label: "Choose a record to trace" }]}
      partial={
        missing
          ? `No record named ${missing} here. Choose another below.`
          : capped && "Only the first 200 records of each type are listed."
      }
      answer={
        records.length > 0 && (
          <Tools>
            <Find
              value={find}
              onChange={(value) => setViewParams({ find: value || null }, { replace: true })}
              placeholder="Find a record"
              label="Find a record"
            />
            <Count n={rows.length} one="record" />
          </Tools>
        )
      }
    >
      {grouped(rows).map((group) => (
        <Fragment key={group.title}>
          <Band title={group.title} count={group.rows.length} />
          {group.rows.map((r) => (
            <Row
              key={r.path}
              id={r.path}
              mark={<RecordMark record={r} />}
              title={label(r)}
              onOpen={() => onFocus(r.path)}
            />
          ))}
        </Fragment>
      ))}
      {!records.length && (
        <Empty title="Nothing to trace yet">
          Once the knowledge base has claims, sources or topics, start from any of them here to see
          what it rests on.
        </Empty>
      )}
      {records.length > 0 && !rows.length && <NoMatch what="record" />}
    </Ledger>
  );
}

export default function TracePage({ configuration }: ViewModuleProps) {
  const query = useGraphQL<DirectoryData>(DIRECTORY_QUERY);
  const nativeQuery = useGraphQL<NativeDirectoryData>(NATIVE_DIRECTORY_QUERY);
  const bindings = useModelBindings();
  const hasNative = Boolean(
    nativeQuery.data &&
    Object.values(nativeQuery.data).some((rows) => Array.isArray(rows) && rows.length > 0),
  );
  return query.data && !query.error && bindings.data && !nativeQuery.isPending ? (
    <TraceBody
      {...directory(query.data, nativeQuery.data)}
      configuration={configuration}
      model={bindings.data.ready}
      nativeGraph={hasNative}
    />
  ) : (
    <main className="ak-sheet ao-trace">
      <PageHead title={TITLE} about={ABOUT} />
      <Ledger
        label="Records to trace"
        what="the records"
        columns={[{ label: "Choose a record to trace" }]}
        status={sectionStatus(query, bindings)}
      />
    </main>
  );
}
