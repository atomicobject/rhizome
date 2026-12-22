// The KB's agent actions. `ChatAction` is one compact control: a chat icon and the task as its
// label, with a caret for the other ways to hand it over. `SelectBox` and `ChatTray` batch several
// items into one request with a note. Selection lives in lib/selection.ts.
//
// Row variant: the control is borderless and hidden until its row is hovered or holds focus. A row
// is any `tr`, `li`, or element with the `kb-chat-row` class. Pages pad their bottom by
// `var(--kb-tray-h)` (0px when the tray is closed); `html.kb-tray-open` pads the body already.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, ReactNode, RefObject } from "react";
import { usePageNavigation } from "@rhizome/kit";
import { composeMessage, selection, useSelection, useSent } from "./lib/selection.ts";
import type { ChatItem } from "./lib/selection.ts";
import { severity } from "./lib/labels.ts";
import "./chat-action.css";

export type { ChatItem };

type ChatActionProps = {
  /** The task as the button's label, e.g. "Investigate". */
  label: string;
  /** The request sent for this action. */
  prompt: string;
  /** When given, the caret menu offers "Add to selection" for this item. */
  item?: ChatItem;
  /** `row`: borderless, shown on row hover/focus. `default`: a small bordered button. */
  variant?: "default" | "row";
  /** What the main click does: `send` (default) submits, `draft` leaves it in the composer. */
  mode?: "send" | "draft";
};

// ---- Icons
const Icon = ({ d, size = 14 }: { d: ReactNode; size?: number }) => (
  <svg className="kb-ico" viewBox="0 0 24 24" width={size} height={size} aria-hidden="true">
    {d}
  </svg>
);
const CHAT = <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />;
const SEND = <path d="M22 2 11 13M22 2l-7 20-4-9-9-4z" />;
const PEN = <path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z" />;
const COPY = (
  <>
    <rect x="9" y="9" width="13" height="13" rx="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </>
);
const PLUS = <path d="M12 5v14M5 12h14" />;
const MINUS = <path d="M5 12h14" />;
const CHECK = <path d="M20 6 9 17l-5-5" />;
const CARET = <path d="m6 9 6 6 6-6" />;
const X = <path d="M18 6 6 18M6 6l12 12" />;

// ---- Hand-over: send, draft, or copy, falling back to copy where there is no chat.
type Outcome = { ok: boolean; text: string; sent?: boolean };
async function copyText(text: string) {
  await navigator.clipboard.writeText(text);
}
function useHandOver() {
  const { sendToChat } = usePageNavigation();
  return async (text: string, how: "send" | "draft" | "copy"): Promise<Outcome> => {
    if (how !== "copy") {
      try {
        await sendToChat(text, { mode: how });
        return { ok: true, sent: true, text: how === "send" ? "Sent" : "In composer" };
      } catch {
        // No chat here (a standalone page): copy instead.
      }
    }
    try {
      await copyText(text);
      return { ok: true, text: how === "copy" ? "Copied" : "Copied, chat not available" };
    } catch {
      return { ok: false, text: "Could not copy" };
    }
  };
}

/** A brief confirmation that clears itself. */
function useFlash(ms = 2000) {
  const [flash, setFlash] = useState<Outcome | null>(null);
  useEffect(() => {
    if (!flash) return;
    const t = window.setTimeout(() => setFlash(null), ms);
    return () => window.clearTimeout(t);
  }, [flash, ms]);
  return [flash, setFlash] as const;
}

// ---- A small accessible menu: focus moves in, arrows move, Escape or a click outside closes.
type MenuEntry =
  | { key: string; label: string; icon: ReactNode; hint?: string; run: () => void }
  | "sep";
function Menu({
  entries,
  onClose,
  anchor,
  up,
}: {
  entries: MenuEntry[];
  onClose: (refocus: boolean) => void;
  anchor: RefObject<HTMLElement | null>;
  up?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector<HTMLElement>("[role=menuitem]")?.focus();
    const outside = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!ref.current?.contains(t) && !anchor.current?.contains(t)) onClose(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [onClose, anchor]);
  const onKey = (e: ReactKeyboardEvent) => {
    const items = [...(ref.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? [])];
    const at = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onClose(true);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const step = e.key === "ArrowDown" ? 1 : -1;
      items[(at + step + items.length) % items.length]?.focus();
    } else if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      items[e.key === "Home" ? 0 : items.length - 1]?.focus();
    } else if (e.key === "Tab") {
      onClose(false);
    }
  };
  return (
    <div ref={ref} role="menu" className={`kb-menu${up ? " kb-menu-up" : ""}`} onKeyDown={onKey}>
      {entries.map((e, i) =>
        e === "sep" ? (
          <div key={`sep${i}`} role="separator" className="kb-menu-sep" />
        ) : (
          <button
            key={e.key}
            type="button"
            role="menuitem"
            tabIndex={-1}
            className="kb-menu-item"
            onClick={() => {
              onClose(true);
              e.run();
            }}
          >
            <Icon d={e.icon} />
            <span>{e.label}</span>
            {e.hint && <kbd>{e.hint}</kbd>}
          </button>
        ),
      )}
    </div>
  );
}

function useMenu() {
  const [open, setOpen] = useState(false);
  const caret = useRef<HTMLButtonElement>(null);
  const close = useRef((refocus: boolean) => {
    setOpen(false);
    if (refocus) caret.current?.focus();
  }).current;
  return { open, setOpen, caret, close };
}

/** One task for an agent: the main part sends it, the caret offers the other ways. */
export function ChatAction({
  label,
  prompt,
  item,
  variant = "default",
  mode = "send",
}: ChatActionProps) {
  const handOver = useHandOver();
  const [flash, setFlash] = useFlash();
  const menu = useMenu();
  const sel = useSelection();
  const picked = !!item && sel.items.some((i) => i.id === item.id);
  const run = async (how: "send" | "draft" | "copy") => {
    const out = await handOver(prompt, how);
    setFlash(out);
    if (out.sent && item) selection.markSent([item.id]);
  };
  const entries: MenuEntry[] = [
    {
      key: "send",
      label: "Send to chat",
      icon: SEND,
      hint: mode === "send" ? "↵" : undefined,
      run: () => void run("send"),
    },
    {
      key: "draft",
      label: "Put in composer",
      icon: PEN,
      hint: mode === "draft" ? "↵" : undefined,
      run: () => void run("draft"),
    },
    { key: "copy", label: "Copy prompt", icon: COPY, run: () => void run("copy") },
    ...(item
      ? ([
          "sep",
          picked
            ? {
                key: "sel",
                label: "Remove from selection",
                icon: MINUS,
                run: () => selection.remove([item.id]),
              }
            : {
                key: "sel",
                label: "Add to selection",
                icon: PLUS,
                run: () => {
                  selection.add([item]);
                  setFlash({ ok: true, text: "Added" });
                },
              },
        ] as MenuEntry[])
      : []),
  ];
  return (
    <span
      className={`kb-chat-action kb-chat-action-${variant}${menu.open || flash ? " is-active" : ""}`}
      data-flash={flash ? (flash.ok ? "ok" : "fail") : undefined}
    >
      <button
        type="button"
        className="kb-ca-main"
        title={prompt.length > 300 ? `${prompt.slice(0, 300)}…` : prompt}
        onClick={() => void run(mode)}
      >
        <Icon d={flash?.ok ? CHECK : CHAT} />
        <span aria-live="polite">{flash ? flash.text : label}</span>
      </button>
      <button
        ref={menu.caret}
        type="button"
        className="kb-ca-caret"
        aria-label={`More ways to ${label.toLowerCase()}`}
        aria-haspopup="menu"
        aria-expanded={menu.open}
        onClick={() => menu.setOpen((v) => !v)}
      >
        <Icon d={CARET} size={12} />
      </button>
      {menu.open && <Menu entries={entries} onClose={menu.close} anchor={menu.caret} />}
    </span>
  );
}

/** A severity as a dot and a word (styles live in chat-action.css, shared by every KB page). */
export function SeverityMark({ value }: { value?: string | null }) {
  const s = severity(value);
  return s.word ? (
    <span className="kb-sev" data-tone={s.tone} data-level={s.level}>
      {s.word}
    </span>
  ) : null;
}

/** A quiet "sent" mark for an item handed to chat this session. */
export function SentMark({ id }: { id: string }) {
  const sent = useSent();
  return sent.has(id) ? (
    <span className="kb-sent">
      <Icon d={CHECK} size={12} />
      sent
    </span>
  ) : null;
}

/** A row checkbox that adds the item to the KB's chat selection. */
export function SelectBox({ item }: { item: ChatItem }) {
  const sel = useSelection();
  const on = sel.items.some((i) => i.id === item.id);
  return (
    <input
      type="checkbox"
      className="kb-select"
      aria-label={`Select ${item.title}`}
      checked={on}
      onClick={(e) => e.stopPropagation()}
      onChange={(e) => selection.toggle(item, e.target.checked)}
    />
  );
}

/** "Select all N" for a list: checked when all are in the selection, part-checked when some are. */
export function SelectAll({ items, label }: { items: ChatItem[]; label?: ReactNode }) {
  const sel = useSelection();
  const ids = new Set(sel.items.map((i) => i.id));
  const n = items.filter((i) => ids.has(i.id)).length;
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = n > 0 && n < items.length;
  }, [n, items.length]);
  if (!items.length) return null;
  return (
    <label className="kb-select-all">
      <input
        ref={ref}
        type="checkbox"
        className="kb-select"
        checked={n > 0 && n === items.length}
        onChange={(e) =>
          e.target.checked ? selection.add(items) : selection.remove(items.map((i) => i.id))
        }
      />
      {label ?? `Select all ${items.length}`}
    </label>
  );
}

/** Adds a whole list to the request being gathered, or takes it out again. */
export function AddAll({ items }: { items: ChatItem[] }) {
  const have = new Set(useSelection().items.map((i) => i.id));
  if (items.length < 2) return null;
  const all = items.every((i) => have.has(i.id));
  return (
    <button
      type="button"
      className="ak-clear"
      onClick={() => (all ? selection.remove(items.map((i) => i.id)) : selection.add(items))}
    >
      {all ? `Take all ${items.length} out of the request` : `Add all ${items.length} to a request`}
    </button>
  );
}

/** The selection tray. Render once per page, at the end of the page's root. */
export function ChatTray() {
  const sel = useSelection();
  const handOver = useHandOver();
  const [flash, setFlash] = useFlash(2500);
  const [listOpen, setListOpen] = useState(false);
  const menu = useMenu();
  const root = useRef<HTMLDivElement>(null);
  const listBtn = useRef<HTMLButtonElement>(null);
  const n = sel.items.length;
  const open = n > 0 || !!flash;

  // Publish the tray's height so pages can keep their last rows clear of it.
  useLayoutEffect(() => {
    const html = document.documentElement;
    const el = root.current;
    if (!open || !el) {
      html.classList.remove("kb-tray-open");
      html.style.setProperty("--kb-tray-h", "0px");
      return;
    }
    const set = () => html.style.setProperty("--kb-tray-h", `${el.offsetHeight + 24}px`);
    set();
    html.classList.add("kb-tray-open");
    const ro = new ResizeObserver(set);
    ro.observe(el);
    return () => {
      ro.disconnect();
      html.classList.remove("kb-tray-open");
      html.style.setProperty("--kb-tray-h", "0px");
    };
  }, [open]);
  useEffect(() => {
    if (!n) setListOpen(false);
  }, [n]);
  useEffect(() => {
    if (!listOpen) return;
    const outside = (e: PointerEvent) => {
      if (!root.current?.contains(e.target as Node)) setListOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [listOpen]);

  if (!open) return null;
  const run = async (how: "send" | "draft" | "copy") => {
    if (!n) return;
    const ids = sel.items.map((i) => i.id);
    const out = await handOver(composeMessage(sel), how);
    setFlash(out);
    // Items picked and note edits made while the request was in flight stay for the next one.
    if (out.sent) selection.settle(ids, sel.note);
  };
  const entries: MenuEntry[] = [
    { key: "send", label: "Send to chat", icon: SEND, hint: "↵", run: () => void run("send") },
    { key: "draft", label: "Put in composer", icon: PEN, run: () => void run("draft") },
    { key: "copy", label: "Copy", icon: COPY, run: () => void run("copy") },
  ];
  return (
    <div
      ref={root}
      className="kb-tray"
      role="region"
      aria-label="Selected for chat"
      onKeyDown={(e) => {
        if (e.key === "Escape" && listOpen) {
          setListOpen(false);
          listBtn.current?.focus();
        }
      }}
    >
      {listOpen && n > 0 && (
        <div className="kb-tray-list">
          <ul>
            {sel.items.map((i) => (
              <li key={i.id}>
                <span className="kb-tray-item">
                  <span className="kb-tray-title">{i.title}</span>
                  <span className="kb-tray-task">{i.task}</span>
                </span>
                <button
                  type="button"
                  className="kb-icon-btn"
                  aria-label={`Remove ${i.title}`}
                  onClick={() => selection.remove([i.id])}
                >
                  <Icon d={X} />
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
      {n > 0 ? (
        <>
          <button
            ref={listBtn}
            type="button"
            className="kb-tray-count"
            aria-expanded={listOpen}
            onClick={() => setListOpen((v) => !v)}
          >
            <b>{n}</b> for chat <Icon d={CARET} size={12} />
          </button>
          <input
            className="kb-tray-note"
            type="text"
            placeholder="Add a note for the agent (optional)"
            aria-label="Note for the agent"
            value={sel.note}
            onChange={(e) => selection.setNote(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.nativeEvent.isComposing) void run("send");
            }}
          />
          <span className="kb-tray-send">
            <button type="button" className="kb-tray-primary" onClick={() => void run("send")}>
              <Icon d={SEND} />
              {flash?.text ?? "Send"}
            </button>
            <button
              ref={menu.caret}
              type="button"
              className="kb-tray-caret"
              aria-label="More ways to send"
              aria-haspopup="menu"
              aria-expanded={menu.open}
              onClick={() => menu.setOpen((v) => !v)}
            >
              <Icon d={CARET} size={12} />
            </button>
            {menu.open && <Menu entries={entries} onClose={menu.close} anchor={menu.caret} up />}
          </span>
          <button
            type="button"
            className="kb-icon-btn"
            aria-label="Clear the selection"
            title="Clear the selection"
            onClick={() => selection.clear()}
          >
            <Icon d={X} />
          </button>
        </>
      ) : (
        <span className="kb-tray-done" role="status">
          <Icon d={flash?.ok ? CHECK : X} />
          {flash?.text}
        </span>
      )}
    </div>
  );
}
