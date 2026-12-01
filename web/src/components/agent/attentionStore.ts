import { useSyncExternalStore } from "react";

// The attention dock's answers in progress, by request, the request it shows
// for each root, and the requests this window has closed. It lives outside
// the components so a draft answer and the shown request survive Inspect,
// switching views, and the pane remounting. Nothing here is persisted: a
// secret answer never leaves memory except to the agent.

/** Picked option labels per question, the Other text per question, and the step shown. */
export type QuestionDraft = {
  step: number;
  picked: Readonly<Record<string, readonly string[]>>;
  other: Readonly<Record<string, string>>;
};

export const EMPTY_DRAFT: QuestionDraft = { step: 0, picked: {}, other: {} };

/** The request a root's dock shows, and where it was, so a closed one leaves the next in its place. */
export type DockFocus = { key: string; index: number };

/** A draft answer and the root conversation its request belongs to. */
type RootedDraft = { rootID: string; draft: QuestionDraft };

type AttentionState = {
  drafts: ReadonlyMap<string, RootedDraft>;
  focus: ReadonlyMap<string, DockFocus>;
  closed: ReadonlySet<string>;
};

const empty = (): AttentionState => ({ drafts: new Map(), focus: new Map(), closed: new Set() });

let state = empty();

const listeners = new Set<() => void>();

function update(next: AttentionState) {
  state = next;

  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => listeners.delete(listener);
}

const snapshot = () => state;

export const useAttention = () => useSyncExternalStore(subscribe, snapshot, snapshot);

export function setQuestionDraft(rootID: string, key: string, draft: QuestionDraft) {
  update({ ...state, drafts: new Map(state.drafts).set(key, { rootID, draft }) });
}

export function focusRequest(rootID: string, focus: DockFocus) {
  update({ ...state, focus: new Map(state.focus).set(rootID, focus) });
}

/** Closes a request here (answered, or answered first elsewhere) and drops its draft. */
export function closeRequest(key: string) {
  const drafts = new Map(state.drafts);

  drafts.delete(key);
  update({ ...state, drafts, closed: new Set(state.closed).add(key) });
}

/** Drops the drafts of requests that closed some other way. */
export function dropDrafts(keys: readonly string[]) {
  if (!keys.some((key) => state.drafts.has(key))) return;
  const drafts = new Map(state.drafts);

  for (const key of keys) drafts.delete(key);
  update({ ...state, drafts });
}

/**
 * Drops a root's drafts whose requests are not in `open`, the root's full
 * set of open requests (its own and its descendants'), even while no dock
 * for the root is mounted.
 */
export function pruneDrafts(rootID: string, open: ReadonlySet<string>) {
  dropDrafts(
    [...state.drafts].flatMap(([key, item]) =>
      item.rootID === rootID && !open.has(key) ? [key] : [],
    ),
  );
}

export function resetAttentionForTests() {
  state = empty();
}
