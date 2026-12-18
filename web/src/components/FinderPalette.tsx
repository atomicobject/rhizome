import { FileCode2, FileText, Search, X } from "lucide-react";
import {
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useEffectEvent,
  useId,
  useRef,
  useState,
} from "react";

import { trapTab } from "./focusManagement";
import { overlayBack } from "./overlayBack";
import { usePhone } from "./shellPanes";

/** One row. Match ranges are [start, end) offsets into `title` and `path`. */
export type FinderPaletteItem = {
  id: string;
  kind: "note" | "code";
  title: string;
  path: string;
  /** Muted label beside the title, such as a note's type. */
  detail?: string;
  titleMatches: number[][];
  pathMatches: number[][];
};

export type FinderPaletteProps<T extends FinderPaletteItem> = {
  open: boolean;
  label: string;
  placeholder: string;
  /** Resolves the rows for a query. The signal aborts when the query changes or the palette closes. */
  search: (query: string, signal: AbortSignal) => Promise<T[]>;
  onOpen: (item: T, options: { beside: boolean }) => void;
  onClose: () => void;
  emptyText: (query: string) => string;
  /** Heading over the rows of an empty query. */
  recentHeading?: string;
  /**
   * The muted label beside a row's title, resolved while rendering so a
   * change (type labels loading) relabels rows without searching again.
   */
  describe?: (item: T) => string | undefined;
  /** A note row's type hue (a CSS color); the row shows it as a dot in place of the file icon. */
  hue?: (item: T) => string | undefined;
  /**
   * Runs a full-text search for the query. A phone has no project search
   * field in its top bar, so the palette offers it under the rows there.
   */
  onSearchAll?: (query: string) => void;
};

type Results<T> = { query: string; items: T[] } | null;

/** True on macOS, where ⌘ is the command modifier; Ctrl elsewhere. */
export const IS_MAC =
  typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

const MOD_KEY = IS_MAC ? "⌘" : "Ctrl+";

/**
 * A keyboard-first finder: a modal combobox over a listbox. Typing never
 * waits on the network; each keystroke aborts the previous request and only
 * the latest response is shown. Closing returns focus to where it was.
 */
export function FinderPalette<T extends FinderPaletteItem>({
  open,
  label,
  placeholder,
  search,
  onOpen,
  onClose,
  emptyText,
  recentHeading,
  describe,
  hue,
  onSearchAll,
}: FinderPaletteProps<T>) {
  const phone = usePhone();
  const closeOnBack = useEffectEvent(onClose);
  const [syncBack] = useState(() => overlayBack(() => closeOnBack()));

  // On a phone the palette fills the screen, so Back closes it first.
  useEffect(() => {
    syncBack(open && phone);

    return () => syncBack(false);
  }, [open, phone, syncBack]);

  const dialogRef = useRef<HTMLDialogElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const returnFocus = useRef<Element | null>(null);
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<Results<T>>(null);
  const [failed, setFailed] = useState(false);
  const [active, setActive] = useState(0);
  // Enter pressed before its query's results arrived; it opens the first of
  // those results instead of a stale row. Editing the query cancels it.
  const pendingOpen = useRef<{ query: string; beside: boolean } | null>(null);
  const id = useId();
  const listId = `${id}-list`;

  useEffect(() => {
    const dialog = dialogRef.current;

    if (!open || !dialog) return;
    returnFocus.current = document.activeElement;

    if (!dialog.open) dialog.showModal();
    inputRef.current?.focus();

    return () => {
      if (dialog.open) dialog.close();
      const previous = returnFocus.current;

      if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
      setQuery("");
      setResults(null);
      pendingOpen.current = null;
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();

    setFailed(false);
    search(query, controller.signal).then(
      (items) => {
        if (controller.signal.aborted) return;
        setResults({ query, items });
        setFailed(false);
        setActive(0);
      },
      () => {
        if (controller.signal.aborted) return;
        setFailed(true);
        pendingOpen.current = null;
      },
    );

    return () => controller.abort();
  }, [open, query, search]);

  const items = results?.items ?? [];
  const current = items[Math.min(active, items.length - 1)];
  const stale = results === null || results.query !== query;

  useEffect(() => {
    if (!current) return;
    const option = document.getElementById(`${id}-${current.id}`);

    option?.scrollIntoView?.({ block: "nearest" });
  }, [current, id]);

  const choose = (item: T | undefined, beside: boolean) => {
    if (!item) return;
    onOpen(item, { beside });
    onClose();
  };

  useEffect(() => {
    const pending = pendingOpen.current;

    if (!pending || stale || results?.query !== pending.query) return;
    pendingOpen.current = null;
    choose(results?.items[0], pending.beside);
  });

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    // Keys that confirm an input method's candidate belong to the input method.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;

    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();

      if (!items.length) return;
      const step = event.key === "ArrowDown" ? 1 : -1;

      setActive(
        (index) => (Math.min(index, items.length - 1) + step + items.length) % items.length,
      );
    } else if (event.key === "Enter") {
      event.preventDefault();
      const beside = event.metaKey || event.ctrlKey;

      // The rows on screen may be for an earlier query; wait for this one's.
      if (stale) pendingOpen.current = { query, beside };
      else choose(current, beside);
    } else if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    }
  };

  if (!open) return null;

  let status: ReactNode = null;

  if (failed) status = "Search is unavailable right now. Try again in a moment.";
  else if (results === null) status = "Searching…";
  else if (!items.length && !stale)
    status = query.trim() ? emptyText(query.trim()) : "Nothing opened yet.";

  return (
    <dialog
      ref={dialogRef}
      className="finder"
      aria-label={label}
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing || event.keyCode === 229) return;

        if (event.key === "Escape") {
          event.preventDefault();
          onClose();
        } else if (dialogRef.current) {
          trapTab(event, dialogRef.current);
        }
      }}
    >
      <div className="finder__panel">
        <div className="finder__input">
          <Search aria-hidden="true" size={18} strokeWidth={1.5} absoluteStrokeWidth />
          <input
            ref={inputRef}
            role="combobox"
            aria-label={label}
            aria-expanded={items.length > 0}
            aria-controls={listId}
            aria-autocomplete="list"
            aria-activedescendant={current ? `${id}-${current.id}` : undefined}
            placeholder={placeholder}
            spellCheck={false}
            autoComplete="off"
            value={query}
            onChange={(event) => {
              pendingOpen.current = null;
              setQuery(event.target.value);
            }}
            onKeyDown={onKeyDown}
          />
          {phone ? (
            <button type="button" className="finder__close" aria-label="Close" onClick={onClose}>
              <X aria-hidden="true" size={20} strokeWidth={1.6} />
            </button>
          ) : null}
        </div>
        {!query.trim() && recentHeading && items.length > 0 && (
          <div className="finder__heading" aria-hidden="true">
            {recentHeading}
          </div>
        )}
        <ul
          id={listId}
          role="listbox"
          aria-label={label}
          className="finder__list"
          aria-busy={stale}
        >
          {items.map((item, index) => {
            const selected = item === current;
            const detail = describe?.(item) ?? item.detail;
            const Icon = item.kind === "code" ? FileCode2 : FileText;
            const color = item.kind === "code" ? undefined : hue?.(item);

            return (
              <li
                key={item.id}
                id={`${id}-${item.id}`}
                role="option"
                aria-selected={selected}
                className="finder__row"
                onMouseMove={() => setActive(index)}
                onMouseDown={(event) => event.preventDefault()}
                onClick={(event) => {
                  // Rows for an earlier query are on their way out; ignore them.
                  if (!stale) choose(item, event.metaKey || event.ctrlKey);
                }}
              >
                {color ? (
                  <span
                    aria-hidden="true"
                    className="finder__icon finder__dot"
                    style={{ background: color }}
                  />
                ) : (
                  <Icon
                    aria-hidden="true"
                    size={16}
                    strokeWidth={1.5}
                    absoluteStrokeWidth
                    className="finder__icon"
                  />
                )}
                <span className="finder__title">
                  <Highlighted text={item.title} ranges={item.titleMatches} />
                </span>
                {detail && (
                  <span className="finder__detail" title={detail}>
                    {detail}
                  </span>
                )}
                <PathText path={item.path} ranges={item.pathMatches} />
              </li>
            );
          })}
        </ul>
        {status && (
          <p className="finder__status" role="status">
            {status}
          </p>
        )}
        {phone && onSearchAll && query.trim() ? (
          <button
            type="button"
            className="finder__search-all"
            onClick={() => {
              onSearchAll(query);
              onClose();
            }}
          >
            <Search aria-hidden="true" size={16} strokeWidth={1.5} absoluteStrokeWidth />
            <span>Search all notes for “{query.trim()}”</span>
          </button>
        ) : null}
        <div className="finder__foot" aria-hidden="true">
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> navigate
          </span>
          <span>
            <kbd>↵</kbd> open
          </span>
          {current?.kind !== "code" && (
            <span>
              <kbd>{MOD_KEY}↵</kbd> open beside
            </span>
          )}
          <span>
            <kbd>esc</kbd> close
          </span>
        </div>
      </div>
    </dialog>
  );
}

type Part = { text: string; mark: boolean };

/** Splits text into marked and unmarked parts. */
export function highlightParts(text: string, ranges: number[][]): Part[] {
  const parts: Part[] = [];

  const push = (value: string, mark: boolean) => {
    if (!value) return;
    const last = parts.at(-1);

    if (last && last.mark === mark) last.text += value;
    else parts.push({ text: value, mark });
  };

  let cursor = 0;

  for (const [from, to] of ranges) {
    const a = Math.max(from, cursor);
    const b = Math.min(to, text.length);

    if (a >= b) continue;
    push(text.slice(cursor, a), false);
    push(text.slice(a, b), true);
    cursor = b;
  }

  push(text.slice(cursor), false);

  return parts;
}

function Highlighted({ text, ranges }: { text: string; ranges: number[][] }) {
  return highlightParts(text, ranges).map((part, index) =>
    part.mark ? <mark key={index}>{part.text}</mark> : part.text,
  );
}

/**
 * A path as its directories, then its filename. When the row is too narrow
 * the directories give way first, ending in an ellipsis, so the filename that
 * tells rows apart stays whole.
 */
function PathText({ path, ranges }: { path: string; ranges: number[][] }) {
  const cut = Math.max(path.lastIndexOf("/"), 0);
  const fileRanges = ranges.map(([from, to]) => [from - cut, to - cut]);

  return (
    <span className="finder__path" title={path}>
      {cut ? (
        <span className="finder__dir">
          <Highlighted text={path.slice(0, cut)} ranges={ranges} />
        </span>
      ) : null}
      <span className="finder__file">
        <Highlighted text={path.slice(cut)} ranges={fileRanges} />
      </span>
    </span>
  );
}
