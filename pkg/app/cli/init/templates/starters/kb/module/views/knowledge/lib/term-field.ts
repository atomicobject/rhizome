// Home's search term: a compact chip once committed, an input while editing. Pure, so the test
// drives the same transitions as the field. A term is committed only on Enter or when the field
// loses focus, never while typing, so a pause mid-word neither swaps the field for a chip nor
// drops keystrokes.

export type TermState = { find: string; draft: string; editing: boolean };
export type TermEvent =
  /** The input took focus, the chip was clicked, or the header's Search the KB ran. */
  | { type: "open" }
  | { type: "input"; text: string }
  | { type: "enter" }
  | { type: "blur" }
  | { type: "clear" }
  /** The `find` param changed from outside the field: Back, or a link. */
  | { type: "external"; find: string };

export const termStart = (find: string): TermState => ({ find, draft: find, editing: false });

/** Whether the field shows the committed term as a chip. */
export const showsChip = (s: TermState) => !!s.find && !s.editing;

/** One transition. `commit` is the new `find` param (null clears it); absent, nothing is written. */
export function termStep(s: TermState, e: TermEvent): { state: TermState; commit?: string | null } {
  switch (e.type) {
    case "open":
      return { state: { ...s, editing: true } };
    case "input":
      return { state: { ...s, draft: e.text } };
    case "enter":
    case "blur": {
      const find = s.draft.trim();
      const state = { find, draft: find, editing: false };
      return find === s.find ? { state } : { state, commit: find || null };
    }
    case "clear":
      return s.find
        ? { state: { ...s, find: "", draft: "" }, commit: null }
        : { state: { ...s, draft: "" } };
    case "external":
      return { state: s.editing ? { ...s, find: e.find } : termStart(e.find) };
  }
}
