// A structured question from an agent (SPEC-0142 US1). Options are native
// radios and checkboxes beside plain text, so their labels and descriptions
// stay selectable and copyable.
import { type KeyboardEvent, useId, useLayoutEffect, useRef } from "react";

import type { AgentUserInputAnswer, AgentUserInputQuestion } from "../../api/types";
import type { QuestionDraft } from "./attentionStore";
import { IS_MAC } from "./ChatAgentPanels";

/** The draft's pick for a question's Other text. */
const OTHER = "\u0000other";

function answersFor(question: AgentUserInputQuestion, draft: QuestionDraft): string[] {
  const other = (draft.other[question.id] ?? "").trim();

  if (!question.options?.length) return other ? [other] : [];

  return (draft.picked[question.id] ?? []).flatMap((label) =>
    label === OTHER ? (other ? [other] : []) : [label],
  );
}

/** The answers a draft gives, one entry per question. */
export function questionAnswers(
  questions: AgentUserInputQuestion[],
  draft: QuestionDraft,
): AgentUserInputAnswer[] {
  return questions.map((question) => ({
    questionId: question.id,
    answers: answersFor(question, draft),
  }));
}

/** A one-line name for a request's questions. */
export function questionTitle(questions: AgentUserInputQuestion[] | undefined): string {
  const first = questions?.[0];

  if (!first) return "A question";

  return first.question || first.header || "A question";
}

function GrowingText({
  id,
  value,
  secret,
  label,
  placeholder,
  onChange,
}: {
  id: string;
  value: string;
  secret: boolean;
  label: string;
  placeholder: string;
  onChange: (value: string) => void;
}) {
  const ref = useRef<HTMLTextAreaElement>(null);

  useLayoutEffect(() => {
    const field = ref.current;

    if (!field) return;
    field.style.height = "auto";
    field.style.height = `${field.scrollHeight}px`;
  }, [value]);

  // A secret is typed hidden and never kept in the transcript.
  if (secret)
    return (
      <input
        id={id}
        type="password"
        className="question-card__text-entry"
        aria-label={label}
        autoComplete="off"
        placeholder={placeholder}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    );

  return (
    <textarea
      ref={ref}
      id={id}
      rows={1}
      className="question-card__text-entry"
      aria-label={label}
      placeholder={placeholder}
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  );
}

function QuestionFields({
  question,
  draft,
  stepped,
  onDraft,
}: {
  question: AgentUserInputQuestion;
  draft: QuestionDraft;
  /** The step tabs already name each question's header. */
  stepped: boolean;
  onDraft: (draft: QuestionDraft) => void;
}) {
  const base = useId();
  const picked = draft.picked[question.id] ?? [];
  const other = draft.other[question.id] ?? "";
  const options = question.options ?? [];
  const type = question.multiSelect ? "checkbox" : "radio";

  const pick = (label: string, on: boolean) => {
    const next = question.multiSelect
      ? on
        ? [...picked.filter((item) => item !== label), label]
        : picked.filter((item) => item !== label)
      : on
        ? [label]
        : [];

    onDraft({ ...draft, picked: { ...draft.picked, [question.id]: next } });
  };

  const typeOther = (text: string) => {
    const others = { ...draft.other, [question.id]: text };

    if (!options.length) {
      onDraft({ ...draft, other: others });

      return;
    }

    // Typing picks Other; clearing it unpicks.
    const rest = picked.filter((item) => item !== OTHER);
    const nextPicked = text.trim() ? (question.multiSelect ? [...rest, OTHER] : [OTHER]) : rest;

    onDraft({ ...draft, other: others, picked: { ...draft.picked, [question.id]: nextPicked } });
  };

  return (
    <fieldset className="question-card__question">
      <legend>
        {question.header && !stepped ? (
          <span className="question-card__header">{question.header}</span>
        ) : null}
        <span className="question-card__prompt">{question.question}</span>
      </legend>
      {options.map((option, index) => {
        const id = `${base}-${index}`;

        return (
          <div className="question-card__option" key={option.label}>
            <input
              id={id}
              type={type}
              name={base}
              checked={picked.includes(option.label)}
              aria-describedby={option.description ? `${id}-about` : undefined}
              onChange={(event) => pick(option.label, event.target.checked)}
            />
            <label htmlFor={id}>{option.label}</label>
            {index < 9 ? (
              <kbd className="question-card__key" aria-hidden="true">
                {index + 1}
              </kbd>
            ) : null}
            {option.description ? (
              <p id={`${id}-about`} className="question-card__about">
                {option.description}
              </p>
            ) : null}
          </div>
        );
      })}
      {options.length && question.allowOther ? (
        <div className="question-card__option question-card__option--other">
          <input
            id={`${base}-other`}
            type={type}
            name={base}
            checked={picked.includes(OTHER)}
            onChange={(event) => pick(OTHER, event.target.checked)}
          />
          <label htmlFor={`${base}-other`}>Other</label>
          <GrowingText
            id={`${base}-other-text`}
            value={other}
            secret={Boolean(question.secret)}
            label="Other answer"
            placeholder="Type another answer"
            onChange={typeOther}
          />
        </div>
      ) : null}
      {options.length ? null : (
        <GrowingText
          id={`${base}-text`}
          value={other}
          secret={Boolean(question.secret)}
          label="Answer"
          placeholder={question.secret ? "Hidden answer" : "Type your answer"}
          onChange={typeOther}
        />
      )}
    </fieldset>
  );
}

const typingIn = (target: EventTarget) =>
  target instanceof HTMLTextAreaElement ||
  (target instanceof HTMLInputElement && (target.type === "text" || target.type === "password"));

export function QuestionCard({
  questions,
  draft,
  busy,
  onDraft,
  onSubmit,
  onDecline,
}: {
  questions: AgentUserInputQuestion[];
  draft: QuestionDraft;
  busy: boolean;
  onDraft: (draft: QuestionDraft) => void;
  onSubmit: (answers: AgentUserInputAnswer[]) => void;
  onDecline: () => void;
}) {
  const step = Math.min(draft.step, Math.max(0, questions.length - 1));
  const question = questions[step];
  const answers = questionAnswers(questions, draft);
  const complete = answers.every((answer) => answer.answers.length > 0);
  const last = step === questions.length - 1;
  const answered = (index: number) => Boolean(answers[index]?.answers.length);

  const advance = () => {
    if (complete) {
      onSubmit(answers);

      return;
    }

    const next = questions.findIndex((_, index) => !answered(index));
    onDraft({ ...draft, step: next < 0 ? step : next });
  };

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();

      if (!busy) advance();

      return;
    }

    const digit = Number(event.key);

    if (
      !question?.options?.length ||
      event.metaKey ||
      event.ctrlKey ||
      event.altKey ||
      typingIn(event.target) ||
      !Number.isInteger(digit) ||
      digit < 1 ||
      digit > Math.min(9, question.options.length)
    )
      return;

    event.preventDefault();
    const label = question.options[digit - 1]?.label ?? "";
    const picked = draft.picked[question.id] ?? [];

    const next = question.multiSelect
      ? picked.includes(label)
        ? picked.filter((item) => item !== label)
        : [...picked, label]
      : [label];

    onDraft({ ...draft, picked: { ...draft.picked, [question.id]: next } });
  };

  if (!question) return null;

  return (
    // The card handles 1–9 and the submit shortcut for the controls inside it.
    <section className="question-card" aria-label="Question" onKeyDown={onKeyDown}>
      {questions.length > 1 ? (
        <div className="question-card__steps" role="tablist" aria-label="Questions">
          {questions.map((item, index) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={index === step}
              className={answered(index) ? "is-answered" : undefined}
              onClick={() => onDraft({ ...draft, step: index })}
            >
              {item.header || `Question ${index + 1}`}
            </button>
          ))}
        </div>
      ) : null}
      <QuestionFields
        key={question.id}
        question={question}
        draft={draft}
        stepped={questions.length > 1}
        onDraft={onDraft}
      />
      <div className="question-card__actions">
        {last || complete ? (
          <button
            type="button"
            className="button button--primary"
            disabled={!complete || busy}
            onClick={() => onSubmit(answers)}
          >
            Submit
          </button>
        ) : (
          <button
            type="button"
            className="button button--primary"
            disabled={!answered(step) || busy}
            onClick={() => onDraft({ ...draft, step: step + 1 })}
          >
            Next
          </button>
        )}
        <button type="button" className="button" disabled={busy} onClick={onDecline}>
          Decline
        </button>
        <span className="question-card__hint">
          {IS_MAC ? "⌘↵" : "Ctrl+Enter"} submits · 1–9 picks
        </span>
      </div>
    </section>
  );
}
