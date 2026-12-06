// The KB-wide chat selection: items picked on any KB page, a note, and the ids sent this session.
// Kept in sessionStorage keyed by vault and experience, like the panel's Recent list, so every
// KB page in this window shares it. Same-frame subscribers hear writes at once; other frames of
// the window hear them through the `storage` event.
import { useSyncExternalStore } from "react";
import { getViewInvocation } from "@rhizome/kit";

/** One thing an agent can be asked about: what it is, and what to do with it. */
export type ChatItem = {
  /** Stable id the agent can find, usually the record's kbId or note path. */
  id: string;
  /** Human title shown in the tray and the request. */
  title: string;
  /** The task verb for this item, e.g. "Plan approach". */
  task: string;
  /** The full request for this item alone. */
  prompt: string;
};

export type Selection = { items: ChatItem[]; note: string };

const EMPTY: Selection = { items: [], note: "" };

function keys() {
  let scope = ":";
  try {
    const { vaultKey, view } = getViewInvocation();
    scope = `${vaultKey ?? ""}:${view.experienceKey ?? view.id}`;
  } catch {
    // Outside a view frame (tests): one shared scope.
  }
  return { selection: `rhizome.kb.selection:${scope}`, sent: `rhizome.kb.sent:${scope}` };
}
let cachedKeys: ReturnType<typeof keys> | undefined;
const storageKeys = () => (cachedKeys ??= keys());

function read(key: string): string | null {
  try {
    return window.sessionStorage.getItem(key);
  } catch {
    return null;
  }
}
const listeners = new Set<() => void>();
function write(key: string, value: string) {
  try {
    window.sessionStorage.setItem(key, value);
    memory.delete(key);
  } catch {
    // Storage refused (private mode or full): the selection lasts as long as this frame.
    memory.set(key, value);
  }
  for (const fn of listeners) fn();
}
const memory = new Map<string, string>();
const raw = (key: string) => memory.get(key) ?? read(key) ?? null;

function subscribe(fn: () => void) {
  listeners.add(fn);
  const onStorage = (e: StorageEvent) => {
    const k = storageKeys();
    if (e.key === null || e.key === k.selection || e.key === k.sent) fn();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(fn);
    window.removeEventListener("storage", onStorage);
  };
}

/** What sessionStorage held; anything malformed is dropped rather than trusted. */
function parseSelection(text: string | null): Selection {
  if (!text) return EMPTY;
  try {
    const v = JSON.parse(text) as Partial<Selection>;
    const items = Array.isArray(v.items)
      ? v.items.filter(
          (i): i is ChatItem =>
            !!i && typeof i.id === "string" && typeof i.title === "string" &&
            typeof i.task === "string" && typeof i.prompt === "string",
        )
      : [];
    return { items, note: typeof v.note === "string" ? v.note : "" };
  } catch {
    return EMPTY;
  }
}

// Snapshots are cached by their stored text so useSyncExternalStore sees a stable value.
let lastSel: { text: string | null; value: Selection } = { text: null, value: EMPTY };
function selectionSnapshot() {
  const text = raw(storageKeys().selection);
  if (text !== lastSel.text) lastSel = { text, value: parseSelection(text) };
  return lastSel.value;
}
let lastSent: { text: string | null; value: ReadonlySet<string> } = { text: null, value: new Set() };
function sentSnapshot() {
  const text = raw(storageKeys().sent);
  if (text !== lastSent.text) {
    let ids: string[] = [];
    try {
      const v = JSON.parse(text ?? "[]");
      if (Array.isArray(v)) ids = v.filter((x) => typeof x === "string");
    } catch {
      // Malformed: nothing marked sent.
    }
    lastSent = { text, value: new Set(ids) };
  }
  return lastSent.value;
}

const save = (next: Selection) => write(storageKeys().selection, JSON.stringify(next));

export const selection = {
  add(items: ChatItem[]) {
    const cur = selectionSnapshot();
    const have = new Set(cur.items.map((i) => i.id));
    const fresh = items.filter((i) => !have.has(i.id));
    if (fresh.length) save({ ...cur, items: [...cur.items, ...fresh] });
  },
  remove(ids: string[]) {
    const drop = new Set(ids);
    const cur = selectionSnapshot();
    save({ ...cur, items: cur.items.filter((i) => !drop.has(i.id)) });
  },
  toggle(item: ChatItem, on: boolean) {
    if (on) selection.add([item]);
    else selection.remove([item.id]);
  },
  setNote: (note: string) => save({ ...selectionSnapshot(), note }),
  clear: () => save(EMPTY),
  /** After a batch went to chat: mark it sent and drop its items, and clear the note it carried
   * unless the note was edited while the request was in flight. */
  settle(ids: string[], sentNote: string) {
    selection.markSent(ids);
    const drop = new Set(ids);
    const cur = selectionSnapshot();
    save({ items: cur.items.filter((i) => !drop.has(i.id)), note: cur.note === sentNote ? "" : cur.note });
  },
  /** Marks ids sent this session. */
  markSent(ids: string[]) {
    const next = new Set([...sentSnapshot(), ...ids]);
    write(storageKeys().sent, JSON.stringify([...next]));
  },
};

/** The current selection; re-renders when any KB page in this window changes it. */
export function useSelection(): Selection {
  return useSyncExternalStore(subscribe, selectionSnapshot, () => EMPTY);
}

/** Ids sent to chat this session. */
export function useSent(): ReadonlySet<string> {
  return useSyncExternalStore(subscribe, sentSnapshot, () => lastSent.value);
}

const DEFAULT_PREAMBLE = "Work through these requests in order. Follow each one as written.";

/** The one message the tray sends: the note, the preamble, then each item's own request. */
export function composeMessage({ items, note }: Selection): string {
  const parts = [note.trim(), DEFAULT_PREAMBLE, ...items.map((i, n) => `${n + 1}. ${i.title}: ${i.prompt}`)];
  return parts.filter(Boolean).join("\n\n");
}
