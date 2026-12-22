// Overview (SPEC-0117): what a scope holds and how its types link. One entry
// serves `workspace.overview` at All notes and `group.overview` for every
// display group. The table lists every type, and at All notes the folders of
// notes without one; its dots are the map's legend. The leaf holds the map, or
// its Matrix, over the open row. The counts, the links, and the folders are
// read apart, so one that fails leaves the others standing.
import {
  Band,
  Empty,
  Ledger,
  Section,
  Segmented,
  openCollection,
  useLedgerSelection,
  useViewContext,
  useViewPreference,
  type LedgerColumn,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useCallback, useMemo, type ReactNode } from "react";

import { UNTYPED, type LinkPair, type TypeSummary } from "./aggregate.ts";
import "./components.tsx";
import { embeddedTypes, folderLines, pluralLabelOf, type FolderLine } from "./members.ts";
import {
  EmbeddedLeaf,
  FolderLeaf,
  OutsideLeaf,
  TypeLeaf,
  type LeafContext,
} from "./overview-leaf.tsx";
import { GroupAnswer, WorkspaceAnswer } from "./overview-answer.tsx";
import { ScopeMap, useMapDrawing, useMapFocus, useMapWidth } from "./overview-map.tsx";
import { ScopeMatrix } from "./overview-matrix.tsx";
import { fmt } from "./overview-parts.tsx";
import { entryRow, headingsOf } from "./overview-rows.tsx";
import { useRememberedOpen } from "./remembered.ts";
import { linkModel, mapNodes, NO_TYPE, outsideTypes, scopeOf, type Scope } from "./scope.ts";
import { blockStatus, useAggregatePart, useScopeModel, type BlockStatus } from "./scope-load.ts";

type Mode = "map" | "matrix";

const MAP: Mode = "map";

const MODE = {
  defaultValue: MAP,
  validate: (value: unknown): value is Mode => value === "map" || value === "matrix",
};

const NO_PAIRS: readonly LinkPair[] = [];

const NO_SUMMARIES: ReadonlyMap<string, TypeSummary> = new Map();

const NO_FOLDERS: readonly FolderLine[] = [];

/** Past this many types the map draws only the open row's band type by type. */
const MAP_TYPES = 24;

/** The map or the Matrix over the leaf, with one line that says how to read it. */
function Cover({
  mode,
  onMode,
  status,
  children,
}: {
  mode: Mode;
  onMode: (mode: Mode) => void;
  status: BlockStatus;
  children: ReactNode;
}) {
  return (
    <div className="ov-cover">
      <div className="ov-cover-head">
        <p className="ov-legend">
          {mode === "map" ? "Sized by notes" : "Links"}
          <span>
            <i data-kind="relation" />
            relations
          </span>
          <span>
            <i data-kind="plain" />
            in the text
          </span>
        </p>
        <Segmented
          label="Map or matrix"
          value={mode}
          options={[
            { value: "map", label: "Map" },
            { value: "matrix", label: "Matrix" },
          ]}
          onChange={onMode}
        />
      </div>
      {status.status === "ready" ? (
        children
      ) : (
        <Section title="Map" className="ov-cover-state" status={status} what="the links" />
      )}
    </div>
  );
}

/** The third column names a status only where some type has one. */
const columnsOf = (staged: boolean): LedgerColumn[] => [
  { label: "Type", width: "minmax(0, 1.35fr)" },
  { label: "Notes", width: "56px", align: "end" },
  { label: staged ? "Status" : "", width: "minmax(0, 1fr)" },
  { label: "Changed", width: "58px", align: "end" },
];

function OverviewPage({ scope }: { scope: Scope }) {
  const data = useScopeModel(scope);
  const links = useAggregatePart("links");
  const folders = useAggregatePart("folders");
  const remembered = useRememberedOpen("overview.expanded");
  const mode = useViewPreference("overview.mode", MODE);
  const { ref: canvas, width } = useMapWidth();
  const { model } = data;
  const summaries = data.summaries ?? NO_SUMMARIES;
  const pairs = links.data?.links ?? NO_PAIRS;
  const workspace = scope.kind === "workspace";
  const rebuilding = Boolean(data.facts?.rebuilding);
  const status = blockStatus(data.reads);

  const labelOf = useCallback(
    (type: string) =>
      type === UNTYPED
        ? NO_TYPE
        : (model?.types.get(type)?.label ?? pluralLabelOf(type, summaries.get(type)?.pluralLabel)),
    [model, summaries],
  );

  const outside = useMemo(() => (model ? outsideTypes(model, pairs) : []), [model, pairs]);

  const lines = useMemo(
    () => (workspace ? folderLines(folders.data?.folders ?? [], summaries) : NO_FOLDERS),
    [workspace, folders.data, summaries],
  );

  const embedded = useMemo(
    () => (workspace ? embeddedTypes(summaries) : []),
    [workspace, summaries],
  );

  const headings = useMemo(
    () =>
      model && !rebuilding
        ? headingsOf(
            model,
            (band) => remembered.choices[band.label] ?? true,
            outside,
            lines,
            embedded,
          )
        : [],
    [model, rebuilding, remembered.choices, outside, lines, embedded],
  );

  const entries = useMemo(
    () => headings.flatMap((heading) => (heading.open ? heading.entries : [])),
    [headings],
  );

  const ids = useMemo(() => entries.map((entry) => entry.id), [entries]);
  const selection = useLedgerSelection({ ids, param: "open" });
  const entry = entries.find((candidate) => candidate.id === selection.selected);

  // The bands the map draws as one node: closed ones, and in a large scope all but the open row's.
  const crowded = (model?.types.size ?? 0) - (model?.empty.length ?? 0) > MAP_TYPES;
  const openBand = entry?.kind === "type" ? entry.band : null;

  const nodes = useMemo(
    () =>
      model
        ? mapNodes(
            model,
            (band) =>
              !(remembered.choices[band.label] ?? true) || (crowded && band.id !== openBand),
          )
        : [],
    [model, remembered.choices, crowded, openBand],
  );

  const linked = useMemo(() => linkModel(nodes, pairs), [nodes, pairs]);
  const drawing = useMapDrawing(nodes, linked, outside, labelOf, width);

  const selectedNode = useMemo(() => {
    if (!entry || entry.kind === "embedded") return null;

    if (entry.kind === "folder") return UNTYPED;

    if (entry.kind === "outside") return entry.outside.type;

    return nodes.find((node) => node.types.includes(entry.node.id))?.id ?? null;
  }, [entry, nodes]);

  const mapFocus = useMapFocus(selectedNode);

  const onNode = (id: string) => {
    const band = model?.bands.find((candidate) => candidate.id === id);

    if (band) {
      remembered.setOpen(band.label, true);
      const first = band.members.at(0);

      if (first) selection.select(first.id);

      return;
    }

    const row = entries.find(
      (candidate) =>
        candidate.id === id ||
        candidate.id === `outside:${id}` ||
        (id === UNTYPED && candidate.kind === "folder"),
    );

    if (row) selection.select(row.id);
    else openCollection(id);
  };

  const choose = (next: Mode) => void mode.set(next).catch(() => {});

  // One type alone, or types nothing joins, make no map: the leaf lists the links there are.
  const drawn = linked.edges.length > 0;
  const linkStatus = blockStatus([links.read]);

  const cover =
    linkStatus.status !== "ready" || drawn ? (
      <Cover mode={mode.value} onMode={choose} status={linkStatus}>
        {model && mode.value === "matrix" ? (
          <ScopeMatrix
            nodes={nodes}
            links={linked}
            outside={workspace ? null : outside}
            selected={selectedNode}
            onSelect={onNode}
          />
        ) : (
          model && (
            <ScopeMap
              model={model}
              drawing={drawing}
              summaries={summaries}
              selected={selectedNode}
              canvas={canvas}
              labelOf={labelOf}
              onSelect={(id, { keyboard }) => {
                if (keyboard) mapFocus.current = id;
                onNode(id);
              }}
            />
          )
        )}
      </Cover>
    ) : null;

  const { selected, select } = selection;
  const onMap = drawn && selected ? () => select(selected, { push: true }) : null;

  const leaf = () => {
    if (!model || !entry) return null;

    const context: LeafContext = {
      model,
      pairs,
      summaries,
      cover,
      labelOf,
      onType: onNode,
    };

    switch (entry.kind) {
      case "type":
        return <TypeLeaf node={entry.node} context={context} />;
      case "outside":
        return <OutsideLeaf outside={entry.outside} context={context} />;
      case "folder":
        return <FolderLeaf line={entry.line} context={context} />;
      case "embedded":
        return <EmbeddedLeaf type={entry.type} context={context} />;
    }
  };

  const staged = useMemo(
    () => [...(model?.types.values() ?? [])].some((node) => node.stats?.lifecycle),
    [model],
  );

  const columns = useMemo(() => columnsOf(staged), [staged]);

  const failed = [
    ...(links.error ? ["the links"] : []),
    ...(workspace && folders.error ? ["the folders"] : []),
  ];

  return (
    <main className="ov-page">
      <Ledger
        label={workspace ? "All notes by type" : `${scope.group} by type`}
        columns={columns}
        selection={selection}
        status={status}
        what="the types"
        partial={failed.length > 0 && `Could not read ${failed.join(" or ")}.`}
        onRetry={() => {
          if (links.error) void links.refetch();

          if (folders.error) void folders.refetch();
        }}
        answer={
          model && data.facts && !rebuilding ? (
            workspace ? (
              <WorkspaceAnswer facts={data.facts} onMap={onMap} />
            ) : (
              <GroupAnswer model={model} onMap={onMap} />
            )
          ) : null
        }
        leaf={leaf()}
      >
        {headings.flatMap((heading) => [
          heading.title && (
            <Band
              key={`band:${heading.key}`}
              title={heading.title}
              count={heading.count === undefined ? undefined : fmt(heading.count)}
              open={heading.open}
              onToggle={heading.band && (() => remembered.setOpen(heading.title, !heading.open))}
            />
          ),
          ...(heading.open && model
            ? heading.entries.map((each) => entryRow(each, model, labelOf))
            : []),
        ])}
        {data.missing && !workspace && (
          <Empty key="missing" title={`No group named ${scope.group}`}>
            It may have been renamed. The sidebar lists the groups there are.
          </Empty>
        )}
        {rebuilding && (
          <Empty key="rebuilding" title="The index is rebuilding">
            Types and counts appear when it finishes.
          </Empty>
        )}
        {model && !rebuilding && headings.length === 0 && (
          <Empty key="none" title="No types yet">
            Notes are listed here by type once the ontology names one.
          </Empty>
        )}
      </Ledger>
    </main>
  );
}

export default function Overview(_props: ViewModuleProps) {
  const context = useViewContext();
  const scope = useMemo(() => scopeOf(context), [context]);

  if (!scope)
    return (
      <main className="gv-page">
        <p className="gv-state" role="status">
          Open this view from All notes or a display group.
        </p>
      </main>
    );

  return <OverviewPage scope={scope} />;
}
