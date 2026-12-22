import { contextOf } from "./lib/contexts.ts";
import { useMemo, useState } from "react";
import type { ReactNode } from "react";
import {
  Count as Tally,
  DisclosureIcon,
  Empty,
  Ledger,
  NodeLink,
  Section,
  sectionStatus,
  usePageNavigation,
  useViewParams,
  useViewPreference,
  workspaceViewHref,
} from "@rhizome/kit";
import { Button } from "@rhizome/ui";
import { badges, name, refKey } from "./lib/knowledge.ts";
import type { Assertion, RecordLink } from "./lib/knowledge.ts";
import type { Edge } from "./lib/relations.ts";
import { useList, type ListData } from "./list-data.ts";
import { useBindingFreshness } from "./data.tsx";
import { GAPS, membership } from "./lib/site.ts";
import { KNOWN_CONFIDENCE, STORED_LABEL, breakdown } from "./lib/kinds.ts";
import { sentence } from "./lib/labels.ts";
import { useProductLabels } from "./area-tabs.tsx";
import { productLabel } from "./lib/decisions.ts";
import { Chip, Count, Find, Pick, SheetPage, Tools } from "./sheet.tsx";
import "./knowledge.css";

/** Today's local date as YYYY-MM-DD (what "en-CA" formats), without an Intl formatter per call. */
export const today = (d = new Date()) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
/** What a page over the model says when its bindings are not ready. */
export function useFreshnessNote() {
  const freshness = useBindingFreshness().data;
  return freshness && freshness.state !== "ready" ? freshness.notice : undefined;
}
/** Shown wherever model data appears: published bindings that are not ready are never
 * presented as current. Nothing while reading or when ready. */
export function ModelFreshness({ className = "ak-footnote" }: { className?: string }) {
  const freshness = useBindingFreshness().data;
  return freshness && freshness.state !== "ready" ? (
    <p className={className} role="status">
      {freshness.notice}
    </p>
  ) : null;
}
// One formatter for every date cell; building one per cell cost 55 ms per render of a long list.
const DATE = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  year: "numeric",
  timeZone: "UTC",
});
const DAY = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
/** A recorded date. `short` leaves the year out while it is this year. */
export function DateValue({ value, short = false }: { value?: string | null; short?: boolean }) {
  const time = value ? Date.parse(value) : NaN;
  const format = short && value?.startsWith(today().slice(0, 4)) ? DAY : DATE;
  return (
    <span title={value || undefined}>
      {Number.isFinite(time) ? format.format(time) : value || "Not recorded"}
    </span>
  );
}
export function Record({ record }: { record: RecordLink }) {
  const view =
    record.ref.typeName === "Assertion"
      ? "kb.assertion"
      : record.ref.typeName === "Source"
        ? "kb.source"
        : undefined;
  return (
    <NodeLink className="link-title" node={record.ref} view={view}>
      {record.ref.typeName === "Concept" ? record.title || name(record) : name(record)}
    </NodeLink>
  );
}
export function TraceLink({ record }: { record: RecordLink }) {
  const { openView } = usePageNavigation();
  return (
    <a
      className="text-link underline-offset-2 hover:underline"
      href={workspaceViewHref("kb.trace", contextOf("kb.trace"), {
        focus: refKey(record.ref),
      })}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey) return;
        e.preventDefault();
        openView("kb.trace", contextOf("kb.trace"), { focus: refKey(record.ref) });
      }}
    >
      Open in Trace
    </a>
  );
}
export function StatusBadges({ a, edges }: { a: Assertion; edges: Edge[] }) {
  return (
    <>
      {badges(a, edges, today()).map((label) => (
        <span key={label} className="ak-status">
          {label}
        </span>
      ))}
    </>
  );
}
export function Field({ label, children }: { label: string; children?: ReactNode }) {
  return (
    <div className="ak-field">
      <dt>{label}</dt>
      <dd>{children || "Not recorded"}</dd>
    </div>
  );
}
/** A list of claims or topics: its title and tabs on the header line, and the read its rows need. */
export function Page({
  title,
  about,
  concepts = false,
  children,
}: {
  title: string;
  about: string;
  concepts?: boolean;
  children: (state: {
    data: ListData;
    edges: Edge[];
    searching: boolean;
    partial?: string;
  }) => ReactNode;
}) {
  const params = useViewParams();
  const filters = useFilters();
  const searchBody = !concepts && !!filters.find.trim() && params.match !== "name";
  const query = useList(concepts, searchBody);
  const state = query.data;
  return (
    <SheetPage title={title} about={about}>
      {state && !query.error ? (
        children({
          ...state,
          searching: query.isPlaceholderData,
          partial: state.incomplete.length
            ? `Incomplete: not every ${state.incomplete.join(", ")} record was read. References cover the records read; unresolved IDs may lie outside them.`
            : undefined,
        })
      ) : (
        <Ledger
          label={title}
          what={title.toLowerCase()}
          columns={[{ label: title }]}
          status={sectionStatus(query)}
        />
      )}
    </SheetPage>
  );
}
/** The shared membership (D1) over the evidence read: a link in either direction. */
export function useMembership<T extends ListData | undefined>(data: T) {
  return useMemo(
    () =>
      data
        ? membership(
            data.concept,
            data.assertion.map((a) => a.path),
          )
        : undefined,
    [data],
  ) as T extends ListData
    ? ReturnType<typeof membership>
    : ReturnType<typeof membership> | undefined;
}
const text = (v: unknown, fallback = "") => (typeof v === "string" ? v : fallback);
export function useFilters() {
  const params = useViewParams();
  return {
    find: text(params.find),
    concept: text(params.concept),
    sort: text(params.sort, "title-asc"),
    assertionKind: text(params.assertionKind),
    confidence: text(params.confidence),
    gap: text(params.gap),
    product: text(params.product),
  };
}
/** Every stored confidence among `rows` with its count, the known ones first. */
function confidences(rows: { confidence?: string | null }[]) {
  const counts = new Map<string, number>();
  for (const { confidence } of rows)
    if (confidence) counts.set(confidence, (counts.get(confidence) ?? 0) + 1);
  const rank = (v: string) => KNOWN_CONFIDENCE.indexOf(v) + 1 || KNOWN_CONFIDENCE.length + 1;
  return [...counts]
    .sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b))
    .map(([value, count]) => ({ value, label: sentence(value), count }));
}
/** The line above a list: a search, then one menu per filter, which turns into a chip while it is
 * on, and at the end what they leave and `trailing`. */
export function Filters({
  data,
  topics = true,
  rows,
  products = [],
  count,
  unit = "assertion",
  trailing,
  pinned,
}: {
  data: ListData;
  topics?: boolean;
  /** The claims shown, for the counts beside each kind and stored confidence. */
  rows?: Parameters<typeof breakdown>[0];
  products?: string[];
  count?: number;
  unit?: string;
  trailing?: ReactNode;
  /** A pin the list holds beside its filters (a comparison), shown and cleared as one. */
  pinned?: { label: ReactNode; clear: Record<string, null> };
}) {
  const productLabels = useProductLabels();
  const { find, concept, assertionKind, confidence, gap, product } = useFilters();
  const { setViewParams } = usePageNavigation();
  const kinds = useMemo(() => breakdown(rows ?? []), [rows]);
  const topic = (c: ListData["concept"][number]) => c.name || c.title || name(c);
  const chosen = concept ? data.concept.find((c) => c.path === concept) : undefined;
  const active =
    pinned || find || concept || assertionKind || confidence || gap || (product && products.length);
  return (
    <Tools>
      <Find
        value={find}
        placeholder={`Find ${unit}s`}
        onChange={(value) => setViewParams({ find: value || null })}
      />
      {(topics || concept) && (
        <Pick
          label="Topic"
          clear="the topic filter"
          all="All topics"
          value={concept}
          shown={chosen ? topic(chosen) : undefined}
          options={data.concept
            .map((c) => ({ value: c.path, label: topic(c) }))
            .sort((a, b) => a.label.localeCompare(b.label))}
          onChange={(value) => setViewParams({ concept: value })}
        />
      )}
      <Pick
        label="Kind"
        clear="the kind filter"
        all="All kinds"
        value={assertionKind}
        shown={sentence(assertionKind)}
        options={kinds.groups.flatMap((g) =>
          g.kinds.flatMap((k) =>
            k.kind
              ? [{ value: k.kind, label: sentence(k.kind), count: k.count, group: g.label }]
              : [],
          ),
        )}
        onChange={(value) => setViewParams({ assertionKind: value })}
      />
      <Pick
        label="Stored confidence"
        clear="the confidence filter"
        all="Any confidence"
        value={confidence}
        shown={
          confidence === "hypothesis,guess"
            ? STORED_LABEL
            : `Stored confidence: ${confidence.split(",").join(" or ")}`
        }
        options={confidences(rows ?? [])}
        onChange={(value) => setViewParams({ confidence: value })}
      />
      {gap && (
        <Chip label="the gap filter" onClear={() => setViewParams({ gap: null })}>
          {GAPS.find((g) => g.id === gap)?.label ?? gap}
        </Chip>
      )}
      {products.length > 0 && (
        <Pick
          label="Product tag"
          clear="the product filter"
          all="All products"
          value={product}
          shown={productLabel(productLabels, product)}
          options={products.map((slug) => ({
            value: slug,
            label: productLabel(productLabels, slug),
          }))}
          onChange={(value) => setViewParams({ product: value })}
        />
      )}
      {pinned && (
        <Chip label="the comparison" onClear={() => setViewParams(pinned.clear)}>
          {pinned.label}
        </Chip>
      )}
      {active && <ClearFilters />}
      {count !== undefined && <Count n={count} one={unit} />}
      {trailing}
    </Tools>
  );
}
export function ClearFilters() {
  const { setViewParams } = usePageNavigation();
  const declared = useViewParams();
  return (
    <button
      type="button"
      className="ak-clear"
      onClick={() =>
        setViewParams(
          Object.fromEntries(
            [
              "find",
              "concept",
              "assertionKind",
              "confidence",
              "gap",
              "product",
              "compare",
              "with",
              "mode",
              "match",
              "recordFolder",
              "topic",
              "area",
            ]
              .filter((k) => k in declared)
              .map((k) => [k, null]),
          ),
        )
      }
    >
      Clear filters
    </button>
  );
}
/** A list whose filters leave nothing, with the way back. */
export const NoMatch = ({ what }: { what: string }) => (
  <Empty title={`No ${what} match these filters`}>
    <ClearFilters />
  </Empty>
);
export function Fold({
  title,
  count,
  children,
  defaultOpen = true,
}: {
  title: string;
  count?: number;
  children: ReactNode;
  defaultOpen?: boolean;
}) {
  const pref = useViewPreference(`group.${title}`, {
    defaultValue: defaultOpen,
    validate: (v: unknown): v is boolean => typeof v === "boolean",
  });
  return (
    <section className="ak-fold">
      <button
        className="ak-fold-title"
        aria-expanded={pref.value}
        disabled={pref.loading}
        onClick={() => {
          void pref.set(!pref.value).catch(() => {});
        }}
      >
        <DisclosureIcon open={pref.value} />
        {title}
        {count !== undefined && <Tally>{count}</Tally>}
      </button>
      {pref.pending && (
        <span role="status" className="text-xs text-muted-foreground">
          Saving display choice…
        </span>
      )}
      {pref.error && (
        <p role="alert">
          {pref.error.message}{" "}
          <Button
            onClick={() => {
              void pref.retry().catch(() => {});
            }}
          >
            Retry
          </Button>
        </p>
      )}
      {pref.value && children}
    </section>
  );
}
export function Basis({ id, children }: { id: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
      >
        Basis <DisclosureIcon open={open} />
      </Button>
      {open && (
        <p id={id} className="ak-basis">
          {children}
        </p>
      )}
    </>
  );
}
export function LinkList({ title, records }: { title: string; records: RecordLink[] }) {
  return (
    <Section
      title={title}
      count={records.length}
      empty={records.length ? undefined : "None recorded"}
    >
      <ul className="ak-list">
        {records.map((r) => (
          <li key={r.path}>
            <Record record={r} />
          </li>
        ))}
      </ul>
    </Section>
  );
}
