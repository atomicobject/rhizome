import {
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { THEMES } from "../../web/src/lib/themes";
import { ChatSettings } from "./ChatSettings";
import { ProviderAccess } from "./ProviderAccess";
import type { ProviderRuntime } from "./ProviderRoutes";
import {
  failure,
  request,
  type AppearanceChoice,
  type SettingsChange,
  type AppSettings,
  type GlobalInfo,
  type LinkInfo,
  type MenuBarSettings,
  type RenderProfiling,
  type UpdateStatus,
} from "./api";
import "./settings.css";

const linkText: Record<LinkInfo["state"], string> = {
  absent: "Not installed. Install it to run rzm from terminals and coding agents.",
  installed: "Installed. rzm runs this app's Rhizome and stops working when the app is deleted.",
  "other-bundle": "Points to another copy of Rhizome.",
  dangling: "Points to a Rhizome app that no longer exists.",
  foreign: "Another rzm is installed here. Rhizome leaves it alone.",
  unsupported: "Available in the released Rhizome app.",
};

/** The command-line tool's state at a glance, in its group's summary line. */
const linkBrief: Record<LinkInfo["state"], string> = {
  absent: "Not installed",
  installed: "Installed",
  "other-bundle": "Points to another copy of Rhizome",
  dangling: "Needs repair",
  foreign: "Another rzm is installed",
  unsupported: "Available in the released app",
};

/** Separates an rzm the login shell already finds from this app's managed link. */
function linkSummary(link: LinkInfo | null): string {
  if (!link) return "Checking…";
  const other = !!link.shell?.path && !link.shell.isApp;
  if (other && link.state === "absent")
    return "Not installed. Your shell already runs another rzm.";
  if (other && link.state === "installed")
    return "Installed, but your shell runs another rzm first";
  return linkBrief[link.state];
}

const linkAction: Partial<Record<LinkInfo["state"], string>> = {
  absent: "Install Command-Line Tool",
  "other-bundle": "Use This App's rzm",
  dangling: "Repair Command-Line Tool",
};

function updateText(status: UpdateStatus | null): string {
  switch (status?.state) {
    case "current":
      return `Rhizome ${status.version} is up to date.`;
    case "checking":
      return "Checking for updates…";
    case "downloading":
      return `Downloading Rhizome ${status.version}…`;
    case "ready":
      return `Rhizome ${status.version} is ready. Restart to finish updating; open repositories reopen afterward.`;
    case "failed":
      return `Could not check for updates: ${status.message}`;
    case "disabled":
      return "This development build does not update itself. Rhizome Dev is updated with make desktop-install-dev.";
    default:
      return "Rhizome checks for updates at launch and once a day.";
  }
}

/** Homebrew's rzm comes before /usr/local/bin on most Apple silicon PATHs. */
function shadowHint(path: string): string {
  return /homebrew|Cellar/.test(path)
    ? " Run brew uninstall rhizome to use this app's rzm."
    : " Remove it or move it later in your PATH to use this app's rzm.";
}

/** React render regions for `rzm diagnostics perf` (SPEC-0116). */
function Diagnostics() {
  const [profiling, setProfiling] = useState<RenderProfiling | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    void request("render-profiling", {})
      .then(setProfiling)
      .catch((cause) => setError(failure(cause).message));
  }, []);
  async function toggle(enabled: boolean) {
    setSaving(true);
    setError("");
    try {
      setProfiling(await request("set-render-profiling", { enabled }));
    } catch (cause) {
      setError(failure(cause).message);
    } finally {
      setSaving(false);
    }
  }
  return (
    <>
      <p>
        Render timings measure how often parts of the page re-render, for rzm diagnostics perf. They
        add noticeable overhead while on.
      </p>
      <p className="hint">
        {profiling?.always
          ? "Always on in Rhizome Dev."
          : "Applies to windows opened after you change it."}
      </p>
      <div className="inline-choices">
        <label>
          <input
            type="checkbox"
            checked={profiling?.enabled ?? false}
            disabled={!profiling || profiling.always || saving}
            onChange={(e) => void toggle(e.target.checked)}
          />
          Record render timings
        </label>
      </div>
      {error && (
        <p className="error-text" role="alert">
          {error}
        </p>
      )}
    </>
  );
}

/** A closed group of technical settings that opens itself when it needs attention. */
function Disclosure({
  title,
  summary,
  attention = false,
  children,
}: {
  title: string;
  summary: string;
  attention?: boolean;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    if (attention && ref.current) ref.current.open = true;
  }, [attention]);
  return (
    <details ref={ref} className="settings-disclosure">
      <summary>
        <span className="settings-disclosure-title">{title}</span>
        <span className={`settings-disclosure-summary${attention ? " attention" : ""}`}>
          {summary}
        </span>
      </summary>
      <div className="settings-disclosure-body">{children}</div>
    </details>
  );
}

const menuBarText = {
  heading: "Menu bar",
  description:
    "Rhizome runs scheduled tasks from the menu bar while its windows are closed. Quit Rhizome Completely stops them.",
  keep: "Keep running in the menu bar when you quit",
  login: "Launch at login, in the menu bar",
};
const systemTrayText: typeof menuBarText = {
  heading: "System tray",
  description:
    "Rhizome runs scheduled tasks from the system tray while its windows are closed. Quit Rhizome Completely stops them.",
  keep: "Keep running in the system tray when you quit",
  login: "Launch at login, in the system tray",
};

/** Menu bar (macOS) or system tray (Linux) hosting of scheduled tasks (SPEC-0104 US8). */
function MenuBar({ text, refreshKey = 0 }: { text: typeof menuBarText; refreshKey?: number }) {
  const [settings, setSettings] = useState<MenuBarSettings | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    let cancelled = false;
    void request("menu-bar-settings", {})
      .then((loaded) => {
        if (!cancelled) setSettings(loaded);
      })
      .catch((cause) => {
        if (!cancelled) setError(failure(cause).message);
      });
    return () => {
      cancelled = true;
    };
  }, [refreshKey]);
  async function change(next: Partial<MenuBarSettings>) {
    setSaving(true);
    setError("");
    try {
      setSettings(await request("set-menu-bar-settings", next));
    } catch (cause) {
      setError(failure(cause).message);
    } finally {
      setSaving(false);
    }
  }
  if (!settings && !error) return null;
  return (
    <div className="setting-group">
      <h2>{text.heading}</h2>
      <p>{text.description}</p>
      <div className="inline-choices">
        <label>
          <input
            type="checkbox"
            checked={settings?.keepInMenuBar ?? true}
            disabled={!settings || saving}
            onChange={(e) => void change({ keepInMenuBar: e.target.checked })}
          />
          {text.keep}
        </label>
        <label>
          <input
            type="checkbox"
            checked={settings?.launchAtLogin ?? false}
            disabled={!settings || saving}
            onChange={(e) => void change({ launchAtLogin: e.target.checked })}
          />
          {text.login}
        </label>
      </div>
      {error && (
        <p className="error-text" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

const APPEARANCES: [AppearanceChoice, string][] = [
  ["auto", "Match System"],
  ["light", "Light"],
  ["dark", "Dark"],
];

/** The app-wide appearance and chrome theme (SPEC-0126 US1). */
function Appearance({
  settings,
  onChange,
}: {
  settings: AppSettings;
  onChange: (change: SettingsChange) => void;
}) {
  const themes = settings.omarchy
    ? [
        { id: "omarchy" as const, label: "Follow Omarchy", swatch: settings.omarchy.accent },
        ...THEMES,
      ]
    : THEMES;
  return (
    <div className="setting-group">
      <h2>Appearance</h2>
      <p>Applies to every window and repository, including the pages they show.</p>
      <div className="segmented" role="radiogroup" aria-label="Appearance">
        {APPEARANCES.map(([appearance, label]) => (
          <label key={appearance}>
            <input
              type="radio"
              name="appearance"
              checked={settings.appearance === appearance}
              onChange={() => onChange({ appearance })}
            />
            {label}
          </label>
        ))}
      </div>
      <div className="theme-swatches" role="radiogroup" aria-label="Theme">
        {themes.map((theme) => (
          <label key={theme.id} style={{ "--swatch": theme.swatch } as CSSProperties}>
            <input
              type="radio"
              name="theme"
              checked={settings.theme === theme.id}
              onChange={() => onChange({ theme: theme.id })}
            />
            <span
              className="swatch"
              aria-hidden="true"
              style={
                theme.id === "omarchy" ? { background: settings.omarchy?.background } : undefined
              }
            />
            {theme.label}
          </label>
        ))}
      </div>
    </div>
  );
}

export type SettingsTab = "app" | "repository";

/** The tab for the repository the window shows. */
export interface RepositoryTab {
  name: string;
  branch?: string;
  /** Changes on the tab that have not been applied. */
  changed: boolean;
  content: ReactNode;
}

export function Settings({
  info,
  link,
  update,
  selected,
  busy,
  onRefresh,
  onLink,
  onCheckUpdates,
  onInstallUpdate,
  onSelect,
  onPick,
  onClose,
  appearance,
  onAppearance,
  developmentBuilds = [],
  providerRuntimes = [],
  onProviderRestart,
  repository,
  tab = "app",
  onTab,
}: {
  info: GlobalInfo | null;
  link: LinkInfo | null;
  update: UpdateStatus | null;
  selected?: string;
  busy: boolean;
  onRefresh: () => void;
  onLink: (action: "install" | "remove") => void;
  onCheckUpdates: () => void;
  onInstallUpdate: () => void;
  onSelect: (value: string | null) => void;
  onPick: () => void;
  onClose: () => void;
  appearance: AppSettings;
  onAppearance: (change: SettingsChange) => void;
  developmentBuilds?: { repository: string; worktree: string; executable: string }[];
  providerRuntimes?: ProviderRuntime[];
  onProviderRestart?: (repository: string, worktree: string) => Promise<void>;
  /** With a repository, Settings has an App tab and one for the project. */
  repository?: RepositoryTab;
  tab?: SettingsTab;
  onTab?: (tab: SettingsTab) => void;
}) {
  const [path, setPath] = useState(selected ?? "");
  /** The repository tab loads when first shown, then keeps its changes. */
  const [repositoryShown, setRepositoryShown] = useState(tab === "repository");
  useEffect(() => {
    if (tab === "repository") setRepositoryShown(true);
  }, [tab]);
  const [removingIntegration, setRemovingIntegration] = useState(false);
  const [integrationError, setIntegrationError] = useState("");
  const [integrationNotice, setIntegrationNotice] = useState("");
  const [trayRefresh, setTrayRefresh] = useState(0);
  useEffect(() => setPath(selected ?? ""), [selected]);
  useEffect(() => {
    const close = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) onClose();
    };
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [onClose]);
  async function removeIntegration() {
    setRemovingIntegration(true);
    setIntegrationError("");
    setIntegrationNotice("");
    try {
      await request("desktop-integration-remove", {});
      setIntegrationNotice("Desktop integration removed. You can delete the app.");
      setTrayRefresh((count) => count + 1);
    } catch (cause) {
      setIntegrationError(failure(cause).message);
    } finally {
      setRemovingIntegration(false);
      onRefresh();
    }
  }
  const action = link && linkAction[link.state];
  const shell = link?.shell;
  const updating = update?.state === "checking" || update?.state === "downloading";
  const macOS = window.__RHIZOME_MACOS__ !== false;
  const linux = window.__RHIZOME_PLATFORM__ === "linux";
  const dev = !!info && (info.isDevApp || info.channel === "dev");
  const linkAttention =
    link?.state === "dangling" ||
    link?.state === "other-bundle" ||
    !!link?.desktopIntegrationError ||
    (link?.state === "installed" && !!shell?.path && !shell.isApp);
  const restarts = providerRuntimes.filter(
    (item) =>
      item.runtime.state === "running" &&
      item.runtime.providerAccess?.some((report) => report.restartRequired),
  ).length;
  const runtimeSummary = [
    !info
      ? "Checking…"
      : !info.path
        ? "No Rhizome executable found"
        : selected
          ? "Uses an executable you chose"
          : "Uses the app's Rhizome",
    developmentBuilds.length > 0 &&
      `${developmentBuilds.length} developer ${developmentBuilds.length === 1 ? "build" : "builds"}`,
  ]
    .filter(Boolean)
    .join(" · ");
  const appSettings = (
    <>
      <p className="settings-scope">
        These settings apply to Rhizome on this computer, in every window. They change no project
        files.
        {repository && ` Settings stored in ${repository.name} are under This project.`}
      </p>
      <div className="installation-status">
        <div>
          <h2>
            {info
              ? info.path
                ? dev
                  ? `Rhizome Dev ${info.version || "(version unavailable)"}${
                      info.commit ? ` (${info.commit}${info.dirty ? "+dirty" : ""})` : ""
                    }`
                  : `Rhizome ${info.version || "(version unavailable)"}`
                : "No Rhizome executable found"
              : "Checking installation…"}
          </h2>
          {info?.branch && dev && <p className="hint">Branch: {info.branch}</p>}
          <p role="status">{updateText(update)}</p>
        </div>
        <div className="actions">
          {update?.state === "ready" ? (
            <button className="primary" onClick={onInstallUpdate}>
              Restart to Update
            </button>
          ) : (
            <button disabled={updating || update?.state === "disabled"} onClick={onCheckUpdates}>
              Check for Updates
            </button>
          )}
        </div>
      </div>
      <Appearance settings={appearance} onChange={onAppearance} />
      {(macOS || linux) && (
        <MenuBar text={linux ? systemTrayText : menuBarText} refreshKey={trayRefresh} />
      )}
      <ChatSettings />
      <div className="settings-technical">
        <h2>Services and tools</h2>
        <p>Most people can leave these as they are. A group opens when it needs attention.</p>
        <Disclosure
          title="Search and evaluation services"
          summary={
            restarts
              ? `${restarts} running ${restarts === 1 ? "repository needs" : "repositories need"} a restart to use a new source`
              : "Team sign-in, provider keys, and where requests go"
          }
          attention={restarts > 0}
        >
          <ProviderAccess
            version={info?.version}
            repositories={providerRuntimes}
            onRestart={onProviderRestart}
          />
        </Disclosure>
        <Disclosure title="Command-line tool" summary={linkSummary(link)} attention={linkAttention}>
          <p>
            {link ? linkText[link.state] : "Checking the command-line tool…"}
            {link?.target && link.state !== "installed" && (
              <>
                {" "}
                <span className="path">{link.target}</span>
              </>
            )}
          </p>
          {link && <p className="path">{link.linkPath}</p>}
          {shell?.error && <p className="hint">Could not check your login shell: {shell.error}</p>}
          {shell && !shell.error && (
            <p className="hint">
              {shell.path ? (
                <>
                  Your login shell runs <span className="path">{shell.path}</span>
                  {shell.version ? ` (${shell.version})` : ""}.
                  {!shell.isApp && link?.state === "installed" && shadowHint(shell.path)}
                </>
              ) : (
                "Your login shell finds no rzm."
              )}
            </p>
          )}
          {link && (action || link.state === "installed") && (
            <div className="actions">
              {action ? (
                <button className="primary" disabled={busy} onClick={() => onLink("install")}>
                  {action}
                </button>
              ) : (
                <button disabled={busy} onClick={() => onLink("remove")}>
                  Remove Command-Line Tool
                </button>
              )}
            </div>
          )}
          {action && macOS && (
            <p className="hint">macOS asks for an administrator password when needed.</p>
          )}
          {!macOS && link && (
            <div className="setting-group">
              <h3>Desktop integration</h3>
              <p>
                Remove this app's desktop and terminal integration before deleting the app. Your
                repositories and preferences stay in place.
              </p>
              {link.desktopIntegrationError && (
                <p className="error-text" role="alert">
                  {link.desktopIntegrationError}
                </p>
              )}
              <button
                disabled={busy || removingIntegration}
                onClick={() => void removeIntegration()}
              >
                Remove Desktop Integration
              </button>
              {integrationNotice && <p role="status">{integrationNotice}</p>}
              {integrationError && (
                <p className="error-text" role="alert">
                  {integrationError}
                </p>
              )}
            </div>
          )}
        </Disclosure>
        <Disclosure
          title="Rhizome runtime"
          summary={runtimeSummary}
          attention={!!info && !info.path}
        >
          <p>
            Each repository keeps its pinned Rhizome version. The app's Rhizome sets up new
            repositories and runs worktrees that select no version of their own.
          </p>
          {info?.path && (
            <p className="settings-runtime-path">
              <span className="path">{info.path}</span>
              <span className="badge">{dev ? "Dev" : info.bundled ? "Bundled" : "Selected"}</span>
            </p>
          )}
          <div className="setting-group">
            <h3>Use an existing executable</h3>
            <p>Choose an installed or locally built Rhizome binary instead of the app's.</p>
            <label htmlFor="global-executable">Global executable path</label>
            <div className="input-actions">
              <input
                id="global-executable"
                className="path"
                value={path}
                onChange={(e) => setPath(e.target.value)}
                placeholder="/absolute/path/to/rzm"
              />
              <button disabled={busy} onClick={onPick}>
                Browse…
              </button>
              <button disabled={busy || !path.trim()} onClick={() => onSelect(path.trim())}>
                Use executable
              </button>
            </div>
            {selected && (
              <p className="hint">
                Selected: <span className="path">{selected}</span>{" "}
                <button
                  className="text-button"
                  disabled={busy}
                  onClick={() => {
                    setPath("");
                    onSelect(null);
                  }}
                >
                  Use the app's Rhizome
                </button>
              </p>
            )}
          </div>
          {developmentBuilds.length > 0 && (
            <div className="setting-group development-builds">
              <h3>Developer builds</h3>
              <p>
                These worktrees run a development build instead of the global installation. When a
                build changes, its running worktrees restart on it.
              </p>
              <ul>
                {developmentBuilds.map((build) => (
                  <li key={`${build.repository}\0${build.worktree}`}>
                    <span>
                      <strong>{build.repository}</strong>{" "}
                      <span className="branch">{build.worktree}</span>
                    </span>
                    <span className="path">{build.executable}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </Disclosure>
        <Disclosure title="Diagnostics" summary="Render timings for performance reports">
          <Diagnostics />
        </Disclosure>
      </div>
    </>
  );
  const actions = (
    <div className="actions">
      {(!repository || tab === "app") && (
        <button disabled={busy} onClick={onRefresh}>
          Refresh
        </button>
      )}
      <button onClick={onClose}>Done</button>
    </div>
  );
  if (!repository) {
    return (
      <section className="settings" aria-labelledby="settings-title">
        <div className="section-heading">
          <h1 id="settings-title">Settings</h1>
          {actions}
        </div>
        {appSettings}
      </section>
    );
  }
  const tabs: SettingsTab[] = ["app", "repository"];
  const keys = (event: KeyboardEvent) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    const next = tabs[(tabs.indexOf(tab) + 1) % tabs.length];
    onTab?.(next);
    document.getElementById(`settings-tab-${next}`)?.focus();
  };
  return (
    <section className="settings" aria-labelledby="settings-title">
      <div className="section-heading">
        <h1 id="settings-title">Settings</h1>
        {actions}
      </div>
      <div className="settings-tabs" role="tablist" aria-label="Settings" onKeyDown={keys}>
        <button
          id="settings-tab-app"
          role="tab"
          aria-selected={tab === "app"}
          aria-controls="settings-panel-app"
          tabIndex={tab === "app" ? 0 : -1}
          onClick={() => onTab?.("app")}
        >
          App
        </button>
        <button
          id="settings-tab-repository"
          role="tab"
          aria-selected={tab === "repository"}
          aria-controls="settings-panel-repository"
          tabIndex={tab === "repository" ? 0 : -1}
          onClick={() => onTab?.("repository")}
        >
          This project · {repository.name}
          {repository.branch && <span className="branch">{repository.branch}</span>}
          {repository.changed && (
            <span className="changed-mark" role="img" aria-label="Changes not applied" />
          )}
        </button>
      </div>
      <div
        id="settings-panel-app"
        role="tabpanel"
        aria-labelledby="settings-tab-app"
        hidden={tab !== "app"}
      >
        {appSettings}
      </div>
      <div
        id="settings-panel-repository"
        role="tabpanel"
        aria-labelledby="settings-tab-repository"
        hidden={tab !== "repository"}
      >
        {repositoryShown && repository.content}
      </div>
    </section>
  );
}
