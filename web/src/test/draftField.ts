import { EditorView } from "@codemirror/view";
import { act } from "@testing-library/react";

/** The editor behind a composer's message field, the element its `textbox` role names. */
export function draftView(field: HTMLElement): EditorView {
  const view = EditorView.findFromDOM(field);

  if (!view) throw new Error("Expected a chat composer's message field");

  return view;
}

/** What the field holds, as a textarea's value. */
export const draftText = (field: HTMLElement) => draftView(field).state.doc.toString();

/** The selected range, as a textarea's `selectionStart` and `selectionEnd`. */
export function draftSelection(field: HTMLElement) {
  const { from, to } = draftView(field).state.selection.main;

  return [from, to];
}

/** Focuses the field and types `text` over what it holds, leaving the caret after it. */
export function typeDraft(field: HTMLElement, text: string) {
  const view = draftView(field);

  act(() => {
    view.focus();
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: text },
      selection: { anchor: text.length },
      userEvent: "input.type",
    });
  });
}

/** Selects from `start` to `end` as the person would. */
export function selectDraft(field: HTMLElement, start: number, end = start) {
  const view = draftView(field);

  act(() => view.dispatch({ selection: { anchor: start, head: end }, userEvent: "select" }));
}
