// The window's one capture state: the selection a person may cite, the target
// under the pointer in pick mode, and the picks waiting to attach. Documents
// and frames propose; only the host's own controls attach.
import { useSyncExternalStore } from "react";

import { ATTACH_CITATIONS_EVENT, type CitationCandidate } from "./citeTargets";

/** A box in this window's viewport. */
export type ViewportRect = { left: number; top: number; width: number; height: number };

/** A document or viewer that offers captures. Compared by identity; the name is for debugging. */
export type CaptureOwner = { readonly name: string };

type Offered = {
  /** It withdraws everything it offered when its page goes. */
  owner: CaptureOwner;
  candidate: CitationCandidate;
  rect: ViewportRect;
  /** False once the page that showed it is no longer the one on screen. */
  valid: () => boolean;
};

export type Proposal = Offered & { done?: () => void };

export type Hover = Offered & {
  /** The same target offered twice has the same identity. */
  identity: unknown;
  /** Measures the target again, so its outline follows it while the page scrolls. */
  measure?: () => ViewportRect;
};

export type Pick = Hover & { key: number; note: string };

export type CaptureState = {
  picking: boolean;
  proposal: Proposal | null;
  hover: Hover | null;
  picks: Pick[];
  /** Bumped when a watched page scrolls or resizes, so outlines measure again. */
  layout: number;
};

let state: CaptureState = { picking: false, proposal: null, hover: null, picks: [], layout: 0 };

let nextKey = 1;

let returnFocus: Element | null = null;

const listeners = new Set<() => void>();

function update(next: Partial<CaptureState>) {
  state = { ...state, ...next };

  for (const listener of listeners) listener();
}

export const getCaptureState = () => state;

export function subscribeCapture(listener: () => void) {
  listeners.add(listener);

  return () => listeners.delete(listener);
}

export const useCaptureState = () => useSyncExternalStore(subscribeCapture, getCaptureState);

/** Hands candidates to the chat draft. A note is kept only when it says something. */
export function attachCitations(candidates: CitationCandidate[]) {
  if (candidates.length === 0) return;

  const detail = candidates.map(({ note, ...candidate }) =>
    note?.trim() ? { ...candidate, note: note.trim() } : candidate,
  );

  window.dispatchEvent(new CustomEvent(ATTACH_CITATIONS_EVENT, { detail }));
}

export function propose(proposal: Proposal) {
  update({ proposal });
}

/** Drops `owner`'s selection proposal, if it is the current one. */
export function clearProposal(owner: CaptureOwner) {
  if (state.proposal?.owner === owner) update({ proposal: null });
}

/** Drops everything `owner` offered: its page left the screen. */
export function withdraw(owner: CaptureOwner) {
  const picks = state.picks.filter((pick) => pick.owner !== owner);

  if (
    state.proposal?.owner !== owner &&
    state.hover?.owner !== owner &&
    picks.length === state.picks.length
  )
    return;

  update({
    proposal: state.proposal?.owner === owner ? null : state.proposal,
    hover: state.hover?.owner === owner ? null : state.hover,
    picks,
  });
}

/** Attaches the proposed quote, if its page is still the one that showed it. */
export function citeProposal(): boolean {
  const { proposal } = state;

  update({ proposal: null });

  if (!proposal?.valid()) return false;
  attachCitations([proposal.candidate]);
  proposal.done?.();

  return true;
}

export function setPicking(picking: boolean) {
  if (picking === state.picking) return;

  if (picking) {
    returnFocus = document.activeElement;
    update({ picking, proposal: null });

    return;
  }

  update({ picking, hover: null, picks: [] });
  const target = returnFocus;
  returnFocus = null;

  if (target instanceof HTMLElement && target.isConnected) target.focus({ preventScroll: true });
}

export const togglePicking = () => setPicking(!state.picking);

export function hoverTarget(hover: Hover | null, owner?: CaptureOwner) {
  if (!state.picking) return;

  if (hover === null) {
    if (state.hover && (!owner || state.hover.owner === owner)) update({ hover: null });

    return;
  }

  const current = state.hover;

  if (current && current.identity === hover.identity && current.owner === hover.owner) return;
  update({ hover });
}

/** Picks a target, or unpicks it when it was already picked. */
export function togglePick(target: Hover) {
  if (!state.picking) return;

  const existing = state.picks.find(
    (pick) => pick.identity === target.identity && pick.owner === target.owner,
  );

  update({
    picks: existing
      ? state.picks.filter((pick) => pick !== existing)
      : [...state.picks, { ...target, key: nextKey++, note: "" }],
  });
}

export function removePick(key: number) {
  update({ picks: state.picks.filter((pick) => pick.key !== key) });
}

export function setPickNote(key: number, note: string) {
  update({ picks: state.picks.map((pick) => (pick.key === key ? { ...pick, note } : pick)) });
}

/** Attaches every pick whose page is still on screen, and leaves pick mode. */
export function attachPicks() {
  const candidates = state.picks
    .filter((pick) => pick.valid())
    .map((pick) => ({ ...pick.candidate, note: pick.note }));

  attachCitations(candidates);
  setPicking(false);
}

/** Enter in pick mode: the focused target joins the picks, then all of them attach. */
export function pickFocusedAndAttach() {
  const { hover, picks } = state;

  if (
    hover &&
    !picks.some((pick) => pick.identity === hover.identity && pick.owner === hover.owner)
  )
    togglePick(hover);

  if (state.picks.length > 0) attachPicks();
}

export function relayout() {
  if (state.picking || state.proposal) update({ layout: state.layout + 1 });
}

/** Clears everything; for tests. */
export function resetCapture() {
  returnFocus = null;
  state = { picking: false, proposal: null, hover: null, picks: [], layout: 0 };

  for (const listener of listeners) listener();
}
