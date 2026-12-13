// Small pieces every Home mode shares: section headings with a trailing
// action, list rows (icon, title, detail, edge), teal action links, recent
// change batches, Continue reading, the reading list, and the note picker.
import { useQuery } from "@tanstack/react-query";
import {
  ArrowRight,
  ArrowUpRight,
  Bookmark,
  ChevronDown,
  ChevronRight,
  FileText,
  History,
  Pin,
  Plus,
  X,
  type LucideIcon,
} from "lucide-react";
import { useId, useState, type MouseEvent, type ReactNode } from "react";

import { findItems } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type { HomeContext } from "./WorkspaceHome";
import type { HomeNote, RecentBatch, RecentNote } from "./workspaceHomeModel";
import { MAX_PINS, shortAge, shortDate, togglePin } from "./workspaceHomeModel";

/** Opened notes Continue reading shows, apart from the reading list. */
export const CONTINUE = 4;

export type OpenNote = (path: string, event: MouseEvent) => void;

export const ICON = { size: 16, strokeWidth: 1.5, absoluteStrokeWidth: true, "aria-hidden": true };

export const fmt = (count: number) => count.toLocaleString();

export const plural = (count: number, one: string, many = `${one}s`) =>
  `${fmt(count)} ${count === 1 ? one : many}`;

/** A section: its heading row, with an optional action at the end, then its content. */
export function Section({
  title,
  action,
  className = "",
  children,
}: {
  title: ReactNode;
  action?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  const id = useId();

  return (
    <section className={`workspace-home__block ${className}`} aria-labelledby={id}>
      <div className="workspace-home__heading">
        <h3 id={id}>{title}</h3>
        {action && <div className="workspace-home__tail">{action}</div>}
      </div>
      {children}
    </section>
  );
}

/** A teal action link, with an optional trailing icon. */
export function ActionLink({
  children,
  icon: Icon,
  onClick,
  label,
}: {
  children: ReactNode;
  icon?: LucideIcon;
  onClick: (event: MouseEvent<HTMLButtonElement>) => void;
  label?: string;
}) {
  return (
    <button type="button" className="workspace-home__link" aria-label={label} onClick={onClick}>
      {children}
      {Icon && <Icon {...ICON} size={14} />}
    </button>
  );
}

export const More = ({ children, onClick }: { children: ReactNode; onClick: () => void }) => (
  <ActionLink icon={ArrowRight} onClick={onClick}>
    {children}
  </ActionLink>
);

/**
 * One list row. With `onOpen` the title is the row's button and its edge an
 * affordance; an `edge` action of its own stays a separate control.
 */
export function Row({
  title,
  detail,
  symbol,
  edge,
  onOpen,
  size,
  hint,
  selected,
}: {
  title: ReactNode;
  detail?: ReactNode;
  symbol?: ReactNode;
  edge?: ReactNode;
  onOpen?: (event: MouseEvent<HTMLButtonElement>) => void;
  size?: "lg";
  hint?: string;
  selected?: boolean;
}) {
  return (
    <li
      className={`workspace-home__row${size ? ` is-${size}` : ""}${onOpen ? " is-action" : ""}`}
      aria-current={selected || undefined}
    >
      {symbol && <span className="workspace-home__sym">{symbol}</span>}
      <div className="workspace-home__grow">
        {onOpen ? (
          <button type="button" className="workspace-home__name" title={hint} onClick={onOpen}>
            {title}
          </button>
        ) : (
          <div className="workspace-home__name">{title}</div>
        )}
        {detail && <div className="workspace-home__detail">{detail}</div>}
      </div>
      {edge && <div className="workspace-home__edge">{edge}</div>}
    </li>
  );
}

export const Glyph = ({ icon: Icon }: { icon: LucideIcon }) => (
  <span className="workspace-home__glyph">
    <Icon {...ICON} size={17} />
  </span>
);

export const Dot = ({ tone }: { tone: number }) => (
  <span className={`workspace-home__dot tone-${tone % 6}`} aria-hidden="true" />
);

/** Notes the reader opened, newest first, each with a pin to keep it on the reading list. */
export function ContinueReading({
  notes,
  details,
  onOpen,
  pinButton,
}: {
  notes: readonly HomeNote[];
  details: ReadonlyMap<string, string>;
  onOpen: OpenNote;
  pinButton: (note: HomeNote) => ReactNode;
}) {
  return (
    <ul className="workspace-home__list">
      {notes.map((note) => (
        <Row
          key={note.path}
          symbol={<History {...ICON} />}
          title={note.title}
          hint={note.path}
          detail={details.get(note.path)}
          onOpen={(event) => onOpen(note.path, event)}
          edge={
            <>
              {pinButton(note)}
              <ArrowUpRight {...ICON} size={15} />
            </>
          }
        />
      ))}
    </ul>
  );
}

const FULL_LIST = `The reading list holds ${MAX_PINS} notes. Remove one to add another.`;

/**
 * The reader's reading list: notes they pinned, in their order. Edit removes
 * a note or adds one from the vault.
 */
export function ReadingList({
  notes,
  details,
  onOpen,
  onRemove,
  onAdd,
}: {
  notes: readonly HomeNote[];
  details: ReadonlyMap<string, string>;
  onOpen: OpenNote;
  onRemove: (note: HomeNote) => void;
  onAdd: (note: HomeNote) => void;
}) {
  const [editing, setEditing] = useState(false);
  const [adding, setAdding] = useState(false);

  return (
    <Section
      title="Reading list"
      action={
        <ActionLink
          label={editing ? "Done editing the reading list" : "Edit the reading list"}
          onClick={() => {
            setEditing(!editing);
            setAdding(false);
          }}
        >
          {editing ? "Done" : "Edit"}
        </ActionLink>
      }
    >
      {notes.length === 0 && !editing && (
        <p className="workspace-home__text">Pin a note, or add one with Edit, to keep it here.</p>
      )}
      <ul className="workspace-home__list">
        {notes.map((note) => (
          <Row
            key={note.path}
            symbol={<Bookmark {...ICON} />}
            title={note.title}
            hint={note.path}
            detail={details.get(note.path)}
            onOpen={(event) => onOpen(note.path, event)}
            edge={
              editing ? (
                <button
                  type="button"
                  className="workspace-home__pin"
                  aria-label={`Remove ${note.title} from the reading list`}
                  title="Remove from the reading list"
                  onClick={() => onRemove(note)}
                >
                  <X {...ICON} size={14} />
                </button>
              ) : (
                <ArrowUpRight {...ICON} size={15} />
              )
            }
          />
        ))}
      </ul>
      {editing &&
        (adding ? (
          <IntroductionPicker
            label="Find a note to add to the reading list"
            onChoose={(note) => {
              onAdd(note);
              setAdding(false);
            }}
            onCancel={() => setAdding(false)}
          />
        ) : notes.length >= MAX_PINS ? (
          <p className="workspace-home__hint">{FULL_LIST}</p>
        ) : (
          <div className="workspace-home__actions">
            <ActionLink icon={Plus} onClick={() => setAdding(true)}>
              Add a note
            </ActionLink>
          </div>
        ))}
    </Section>
  );
}

/** "Type · date" for a note Home knows; the type alone, or the folder for an untyped note, otherwise. */
export function noteDetail(
  note: Pick<RecentNote, "type" | "folder"> & { updatedAt?: number | null },
  typeLabel: string | undefined,
  now: number,
) {
  // A top folder is often one shared root such as docs/, so a type says more.
  const second =
    note.updatedAt != null
      ? shortDate(note.updatedAt, now)
      : typeLabel
        ? null
        : note.folder || null;

  return [typeLabel ?? null, second].filter(Boolean).join(" · ");
}

/** A batch of recent changes that expands to its notes. */
export function BatchRow({
  batch,
  now,
  onOpen,
  defaultOpen = false,
  edge,
  boxed = false,
  detail,
}: {
  batch: RecentBatch;
  now: number;
  onOpen: OpenNote;
  defaultOpen?: boolean;
  edge?: ReactNode;
  boxed?: boolean;
  /** Overrides the batch's own detail, such as what a single note says about itself. */
  detail?: string | null;
}) {
  const [open, setOpen] = useState(defaultOpen);
  const single = batch.notes.length === 1;
  const Chevron = open ? ChevronDown : ChevronRight;
  const id = useId();

  return (
    <li className={`workspace-home__batch${boxed ? " is-feed" : ""}`}>
      <div className="workspace-home__batch-head">
        <button
          type="button"
          className="workspace-home__batch-toggle"
          aria-expanded={single ? undefined : open}
          aria-controls={single ? undefined : id}
          title={single ? batch.notes[0].path : undefined}
          onClick={(event) => (single ? onOpen(batch.notes[0].path, event) : setOpen(!open))}
        >
          {single ? <FileText {...ICON} /> : <Chevron {...ICON} />}
          <span className="workspace-home__batch-label">{batch.label}</span>
        </button>
        <span className="workspace-home__age num">{shortAge(batch.newest, now)}</span>
        {edge}
      </div>
      <div className="workspace-home__batch-detail">{detail || batch.detail}</div>
      {open && !single && (
        <ul id={id} className="workspace-home__batch-notes">
          {batch.notes.map((note) => (
            <li key={note.path}>
              <button type="button" title={note.path} onClick={(event) => onOpen(note.path, event)}>
                <FileText {...ICON} size={14} />
                <span>{note.title}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

/** One recent note per row with its folder and date, for vaults without note types. */
export function RecentNoteRow({
  note,
  now,
  onOpen,
}: {
  note: RecentNote;
  now: number;
  onOpen: OpenNote;
}) {
  return (
    <Row
      symbol={<FileText {...ICON} />}
      title={note.title}
      hint={note.path}
      detail={note.folder || "Vault root"}
      onOpen={(event) => onOpen(note.path, event)}
      edge={
        note.updatedAt !== null && (
          <time className="num" dateTime={new Date(note.updatedAt).toISOString()}>
            {shortDate(note.updatedAt, now)}
          </time>
        )
      }
    />
  );
}

export function PinButton({
  pinned,
  title,
  full,
  onToggle,
}: {
  pinned: boolean;
  title: string;
  /** The reading list holds MAX_PINS notes, so only unpinning works. */
  full: boolean;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      className="workspace-home__pin"
      aria-pressed={pinned}
      aria-label={`${pinned ? "Unpin" : "Pin"} ${title}`}
      aria-disabled={(full && !pinned) || undefined}
      title={pinned ? "Remove from the reading list" : full ? FULL_LIST : "Add to the reading list"}
      onClick={() => (full && !pinned ? undefined : onToggle())}
    >
      <Pin {...ICON} size={14} />
    </button>
  );
}

/** Find a note: to introduce the vault, or for the reading list. */
export function IntroductionPicker({
  onChoose,
  onCancel,
  label = "Find a note to introduce this vault",
}: {
  onChoose: (note: HomeNote) => void;
  onCancel: () => void;
  label?: string;
}) {
  const [query, setQuery] = useState("");
  const trimmed = query.trim();

  const matches = useQuery({
    queryKey: [...queryKeys.search.all(), "home-intro", trimmed],
    queryFn: ({ signal }) => findItems(trimmed, { kind: "note", limit: 6, signal }),
    enabled: trimmed !== "",
  });

  return (
    <div className="workspace-home__picker">
      <input
        type="search"
        // The picker opens on request, so typing starts at once.
        autoFocus
        aria-label={label}
        placeholder="Find a note…"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") onCancel();
        }}
      />
      <button type="button" className="workspace-home__link" onClick={onCancel}>
        Cancel
      </button>
      {trimmed !== "" && (
        <ul className="workspace-home__list" aria-label="Matching notes">
          {(matches.data?.items ?? []).map((item) => (
            <Row
              key={item.path}
              title={item.title || item.path}
              hint={item.path}
              detail={item.path}
              onOpen={() => onChoose({ path: item.path, title: item.title || item.path })}
            />
          ))}
          {matches.data && matches.data.items.length === 0 && (
            <li className="workspace-home__hint">No notes match.</li>
          )}
        </ul>
      )}
    </div>
  );
}

/**
 * Continue reading (notes the reader opened) and the reading list (notes they
 * pinned). Each has its own rows, so neither crowds the other out.
 */
export function ReadingSections({
  context,
  limit = CONTINUE,
  title = "Continue reading",
  showEmptyList = false,
}: {
  context: HomeContext;
  limit?: number;
  title?: string;
  /** Shows the reading list before anything is pinned, so the reader can start one. */
  showEmptyList?: boolean;
}) {
  const { home, open, pinButton, updatePins, continueReading, continueDetails } = context;
  const pins = home.pins.value.notes;

  return (
    <>
      {(continueReading.length > 0 || home.opened.isError) && (
        <Section title={title}>
          {home.opened.isError ? (
            <Retry onRetry={() => void home.opened.refetch()}>
              Reading history could not be loaded.
            </Retry>
          ) : (
            <ContinueReading
              notes={continueReading.slice(0, limit)}
              details={continueDetails}
              onOpen={open}
              pinButton={pinButton}
            />
          )}
        </Section>
      )}
      {home.canPin && (pins.length > 0 || showEmptyList) && (
        <ReadingList
          notes={pins.map((note) => ({ ...note, title: home.titleOf(note.path, note.title) }))}
          details={continueDetails}
          onOpen={open}
          onRemove={(note) => updatePins((current) => togglePin(current, note))}
          onAdd={(note) =>
            updatePins((current) =>
              current.notes.some((each) => each.path === note.path)
                ? current
                : togglePin(current, note),
            )
          }
        />
      )}
    </>
  );
}

/** A failed read, with a retry. */
export const Retry = ({ children, onRetry }: { children: ReactNode; onRetry: () => void }) => (
  <p role="alert" className="workspace-home__hint">
    {children}{" "}
    <button type="button" className="workspace-home__link" onClick={onRetry}>
      Retry
    </button>
  </p>
);
