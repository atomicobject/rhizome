// One request to an agent, gathered from several records: `AddAll` puts a whole list in it, and
// `ChatTray` shows what it holds, takes a note and hands it over. The selection lives in
// lib/selection.ts, so it follows the person from page to page. `html.kb-tray-open` takes the
// tray's height, `var(--kb-tray-h)`, off the page.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, ReactNode, RefObject } from "react";
import { usePageNavigation } from "@rhizome/kit";
import { composeMessage, selection, useSelection } from "./lib/selection.ts";
import type { ChatItem } from "./lib/selection.ts";
import "./chat-action.css";

export type { ChatItem };

// ---- Icons
const Icon = ({ d, size = 14 }: { d: ReactNode; size?: number }) => (
  <svg className="kb-ico" viewBox="0 0 24 24" width={size} height={size} aria-hidden="true">
    {d}
  </svg>
);
const SEND = <path d="M22 2 11 13M22 2l-7 20-4-9-9-4z" />;
const PEN = <path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z" />;
const COPY = (
  <>
    <rect x="9" y="9" width="13" height="13" rx="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </>
);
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
type MenuEntry = {
  key: string;
  label: string;
  icon: ReactNode;
  hint?: string;
  run: () => void;
};
function Menu({
  entries,
  onClose,
  anchor,
}: {
  entries: MenuEntry[];
  onClose: (refocus: boolean) => void;
  anchor: RefObject<HTMLElement | null>;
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
    <div ref={ref} role="menu" className="kb-menu" onKeyDown={onKey}>
      {entries.map((e) => (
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
      ))}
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

/** Adds a whole list to the request being gathered, or takes it out again. */
export function AddAll({ items }: { items: ChatItem[] }) {
  const have = new Set(useSelection().items.map((i) => i.id));
  if (items.length < 2) return null;
  const all = items.every((i) => have.has(i.id));
  const count = items.length.toLocaleString("en-US");
  return (
    <button
      type="button"
      className="ak-clear"
      onClick={() => (all ? selection.remove(items.map((i) => i.id)) : selection.add(items))}
    >
      {all ? `Take all ${count} out of the request` : `Add all ${count} to a request`}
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

  // The page gives up the tray's height, so nothing sits behind it.
  useLayoutEffect(() => {
    const html = document.documentElement;
    const el = root.current;
    if (!open || !el) {
      html.classList.remove("kb-tray-open");
      html.style.setProperty("--kb-tray-h", "0px");
      return;
    }
    const set = () => html.style.setProperty("--kb-tray-h", `${el.offsetHeight}px`);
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
            {menu.open && <Menu entries={entries} onClose={menu.close} anchor={menu.caret} />}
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
