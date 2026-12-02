// The message field every chat composer shares: attached citations above, then
// a plain textarea over a layer that marks recognized skills and inserted
// citation references. The textarea stays native, so typing, selection, undo,
// dictation, and composition behave as they always do.
import { type KeyboardEvent, type ReactNode, type RefObject, useId, useRef } from "react";

import type { SkillAutocomplete } from "../agent/SkillAutocomplete";
import type { SkillInvocation } from "../agent/skillMatch";
import { citationName } from "./citation";
import type { ChatDraft } from "./chatDraft";
import { CitationTray } from "./CitationParts";
import { setChatDraftText, useChatDraft } from "./chatSession";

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

export function DraftField({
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
  const describedBy = useId();
  const marks = draftMarks(draft, skills?.invocations ?? []);

  return (
    <>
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
          onFocus={(event) => skills?.onFocus(event.currentTarget)}
          onBlur={(event) => skills?.onBlur(event.relatedTarget)}
          onSelect={(event) => skills?.onSelect(event.currentTarget)}
          onScroll={(event) => {
            if (layer.current) layer.current.scrollTop = event.currentTarget.scrollTop;
          }}
          onChange={(event) => {
            setChatDraftText(draftKey, event.target.value, event.target.selectionEnd);
            skills?.onChangeSelection(event.currentTarget);
          }}
          onKeyDown={(event) => {
            if (skills?.handleKeyDown(event)) return;
            onKeyDown?.(event);
          }}
        />
        {marks.length ? (
          <p id={describedBy} className="sr-only">
            {marks.map((mark) => mark.name).join(". ")}
          </p>
        ) : null}
      </div>
      {skills?.popover}
    </>
  );
}
