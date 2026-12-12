import { useEffect, useRef, useState, type ReactNode } from "react";
import type { SetupPlan } from "../api";
import { AgentChoices } from "./AgentChoices";
import {
  ACTION_ITEMS,
  KNOWLEDGE_BASE,
  OBLIGATIONS,
  SPECS,
  addonBlock,
  agentSummary,
  starterSummary,
  workflowBlock,
  type Selection,
  type Stage,
} from "./choices";
import "./guide.css";

type Path = "search" | "kb" | "specs";

const PATHS: {
  id: Path;
  name: string;
  fit: string;
  question: string;
  example: ReactNode;
  outcome: string;
  upkeep: string;
  skip: string;
}[] = [
  {
    id: "search",
    name: "Search",
    fit: "Find what your notes and code already say. Both starters include it.",
    question: "How long does a reset link last today?",
    example: (
      <>
        Find the <b>design note</b> that says 30 minutes. Follow its link to the <b>function</b>{" "}
        that sets the expiry.
      </>
    ),
    outcome: "Keyword search across notes and code that follows your edits.",
    upkeep: "Nothing new. Keep writing notes the way you do.",
    skip: "You only need a one-time look. Exploring needs no setup.",
  },
  {
    id: "kb",
    name: "Knowledge Base",
    fit: "Build a model of how the product behaves, with the sources behind each claim.",
    question: "Where do our sources disagree?",
    example: (
      <>
        A <b>help article</b> says links last 24 hours. The <b>code</b> says 30 minutes. Record the
        claim, link both sources, and flag the conflict for review.
      </>
    ),
    outcome: "Views of claims, their sources, and disagreements to resolve.",
    upkeep: "Someone reviews new evidence and settles conflicting claims.",
    skip: "An occasional link in a note is enough, or nobody will review claims.",
  },
  {
    id: "specs",
    name: "Agentic Engineering",
    fit: "Guide a coding agent through a change, from a written spec to verified work.",
    question: "How do we change the rule?",
    example: (
      <>
        <b>Spec</b> · Reset links expire after 15 minutes.
        <br />
        <b>Plan</b> · Change the token check and the email.
        <br />
        <b>Check</b> · Run the expiry tests.
      </>
    ),
    outcome: "Specs, plans, and review guidance in docs/ for you and your agent.",
    upkeep: "Fill in your test commands, then review each plan and how it was verified.",
    skip: "You already have a process you like, or nobody changes code here.",
  },
];

const KEEP_TRACK = [
  {
    id: ACTION_ITEMS,
    label: "Follow-ups in notes",
    example:
      "A checkbox in meeting notes with an owner and a due date, gathered into one list with the rest.",
    upkeep: "Each assignee needs a Person note.",
  },
  {
    id: KNOWLEDGE_BASE,
    label: "Claims and the sources behind them",
    example:
      "The code says a reset link lasts 30 minutes. A help article says 24 hours. Both link to one claim, flagged for review.",
    upkeep: "Sources, claims, and models go in their own folders.",
  },
];

const DECIDE = [
  {
    id: "none",
    label: "Our own process",
    example: "Read the rule in a design note and open the test beside it.",
    upkeep: "Adds no planning documents.",
  },
  {
    id: SPECS,
    label: "Specs an agent works from",
    example: "Spec, plan, and check for the 15-minute rule, written before the agent edits code.",
    upkeep: "Fill in test commands before delegating. Needs Node 20 and Git.",
  },
  {
    id: OBLIGATIONS,
    label: "Specs traced to outside obligations",
    example:
      "A security standard says links expire within 15 minutes. A person accepts that requirement, and the spec and tests cite it.",
    upkeep: "Includes the spec workflow. A person accepts each requirement against its source.",
  },
];

/** Compares Search, Knowledge Base, and Agentic Engineering side by side,
 * then stages the person's answers. It never applies anything. */
export function StarterGuide({
  plan,
  selection,
  onStage,
  onClose,
  closeLabel,
  applyLabel,
  disabled,
}: {
  /** The latest report, which says what this project's Rhizome offers. */
  plan: SetupPlan;
  /** What is staged now. */
  selection: Selection;
  onStage: (stage: Stage) => void;
  onClose: () => void;
  closeLabel: string;
  /** Completes "Nothing changes until you …". */
  applyLabel: string;
  disabled?: boolean;
}) {
  const [topic, setTopic] = useState<"kb" | "specs" | null>(null);
  const followup = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (topic) {
      followup.current?.focus({ preventScroll: true });
      followup.current?.scrollIntoView?.({ block: "center" });
    }
  }, [topic]);
  const kbOn = selection.addons.includes(KNOWLEDGE_BASE);
  const specsOn = selection.workflow !== "none";
  const staged: Record<Path, boolean> = { search: !kbOn && !specsOn, kb: kbOn, specs: specsOn };
  const kbBlock = kbOn ? undefined : addonBlock(plan, selection, KNOWLEDGE_BASE, true);
  const bothBlock = kbBlock ?? (specsOn ? undefined : workflowBlock(plan, SPECS));

  const act = (path: Path) => {
    if (path !== "search") return setTopic(topic === path ? null : path);
    setTopic(null);
    onStage({
      ...(specsOn ? { workflow: "none" } : {}),
      ...(kbOn ? { addons: { [KNOWLEDGE_BASE]: false } } : {}),
    });
  };
  const actionLabel: Record<Path, string> = {
    search: selection.addons.some((id) => id !== KNOWLEDGE_BASE)
      ? staged.search
        ? "Keep my add-ons"
        : "Skip both starters"
      : staged.search
        ? "Search only selected"
        : "Use search only",
    kb: "Explore Knowledge Base",
    specs: "Explore Agentic Engineering",
  };

  return (
    <section className="starter-guide" aria-labelledby="guide-title">
      <h2 id="guide-title">What do you want Rhizome to help with?</h2>
      <p className="guide-lede">
        Suppose a password reset link expires in 30 minutes. Compare what you can do with that rule.
        You’ll review your choices before anything changes.
      </p>
      <fieldset className="guide-body" disabled={disabled}>
        <div className="guide-paths">
          {PATHS.map((path) => (
            <section key={path.id} className="guide-path" aria-labelledby={`guide-${path.id}`}>
              <h3 id={`guide-${path.id}`}>
                {path.name} {staged[path.id] && <span className="recommended">Selected</span>}
              </h3>
              <p>{path.fit}</p>
              <div className="guide-example">
                <span className="guide-tag">Example</span>
                <p className="guide-question">{path.question}</p>
                <p>{path.example}</p>
              </div>
              <button
                disabled={path.id === "search" && staged.search}
                aria-expanded={path.id === "search" ? undefined : topic === path.id}
                aria-controls={path.id === "search" ? undefined : "guide-followup"}
                onClick={() => act(path.id)}
              >
                {actionLabel[path.id]}
              </button>
              <dl className="guide-terms">
                <dt>You get</dt>
                <dd>{path.outcome}</dd>
                <dt>You maintain</dt>
                <dd>{path.upkeep}</dd>
                <dt>Skip it when</dt>
                <dd>{path.skip}</dd>
              </dl>
            </section>
          ))}
        </div>

        {topic && (
          <div
            ref={followup}
            tabIndex={-1}
            id="guide-followup"
            className="guide-followup"
            role="region"
            aria-labelledby="guide-followup-title"
          >
            {topic === "kb" ? (
              <>
                <h3 id="guide-followup-title">What do you need to keep track of?</h3>
                <p className="hint">
                  Choose any. If you only need to find existing notes, search already does that.
                </p>
                <div className="guide-options">
                  {KEEP_TRACK.map((option) => {
                    const on = selection.addons.includes(option.id);
                    return (
                      <Option
                        key={option.id}
                        type="checkbox"
                        label={option.label}
                        example={option.example}
                        upkeep={option.upkeep}
                        checked={on}
                        block={addonBlock(plan, selection, option.id, !on)}
                        onChange={() => onStage({ addons: { [option.id]: !on } })}
                      />
                    );
                  })}
                </div>
              </>
            ) : (
              <>
                <h3 id="guide-followup-title">How should changes be decided?</h3>
                <div
                  className="guide-options"
                  role="radiogroup"
                  aria-labelledby="guide-followup-title"
                >
                  {DECIDE.map((option) => (
                    <Option
                      key={option.id}
                      type="radio"
                      label={option.label}
                      example={option.example}
                      upkeep={option.upkeep}
                      checked={selection.workflow === option.id}
                      block={workflowBlock(plan, option.id)}
                      onChange={() => onStage({ workflow: option.id })}
                    />
                  ))}
                </div>
              </>
            )}
          </div>
        )}

        <div className="guide-both">
          <div>
            <b>Need both starters?</b>
            <p className="hint">
              Use Knowledge Base to record how it works today and Agentic Engineering to deliver the
              change.
            </p>
            {bothBlock && <p className="hint warning-ink">{bothBlock}</p>}
          </div>
          <button
            disabled={(kbOn && specsOn) || !!bothBlock}
            onClick={() =>
              onStage({
                ...(specsOn ? {} : { workflow: SPECS }),
                ...(kbOn ? {} : { addons: { [KNOWLEDGE_BASE]: true } }),
              })
            }
          >
            {kbOn && specsOn ? "Both selected" : "Use both"}
          </button>
        </div>

        <div className="guide-agents" role="group" aria-labelledby="guide-agents-title">
          <h3 id="guide-agents-title">
            Agent guidance <span className="recommended">Optional</span>
          </h3>
          <p className="hint">
            Add instructions and skills so your coding agent can use Rhizome and any starters you
            choose.
            {plan.configured &&
              " Turning this off leaves existing files in place and stops updating them."}
          </p>
          <AgentChoices
            agents={plan.agents}
            value={selection.agents}
            namedOnly={selection.namedOnly}
            onChange={(agents) => onStage({ agents })}
          />
        </div>
      </fieldset>

      <div className="guide-foot" role="status">
        <p>
          <b>Selected</b> · {starterSummary(plan, selection)} · Agent guidance ·{" "}
          {agentSummary(plan, selection.agents, selection.namedOnly)}.
          <span className="hint"> Nothing changes until you {applyLabel}.</span>
        </p>
        <button className="primary" onClick={onClose}>
          {closeLabel}
        </button>
      </div>
    </section>
  );
}

function Option({
  type,
  label,
  example,
  upkeep,
  checked,
  block,
  onChange,
}: {
  type: "checkbox" | "radio";
  label: string;
  example: string;
  upkeep: string;
  checked: boolean;
  block?: string;
  onChange: () => void;
}) {
  return (
    <label className={block ? "guide-option blocked" : "guide-option"}>
      <input
        type={type}
        name={type === "radio" ? "guide-decide" : undefined}
        checked={checked}
        disabled={!!block}
        onChange={onChange}
      />
      <span className="choice-label">{label}</span>
      <span className="guide-option-detail">
        <span className="guide-tag">Example</span> {example}
      </span>
      <span className="guide-option-detail">{block ?? upkeep}</span>
    </label>
  );
}
