// Every relationship a trace read, as a list: the ones the map draws, the second paths between its
// records, the ones no direction could be given, and a source's own record of what was extracted.
// The open one names both records and each place that declares it.
import { Fragment, useState } from "react";
import type { ReactNode } from "react";
import {
  Band,
  Empty,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  NodeLink,
  Row,
  useLedgerSelection,
  useTypeColors,
} from "@rhizome/kit";
import { ArrowUpRight, Waypoints } from "lucide-react";
import { sentence } from "../lib/labels.ts";
import type { Extraction } from "./data.ts";
import { said } from "./graph.tsx";
import { edgeRole } from "./layout.ts";
import { edgeKey, kind, label, presentation } from "./model.ts";
import type { Record as KnowledgeRecord, Trace, TraceEdge } from "./model.ts";

const relation = (edge: TraceEdge) => sentence(edge.rel);
/** Bands in reading order: the trace's own steps, then what sits outside them. */
const ORDER = ["Related to the focus", "Upstream", "Downstream", "Second path"];
const rank = (role: string) => ORDER.findIndex((r) => role.startsWith(r)) >>> 0;
const NOT_COUNTED = "Not counted in the trace";

export function RecordMark({ record }: { record: KnowledgeRecord }) {
  const color = useTypeColors();
  return <Mark kind="type" color={color(record.__typename)} label={kind(record)} />;
}

export function Links({
  trace,
  records,
  extraction,
  total,
  partial,
  foot,
  onFocus,
}: {
  trace: Trace;
  records: KnowledgeRecord[];
  /** What a source records as extracted from it, and how many entries it has in all. */
  extraction: Extraction[];
  total: number;
  partial?: ReactNode;
  foot: ReactNode;
  onFocus: (path: string) => void;
}) {
  const byPath = new Map(records.map((record) => [record.path, record]));
  const all = new Set(trace.nodes.keys());
  const roles = new Map<string, TraceEdge[]>();
  for (const edge of trace.edges) {
    const role = edgeRole(edge, trace, all);
    roles.set(role, [...(roles.get(role) ?? []), edge]);
  }
  const bands = [
    ...[...roles].sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b)),
    ...(trace.listOnly.length ? [[NOT_COUNTED, trace.listOnly] as [string, TraceEdge[]]] : []),
  ];
  const [closed, setClosed] = useState<Record<string, boolean>>({});
  const edges = bands.flatMap(([role, rows]) => (closed[role] ? [] : rows));
  const extracted = closed.extraction ? [] : extraction;
  const selection = useLedgerSelection({
    ids: [...edges.map(edgeKey), ...extracted.map((_, i) => `extracted:${i}`)],
    param: "link",
  });
  const open = edges.find((e) => edgeKey(e) === selection.selected);
  const entry = extracted.find((_, i) => `extracted:${i}` === selection.selected);
  const toggle = (id: string) => setClosed((all) => ({ ...all, [id]: !all[id] }));
  const name = (path: string) => {
    const record = byPath.get(path);
    return path === trace.focus.path ? "the focus" : record ? label(record) : path;
  };
  /** The end a row is about: the record its step reached, never the focus itself. */
  const reached = new Map(
    [...trace.nodes.values()].flatMap((n) => (n.edge ? [[edgeKey(n.edge), n.record.path]] : [])),
  );
  const about = (edge: TraceEdge) =>
    reached.get(edgeKey(edge)) ?? (edge.from === trace.focus.path ? edge.to : edge.from);
  return (
    <Ledger
      label="Trace relationships"
      selection={selection}
      columns={[{ label: "Record" }, { label: "How it relates", width: "minmax(0, 1fr)" }]}
      partial={partial}
      foot={foot}
      leaf={
        open ? (
          <LinkLeaf
            key={edgeKey(open)}
            edge={open}
            role={bands.find(([, rows]) => rows.includes(open))?.[0] ?? ""}
            byPath={byPath}
            onFocus={onFocus}
          />
        ) : (
          entry && <ExtractionLeaf entry={entry} source={trace.focus} />
        )
      }
    >
      {bands.map(([role, rows]) => (
        <Fragment key={role}>
          <Band
            title={role}
            count={rows.length}
            open={!closed[role]}
            onToggle={() => toggle(role)}
          />
          {!closed[role] &&
            rows.map((edge) => {
              const record = byPath.get(about(edge));
              return (
                <Row
                  key={edgeKey(edge)}
                  id={edgeKey(edge)}
                  mark={record && <RecordMark record={record} />}
                  title={name(about(edge))}
                >
                  {said(edge, about(edge), name)}
                </Row>
              );
            })}
        </Fragment>
      ))}
      {total > 0 && (
        <Band
          key="extraction"
          title="Extraction history"
          count={total}
          note={extraction.length < total ? `the first ${extraction.length} are listed` : undefined}
          open={!closed.extraction}
          onToggle={() => toggle("extraction")}
        />
      )}
      {extracted.map((row, i) => (
        <Row
          key={`extracted:${i}`}
          id={`extracted:${i}`}
          mark={row.record && <RecordMark record={row.record} />}
          title={row.record ? label(row.record) : row.id}
        >
          {citing(row)}
        </Row>
      ))}
      {!trace.edges.length && !trace.listOnly.length && !total && (
        <Empty title="Nothing is linked to this record">
          What it cites, what cites it and what it names show here once they are recorded.
        </Empty>
      )}
    </Ledger>
  );
}

const citing = (row: Extraction) =>
  !row.record
    ? "Matches no claim, or several"
    : row.cites === true
      ? "Also cites this source"
      : row.cites === false
        ? "Does not cite this source"
        : "Citation not read within the query budget";

function Named({ record, path }: { record?: KnowledgeRecord; path: string }) {
  return record ? (
    <ul>
      <LeafItem
        mark={<RecordMark record={record} />}
        detail={
          <>
            {kind(record)} {record.aoId && <code className="ak-key">{record.aoId}</code>}
          </>
        }
      >
        <NodeLink node={record.ref} view={presentation(record)}>
          {label(record)}
        </NodeLink>
      </LeafItem>
    </ul>
  ) : (
    <span className="ak-key">{path}</span>
  );
}

const TraceFrom = ({
  record,
  onFocus,
}: {
  record: KnowledgeRecord;
  onFocus: (p: string) => void;
}) => (
  <LeafAction icon={<Waypoints />} shortcut="T" onClick={() => onFocus(record.path)}>
    Trace from here
  </LeafAction>
);
const Open = ({ record }: { record: KnowledgeRecord }) => (
  <LeafAction
    icon={<ArrowUpRight />}
    shortcut="Enter"
    node={record.ref}
    view={presentation(record)}
  >
    Open
  </LeafAction>
);

function LinkLeaf({
  edge,
  role,
  byPath,
  onFocus,
}: {
  edge: TraceEdge;
  role: string;
  byPath: Map<string, KnowledgeRecord>;
  onFocus: (path: string) => void;
}) {
  const from = byPath.get(edge.from);
  return (
    <Leaf
      kind="Relationship"
      title={relation(edge)}
      sentence
      facts={[
        { label: "From", value: <Named record={from} path={edge.from} /> },
        { label: "To", value: <Named record={byPath.get(edge.to)} path={edge.to} /> },
        { label: "Here", value: role },
        {
          label: "Authored in",
          count: edge.locations.length > 1 ? edge.locations.length : undefined,
          value: (
            <ul>
              {edge.locations.map((location) => {
                const node = location.ref ?? byPath.get(location.path)?.ref;
                const place = `${location.path} › ${location.section}`;
                return (
                  <LeafItem key={place}>
                    {node ? <NodeLink node={node}>{place}</NodeLink> : place}
                  </LeafItem>
                );
              })}
            </ul>
          ),
        },
      ]}
      actions={
        from && (
          <>
            <Open record={from} />
            <TraceFrom record={from} onFocus={onFocus} />
          </>
        )
      }
    >
      {role === NOT_COUNTED && (
        <p className="ak-note">
          Its declaration gives no direction the trace can follow, so the map leaves it out.
        </p>
      )}
    </Leaf>
  );
}

function ExtractionLeaf({ entry, source }: { entry: Extraction; source: KnowledgeRecord }) {
  return (
    <Leaf
      kind="Extraction"
      title={entry.record ? label(entry.record) : entry.id}
      sentence
      facts={[
        { label: "From", value: <Named record={source} path={source.path} /> },
        { label: "Citation", value: citing(entry) },
      ]}
      actions={entry.record && <Open record={entry.record} />}
    >
      <p className="ak-note">
        {label(source)} records this claim as extracted from it. That is not evidence of support.
      </p>
    </Leaf>
  );
}
