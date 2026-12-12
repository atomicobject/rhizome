import { useEffect, useRef, useState } from "react";
import {
  failure,
  type BuildIdentity,
  type Failure,
  type GlobalInfo,
  type LocalOverrideResult,
  type Runtime,
  type Worktree,
} from "./api";

export interface RepositoryRhizomeProps {
  name: string;
  worktree: Worktree;
  chosen?: string;
  bundledExecutables?: string[];
  app: GlobalInfo | null;
  runtime?: Runtime;
  onSelect: (executable: string | null, bundled?: boolean) => Promise<LocalOverrideResult | void>;
  onChoose: () => Promise<boolean>;
  onAdvance: () => Promise<void>;
  onRestart?: () => Promise<void>;
  onTrust?: () => Promise<void>;
}

function formatBuild(build?: BuildIdentity, version?: string, buildId?: string): string {
  const v = build?.version || version;
  const id = build?.buildId || buildId;
  const devTag =
    build?.channel === "dev"
      ? [
          "dev",
          build.commit ? `${build.commit}${build.dirty ? "+dirty" : ""}` : undefined,
          build.branch,
        ]
          .filter(Boolean)
          .join(" ")
      : undefined;
  return (
    [v && (devTag ? `${v} (${devTag})` : v), id && `build ${id.slice(0, 8)}`]
      .filter(Boolean)
      .join(" · ") || "Build unavailable"
  );
}

function normalizeVersion(version: string): string {
  return version.trim().replace(/^v/, "");
}

/** The local execution choice is independent of the shared repository pin. */
export function RepositoryRhizome({
  name,
  worktree,
  chosen,
  bundledExecutables,
  app,
  runtime,
  onSelect,
  onChoose,
  onAdvance,
  onRestart,
  onTrust,
  unsupported,
  onReload,
  disabled,
  note,
  onChanging,
}: RepositoryRhizomeProps & {
  unsupported: boolean;
  onReload: () => Promise<void>;
  disabled: boolean;
  /** Why the choice is locked, when it is. */
  note?: string;
  onChanging?: (changing: boolean) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [trusting, setTrusting] = useState(false);
  const [error, setError] = useState<Failure | null>(null);
  const [revertNotice, setRevertNotice] = useState<string | null>(null);
  const isDevApp = !!(app?.isDevApp || app?.channel === "dev");
  const effectiveRepoAuthority = worktree.repoAuthority ?? worktree.authority;
  const managed = effectiveRepoAuthority === "managed";
  const sourceDevelopment = worktree.authority === "development" && !worktree.configuredDevelopment;
  const override = worktree.override;
  const pin = worktree.pinnedVersion;
  const appPath = app?.bundledPath || app?.path;
  const overrideMatchesThisApp =
    override != null &&
    ((override.mode === "dev-app" && isDevApp) || (override.mode === "app" && !isDevApp)) &&
    (!override.target || !appPath || override.target === appPath);
  const followsApp =
    overrideMatchesThisApp || (!override && !!bundledExecutables?.includes(worktree.path));
  const customChosen =
    override && !overrideMatchesThisApp
      ? override.executable || override.target || override.appRoot
      : chosen;
  const selection =
    followsApp || (customChosen && customChosen === appPath)
      ? "app"
      : customChosen
        ? "other"
        : "default";
  const offer =
    !isDevApp && worktree.authority === "managed" && worktree.pinOffer?.state === "advance"
      ? worktree.pinOffer
      : null;
  const globalDefault =
    effectiveRepoAuthority !== "managed" &&
    effectiveRepoAuthority !== "external" &&
    effectiveRepoAuthority !== "development";
  const selectedGlobal =
    app && (customChosen ? customChosen === app.path : globalDefault) ? app : undefined;
  const selected: {
    path?: string;
    version?: string;
    buildId?: string;
    build?: BuildIdentity;
  } = sourceDevelopment
    ? { path: worktree.executable, build: worktree.selectedBuild }
    : selection === "app" && app?.bundledPath
      ? {
          path: app.bundledPath,
          version: app.bundledVersion || selectedGlobal?.version,
          buildId: app.bundledBuildId || selectedGlobal?.buildId,
          build: worktree.selectedBuild || app.bundledBuild || app.build,
        }
      : selection === "default" && worktree.configuredDevelopment
        ? { path: worktree.executable, build: worktree.selectedBuild }
        : selectedGlobal
          ? {
              path: selectedGlobal.path,
              version: selectedGlobal.version,
              buildId: selectedGlobal.buildId,
              build: selectedGlobal.build,
            }
          : {
              path: worktree.executable || customChosen,
              version: selection === "default" && managed ? pin : undefined,
              build: worktree.selectedBuild,
            };
  const {
    path: selectedPath,
    version: selectedVersion,
    buildId: selectedBuildId,
    build: selectedBuild,
  } = selected;
  const serving = runtime?.state === "running" ? runtime : undefined;
  const resolvedSelectedBuildId = selectedBuildId || selectedBuild?.buildId;
  const resolvedServingBuildId = serving?.buildId || serving?.build?.buildId;
  const differentBuild =
    serving &&
    (resolvedServingBuildId && resolvedSelectedBuildId
      ? resolvedServingBuildId !== resolvedSelectedBuildId
      : (serving.executable && selectedPath && serving.executable !== selectedPath) ||
        (serving.version &&
          selectedVersion &&
          normalizeVersion(serving.version) !== normalizeVersion(selectedVersion)));

  const versionDetails = useRef<HTMLDetailsElement>(null);
  const needsAttention = !!(
    unsupported ||
    offer ||
    differentBuild ||
    override?.missing ||
    !worktree.trusted ||
    error
  );
  useEffect(() => {
    if (needsAttention && versionDetails.current) versionDetails.current.open = true;
  }, [needsAttention]);

  async function change(action: () => Promise<LocalOverrideResult | void | boolean>) {
    setBusy(true);
    onChanging?.(true);
    setError(null);
    setRevertNotice(null);
    try {
      const outcome = await action();
      if (outcome && typeof outcome === "object" && outcome.revertNotice) {
        setRevertNotice(outcome.revertNotice);
      }
      if (outcome !== false) await onReload();
    } catch (cause) {
      setError(failure(cause));
      // The choice may be saved even when the restart after it failed, so
      // settings read with the previous executable are stale either way.
      await onReload().catch(() => {});
    } finally {
      setBusy(false);
      onChanging?.(false);
    }
  }

  const useApp = () => appPath && void change(() => onSelect(appPath, true));

  async function trust() {
    if (!onTrust) return;
    setTrusting(true);
    setError(null);
    try {
      await onTrust();
      await onReload();
    } catch (cause) {
      setError(failure(cause));
    } finally {
      setTrusting(false);
    }
  }
  // Offered only when it would change what runs.
  const canUseApp = !!appPath && !sourceDevelopment && selection !== "app";
  const unavailable = unsupported && (
    <span className="recommended warning-ink">Can't change settings from the app</span>
  );
  const defaultLabel = managed
    ? `Pinned version, ${pin || "unknown"}`
    : worktree.configuredDevelopment
      ? "Configured dev binary (devBinaryDir)"
      : effectiveRepoAuthority === "external"
        ? "External binary manager"
        : "Global Rhizome";
  const appChoiceLabel = isDevApp ? "Rhizome Dev (this app)" : "The app's Rhizome";

  return (
    <>
      <details ref={versionDetails} className="repo-rhizome settings-group">
        <summary>
          <span className="settings-group-title">Rhizome version</span>
          <span className="settings-group-value">
            {selectedBuild?.version || selectedVersion || "Version details"}
            {worktree.trusted ? " · Trusted" : ""}
          </span>
        </summary>
        {sourceDevelopment ? (
          <p>
            Development source checkout {unavailable}
            <span className="path choice-detail">{worktree.executable}</span>
          </p>
        ) : (
          <fieldset className="setup-form" disabled={busy || disabled}>
            <div className="choices" role="radiogroup" aria-label="Rhizome executable">
              <label className="choice">
                <input
                  type="radio"
                  name="repo-executable"
                  checked={selection === "default"}
                  onChange={() => void change(() => onSelect(null))}
                />
                <span className="choice-label">
                  {defaultLabel} {selection === "default" && unavailable}
                </span>
                <span className="choice-detail">
                  {managed
                    ? "From .rhizome/config.yml. Everyone gets this version."
                    : worktree.configuredDevelopment
                      ? `From rhizome.devBinaryDir in .rhizome/config.yml${worktree.executable ? ` (${worktree.executable})` : ""}.`
                      : effectiveRepoAuthority === "external"
                        ? "Uses a running Rhizome or the app's global executable."
                        : app?.path || "No global executable found."}
                </span>
              </label>
              {appPath && (
                <label className="choice">
                  <input
                    type="radio"
                    name="repo-executable"
                    checked={selection === "app"}
                    onClick={selection === "app" && !followsApp ? useApp : undefined}
                    onChange={useApp}
                  />
                  <span className="choice-label">
                    {appChoiceLabel} {selection === "app" && unavailable}
                  </span>
                  <span className="choice-detail">
                    {isDevApp
                      ? managed
                        ? "Local override on this Mac. .rhizome/config.yml stays pinned and rebuilds of Rhizome Dev apply automatically."
                        : "Local override on this Mac. Follows rebuilds of Rhizome Dev."
                      : managed
                        ? "This Mac only. The pin stays as it is."
                        : "This Mac only."}
                  </span>
                </label>
              )}
              <label className="choice">
                <input
                  type="radio"
                  name="repo-executable"
                  checked={selection === "other"}
                  onChange={() => void change(onChoose)}
                  onClick={() => selection === "other" && void change(onChoose)}
                />
                <span className="choice-label">
                  Another executable… {selection === "other" && unavailable}
                </span>
                {customChosen && selection === "other" && (
                  <span className="choice-detail path">{customChosen}</span>
                )}
              </label>
            </div>
          </fieldset>
        )}
        {note && <p className="hint">{note}</p>}
        {override?.missing && (
          <p className="error-text" role="alert">
            The saved local override target is missing (
            {override.target || override.executable || override.appRoot}). Choose another executable
            or switch back to the repository default.
          </p>
        )}
        <p className="hint">
          <strong>Selected</strong> {formatBuild(selectedBuild, selectedVersion, selectedBuildId)}
        </p>
        {serving && (
          <p className="hint">
            <strong>Serving</strong> {formatBuild(serving.build, serving.version, serving.buildId)}
            {serving.executable && serving.executable !== selectedPath && (
              <>
                {" "}
                <span className="path">{serving.executable}</span>
              </>
            )}
          </p>
        )}
        {differentBuild && (
          <div className="actions start">
            <p className="hint warning-ink">
              {serving?.mode === "attached"
                ? "The serving build differs from the selected build. Stop the terminal runtime (`rzm stop`) to switch."
                : "The serving build differs from the selected build."}
            </p>
            {onRestart && serving?.mode !== "attached" && (
              <button disabled={busy || disabled} onClick={() => void change(onRestart)}>
                Restart runtime
              </button>
            )}
          </div>
        )}
        {revertNotice && <p className="hint warning-ink">{revertNotice}</p>}
        {worktree.trusted && <p className="hint">Trusted on this Mac</p>}
        {!worktree.trusted && onTrust && (
          <div className="actions start">
            <span className="hint">Not trusted on this Mac</span>
            <button disabled={busy || disabled || trusting} onClick={() => void trust()}>
              {trusting ? "Trusting…" : "Trust this worktree"}
            </button>
          </div>
        )}
        {offer && !unsupported && (
          <div className="actions start">
            <button disabled={busy || disabled} onClick={() => void onAdvance()}>
              Update {name} to {offer.available}
            </button>
            <span className="hint">
              Review the version and Rhizome file changes before upgrading.
            </span>
          </div>
        )}
        {error && (
          <p className="error-text" role="alert">
            {error.message}
          </p>
        )}
        {busy && <p role="status">Changing Rhizome…</p>}
      </details>
      {unsupported && (
        <div className="repo-settings-status" role="alert">
          <h2>This repository's Rhizome is too old to change settings here</h2>
          <p>
            {selectedVersion || selectedPath || "The selected Rhizome executable"} cannot report
            these settings for {name}.
          </p>
          <div className="actions start">
            {offer && (
              <button
                className="primary"
                disabled={busy || disabled}
                onClick={() => void onAdvance()}
              >
                Update {name} to {offer.available}
              </button>
            )}
            {canUseApp && (
              <button
                className={offer ? "" : "primary"}
                disabled={busy || disabled}
                onClick={useApp}
              >
                {offer
                  ? "Use the app's Rhizome instead"
                  : "Use the app's Rhizome for this repository"}
              </button>
            )}
          </div>
          {(offer || canUseApp) && (
            <p className="hint">
              {offer
                ? "Review the version and Rhizome file changes before upgrading."
                : managed
                  ? "Only this Mac changes. The repository stays pinned for everyone else. You can switch back under Rhizome version."
                  : "Only this Mac changes. You can switch back under Rhizome version."}
            </p>
          )}
          <p className="hint">
            {offer || canUseApp ? "Or run" : "Run"} <code>rzm init</code> in this folder from a
            terminal.
          </p>
        </div>
      )}
    </>
  );
}
