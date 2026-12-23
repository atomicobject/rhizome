import { useEffect, useReducer, useState, type ReactNode } from "react";
import type { Failure, OpenState } from "./api";

const progress: Partial<Record<OpenState["step"], string>> = {
  checking: "Checking the worktree",
  seeding: "Copying the index",
  starting: "Starting Rhizome",
  loading: "Loading the workspace",
};

/** Progress shorter than this, such as reopening a running worktree, shows nothing. */
const QUIET_MS = 800;

/** Whether `delay` has passed since `started`, rerendering when it does. It
 * reads the clock while rendering, so a new `started` is judged on its own
 * first render rather than by the previous one's elapsed time. */
function useElapsedPast(started: number, delay: number) {
  const [tick, rerender] = useReducer((count: number) => count + 1, 0);
  const past = Date.now() - started >= delay;
  // Re-arm until a render sees the deadline: a timer can fire a millisecond
  // early, and the deadline can pass between a render and its effect.
  useEffect(() => {
    // Progress without a start time has no deadline to wait for.
    if (past || !Number.isFinite(started)) return;
    const timer = window.setTimeout(rerender, Math.max(0, started + delay - Date.now()));
    return () => window.clearTimeout(timer);
  }, [started, delay, tick, past]);
  return past;
}

export function Elapsed({ started }: { started: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  return <span className="elapsed">{Math.max(0, Math.floor((now - started) / 1000))}s</span>;
}

const reconnecting = {
  stopped: "Rhizome stopped — reconnecting",
  moved: "Rhizome moved to a new address — reconnecting",
};

function basename(path: string) {
  return path.split("/").filter(Boolean).pop() ?? path;
}

export function OpenStatus({
  state,
  busy,
  onRetry,
  onTrust,
  onSkipSeed,
  configuredDevelopment,
  appAction,
  canCheckForUpdates = true,
  onChooseExecutable,
  onRestoreDefault,
  restoreDefaultLabel,
  onManageInstallation,
  upgrade,
  upgradeCaution,
  onUpgrade,
  onCheckForUpdates,
}: {
  state: OpenState;
  busy: boolean;
  onRetry: () => void;
  onTrust: () => void;
  onSkipSeed: () => void;
  configuredDevelopment?: boolean;
  appAction?: { label: string; run: () => void };
  /** False when this build does not self-update (such as Rhizome Dev). */
  canCheckForUpdates?: boolean;
  onChooseExecutable: () => void;
  onRestoreDefault?: () => void;
  restoreDefaultLabel?: string;
  onManageInstallation: () => void;
  /** The app's newer Rhizome, when the worktree's pin can move to it. */
  upgrade?: string;
  /** What the app could not check about that Rhizome. */
  upgradeCaution?: string;
  onUpgrade: (version: string) => void;
  onCheckForUpdates: () => void;
}) {
  const title = progress[state.step];
  const shown = useElapsedPast(state.started, QUIET_MS);
  if (state.reconnecting && (title || state.step === "error")) {
    return (
      <div className="status-panel" role="status" aria-live="polite">
        <span className="spinner" aria-hidden="true" />
        <h1>
          {reconnecting[state.reconnecting]}… <Elapsed started={state.started} />
        </h1>
        {title && <p>{title}…</p>}
        {state.step === "error" && (
          <p className="error-text">The last attempt failed: {state.message}</p>
        )}
        <p className="path">{state.worktree}</p>
      </div>
    );
  }
  if (title) {
    if (!shown) return null;
    return (
      <div className="status-panel" role="status" aria-live="polite">
        <span className="spinner" aria-hidden="true" />
        <h1>
          {title}
          {state.step === "seeding" && state.primary
            ? ` from ${basename(state.primary)}`
            : ""}…{" "}
          <Elapsed started={state.started} />
        </h1>
        <p className="path">{state.worktree}</p>
        {state.step === "seeding" && (
          <p className="hint">
            The new worktree starts from the primary worktree’s index, then catches up.
          </p>
        )}
      </div>
    );
  }
  if (state.step === "sleeping") {
    return (
      <div className="status-panel">
        <h1>Rhizome is sleeping</h1>
        <p>You stopped Rhizome for this worktree. It starts again when you open it.</p>
        <p className="path">{state.worktree}</p>
        <button className="primary" disabled={busy} onClick={onRetry}>
          Start Rhizome
        </button>
      </div>
    );
  }
  if (state.step === "trust") {
    return (
      <div className="status-panel">
        <h1>Trust this worktree?</h1>
        <p>
          Opening it can run the Rhizome executable this worktree selects and download its pinned
          version. Trust is recorded for this worktree only.
        </p>
        <p className="path confirmation-path">{state.worktree}</p>
        <button className="primary" disabled={busy} onClick={onTrust}>
          Trust and open
        </button>
      </div>
    );
  }
  if (state.step === "seed-error" || state.step === "error") {
    // A pin that can never install or run leads with updating or using the app's
    // Rhizome; any other install failure may be transient, so retrying stays first.
    const tooOld = state.code === "pinned_version_unsupported";
    const unavailable = state.code === "pinned_version_unavailable";
    const overrideMissing = state.code === "override_missing";
    const unpublished = unavailable || tooOld;
    const offered = unpublished || state.code === "install_error" ? upgrade : undefined;
    const missingDev = state.code === "missing_executable" && configuredDevelopment;
    const useApp = (unavailable || missingDev) && appAction;
    const checkUpdates = unpublished && !offered && canCheckForUpdates;
    const hasPrimaryAction = !!(
      useApp ||
      (unpublished && (offered || checkUpdates)) ||
      (overrideMissing && onRestoreDefault)
    );
    const upgradeButton = offered && (
      <button
        className={unpublished ? "primary" : undefined}
        disabled={busy}
        onClick={() => onUpgrade(offered)}
      >
        Update to Rhizome {offered}
      </button>
    );
    const useAppButton = useApp && (
      <button className={!offered ? "primary" : undefined} disabled={busy} onClick={useApp.run}>
        {useApp.label}
      </button>
    );
    return (
      <div className="status-panel" role="alert">
        <h1>
          {state.step === "seed-error"
            ? "Could not copy the index"
            : "Could not open this worktree"}
        </h1>
        <p className="error-text">{state.message}</p>
        <p className="path">{state.worktree}</p>
        {missingDev && (
          <p className="hint">
            <code>rhizome.devBinaryDir</code> in <code>.rhizome/config.yml</code> selects this
            build. Your choice applies to Desktop and terminal <code>rzm</code> for this worktree
            only. The shared config stays unchanged.
          </p>
        )}
        {offered && (
          <p className="hint">
            {useApp
              ? "Updating changes the version in .rhizome/config.yml. Commit it to share the update, or use the app’s Rhizome for this worktree only."
              : "Updating changes the version in .rhizome/config.yml. Commit it to share the update."}
          </p>
        )}
        {offered && upgradeCaution && <p className="hint">{upgradeCaution}</p>}
        {unpublished && !offered && (
          <p className="hint">
            {tooOld
              ? "The app can’t move this pin. Update the version in .rhizome/config.yml, or a newer app may offer it."
              : useApp
                ? "Use the app’s Rhizome for this worktree only, or choose another executable. The pin in .rhizome/config.yml stays as it is."
                : "The app can’t move this pin. A newer app may include it, or choose a Rhizome executable for this worktree."}
          </p>
        )}
        <div className="actions">
          {overrideMissing && onRestoreDefault && (
            <button className="primary" disabled={busy} onClick={onRestoreDefault}>
              {restoreDefaultLabel || "Restore repository default"}
            </button>
          )}
          {unpublished && upgradeButton}
          {useAppButton}
          {checkUpdates && (
            <button
              className={!useApp ? "primary" : undefined}
              disabled={busy}
              onClick={onCheckForUpdates}
            >
              Check for App Updates
            </button>
          )}
          {/* Retrying an unpublished pin requests the same missing release. */}
          <button
            className={hasPrimaryAction ? undefined : "primary"}
            disabled={busy}
            onClick={onRetry}
          >
            Try again
          </button>
          {!unpublished && upgradeButton}
          {state.step === "seed-error" && (
            <button disabled={busy} onClick={onSkipSeed}>
              Start without copying
            </button>
          )}
          {(missingDev ||
            overrideMissing ||
            state.code === "external_executable_required" ||
            (unpublished && !offered && !tooOld)) && (
            <button disabled={busy} onClick={onChooseExecutable}>
              Choose executable…
            </button>
          )}
          {state.code === "missing_executable" && !missingDev && (
            <button disabled={busy} onClick={onManageInstallation}>
              Manage installation
            </button>
          )}
        </div>
      </div>
    );
  }
  return null;
}

export function Notice({
  title,
  failure,
  children,
}: {
  title: string;
  failure?: Failure | null;
  children?: ReactNode;
}) {
  return (
    <div className="status-panel" role={failure ? "alert" : undefined}>
      <h1>{title}</h1>
      {failure && <p className="error-text">{failure.message}</p>}
      {children}
    </div>
  );
}
