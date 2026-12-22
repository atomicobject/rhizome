// What the Knowledge Base adds to the kit's Ledger: a page whose title and sections sit on the
// workspace's header line, the filters above a list, the note under it, and a record's masthead.
import { useEffect, useRef, useState } from "react";
import type { ReactNode, Ref } from "react";
import { useViewHeader, useViewParams } from "@rhizome/kit";
import type { ViewHeaderInput } from "@rhizome/kit";
import { ChevronDown, Search, X } from "lucide-react";
import { COVERAGE, COVERAGE_LABEL } from "./lib/knowledge.ts";
import type { Coverage } from "./lib/knowledge.ts";
import "./sheet.css";

export type PageTab = { value: string; label: string; count?: number };
export type PageTabs = {
  label: string;
  value: string;
  options: PageTab[];
  onChange: (value: string) => void;
};

export type HeadProps = {
  title: string;
  /** In the title's info tip. The workspace refuses a head whose `about` is over 80 characters. */
  about?: string;
  tabs?: PageTabs;
  actions?: ViewHeaderInput["actions"];
};

/** The page's title, sections and tools on the workspace's header line. A standalone page has no
 * header above it and draws them here. */
export function PageHead({ title, about, tabs, actions }: HeadProps) {
  const sections = tabs && tabs.options.length > 1 ? tabs : undefined;
  const { shown } = useViewHeader({
    subtitle: about,
    actions,
    switch: sections && { id: "section", place: "tabs", ...sections },
  });
  if (shown) return <h1 className="sr-only">{title}</h1>;
  return (
    <header className="ak-sheet-head">
      <h1>{title}</h1>
      {sections && (
        <div role="tablist" aria-label={sections.label}>
          {sections.options.map((o) => (
            <button
              key={o.value}
              type="button"
              role="tab"
              aria-selected={o.value === sections.value}
              onClick={() => sections.onChange(o.value)}
            >
              {o.label}
              {o.count !== undefined && <span>{o.count.toLocaleString("en-US")}</span>}
            </button>
          ))}
        </div>
      )}
      {actions?.map((a) => (
        <button key={a.id} type="button" className="ak-sheet-tool" onClick={a.onSelect}>
          {a.label}
        </button>
      ))}
      {about && <p>{about}</p>}
    </header>
  );
}

/** A page that fills the frame: its head, then a Ledger or a document. */
export const SheetPage = ({
  className,
  children,
  ...head
}: HeadProps & { className?: string; children: ReactNode }) => (
  <main className={className ? `ak-sheet ${className}` : "ak-sheet"}>
    <PageHead {...head} />
    {children}
  </main>
);

/** The line above a list's column head: its filters, then what they leave. */
export const Tools = ({ children }: { children: ReactNode }) => (
  <div className="ak-tools">{children}</div>
);

/** A sentence above the rows, for a filter that needs its rule stated. */
export const Rule = ({ alert, children }: { alert?: boolean; children: ReactNode }) => (
  <p className="ak-rule-line" role={alert ? "alert" : undefined}>
    {children}
  </p>
);

/** The page's own search, kept on the URL once typing pauses. */
export function Find({
  value,
  onChange,
  label = "Find text",
  placeholder,
  ref,
}: {
  value: string;
  onChange: (value: string) => void;
  label?: string;
  placeholder: string;
  ref?: Ref<HTMLInputElement>;
}) {
  const [draft, setDraft] = useState(value);
  // What the field last reported, so its own value coming back does not undo newer typing.
  const reported = useRef(value);
  const report = (text: string) => {
    if (text === reported.current) return;
    reported.current = text;
    onChange(text);
  };
  useEffect(() => {
    if (value === reported.current) return;
    reported.current = value;
    setDraft(value);
  }, [value]);
  useEffect(() => {
    const timer = setTimeout(() => report(draft), 400);
    return () => clearTimeout(timer);
  }, [draft]);
  return (
    <label className="ak-find">
      <Search size={15} aria-hidden />
      <input
        ref={ref}
        type="search"
        aria-label={label}
        value={draft}
        placeholder={placeholder}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") report(draft);
        }}
      />
      {draft && (
        <button
          type="button"
          aria-label="Clear the search"
          onClick={() => {
            setDraft("");
            report("");
          }}
        >
          <X size={14} aria-hidden />
        </button>
      )}
    </label>
  );
}

export type Choice = { value: string; label: string; count?: number; group?: string };
const choice = (o: Choice) => (
  <option key={o.value} value={o.value}>
    {o.label}
    {o.count !== undefined && ` (${o.count.toLocaleString("en-US")})`}
  </option>
);

/** One filter: a quiet menu of its values while it is off, and a chip that clears it while on. */
export function Pick({
  label,
  all,
  value,
  shown,
  options,
  onChange,
  clear,
}: {
  label: string;
  /** What the menu says while nothing is chosen, such as "All topics". */
  all: string;
  value: string;
  /** The chosen value's words, when it is not one of `options`. */
  shown?: string;
  options: Choice[];
  onChange: (value: string | null) => void;
  /** Names the filter where the chip clears it: "Remove {clear}". */
  clear: string;
}) {
  if (value)
    return (
      <Chip label={clear} onClear={() => onChange(null)}>
        {shown ?? options.find((o) => o.value === value)?.label ?? value}
      </Chip>
    );
  if (!options.length) return null;
  const groups = [...new Set(options.map((o) => o.group))];
  return (
    <span className="ak-pick">
      <select aria-label={label} value="" onChange={(e) => onChange(e.target.value || null)}>
        <option value="">{all}</option>
        {groups.map((g) => {
          const mine = options.filter((o) => o.group === g).map(choice);
          return g ? (
            <optgroup key={g} label={g}>
              {mine}
            </optgroup>
          ) : (
            mine
          );
        })}
      </select>
      <ChevronDown size={14} aria-hidden />
    </span>
  );
}

/** One filter that is on, with its way off. */
export function Chip({
  children,
  onClear,
  label,
}: {
  children: ReactNode;
  onClear: () => void;
  label: string;
}) {
  return (
    <span className="ak-chip-x">
      <span>{children}</span>
      <button type="button" aria-label={`Remove ${label}`} onClick={onClear}>
        <X size={13} aria-hidden />
      </button>
    </span>
  );
}

/** A band that starts closed, and opens for the record a link names inside it. */
export function useFold(param: string, holds: (id: string) => boolean, start: boolean) {
  const named = useViewParams()[param];
  const [set, setSet] = useState<boolean>();
  const open = set ?? (start || (typeof named === "string" && holds(named)));
  return { open, toggle: () => setSet(!open) };
}

/** What the filters leave, at the end of their line. */
export const Count = ({ n, one, many }: { n: number; one: string; many?: string }) => (
  <span className="ak-tools-end" role="status">
    {n.toLocaleString("en-US")} {n === 1 ? one : (many ?? `${one}s`)}
  </span>
);

/** What a set of claims' citations point at, as one bar. */
export function Share({ counts }: { counts: Map<Coverage, number> }) {
  const parts = COVERAGE.flatMap((c) => (counts.get(c) ? [{ c, n: counts.get(c)! }] : []));
  const words = parts.map(({ c, n }) => `${n} ${COVERAGE_LABEL[c].toLocaleLowerCase()}`).join(", ");
  return (
    <span className="ak-share" role="img" aria-label={words} title={words}>
      {parts.map(({ c, n }) => (
        <i key={c} data-coverage={c} style={{ flexGrow: n }} />
      ))}
    </span>
  );
}
