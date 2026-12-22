// Floating `$` and `/` skill picker shared by the Agent page and Chat drawer composers.
import {
  type CSSProperties,
  type RefObject,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal, flushSync } from "react-dom";

import type { AgentSkill } from "../../api/types";
import type { DraftFieldHandle } from "../chat/draftEditor";
import { HARNESS_LABELS } from "./chatAgent";
import type { ChatAgent } from "./ChatAgentControls";
import {
  applySkillSelection,
  findSkillInvocations,
  findSkillTrigger,
  matchSkills,
  mayInvokeSkill,
  nativeSkillSigil,
} from "./skillMatch";

const TOP_INSET = 56;

const BOTTOM_INSET = 12;

function popoverPlacement(field: DraftFieldHandle | null): CSSProperties {
  if (!field) return { visibility: "hidden" };

  const frame = (
    field.element.closest(".agent-composer__frame") ?? field.element
  ).getBoundingClientRect();

  const width = Math.min(Math.max(frame.width, 300), 460, window.innerWidth - 16);
  const left = Math.max(8, Math.min(frame.left, window.innerWidth - 8 - width));
  const spaceAbove = frame.top - TOP_INSET - 8;
  const spaceBelow = window.innerHeight - frame.bottom - BOTTOM_INSET - 8;

  if (spaceAbove < 180 && spaceBelow > spaceAbove) {
    return {
      left,
      top: frame.bottom + 8,
      width,
      maxHeight: Math.max(120, Math.min(300, spaceBelow)),
    };
  }

  return {
    left,
    bottom: window.innerHeight - frame.top + 8,
    width,
    maxHeight: Math.max(120, Math.min(300, spaceAbove)),
  };
}

export function useSkillAutocomplete({
  draft,
  onChange,
  composerRef,
  agent,
  disabled,
}: {
  draft: string;
  onChange: (value: string) => void;
  composerRef: RefObject<DraftFieldHandle | null>;
  agent: ChatAgent;
  disabled: boolean;
}) {
  // `typed` when the person's typing put the caret there, not a click or an arrow key.
  const [selection, setSelection] = useState<{
    start: number;
    end: number;
    typed?: boolean;
  } | null>(null);

  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const [active, setActive] = useState(0);
  const listId = useId();
  const panelRef = useRef<HTMLDivElement>(null);

  const harness = agent.choice?.harness;

  const sigil = nativeSkillSigil(harness);

  // A pasted or restored invocation is recognized against the catalog, which
  // loads once the text could name a skill.
  const complete = useMemo(
    () => findSkillInvocations(draft, sigil, agent.skills),
    [draft, sigil, agent.skills],
  );

  const trigger = useMemo(() => {
    if (disabled || !selection) return null;
    const found = findSkillTrigger(draft, selection.start, selection.end);

    // A finished skill the caret only moved to stays a chip.
    if (found && !selection.typed && complete.some(({ start }) => start === found.start))
      return null;

    return found;
  }, [disabled, draft, selection, complete]);

  const triggerKey = trigger ? `${trigger.start}:${trigger.char}` : null;
  const dismissed = Boolean(triggerKey && triggerKey === dismissedKey);

  useEffect(() => {
    if (!triggerKey) setDismissedKey(null);
  }, [triggerKey]);

  const warmSkillsRef = useRef(agent.warmSkills);

  warmSkillsRef.current = agent.warmSkills;

  useEffect(() => {
    if (triggerKey && !disabled) warmSkillsRef.current();
  }, [triggerKey, disabled]);

  const matches = useMemo(
    () => (trigger && !dismissed ? matchSkills(agent.skills, trigger.query) : []),
    [agent.skills, trigger, dismissed],
  );

  const loadingOnly = Boolean(trigger && !dismissed && matches.length === 0 && agent.skillsLoading);

  const errorOnly = Boolean(
    trigger && !dismissed && matches.length === 0 && !loadingOnly && agent.skillsError,
  );

  const open =
    !disabled && Boolean(trigger && !dismissed && (matches.length > 0 || loadingOnly || errorOnly));

  // The one still being typed in the open picker is not a chip yet.
  const invocations = open ? complete.filter(({ start }) => start !== trigger?.start) : complete;

  const mayInvoke = !disabled && mayInvokeSkill(draft, sigil);

  useEffect(() => {
    if (mayInvoke) warmSkillsRef.current();
  }, [mayInvoke]);

  useEffect(() => {
    setActive(0);
  }, [trigger?.query, triggerKey, harness]);

  const clampedActive = matches.length > 0 ? Math.min(active, matches.length - 1) : 0;
  const optionId = (index: number) => `${listId}-option-${index}`;

  useEffect(() => {
    if (!open || matches.length === 0) return;
    document.getElementById(optionId(clampedActive))?.scrollIntoView?.({ block: "nearest" });
  }, [open, clampedActive, matches.length, listId]);

  useEffect(() => {
    if (!open) return;

    const onMouseDown = (event: MouseEvent) => {
      const target = event.target instanceof Node ? event.target : null;

      if (!panelRef.current?.contains(target) && !composerRef.current?.element.contains(target)) {
        if (triggerKey) setDismissedKey(triggerKey);
      }
    };

    document.addEventListener("mousedown", onMouseDown);

    return () => document.removeEventListener("mousedown", onMouseDown);
  }, [open, triggerKey, composerRef]);

  const selectSkill = (skill: AgentSkill) => {
    if (!trigger) return;
    const next = applySkillSelection(draft, trigger, skill.name, sigil);
    // The field shows the new text before the next key, which goes after the skill.
    flushSync(() => {
      setDismissedKey(null);
      setSelection({ start: next.caret, end: next.caret });
      onChange(next.value);
    });
    composerRef.current?.focus();
    composerRef.current?.setSelection(next.caret);
  };

  const handleKeyDown = (event: KeyboardEvent): boolean => {
    if (!open || event.isComposing) return false;

    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();

      if (triggerKey) setDismissedKey(triggerKey);

      return true;
    }

    if (
      errorOnly &&
      event.key === "Tab" &&
      !event.shiftKey &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey
    ) {
      const retryButton = panelRef.current?.querySelector<HTMLButtonElement>(
        ".chat-skill-picker__retry",
      );

      if (retryButton) {
        event.preventDefault();
        retryButton.focus();

        return true;
      }
    }

    if (matches.length === 0) return false;

    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActive((current) => (current + 1) % matches.length);

      return true;
    }

    if (event.key === "ArrowUp") {
      event.preventDefault();
      setActive((current) => (current - 1 + matches.length) % matches.length);

      return true;
    }

    if (
      (event.key === "Enter" || event.key === "Tab") &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey &&
      !event.shiftKey
    ) {
      const chosen = matches[clampedActive];

      if (!chosen) return false;
      event.preventDefault();
      selectSkill(chosen);

      return true;
    }

    return false;
  };

  const popover = open ? (
    <SkillPopover
      panelRef={panelRef}
      composerRef={composerRef}
      listId={listId}
      optionId={optionId}
      triggerChar={sigil}
      harnessLabel={harness ? HARNESS_LABELS[harness] : ""}
      matches={matches}
      loading={loadingOnly}
      error={errorOnly ? agent.skillsError : ""}
      active={clampedActive}
      draft={draft}
      onHover={setActive}
      onSelect={selectSkill}
      onRetry={agent.retrySkills}
      onDismiss={() => {
        if (triggerKey) setDismissedKey(triggerKey);
      }}
      onBlur={() => setSelection(null)}
    />
  ) : null;

  return {
    open,
    popover,
    /** The draft's complete invocations of the active provider's skills, shown as chips. */
    invocations,
    handleKeyDown,
    onFocus: (range: { start: number; end: number }) => {
      if (!disabled) agent.warmSkills();
      setSelection(range);
    },
    onBlur: (relatedTarget: EventTarget | null) => {
      const target = relatedTarget instanceof Node ? relatedTarget : null;

      if (target && panelRef.current?.contains(target)) return;

      setSelection(null);
    },
    onSelect: (range: { start: number; end: number }, typed: boolean) =>
      setSelection({ ...range, typed }),
    ariaProps: {
      "aria-autocomplete": "list" as const,
      "aria-expanded": open,
      "aria-controls": open ? listId : undefined,
      "aria-activedescendant": open && matches[clampedActive] ? optionId(clampedActive) : undefined,
    },
  };
}

function SkillPopover({
  panelRef,
  composerRef,
  listId,
  optionId,
  triggerChar,
  harnessLabel,
  matches,
  loading,
  error,
  active,
  draft,
  onHover,
  onSelect,
  onRetry,
  onDismiss,
  onBlur,
}: {
  panelRef: RefObject<HTMLDivElement | null>;
  composerRef: RefObject<DraftFieldHandle | null>;
  listId: string;
  optionId: (index: number) => string;
  triggerChar: "$" | "/";
  harnessLabel: string;
  matches: AgentSkill[];
  loading: boolean;
  error: string;
  active: number;
  draft: string;
  onHover: (index: number) => void;
  onSelect: (skill: AgentSkill) => void;
  onRetry: () => void;
  onDismiss: () => void;
  onBlur: () => void;
}) {
  const [style, setStyle] = useState<CSSProperties>(() => popoverPlacement(composerRef.current));

  useLayoutEffect(() => {
    setStyle(popoverPlacement(composerRef.current));
  }, [composerRef, draft, matches.length]);

  useEffect(() => {
    const update = () => setStyle(popoverPlacement(composerRef.current));
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);

    return () => {
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
    };
  }, [composerRef]);

  return createPortal(
    <div
      ref={panelRef}
      className="chat-agent-popover chat-skill-picker"
      style={style}
      onMouseDown={(event) => event.preventDefault()}
      onBlur={(event) => {
        const target = event.relatedTarget instanceof Node ? event.relatedTarget : null;

        if (
          target &&
          (panelRef.current?.contains(target) || composerRef.current?.element.contains(target))
        ) {
          return;
        }

        onBlur();
      }}
    >
      <div className="chat-skill-picker__header">
        <span className="chat-skill-picker__title">
          Skills
          {harnessLabel ? (
            <span className="chat-skill-picker__provider"> · {harnessLabel}</span>
          ) : null}
        </span>
        {!loading && !error ? (
          <span className="chat-skill-picker__hint" aria-hidden="true">
            ↑↓ · ↵
          </span>
        ) : null}
      </div>
      <div className="chat-skill-picker__list" id={listId} role="listbox" aria-label="Skills">
        {loading ? (
          <p className="chat-skill-picker__status" role="status">
            Loading skills…
          </p>
        ) : error ? (
          <div className="chat-skill-picker__error" role="alert">
            <span>Could not load skills: {error}</span>
            <button
              type="button"
              className="chat-skill-picker__retry"
              onClick={() => {
                onRetry();
                composerRef.current?.focus();
              }}
              onKeyDown={(event) => {
                if (event.key === "Escape") {
                  event.preventDefault();
                  event.stopPropagation();
                  onDismiss();
                  composerRef.current?.focus();
                } else if (event.key === "Tab" && event.shiftKey) {
                  event.preventDefault();
                  event.stopPropagation();
                  composerRef.current?.focus();
                }
              }}
            >
              Retry
            </button>
          </div>
        ) : (
          matches.map((skill, index) => (
            <div
              key={skill.name}
              id={optionId(index)}
              role="option"
              aria-selected={index === active}
              className={`chat-skill-picker__row${index === active ? " is-active" : ""}`}
              onMouseMove={() => onHover(index)}
              onClick={() => onSelect(skill)}
            >
              <div className="chat-skill-picker__top">
                <span className="chat-skill-picker__name">
                  <span className="chat-skill-picker__sigil">{triggerChar}</span>
                  {skill.name}
                </span>
                {skill.scope ? (
                  <span className="chat-skill-picker__scope">{skill.scope}</span>
                ) : null}
              </div>
              {skill.description ? (
                <div className="chat-skill-picker__description">{skill.description}</div>
              ) : null}
            </div>
          ))
        )}
      </div>
    </div>,
    document.body,
  );
}

export type SkillAutocomplete = ReturnType<typeof useSkillAutocomplete>;
