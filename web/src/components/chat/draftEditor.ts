// The composer's CodeMirror pieces. Its document is the draft's text; skill
// invocations and inserted references are drawn over as chips, which the
// caret steps over and Backspace removes whole.
import {
  Annotation,
  type ChangeSet,
  Compartment,
  EditorSelection,
  type EditorState,
  StateEffect,
  StateField,
} from "@codemirror/state";
import { Decoration, type DecorationSet, EditorView, WidgetType } from "@codemirror/view";

import type { InlineChipKind } from "./InlineChip";

/** A chip over the draft's text from `from` to `to`; `id` names what it opens. */
export type DraftChip = {
  id: string;
  from: number;
  to: number;
  kind: InlineChipKind;
  label: string;
  /** The accessible name. */
  name: string;
  title: string;
};

/** A change the store made, which the field shows but does not send back. */
export const fromStore = Annotation.define<boolean>();

/** Reconfigured to start a new undo history. */
export const historySlot = new Compartment();

/**
 * A chip as an `InlineChip` the field rendered once per kind (`look`), with
 * its own label, wrapped in a button that opens it.
 */
class ChipWidget extends WidgetType {
  constructor(
    readonly chip: DraftChip,
    readonly look: Element,
    readonly controls: string,
  ) {
    super();
  }

  eq(other: ChipWidget) {
    return (
      JSON.stringify(other.chip) === JSON.stringify(this.chip) && other.controls === this.controls
    );
  }

  toDOM() {
    const button = document.createElement("button");

    button.type = "button";
    button.className = "draft-chip";
    button.append(this.look.cloneNode(true));
    this.label(button);

    return button;
  }

  /** Keeps the button, and so its focus, when the chip opens or closes. */
  updateDOM(dom: HTMLElement, _view: EditorView, from: this) {
    if (from.chip.kind !== this.chip.kind) return false;
    this.label(dom);

    return true;
  }

  private label(button: HTMLElement) {
    const label = button.querySelector(".inline-chip__label");

    button.dataset.chip = this.chip.id;
    button.title = this.chip.title;
    button.setAttribute("aria-label", this.chip.name);
    button.setAttribute("aria-expanded", String(Boolean(this.controls)));

    if (this.controls) button.setAttribute("aria-controls", this.controls);
    else button.removeAttribute("aria-controls");

    if (label) label.textContent = this.chip.label;
  }
}

const setChips = StateEffect.define<DecorationSet>();

export const chipField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(chips, transaction) {
    for (const effect of transaction.effects) if (effect.is(setChips)) return effect.value;

    return chips.map(transaction.changes);
  },
  provide: (field) => [
    EditorView.decorations.from(field),
    EditorView.atomicRanges.of((view) => view.state.field(field)),
  ],
});

/** The effect that draws `chips`, each in its kind's look; `open` is the expanded chip's id. */
export function drawChips(
  chips: DraftChip[],
  looks: Element,
  open: string,
  panelID: string,
): StateEffect<DecorationSet> {
  return setChips.of(
    Decoration.set(
      chips.flatMap((chip) => {
        const look = looks.querySelector(`.inline-chip--${chip.kind}`);

        return look
          ? [
              Decoration.replace({
                widget: new ChipWidget(chip, look, chip.id === open ? panelID : ""),
              }).range(chip.from, chip.to),
            ]
          : [];
      }),
    ),
  );
}

/**
 * The store's text as a change to the field's: the shortest edit between
 * their common ends. The caret and any selection keep to the text they were
 * on, and text inserted at the caret goes before it.
 */
export function storeChange(state: EditorState, text: string) {
  const old = state.doc.toString();
  const shorter = Math.min(old.length, text.length);
  let prefix = 0;

  while (prefix < shorter && old[prefix] === text[prefix]) prefix++;

  let suffix = 0;

  while (
    suffix < shorter - prefix &&
    old[old.length - 1 - suffix] === text[text.length - 1 - suffix]
  )
    suffix++;

  const changes = state.changes({
    from: prefix,
    to: old.length - suffix,
    insert: text.slice(prefix, text.length - suffix),
  });

  const { anchor, head, empty } = state.selection.main;
  const forward = anchor <= head;

  const selection = empty
    ? EditorSelection.cursor(changes.mapPos(head, 1))
    : EditorSelection.range(
        changes.mapPos(anchor, forward ? 1 : -1),
        changes.mapPos(head, forward ? -1 : 1),
      );

  return { changes, selection };
}

/** Whether `changes` delete any of a drawn chip. */
export function cutsChip(state: EditorState, changes: ChangeSet) {
  let cuts = false;

  changes.iterChangedRanges((from, to) =>
    state.field(chipField).between(from, to, (chipFrom, chipTo) => {
      if (chipFrom < to && chipTo > from) cuts = true;
    }),
  );

  return cuts;
}

/** The composer's message field, as its callers reach it. */
export type DraftFieldHandle = {
  focus: () => void;
  /** The selected range, as offsets into the draft's text. */
  selection: () => { start: number; end: number };
  setSelection: (start: number, end?: number) => void;
  /** The field's outermost element. */
  element: HTMLElement;
};
