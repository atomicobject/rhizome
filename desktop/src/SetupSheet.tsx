import { useEffect, useRef, useState } from "react";
import {
  failure,
  request,
  type Failure,
  type ScopeRule,
  type SetupChoices,
  type SetupPlan,
  type SetupResult,
} from "./api";
import { CredentialImport } from "./CredentialImport";
import { TeamAccount } from "./TeamAccount";
import { IndexScope, rulePath, type RuleAction } from "./IndexScope";
import { Elapsed, Notice } from "./Status";
import { ProjectPreview } from "./ProjectPreview";
import { AgentChoices } from "./guide/AgentChoices";
import {
  QUICK_SETUP,
  agentSummary,
  firstAction,
  joinWords,
  stageChoices,
  starterSummary,
  toggle,
  withWorkflow,
  workflowChoices,
} from "./guide/choices";
import { StarterGuide } from "./guide/StarterGuide";
import "./guide/guide.css";

/** How long the sheet waits after a change before asking for a fresh report. */
const REFRESH_MS = 250;

/** The first-run setup of one unconfigured worktree. It starts with search
 * alone; every choice rzm init asks in a terminal is a disclosure or the
 * starter guide away, and nothing is written until Set up. */
export function SetupSheet({
  repository,
  worktree,
  onOpen,
  onManageInstallation,
  onTrusted,
}: {
  repository: string;
  worktree: string;
  /** Continues into the normal open steps. */
  onOpen: () => void;
  onManageInstallation: () => void;
  onTrusted?: () => void;
}) {
  const [plan, setPlan] = useState<SetupPlan | null>(null);
  const [choices, change] = useState<SetupChoices>(QUICK_SETUP);
  /** The choices the plan describes; any others are not reported yet. */
  const [reported, setReported] = useState<SetupChoices | null>(null);
  const [problem, setProblem] = useState<Failure | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [key, setKey] = useState("");
  const [credentialRevision, setCredentialRevision] = useState(0);
  const [view, setView] = useState<"preview" | "sheet" | "scope" | "guide">("preview");
  const previewing = view === "preview";
  const [started, setStarted] = useState<number | null>(null);
  const [setupError, setSetupError] = useState<Failure | null>(null);
  const [result, setResult] = useState<SetupResult | null>(null);
  const alive = useRef(true);
  const reports = useRef(0);
  const id = repository;

  async function report(next: SetupChoices) {
    const ticket = ++reports.current;
    setRefreshing(true);
    try {
      const fresh = await request("setup-report", { id, worktree, choices: next });
      if (!alive.current || ticket !== reports.current) return;
      setPlan(fresh);
      setReported(next);
      setProblem(null);
    } catch (cause) {
      if (alive.current && ticket === reports.current) setProblem(failure(cause));
    } finally {
      if (alive.current && ticket === reports.current) setRefreshing(false);
    }
  }

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  // Preview needs no init report. Invalidate the last report as soon as the
  // draft changes, including while a newer request is waiting to start.
  useEffect(() => {
    if (previewing) return;
    let timer: number | undefined;
    if (!plan) void report(choices);
    else timer = window.setTimeout(() => void report(choices), REFRESH_MS);
    return () => {
      ++reports.current;
      window.clearTimeout(timer);
    };
  }, [previewing, choices, credentialRevision]);

  async function setUp() {
    if (!plan) return;
    const chosen = plan.search.providers.find((p) => p.id === choices.search);
    // Only a provider that still needs a key receives one.
    const typed = chosen?.key && !chosen.ready ? key.trim() : "";
    // The key leaves the sheet only with this request, and only once.
    setKey("");
    setSetupError(null);
    setStarted(Date.now());
    try {
      const done = await request("initialize", {
        id,
        worktree,
        choices,
        ...(typed ? { key: typed } : {}),
      });
      if (alive.current) setResult(done.result);
    } catch (cause) {
      if (!alive.current) return;
      const problem = failure(cause);
      setSetupError(problem);
      // A key saved before the failure changes readiness; a partial setup
      // has configured the folder, so there is no report to refresh.
      if (problem.code !== "setup_partial") void report(choices);
    } finally {
      if (alive.current) setStarted(null);
    }
  }

  if (previewing) {
    return (
      <ProjectPreview
        repository={repository}
        worktree={worktree}
        onSetup={() => setView("sheet")}
        onCompare={() => setView("guide")}
        onTrusted={onTrusted}
      />
    );
  }

  if (!plan) {
    const back = (
      <button
        onClick={() => {
          setProblem(null);
          setView("preview");
        }}
      >
        Back to preview
      </button>
    );
    if (!problem) return <Notice title="Checking what Rhizome would set up…">{back}</Notice>;
    if (problem.code === "trust_required") {
      return (
        <Notice title="Trust this worktree?">
          <p>
            Setting up runs the Rhizome executable this worktree selects. Trust is recorded for this
            worktree only.
          </p>
          <p className="path confirmation-path">{worktree}</p>
          <button
            className="primary"
            disabled={refreshing}
            onClick={() =>
              void request("trust", { id, worktree })
                .then(() => report(choices))
                .catch((cause) => setProblem(failure(cause)))
            }
          >
            Trust and continue
          </button>
          {back}
        </Notice>
      );
    }
    const unsupported = problem.code === "setup_unsupported";
    return (
      <Notice
        title={
          unsupported
            ? "Rhizome needs an update to set up from the app"
            : "Could not check this folder"
        }
        failure={problem}
      >
        {unsupported && (
          <p>
            Update Rhizome under Manage installation, or run <code>rzm init</code> in a terminal in
            this folder.
          </p>
        )}
        <p className="path">{worktree}</p>
        <div className="actions">
          {back}
          {(unsupported || problem.code === "missing_executable") && (
            <button onClick={onManageInstallation}>Manage installation</button>
          )}
          <button className="primary" disabled={refreshing} onClick={() => void report(choices)}>
            Try again
          </button>
        </div>
      </Notice>
    );
  }

  if (result) {
    return (
      <section className="setup-sheet" aria-labelledby="setup-title">
        <h1 id="setup-title">Rhizome is set up in {plan.name}</h1>
        <p className="path">{plan.root}</p>
        <div className="setup-next">
          <h2>Start here</h2>
          <p>{firstAction(choices, plan.name)}</p>
        </div>
        <ul className="setup-summary">
          {result.summary.map((line) => (
            <li key={line}>
              <span className="check" aria-hidden="true">
                ✓
              </span>
              {line}
            </li>
          ))}
        </ul>
        {result.pin.error && (
          <p className="warning-text" role="alert">
            Rhizome {result.pin.version} could not be installed for this repository:{" "}
            {result.pin.error}. Opening the workspace tries again.
          </p>
        )}
        {result.kept.length > 0 && (
          <p className="hint">Left as they are: {joinWords(result.kept)}.</p>
        )}
        {result.warnings.map((warning) => (
          <p key={warning} className="warning-text">
            {warning}
          </p>
        ))}
        {result.searchHint && <p>{result.searchHint}</p>}
        <p>
          Commit {joinWords(result.commit)} so your team shares this setup. You can change these
          choices later in project settings.
        </p>
        <div className="setup-actions">
          <button className="primary" onClick={onOpen}>
            Open workspace
          </button>
          <button
            onClick={() =>
              void request("reveal", { worktree }).catch((cause) => setSetupError(failure(cause)))
            }
          >
            Reveal in Finder
          </button>
        </div>
      </section>
    );
  }

  const held = (rule: ScopeRule): RuleAction => {
    if (rule.layer !== "rhizome") return undefined;
    const path = rulePath(rule.pattern);
    const same = (value: string) => rulePath(value) === path;
    if (rule.included && choices.includeIgnored.some(same)) {
      return {
        label: "Undo",
        run: () =>
          change({ ...choices, includeIgnored: choices.includeIgnored.filter((v) => !same(v)) }),
      };
    }
    if (choices.skip.some(same)) {
      return {
        label: "Undo",
        run: () => change({ ...choices, skip: choices.skip.filter((v) => !same(v)) }),
      };
    }
    if (rule.reason && rule.planned) {
      return {
        label: "Keep indexed",
        run: () => change({ ...choices, keepIndexed: toggle(choices.keepIndexed, path, true) }),
      };
    }
    return undefined;
  };

  if (view === "scope") {
    const ruled = new Set(
      plan.scope.rules.filter((r) => r.layer === "rhizome").map((r) => rulePath(r.pattern)),
    );
    const unruled = (list: string[]) => list.filter((value) => !ruled.has(rulePath(value)));
    const pending = [
      ...unruled(choices.skip).map((path) => ({
        label: "Skip",
        path,
        undo: () => change({ ...choices, skip: choices.skip.filter((v) => v !== path) }),
      })),
      ...unruled(choices.includeIgnored).map((path) => ({
        label: "Index",
        path,
        undo: () =>
          change({ ...choices, includeIgnored: choices.includeIgnored.filter((v) => v !== path) }),
      })),
    ];
    return (
      <IndexScope
        pending={pending}
        name={plan.name}
        path={plan.root}
        scope={plan.scope}
        busy={refreshing}
        error={problem}
        note="Changes here become part of setup. Nothing is written until you choose Set up Rhizome."
        actionFor={held}
        kept={choices.keepIndexed.map((path) => ({
          path,
          undo: () => change({ ...choices, keepIndexed: toggle(choices.keepIndexed, path, false) }),
        }))}
        onSkip={(path) => change({ ...choices, skip: toggle(choices.skip, path, true) })}
        onInclude={(path) =>
          change({ ...choices, includeIgnored: toggle(choices.includeIgnored, path, true) })
        }
        onClose={() => setView("sheet")}
        closeLabel="Back to setup"
      />
    );
  }

  const running = started !== null;
  if (view === "guide") {
    return (
      <StarterGuide
        plan={plan}
        selection={choices}
        disabled={running}
        onStage={(stage) => change(stageChoices(plan, choices, stage))}
        onClose={() => setView("sheet")}
        closeLabel="Back to setup"
        applyLabel="choose Set up Rhizome"
      />
    );
  }

  const provider = plan.search.providers.find((p) => p.id === choices.search);
  const needsKey = !!provider?.key && !provider.ready;
  // Setup wrote part of the configuration, so it cannot run again here.
  const partial = setupError?.code === "setup_partial";
  const reportedAddons = plan.addons.filter((a) => a.enabled).map((a) => a.id);
  const searchStatus =
    choices.search === "off"
      ? "Keywords and filenames. Search by meaning stays off."
      : `${provider?.label ?? choices.search}${
          provider?.ready ? "" : provider?.key ? ", needs a key" : ", not installed"
        }`;

  return (
    <section className="setup-sheet" aria-labelledby="setup-title">
      <button
        className="link-button"
        disabled={running || partial}
        onClick={() => setView("preview")}
      >
        Back to preview
      </button>
      <h1 id="setup-title">Set up Rhizome in {plan.name}</h1>
      <p className="path">{plan.root}</p>
      <p className="lede">
        Start with search. Rhizome indexes this repository's notes and code on this computer and
        keeps the index current as files change. Starters and agent guidance are optional, and you
        can add them now or later in project settings.
      </p>
      <section className="setup-quick" aria-label="Quick setup">
        <dl className="findings">
          <dt>Found</dt>
          <dd>
            {plan.findings.docs}. {plan.findings.code}.
          </dd>
          <dt>Skip</dt>
          <dd>
            {plan.findings.skip ?? "nothing suggested"}{" "}
            <button
              className="link-button"
              disabled={running || partial}
              onClick={() => setView("scope")}
            >
              What gets indexed…
            </button>
          </dd>
          <dt>Starters</dt>
          <dd>
            {starterSummary(
              plan,
              reported === choices
                ? { ...choices, workflow: plan.workflow, addons: reportedAddons }
                : choices,
            )}
          </dd>
          <dt>Agent guidance</dt>
          <dd>{agentSummary(plan, choices.agents)}</dd>
          <dt>Search</dt>
          <dd className={needsKey ? "warning-ink" : undefined}>{searchStatus}</dd>
          <dt>Writes</dt>
          <dd className={refreshing ? "writes refreshing" : "writes"} aria-busy={refreshing}>
            <ul className="writes-summary">
              {plan.writes.summary.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
            <details>
              <summary>
                All {plan.writes.files.length} files
                {refreshing && <span className="muted"> · updating…</span>}
              </summary>
              <ul className="file-list">
                {plan.writes.files.map((file) => (
                  <li key={file}>{file}</li>
                ))}
              </ul>
            </details>
          </dd>
        </dl>
        {problem && (
          <p className="error-text" role="alert">
            {problem.message}
          </p>
        )}
        {setupError && (
          <div className="setup-error" role="alert">
            <p className="error-text">Setup failed: {setupError.message}</p>
            {partial && (
              <button className="primary" onClick={onOpen}>
                Open workspace
              </button>
            )}
          </div>
        )}
        <div className="setup-actions">
          {partial ? null : running ? (
            <span className="setup-running" role="status" aria-live="polite">
              <span className="spinner" aria-hidden="true" />
              Setting up Rhizome… <Elapsed started={started} />
            </span>
          ) : (
            <button
              className="primary"
              disabled={refreshing || !!problem || reported !== choices}
              onClick={() => void setUp()}
            >
              {setupError ? "Try again" : "Set up Rhizome"}
            </button>
          )}
          <button disabled={running || partial} onClick={() => setView("guide")}>
            Compare starters…
          </button>
          <span className="hint">
            {plan.pin ? `Pins Rhizome ${plan.pin} for this repository and trusts` : "Trusts"} this
            worktree to run it.
          </span>
        </div>
      </section>

      <details className="setup-more">
        <summary>
          Change choices
          <span className="hint">Starters, add-ons, agents, search provider</span>
        </summary>
        <fieldset className="setup-form" disabled={running || partial}>
          <div className="setup-row" role="radiogroup" aria-labelledby="setup-workflow">
            <h2 id="setup-workflow">Workflow</h2>
            <div className="choices">
              {workflowChoices(plan).map((workflow) => (
                <label key={workflow.id} className="choice">
                  <input
                    type="radio"
                    name="workflow"
                    checked={choices.workflow === workflow.id}
                    onChange={() =>
                      change({
                        ...choices,
                        workflow: workflow.id,
                        addons: withWorkflow(plan, choices.addons, choices.workflow, workflow.id),
                      })
                    }
                  />
                  <span className="choice-label">{workflow.label}</span>
                  <span className="choice-detail">{workflow.description}</span>
                </label>
              ))}
              {plan.addons.map((addon) => {
                const chosen = choices.addons.includes(addon.id);
                // Another add-on needs it: the report turns it on regardless.
                const needed = !chosen && reported === choices && addon.enabled;
                return (
                  <label key={addon.id} className="choice addon">
                    <input
                      type="checkbox"
                      checked={chosen || needed}
                      disabled={needed}
                      onChange={(e) =>
                        change({
                          ...choices,
                          addons: toggle(choices.addons, addon.id, e.target.checked),
                        })
                      }
                    />
                    <span className="choice-label">{addon.label}</span>
                    <span className="choice-detail">
                      {addon.description}.
                      {needed
                        ? " Included because another add-on needs it."
                        : addon.defaultFor.includes(choices.workflow)
                          ? " Included with this workflow by default."
                          : ""}
                    </span>
                  </label>
                );
              })}
            </div>
          </div>

          <div className="setup-row" role="group" aria-labelledby="setup-agents">
            <h2 id="setup-agents">Agents</h2>
            <AgentChoices
              agents={plan.agents}
              value={choices.agents}
              onChange={(agents) => change({ ...choices, agents })}
            />
          </div>

          <div className="setup-row">
            <h2>
              <label htmlFor="setup-search">Search</label>
            </h2>
            <div>
              <div className="search-choice">
                <select
                  id="setup-search"
                  value={choices.search}
                  onChange={(e) => {
                    // A key typed for one provider never goes to another.
                    setKey("");
                    change({ ...choices, search: e.target.value });
                  }}
                >
                  {plan.search.providers.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.label}
                    </option>
                  ))}
                </select>
                <span className={needsKey ? "warning-ink" : "muted"}>
                  {choices.search === "off"
                    ? "Semantic search stays off; keyword search still works."
                    : provider?.ready
                      ? provider.key
                        ? "Key found"
                        : "Installed"
                      : provider?.key
                        ? "Needs a key"
                        : "Not installed"}
                </span>
              </div>
              {needsKey && provider && (
                <>
                  <input
                    className="key-input"
                    type="password"
                    autoComplete="off"
                    spellCheck={false}
                    aria-label={
                      provider.teamKey
                        ? `Atomic Object Rhizome key or ${provider.keyLabel}`
                        : provider.keyLabel
                    }
                    placeholder={
                      provider.teamKey
                        ? `Atomic Object Rhizome key or ${provider.keyLabel}`
                        : provider.keyLabel
                    }
                    value={key}
                    onChange={(e) => setKey(e.target.value)}
                  />
                  <p className="hint">
                    Saved to ~/.config/rhizome/config.yml when you set up, never in this repository.
                    Leave it empty to set up without semantic search and add a key later.
                  </p>
                </>
              )}
              {!provider?.ready && provider?.hint && <p className="hint">{provider.hint}</p>}
            </div>
          </div>

          {plan.ignoredRepositories.length > 0 && (
            <div className="setup-row" role="group" aria-labelledby="setup-nested">
              <h2 id="setup-nested">Ignored repos</h2>
              <div className="choices">
                {plan.ignoredRepositories.map((repo) => (
                  <label key={repo.path} className="choice">
                    <input
                      type="checkbox"
                      checked={choices.includeIgnored.includes(repo.path)}
                      onChange={(e) =>
                        change({
                          ...choices,
                          includeIgnored: toggle(
                            choices.includeIgnored,
                            repo.path,
                            e.target.checked,
                          ),
                        })
                      }
                    />
                    <span className="choice-label">
                      Index <code>{repo.path}</code>
                    </span>
                    <span className="choice-detail">
                      A Git repository inside this one that Git ignores
                      {repo.source ? ` (${repo.source}:${repo.line})` : ""}.
                    </span>
                  </label>
                ))}
              </div>
            </div>
          )}
        </fieldset>
      </details>

      <details className="setup-more">
        <summary>
          Search keys and sign-in
          <span className="hint">Optional, for search by meaning</span>
        </summary>
        <TeamAccount
          setup
          disabled={running || partial}
          onChange={() => {
            setRefreshing(true);
            setCredentialRevision((revision) => revision + 1);
          }}
        />
        <CredentialImport
          disabled={running || partial}
          onImported={() => {
            setRefreshing(true);
            setCredentialRevision((revision) => revision + 1);
          }}
        />
      </details>
    </section>
  );
}
