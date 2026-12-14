import { contextOf } from "./lib/contexts.ts";
import { useEffect, useId, useMemo, useState } from "react";
import type { ReactNode } from "react";
import {
  Count,
  DisclosureIcon,
  NodeLink,
  Section,
  SectionBody,
  sectionStatus,
  usePageNavigation,
  useViewParams,
  useViewPreference,
  workspaceViewHref,
} from "@rhizome/kit";
import { Button } from "@rhizome/ui";
import { ChevronDown, Search, X } from "lucide-react";
import { badges, name, refKey } from "./lib/knowledge.ts";
import type { Assertion, RecordLink } from "./lib/knowledge.ts";
import type { Edge } from "./lib/relations.ts";
import { useList, type ListData } from "./list-data.ts";
import { useBindingFreshness } from "./data.tsx";
import { GAPS, membership } from "./lib/site.ts";
import { STORED_LABEL } from "./lib/kinds.ts";
import { sentence } from "./lib/labels.ts";
import { useProductLabels } from "./area-tabs.tsx";
import { productLabel } from "./lib/decisions.ts";
import "./knowledge.css";

/** Today's local date as YYYY-MM-DD (what "en-CA" formats), without an Intl formatter per call. */
export const today = (d = new Date()) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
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
export function DateValue({ value }: { value?: string | null }) {
  const time = value ? Date.parse(value) : NaN;
  return (
    <span title={value || undefined}>
      {Number.isFinite(time) ? DATE.format(time) : value || "Not recorded"}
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
export function Page({
  concepts = false,
  children,
}: {
  concepts?: boolean;
  children: (state: { data: ListData; edges: Edge[]; searching: boolean }) => ReactNode;
}) {
  const params = useViewParams();
  const filters = useFilters();
  const searchBody = !concepts && !!filters.find.trim() && params.match !== "name";
  const query = useList(concepts, searchBody);
  const state = query.data;
  return (
    <main className="ak-page">
      <SectionBody status={sectionStatus(query)} what="knowledge">
        {() =>
          state ? (
            <>
              {state.incomplete.length > 0 && (
                <p role="alert" className="text-risk">
                  Incomplete: not every {state.incomplete.join(", ")} record was read. References
                  and observations cover the records read; unresolved IDs may lie outside them.
                </p>
              )}
              {children({ ...state, searching: query.isPlaceholderData })}
            </>
          ) : null
        }
      </SectionBody>
    </main>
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
/** One active filter as a removable chip. */
function Chip({
  children,
  onClear,
  label,
}: {
  children: ReactNode;
  onClear: () => void;
  label: string;
}) {
  return (
    <span className="kb-chip">
      {children}
      <button type="button" aria-label={`Remove ${label}`} onClick={onClear}>
        <X size={13} aria-hidden />
      </button>
    </span>
  );
}
/** The filter bar: a search term, a chip per active filter (each removable), a topic and product
 * picker while none is chosen, Clear filters, and at the right the result count and `trailing`. */
export function Filters({
  data,
  concepts = true,
  products = [],
  count,
  trailing,
  pinned,
}: {
  data: ListData;
  concepts?: boolean;
  products?: string[];
  count?: number;
  trailing?: ReactNode;
  /** A pin the list holds beside its filters (a comparison), shown and cleared as one. */
  pinned?: { label: ReactNode; clear: Record<string, null> };
}) {
  const productLabels = useProductLabels();
  const { find, concept, assertionKind, confidence, gap, product } = useFilters();
  const { setViewParams } = usePageNavigation();
  const conceptId = useId();
  const productId = useId();
  const [draft, setDraft] = useState(find);
  useEffect(() => {
    setDraft(find);
  }, [find]);
  useEffect(() => {
    if (draft === find) return;
    const timer = setTimeout(() => setViewParams({ find: draft || null }), 400);
    return () => clearTimeout(timer);
  }, [draft, find]);
  const chosen = concept ? data.concept.find((c) => c.path === concept) : undefined;
  const gapLabel = GAPS.find((g) => g.id === gap)?.label ?? gap;
  const confidenceLabel =
    confidence === "hypothesis,guess"
      ? STORED_LABEL
      : `Stored confidence: ${confidence.split(",").join(" or ")}`;
  const active =
    pinned ||
    find ||
    concept ||
    assertionKind ||
    confidence ||
    gap ||
    (product && products.includes(product));
  return (
    <div className="ak-filters kb-filterbar">
      <label className="kb-term">
        <Search size={15} aria-hidden />
        <input
          aria-label="Find text"
          value={draft}
          placeholder="Find in knowledge"
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") setViewParams({ find: draft || null });
          }}
        />
        {draft && (
          <button
            type="button"
            aria-label="Clear the search"
            onClick={() => {
              setDraft("");
              setViewParams({ find: null });
            }}
          >
            <X size={13} aria-hidden />
          </button>
        )}
      </label>
      {concepts &&
        (concept ? (
          <Chip label="the topic filter" onClear={() => setViewParams({ concept: null })}>
            {chosen ? chosen.name || chosen.title || name(chosen) : concept}
          </Chip>
        ) : (
          <span className="kb-pick">
            <label htmlFor={conceptId} className="sr-only">
              Topic
            </label>
            <select
              id={conceptId}
              value=""
              onChange={(e) => setViewParams({ concept: e.target.value || null })}
            >
              <option value="">All topics</option>
              {[...data.concept]
                .sort((a, b) =>
                  (a.name || a.title || name(a)).localeCompare(b.name || b.title || name(b)),
                )
                .map((c) => (
                  <option key={c.path} value={c.path}>
                    {c.name || c.title || name(c)}
                  </option>
                ))}
            </select>
            <ChevronDown size={14} aria-hidden />
          </span>
        ))}
      {assertionKind && (
        <Chip label="the kind filter" onClear={() => setViewParams({ assertionKind: null })}>
          {sentence(assertionKind)}
        </Chip>
      )}
      {confidence && (
        <Chip label="the confidence filter" onClear={() => setViewParams({ confidence: null })}>
          {confidenceLabel}
        </Chip>
      )}
      {gap && (
        <Chip label="the gap filter" onClear={() => setViewParams({ gap: null })}>
          {gapLabel}
        </Chip>
      )}
      {products.length > 0 &&
        (product && products.includes(product) ? (
          <Chip label="the product filter" onClear={() => setViewParams({ product: null })}>
            {productLabel(productLabels, product)}
          </Chip>
        ) : (
          <span className="kb-pick">
            <label htmlFor={productId} className="sr-only">
              Product tag
            </label>
            <select
              id={productId}
              value=""
              onChange={(e) => setViewParams({ product: e.target.value || null })}
            >
              <option value="">All products</option>
              {products.map((slug) => (
                <option key={slug} value={slug}>
                  {productLabel(productLabels, slug)}
                </option>
              ))}
            </select>
            <ChevronDown size={14} aria-hidden />
          </span>
        ))}
      {pinned && (
        <Chip label="the comparison" onClear={() => setViewParams(pinned.clear)}>
          {pinned.label}
        </Chip>
      )}
      {active && <ClearFilters link />}
      {(count !== undefined || trailing) && (
        <span className="kb-filtertail">
          {count !== undefined && (
            <span className="kb-results" role="status">
              {count.toLocaleString("en-US")} {count === 1 ? "result" : "results"}
            </span>
          )}
          {trailing}
        </span>
      )}
    </div>
  );
}
export function ClearFilters({ link = false }: { link?: boolean }) {
  const { setViewParams } = usePageNavigation();
  const declared = useViewParams();
  const clear = () =>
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
        ]
          .filter((k) => k in declared)
          .map((k) => [k, null]),
      ),
    );
  return link ? (
    <button type="button" className="kb-act" onClick={clear}>
      Clear filters
    </button>
  ) : (
    <Button size="sm" variant="ghost" onClick={clear}>
      Clear filters
    </Button>
  );
}
export function Empty() {
  return (
    <p className="ak-empty">
      None match the current filter. <ClearFilters />
    </p>
  );
}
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
        {count !== undefined && <Count>{count}</Count>}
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
