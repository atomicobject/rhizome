// The message field every chat composer shares: attached citations above, then
// a small CodeMirror editor whose text is the draft's, exactly as it is sent.
// Each recognized skill and each inserted reference shows in the text as one
// inline chip, which opens its description or the citation's details.
import {
  history,
  historyKeymap,
  insertNewline,
  isolateHistory,
  standardKeymap,
} from "@codemirror/commands";
import { Compartment, EditorState, type Extension, Prec } from "@codemirror/state";
import { EditorView, keymap, placeholder as placeholderText } from "@codemirror/view";
import { type ReactNode, type RefObject, useId, useLayoutEffect, useRef, useState } from "react";

import type { SkillAutocomplete } from "../agent/SkillAutocomplete";
import type { SkillInvocation } from "../agent/skillMatch";
import { type ChatCitation, citationName, citationReference, citationSummary } from "./citation";
import type { ChatDraft } from "./chatDraft";
import { CitationTray, KindIcon } from "./CitationParts";
import {
  cancelChatUploads,
  chatDraftKey,
  isRecoveredDraft,
  linkChatMention,
  openRecoveredDraft,
  readChatDraft,
  setChatDraftText,
  uploadChatFile,
  useChatDraft,
  useChatPane,
} from "./chatSession";
import {
  chipField,
  cutsChip,
  type DraftChip,
  type DraftFieldHandle,
  drawChips,
  fromStore,
  historySlot,
  storeChange,
} from "./draftEditor";
import { InlineChip, type InlineChipKind } from "./InlineChip";

const CHIP_KINDS: InlineChipKind[] = ["skill", "file", "quote", "element"];

const settingsSlot = new Compartment();

/** Skill invocations and inserted references, in order, as the field's chips. */
export function draftChips(draft: ChatDraft, invocations: SkillInvocation[]): DraftChip[] {
  const citations = new Map(draft.citations.map((citation) => [citation.id, citation]));

  const chips: DraftChip[] = [
    ...invocations.map(({ start, end, skill }) => ({
      id: `skill:${skill.name}`,
      from: start,
      to: end,
      kind: "skill" as const,
      label: skill.name,
      name: `Skill: ${skill.name}`,
      title: skill.description ?? "",
    })),
    ...draft.mentions.flatMap((mention) => {
      const citation = citations.get(mention.citationId);

      return citation
        ? [
            {
              id: citation.id,
              from: mention.start,
              to: mention.end,
              kind: citation.kind,
              label: citation.label,
              name: citationName(citation),
              title: citationSummary(citation),
            },
          ]
        : [];
    }),
  ].sort((left, right) => left.from - right.from);

  return chips.filter((chip, index) => index === 0 || chip.from >= (chips[index - 1]?.to ?? 0));
}

const selected = (view: EditorView) => ({
  start: view.state.selection.main.from,
  end: view.state.selection.main.to,
});

function OtherDrafts() {
  const { drafts, sending } = useChatPane();

  return [...drafts].map(([key, draft]) => {
    if (!isRecoveredDraft(key)) return null;
    const label = draft.text.trim() || draft.citations[0]?.label || "Previous message";

    return (
      <button
        key={key}
        type="button"
        className="chat-attach"
        disabled={sending}
        onClick={() => openRecoveredDraft(key)}
      >
        Open draft “{label.slice(0, 64)}”
      </button>
    );
  });
}

export function DraftField({
  children,
  draftKey,
  fieldRef,
  skills,
  leading,
  label = "Message",
  placeholder,
  disabled = false,
  onKeyDown,
}: {
  children: ReactNode;
  draftKey: string;
  fieldRef: RefObject<DraftFieldHandle | null>;
  /** The skill picker, where the composer knows its agent. */
  skills?: SkillAutocomplete;
  /** First in the attachment row, such as the page being looked at. */
  leading?: ReactNode;
  label?: string;
  placeholder: string;
  disabled?: boolean;
  /** Runs when the skill picker did not take the key. */
  onKeyDown?: (event: KeyboardEvent) => void;
}) {
  const draft = useChatDraft(draftKey);
  const host = useRef<HTMLDivElement>(null);
  const looks = useRef<HTMLSpanElement>(null);
  const editor = useRef<EditorView | null>(null);
  const picker = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const [openID, setOpenID] = useState("");
  const panelID = useId();
  const describedBy = useId();
  const chips = draftChips(draft, skills?.invocations ?? []);
  const openSkill = chips.find((chip) => chip.kind === "skill" && chip.id === openID);

  // A textarea's defaults, which CodeMirror turns off for code.
  const attributes = Object.fromEntries([
    ["aria-label", label],
    ["aria-disabled", String(disabled)],
    ["spellcheck", "true"],
    ["autocorrect", "on"],
    ["autocapitalize", "sentences"],
    ...(chips.length ? [["aria-describedby", describedBy]] : []),
    ...Object.entries(skills?.ariaProps ?? {}).flatMap(([name, value]) =>
      value === undefined ? [] : [[name, String(value)]],
    ),
  ]);

  const settings: Extension = [
    EditorView.editable.of(!disabled),
    EditorState.readOnly.of(disabled),
    EditorView.contentAttributes.of(attributes),
    placeholderText(placeholder),
  ];

  const settingsKey = JSON.stringify([disabled, placeholder, attributes]);

  // What the editor shows, so a render only dispatches what changed.
  const shown = useRef({
    key: draftKey,
    chips: "",
    settings: settingsKey,
    sent: draft.delivery?.submission,
  });

  // The editor's handlers read the latest render's values.
  const latest = useRef({ draftKey, skills, onKeyDown, attach });

  latest.current = { draftKey, skills, onKeyDown, attach };

  useLayoutEffect(() => {
    if (!host.current) return;

    const view = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: readChatDraft(latest.current.draftKey).text,
        extensions: [
          historySlot.of(history()),
          settingsSlot.of(settings),
          chipField,
          EditorView.lineWrapping,
          Prec.highest(
            EditorView.domEventHandlers({
              keydown(event) {
                const { skills, onKeyDown } = latest.current;

                if (skills?.handleKeyDown(event)) return true;

                if (
                  event.key === "Enter" &&
                  !event.metaKey &&
                  !event.ctrlKey &&
                  window.matchMedia?.("(pointer: coarse)").matches
                )
                  return false;
                onKeyDown?.(event);

                return event.defaultPrevented;
              },
              paste(event) {
                if (!event.clipboardData?.files.length) return false;
                event.preventDefault();
                latest.current.attach(event.clipboardData.files);

                return true;
              },
              // The frame attaches dropped files; the editor would insert their contents.
              drop: (event) => Boolean(event.dataTransfer?.files.length),
              focus(_event, view) {
                latest.current.skills?.onFocus(selected(view));

                return false;
              },
              blur(event) {
                latest.current.skills?.onBlur(event.relatedTarget);

                return false;
              },
            }),
          ),
          keymap.of([
            { key: "Enter", run: insertNewline, shift: insertNewline },
            ...standardKeymap.filter((binding) => binding.key !== "Escape"),
            ...historyKeymap,
          ]),
          EditorView.updateListener.of((update) => {
            if (update.transactions.some((transaction) => transaction.annotation(fromStore)))
              return;
            const { draftKey, skills } = latest.current;

            if (update.docChanged) {
              // An edit can drop a chip the store keeps, so the next render draws them all again.
              shown.current.chips = "";
              setChatDraftText(
                draftKey,
                update.state.doc.toString(),
                update.state.selection.main.head,
              );
            }

            if ((update.docChanged || update.selectionSet) && update.view.hasFocus)
              skills?.onSelect(
                selected(update.view),
                update.transactions.some((transaction) => transaction.isUserEvent("input")),
              );
          }),
        ],
      }),
    });

    editor.current = view;
    shown.current = {
      ...shown.current,
      key: latest.current.draftKey,
      chips: "",
      settings: settingsKey,
    };
    fieldRef.current = {
      focus: () => view.focus(),
      selection: () => selected(view),
      setSelection(start, end = start) {
        const { length } = view.state.doc;

        view.dispatch({
          selection: { anchor: Math.min(start, length), head: Math.min(end, length) },
        });
      },
      element: view.dom,
    };

    return () => {
      view.destroy();
      editor.current = null;
      fieldRef.current = null;
    };
  }, []);

  useLayoutEffect(() => {
    const view = editor.current;

    if (!view || !looks.current) return;

    const sent = draft.delivery?.submission;
    // A message of attachments alone leaves the empty text as it was.
    const emptied = sent !== undefined && sent !== shown.current.sent && !draft.text;

    shown.current.sent = sent;

    if (shown.current.key !== draftKey || emptied || view.state.doc.toString() !== draft.text) {
      const change = storeChange(view.state, draft.text);

      // A picked skill or an uploaded file can be undone. Another draft, a
      // send, or a removed citation cannot, so each starts a new history.
      const undoable =
        shown.current.key === draftKey &&
        Boolean(draft.text) &&
        !cutsChip(view.state, change.changes);

      view.dispatch({
        ...change,
        annotations: [fromStore.of(true), isolateHistory.of("full")],
        effects: undoable ? [] : historySlot.reconfigure([]),
      });

      if (!undoable) view.dispatch({ effects: historySlot.reconfigure(history()) });
      shown.current.key = draftKey;
      // The new text can drop chips that the new draft has too.
      shown.current.chips = "";
    }

    const chipsKey = JSON.stringify([chips, openID]);

    if (chipsKey !== shown.current.chips) {
      view.dispatch({ effects: drawChips(chips, looks.current, openID, panelID) });
      shown.current.chips = chipsKey;
    }

    if (settingsKey !== shown.current.settings) {
      view.dispatch({ effects: settingsSlot.reconfigure(settings) });
      shown.current.settings = settingsKey;
    }
  });

  function attach(files: FileList) {
    if (disabled || !files.length) return;
    const view = editor.current;
    const at = view ? view.state.selection.main.from : draft.text.length;

    view?.focus();

    for (const file of files) void uploadChatFile(draftKey, file, at);
  }

  /** Puts the reference at the caret as typing, so undo takes it out. */
  function insertReference(citation: ChatCitation) {
    const view = editor.current;

    if (!view) return;
    const { from } = view.state.selection.main;

    view.focus();
    view.dispatch(view.state.replaceSelection(citationReference(citation)), {
      userEvent: "input",
    });
    linkChatMention(draftKey, citation.id, from);
  }

  const toggle = (id: string) => setOpenID((current) => (current === id ? "" : id));

  return (
    <div
      className={`agent-composer__frame${dragging ? " is-dragging" : ""}`}
      onDragOver={(event) => {
        if (!event.dataTransfer.types.includes("Files")) return;
        event.preventDefault();
        event.dataTransfer.dropEffect = disabled ? "none" : "copy";
        setDragging(!disabled);
      }}
      onDragLeave={(event) => {
        if (
          event.relatedTarget instanceof Node &&
          event.currentTarget.contains(event.relatedTarget)
        )
          return;
        setDragging(false);
      }}
      onDrop={(event) => {
        setDragging(false);

        if (!event.dataTransfer.files.length) return;
        event.preventDefault();
        attach(event.dataTransfer.files);
      }}
    >
      {draftKey === chatDraftKey("") && <OtherDrafts />}
      <CitationTray
        draftKey={draftKey}
        draft={draft}
        fieldRef={fieldRef}
        leading={leading}
        openID={openID}
        panelID={panelID}
        onToggle={toggle}
        onInsert={insertReference}
      />
      {openSkill ? (
        <p id={panelID} className="draft-skill-details" role="region" aria-label={openSkill.name}>
          {openSkill.title || "This agent's skill catalog has no description for it."}
        </p>
      ) : null}
      <div
        className="draft-field"
        ref={host}
        onClick={(event) => {
          const id =
            event.target instanceof Element
              ? event.target.closest<HTMLElement>("[data-chip]")?.dataset.chip
              : undefined;

          if (id) toggle(id);
        }}
      />
      <span hidden ref={looks}>
        {CHIP_KINDS.map((kind) => (
          <InlineChip key={kind} kind={kind} label="" />
        ))}
      </span>
      {chips.length ? (
        <p id={describedBy} className="sr-only">
          {chips.map((chip) => chip.name).join(". ")}
        </p>
      ) : null}
      {skills?.popover}
      <input
        type="file"
        multiple
        hidden
        disabled={disabled}
        ref={picker}
        onChange={(event) => {
          if (event.target.files) attach(event.target.files);
          event.target.value = "";
        }}
      />
      {draft.uploads.length ? (
        <p className="agent-composer__upload">
          <span role="status">
            Uploading {draft.uploads.length === 1 ? "file" : `${draft.uploads.length} files`}…
          </span>{" "}
          <button
            type="button"
            className="agent-composer__upload-cancel"
            aria-label={draft.uploads.length === 1 ? "Cancel upload" : "Cancel uploads"}
            onClick={() => {
              cancelChatUploads(draftKey);
              fieldRef.current?.focus();
            }}
          >
            Cancel
          </button>
        </p>
      ) : null}
      <div className="agent-composer__bar">
        <button
          type="button"
          className="chat-agent-trigger agent-composer__attach"
          title="Attach files"
          aria-label="Attach files"
          disabled={disabled}
          onClick={() => picker.current?.click()}
        >
          <KindIcon kind="file" />
        </button>
        {children}
      </div>
    </div>
  );
}
