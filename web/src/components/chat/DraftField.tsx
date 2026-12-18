// The message field every chat composer shares: attached citations above, then
// a plain textarea over a layer that marks recognized skills and inserted
// citation references, then the recognized skills with their descriptions.
// The textarea stays native, so typing, selection, undo, dictation, and
// composition behave as they always do; an icon inside it would shift the
// text away from its marks, so a skill's icon sits on its chip below.
import {
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import type { SkillAutocomplete } from "../agent/SkillAutocomplete";
import type { SkillInvocation } from "../agent/skillMatch";
import { citationName } from "./citation";
import type { ChatDraft } from "./chatDraft";
import { CitationTray, KindIcon } from "./CitationParts";
import {
  cancelChatUploads,
  chatDraftKey,
  isRecoveredDraft,
  openRecoveredDraft,
  setChatDraftText,
  uploadChatFile,
  useChatDraft,
  useChatPane,
} from "./chatSession";

type Mark = { start: number; end: number; kind: "skill" | "mention"; name: string };

/** Skill invocations and inserted references, in order, for the marking layer. */
export function draftMarks(draft: ChatDraft, invocations: SkillInvocation[]): Mark[] {
  const citations = new Map(draft.citations.map((citation) => [citation.id, citation]));

  const marks: Mark[] = [
    ...invocations.map(({ start, end, skill }) => ({
      start,
      end,
      kind: "skill" as const,
      name: `Skill: ${skill.name}`,
    })),
    ...draft.mentions.flatMap((mention) => {
      const citation = citations.get(mention.citationId);

      return citation
        ? [
            {
              start: mention.start,
              end: mention.end,
              kind: "mention" as const,
              name: citationName(citation),
            },
          ]
        : [];
    }),
  ].sort((left, right) => left.start - right.start);

  return marks.filter((mark, index) => index === 0 || mark.start >= (marks[index - 1]?.end ?? 0));
}

function MarkedText({ text, marks }: { text: string; marks: Mark[] }) {
  const parts: ReactNode[] = [];
  let at = 0;

  for (const mark of marks) {
    parts.push(text.slice(at, mark.start));
    parts.push(
      <mark key={mark.start} className={`draft-field__mark draft-field__mark--${mark.kind}`}>
        {text.slice(mark.start, mark.end)}
      </mark>,
    );
    at = mark.end;
  }

  // A trailing newline needs a character after it to take up its line.
  parts.push(`${text.slice(at)}​`);

  return parts;
}

/** A skill's cube, as the composer marks it. */
function SkillIcon() {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth={1.3}>
      <path d="M8 2.2 13 5v6L8 13.8 3 11V5zM3 5l5 2.8L13 5M8 7.8v6" strokeLinejoin="round" />
    </svg>
  );
}

/**
 * Each skill the message invokes, once, as written: a chip that opens its
 * catalog description. The invocation itself stays in the text as typed.
 */
function SkillChips({ text, invocations }: { text: string; invocations: SkillInvocation[] }) {
  const [openName, setOpenName] = useState("");
  const panelID = useId();

  const skills = [
    ...new Map(
      invocations.map(({ skill, start, end }) => [
        skill.name,
        { skill, token: text.slice(start, end) },
      ]),
    ).values(),
  ];

  if (!skills.length) return null;
  const open = skills.find(({ skill }) => skill.name === openName)?.skill;

  return (
    <div className="draft-skills">
      <div className="draft-skills__chips" role="group" aria-label="Skills in this message">
        {skills.map(({ skill, token }) => (
          <button
            key={skill.name}
            type="button"
            className={`draft-skill${skill === open ? " is-open" : ""}`}
            aria-label={`Skill: ${skill.name}`}
            aria-expanded={skill === open}
            aria-controls={skill === open ? panelID : undefined}
            onClick={() => setOpenName((current) => (current === skill.name ? "" : skill.name))}
          >
            <SkillIcon />
            <span>{token}</span>
          </button>
        ))}
      </div>
      {open ? (
        <p
          id={panelID}
          className="draft-skills__details"
          role="region"
          aria-label={`Skill: ${open.name}`}
        >
          {open.description || "This agent's skill catalog has no description for it."}
        </p>
      ) : null}
    </div>
  );
}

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
  rows,
  disabled = false,
  onKeyDown,
}: {
  children: ReactNode;
  draftKey: string;
  fieldRef: RefObject<HTMLTextAreaElement | null>;
  /** The skill picker, where the composer knows its agent. */
  skills?: SkillAutocomplete;
  /** First in the attachment row, such as the page being looked at. */
  leading?: ReactNode;
  label?: string;
  placeholder: string;
  rows: number;
  disabled?: boolean;
  /** Runs when the skill picker did not take the key. */
  onKeyDown?: (event: KeyboardEvent<HTMLTextAreaElement>) => void;
}) {
  const draft = useChatDraft(draftKey);
  const layer = useRef<HTMLDivElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const pending = useRef(draft.uploads);
  // The caret before a finished upload re-rendered the text, which moves it to the end.
  const caret = useRef({ start: 0, end: 0 });
  const describedBy = useId();
  const marks = draftMarks(draft, skills?.invocations ?? []);

  useLayoutEffect(() => {
    const previous = pending.current;

    pending.current = draft.uploads;
    const field = fieldRef.current;

    if (!previous.length || !field || document.activeElement !== field) return;

    const inserted = draft.mentions
      .filter((mention) => previous.some(({ id }) => id === mention.citationId))
      .sort((left, right) => left.start - right.start);

    if (!inserted.length) return;
    let { start, end } = caret.current;
    const collapsed = start === end;

    // Text inserted at or before the caret pushes it along; text after leaves it.
    for (const mention of inserted) {
      const length = mention.end - mention.start;

      if (mention.start <= start) start += length;

      // A selection ending at the insertion point stays off the new reference.
      if (collapsed ? mention.start <= end : mention.start < end) end += length;
    }

    field.setSelectionRange(start, end);
    caret.current = { start, end };
  }, [draft, fieldRef]);

  function attach(files: FileList) {
    if (disabled || !files.length) return;
    const field = fieldRef.current;
    const at = field?.selectionStart ?? draft.text.length;

    if (field) {
      field.focus();
      caret.current = { start: field.selectionStart, end: field.selectionEnd };
    }

    for (const file of files) void uploadChatFile(draftKey, file, at);
  }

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
      <CitationTray draftKey={draftKey} draft={draft} fieldRef={fieldRef} leading={leading} />
      <div className="draft-field">
        <div className="draft-field__layer" ref={layer} aria-hidden="true">
          <MarkedText text={draft.text} marks={marks} />
        </div>
        <textarea
          ref={fieldRef}
          value={draft.text}
          aria-label={label}
          aria-describedby={marks.length ? describedBy : undefined}
          placeholder={placeholder}
          rows={rows}
          disabled={disabled}
          {...skills?.ariaProps}
          onFocus={(event) => {
            caret.current = {
              start: event.currentTarget.selectionStart,
              end: event.currentTarget.selectionEnd,
            };
            skills?.onFocus(event.currentTarget);
          }}
          onBlur={(event) => skills?.onBlur(event.relatedTarget)}
          onSelect={(event) => {
            caret.current = {
              start: event.currentTarget.selectionStart,
              end: event.currentTarget.selectionEnd,
            };
            skills?.onSelect(event.currentTarget);
          }}
          onPaste={(event) => {
            if (!event.clipboardData.files.length) return;
            event.preventDefault();
            attach(event.clipboardData.files);
          }}
          onScroll={(event) => {
            if (layer.current) layer.current.scrollTop = event.currentTarget.scrollTop;
          }}
          onChange={(event) => {
            caret.current = { start: event.target.selectionStart, end: event.target.selectionEnd };
            setChatDraftText(draftKey, event.target.value, event.target.selectionEnd);
            skills?.onChangeSelection(event.currentTarget);
          }}
          onKeyDown={(event) => {
            if (skills?.handleKeyDown(event)) return;

            if (
              event.key === "Enter" &&
              !event.metaKey &&
              !event.ctrlKey &&
              window.matchMedia?.("(pointer: coarse)").matches
            )
              return;
            onKeyDown?.(event);
          }}
        />
        {marks.length ? (
          <p id={describedBy} className="sr-only">
            {marks.map((mark) => mark.name).join(". ")}
          </p>
        ) : null}
      </div>
      <SkillChips text={draft.text} invocations={skills?.invocations ?? []} />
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
