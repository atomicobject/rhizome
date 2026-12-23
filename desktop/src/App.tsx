import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { applyDesktopTheme } from "../../web/src/lib/desktopTheme";
import {
  attach,
  failure,
  pickPath,
  request,
  type Discovery,
  type Alert,
  type AppSettings,
  type Failure,
  type FinderChoice,
  type GlobalInfo,
  type LinkInfo,
  type UpdateStatus,
  type Library,
  type MenuEntry,
  type Message,
  type OpenState,
  type PageCommand,
  type PageState,
  type PopupItem,
  type Repository,
  type SetupPlan,
  type WindowSession,
} from "./api";
import {
  basename,
  repositoryRows,
  Switcher,
  useFinder,
  worktreeName,
  worktreeRows,
  type Runtimes,
} from "./Switcher";
import { ScopePage } from "./IndexScope";
import { PageSections, PageTools } from "./PageControls";
import { RepositorySettings } from "./RepositorySettings";
import { Settings, type SettingsTab } from "./Settings";
import "./start.css";
import { providerAccessChanged } from "./ProviderAccess";
import { chatSettingsChanged } from "./ChatSettings";
import { SetupSheet } from "./SetupSheet";
import { UpgradeSheet, type UpgradeMode } from "./UpgradeSheet";
import { Notice, OpenStatus } from "./Status";
import { teamChanged, teamProgress } from "./TeamAccount";
import { isMacOS, shortcut } from "./keyboard";

type Found = { info?: Discovery; error?: Failure };
type Target = { repository?: string; worktree?: string; after: number };
const DEFAULT_SETTINGS: AppSettings = { theme: "graphite", appearance: "auto" };

export function App() {
  const [library, setStoredLibrary] = useState<Library | null>(null);
  const [loadError, setLoadError] = useState<Failure | null>(null);
  const [found, setFound] = useState<Record<string, Found>>({});
  const [runtimes, setRuntimes] = useState<Runtimes>({});
  const [selectedSession, setSelection] = useState<WindowSession>();
  const selection = selectedSession ?? {};
  const [appSettings, setAppSettings] = useState<AppSettings>(
    () => window.__RHIZOME_SHELL_SETTINGS__ ?? DEFAULT_SETTINGS,
  );
  const [settings, setSettings] = useState(false);
  /** The Settings tab last chosen; Settings opens on it. */
  const [settingsTab, setSettingsTab] = useState<SettingsTab>("app");
  /** The worktree a repository menu opened Settings for, else the window's. */
  const [settingsFor, setSettingsFor] = useState<{ repository: string; worktree: string } | null>(
    null,
  );
  /** The repository tab has changes that have not been applied. */
  const [settingsChanged, setSettingsChanged] = useState(false);
  /** The worktree whose What gets indexed page covers the content area, and
   * whether closing it returns to that worktree's settings. */
  const [scopeView, setScopeView] = useState<{
    repository: string;
    worktree: string;
    fromSettings?: boolean;
  } | null>(null);
  const [global, setGlobal] = useState<GlobalInfo | null>(null);
  const [link, setLink] = useState<LinkInfo | null>(null);
  const [update, setUpdate] = useState<UpdateStatus | null>(null);
  const [upgrade, setUpgrade] = useState<{
    repository: Repository;
    worktree: string;
    mode: UpgradeMode;
  } | null>(null);
  const [filePlans, setFilePlans] = useState<Record<string, SetupPlan | undefined>>({});
  const fileChecks = useRef(new Map<string, Promise<void>>());
  const fileCheckTickets = useRef(new Map<string, number>());
  const pendingFileChecks = useRef(new Map<string, { id: string; key: string }>());
  const checkedFiles = useRef(new Map<string, string>());
  const [busy, setBusy] = useState("");
  const [alert, setAlert] = useState<Alert | null>(null);
  const [open, setOpen] = useState<OpenState | null>(null);
  const [notice, setNotice] = useState("");
  /** The state the workspace page last reported for the toolbar. */
  const [page, setPage] = useState<PageState | null>(null);
  const searchField = useRef<HTMLInputElement>(null);
  const target = useRef<Target>({ after: 0 });
  const savedSession = useRef<WindowSession>(undefined);
  // Numbers each selection when the user makes it; only the newest may open.
  const selecting = useRef(0);
  /** When the user last chose a worktree here; a terminal open begun earlier yields. */
  const chose = useRef(0);
  const seen = useRef(0);
  const menus = useRef<Record<string, () => void>>({});
  /** Counts update messages, so a slower status request cannot undo a newer one. */
  const updateMessages = useRef(0);
  const remembered = useRef<Record<string, string>>({});
  const handler = useRef<(message: Message) => void>(() => {});
  /** A settings message arrived; it is newer than any reply still in flight. */
  const settingsHeard = useRef(false);
  const region = useRef<HTMLDivElement>(null);
  const reported = useRef("");
  const revision = useRef(-1);

  /** Applies a library snapshot unless this shell already holds a newer one,
   * as when another window's later save arrived before this response. */
  function setLibrary(saved: Library) {
    if (saved.revision <= revision.current) return false;
    revision.current = saved.revision;
    setStoredLibrary(saved);
    return true;
  }

  const discover = useCallback(async (repository: Repository) => {
    try {
      const info = await request("discover", { id: repository.id });
      setFound((current) => ({ ...current, [repository.id]: { info } }));
      return info;
    } catch (cause) {
      setFound((current) => ({ ...current, [repository.id]: { error: failure(cause) } }));
      return undefined;
    }
  }, []);

  async function perform(label: string, task: () => Promise<void>) {
    setBusy(label);
    setAlert(null);
    try {
      await task();
    } catch (cause) {
      setAlert(failure(cause));
    } finally {
      setBusy("");
    }
  }

  async function openWorktree(
    id: string,
    worktree: string,
    skipSeed = false,
    ticket = ++selecting.current,
    keepSettings = false,
  ) {
    if (ticket !== selecting.current) return;
    remembered.current[id] = worktree;
    target.current = { repository: id, worktree, after: seen.current };
    setSelection({ repository: id, worktree });
    if (!keepSettings) setSettings(false);
    setScopeView(null);
    setOpen({
      type: "open",
      generation: seen.current,
      started: Date.now(),
      repository: id,
      worktree,
      step: "checking",
    });
    try {
      const result = await request("open", { id, worktree, skipSeed, selection: ticket });
      seen.current = Math.max(seen.current, result.generation);
      setLibrary(result.library);
    } catch (cause) {
      if (ticket !== selecting.current) return;
      const problem = failure(cause);
      setOpen((current) => current && { ...current, step: "error", ...problem });
      return problem;
    }
  }

  /** Opens a repository's worktree: `worktree` when it still exists, else the
   * one last opened here, else the primary; `primary` skips the remembered one. */
  async function selectRepository(
    current: Library,
    id: string,
    worktree?: string,
    primary = false,
  ) {
    const ticket = ++selecting.current;
    const repository = current.repositories.find((r) => r.id === id);
    if (!repository) return;
    target.current = { repository: id, after: seen.current };
    const info = await discover(repository);
    if (ticket !== selecting.current) return;
    if (!info) return deselect(id, ticket);
    const known = (path?: string) => path && info.worktrees.some((w) => w.path === path);
    const choice =
      [worktree, primary ? undefined : remembered.current[id]].find(known) ?? info.primary;
    await openWorktree(id, choice, false, ticket);
  }

  /** Shows no worktree; the native pane stops displaying and keeping one alive. */
  function deselect(repository?: string, ticket = ++selecting.current) {
    target.current = { repository, after: seen.current };
    setSelection(repository ? { repository } : {});
    setScopeView(null);
    setOpen(null);
    void request("deselect", { selection: ticket }).catch(() => {});
  }

  /** Applies a library saved by any window, moving off a repository it no longer has. */
  function applyLibrary(saved: Library) {
    if (!setLibrary(saved)) return;
    const { repository, worktree } = target.current;
    if (!repository || saved.repositories.some((r) => r.id === repository)) return;
    const next =
      saved.repositories.find((r) => worktree && r.acknowledged.includes(worktree)) ??
      saved.repositories[0];
    if (next) void selectRepository(saved, next.id, worktree);
    else deselect();
  }

  async function load() {
    setLoadError(null);
    try {
      const saved = await request("list", {});
      setLibrary(saved);
      // A selection made meanwhile, such as one from the terminal, stands.
      if (selecting.current > 0) return;
      const session = savedSession.current;
      const recent = [...saved.repositories].sort(
        (a, b) => (b.lastOpened ?? 0) - (a.lastOpened ?? 0),
      )[0];
      const restore = saved.repositories.some((r) => r.id === session?.repository)
        ? session
        : { repository: recent?.id };
      if (restore?.repository) await selectRepository(saved, restore.repository, restore.worktree);
      else setSelection({});
    } catch (cause) {
      setLoadError(failure(cause));
    }
  }

  useEffect(() => {
    void attach((message) => handler.current(message)).then((session) => {
      savedSession.current = session;
      void request("settings", {})
        .then((saved) => settingsHeard.current || setAppSettings(saved))
        .catch(() => {});
      // An update can become ready before this window attaches.
      void refreshUpdateStatus().catch(() => {});
      // A moved or deleted app leaves the command-line link pointing elsewhere.
      void request("cli-link-status", {})
        .then(setLink)
        .catch(() => {});
      void request("global-status", {})
        .then(setGlobal)
        .catch(() => {});
      return load();
    });
    // The shell attaches once; later messages use the current handler.
  }, []);

  useEffect(() => {
    if (!selectedSession) return;
    void request("session", {
      repository: selectedSession.repository ?? null,
      worktree: selectedSession.worktree ?? null,
    }).catch(() => {});
  }, [selectedSession]);

  // Before paint, so a new window never shows another theme first.
  useLayoutEffect(() => {
    applyDesktopTheme(document.documentElement, appSettings);
  }, [appSettings]);

  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(""), 2000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const covered = !!upgrade || settings || !!scopeView || !selection.worktree;
  const report = useCallback(() => {
    const box = region.current?.getBoundingClientRect();
    if (!box) return;
    const layout = { x: box.left, y: box.top, width: box.width, height: box.height, covered };
    const key = JSON.stringify(layout);
    if (key === reported.current) return;
    reported.current = key;
    void request("layout", layout).catch(() => {
      reported.current = "";
    });
  }, [covered]);
  useLayoutEffect(report);
  useEffect(() => {
    const observer = new ResizeObserver(report);
    if (region.current) observer.observe(region.current);
    const resized = () => {
      reported.current = "";
      report();
    };
    window.addEventListener("resize", resized);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", resized);
    };
  }, [report]);

  // Page controls appear only while the page they act on is on screen.
  const shown = !covered && open?.step === "ready" ? page : null;
  // A page reports its sidebar once the app has sent it one; GraphQL has none.
  const sidebarCollapsed = shown?.section === "graphql" ? undefined : shown?.sidebarCollapsed;
  const paneCollapsed = shown?.paneCollapsed;
  const pageCommand = (command: PageCommand) => void request("page", command).catch(() => {});

  const repositories = library?.repositories ?? [];
  const selected = repositories.find((r) => r.id === selection.repository);
  const selectedFound = selected ? found[selected.id] : undefined;
  const worktree = selectedFound?.info?.worktrees.find((w) => w.path === selection.worktree);
  const sleeping = open?.step === "sleeping" ? open.repository : undefined;

  const checkFiles = useCallback((id: string, path: string, key?: string) => {
    const ticket = (fileCheckTickets.current.get(path) ?? 0) + 1;
    fileCheckTickets.current.set(path, ticket);
    setFilePlans((plans) => ({ ...plans, [path]: undefined }));
    if (fileChecks.current.has(path)) {
      pendingFileChecks.current.set(path, { id, key: key ?? "" });
      return fileChecks.current.get(path)!;
    }
    const run = (repoId: string, activeTicket: number): Promise<void> => {
      const check = request("settings-report", { id: repoId, worktree: path })
        .then((plan) => {
          if (fileCheckTickets.current.get(path) !== activeTicket) return;
          setFilePlans((plans) => ({ ...plans, [path]: plan }));
        })
        .catch(() => {
          if (fileCheckTickets.current.get(path) !== activeTicket) return;
          checkedFiles.current.delete(path);
        })
        .finally(() => {
          fileChecks.current.delete(path);
          const pending = pendingFileChecks.current.get(path);
          if (pending) {
            pendingFileChecks.current.delete(path);
            const nextTicket = fileCheckTickets.current.get(path) ?? activeTicket + 1;
            void run(pending.id, nextTicket);
          }
        });
      fileChecks.current.set(path, check);
      return check;
    };
    return run(id, ticket);
  }, []);

  useEffect(() => {
    if (
      !selected ||
      !worktree?.configured ||
      !worktree.trusted ||
      worktree.trustRequired ||
      worktree.error ||
      worktree.override?.missing ||
      worktree.pinOffer?.state === "advance" ||
      open?.step !== "ready" ||
      open.worktree !== worktree.path
    )
      return;
    const key = JSON.stringify([
      selected.id,
      worktree.path,
      open.generation,
      worktree.pinnedVersion,
      worktree.authority,
      worktree.executable,
      worktree.override?.mode,
      runtimes[worktree.path]?.buildId,
      global?.bundledBuildId,
      selected.executables?.[worktree.path],
      library?.globalExecutable,
    ]);
    if (checkedFiles.current.get(worktree.path) === key) return;
    checkedFiles.current.set(worktree.path, key);
    void checkFiles(selected.id, worktree.path, key);
  }, [
    selected,
    worktree,
    open,
    runtimes,
    global?.bundledBuildId,
    library?.globalExecutable,
    checkFiles,
  ]);

  const finder = useFinder(
    appSettings,
    (mode) => {
      if (!library) return { rows: [] };
      if (mode === "repositories")
        return { rows: repositoryRows(library, found, runtimes, selection.repository, sleeping) };
      if (!selected || !selectedFound?.info)
        return { rows: [], error: selectedFound?.error?.message };
      return {
        rows: worktreeRows(
          selected,
          selectedFound.info,
          runtimes,
          selection.worktree,
          sleeping === selected.id,
        ),
      };
    },
    (cause) => setAlert(failure(cause)),
  );

  function chooseInFinder(choice: FinderChoice) {
    if (choice.choice === "menu") {
      const repository = repositories.find((r) => r.id === choice.repository);
      if (repository) repositoryMenu(repository, { x: choice.x, y: choice.y });
      return;
    }
    finder.closed();
    if (choice.choice === "add") addRepository();
    if (choice.choice !== "open" || choice.newWindow || !library) return;
    chose.current = Date.now();
    // Choosing a workspace shows it, even the one Settings or What Gets
    // Indexed covers now.
    setSettings(false);
    setScopeView(null);
    // Choosing what this window already shows, or is opening, changes nothing;
    // a stopped or failed worktree opens again. A repository means its primary
    // checkout, so its own row still switches this window off a feature worktree.
    const { repository, worktree } = target.current;
    const settled =
      open?.step === "sleeping" || open?.step === "error" || open?.step === "seed-error";
    const showing = (path?: string) => !!path && path === worktree && !settled;
    if (choice.worktree) {
      if (!showing(choice.worktree)) void openWorktree(choice.repository, choice.worktree);
    } else if (
      choice.repository !== repository ||
      !showing(found[choice.repository]?.info?.primary)
    ) {
      void selectRepository(library, choice.repository, undefined, true);
    }
  }

  function popup(items: PopupItem[], at: HTMLElement | { x: number; y: number }): Promise<void> {
    menus.current = {};
    let next = 0;
    const convert = (list: PopupItem[]): MenuEntry[] =>
      list.map(({ run, items: children, ...entry }) => {
        const id = `m${next++}`;
        if (run) menus.current[id] = run;
        return { ...entry, id, items: children && convert(children) };
      });
    const box = at instanceof HTMLElement ? at.getBoundingClientRect() : undefined;
    const point = box ? { x: box.left, y: box.bottom + 4 } : (at as { x: number; y: number });
    return request("menu", { ...point, items: convert(items) }).then(
      () => undefined,
      (cause) => setAlert(failure(cause)),
    );
  }

  function addRepository() {
    void perform("Adding repository…", async () => {
      const path = await pickPath(true);
      if (!path) return;
      const result = await request("add", { path });
      setLibrary(result.library);
      chose.current = Date.now();
      await selectRepository(result.library, result.id);
    });
  }

  const isDevApp = !!(global?.isDevApp || global?.channel === "dev");

  async function setWorktreeOverride(
    repository: Repository,
    path: string,
    mode: "dev-app" | "app" | "executable" | "default",
    executable?: string | null,
    reopenAfter = true,
  ) {
    const result = await request("set-local-override", {
      id: repository.id,
      worktree: path,
      mode,
      executable: executable ?? null,
    });
    checkedFiles.current.delete(path);
    await discover(repository);
    const rt = runtimes[path];
    if (rt?.state === "running" && rt.mode === "attached") {
      setNotice("Saved locally. Stop the terminal runtime (rzm stop) to switch.");
    } else if (rt?.state === "running" || rt?.state === "starting") {
      await request("restart", { id: repository.id, worktree: path });
    }
    if (reopenAfter && target.current.worktree === path && open?.step !== "sleeping") {
      await openWorktree(repository.id, path, false, undefined, settings);
    }
    if (result.revertNotice) setNotice(result.revertNotice);
    return result;
  }

  async function setWorktreeExecutable(
    repository: Repository,
    path: string,
    executable: string | null,
    bundled = false,
  ) {
    if (executable === null) {
      return setWorktreeOverride(repository, path, "default", null);
    }
    if (bundled) {
      return setWorktreeOverride(repository, path, isDevApp ? "dev-app" : "app", null);
    }
    return setWorktreeOverride(repository, path, "executable", executable);
  }

  async function chooseExecutable(repository: Repository, path: string) {
    const executable = await pickPath(false);
    if (!executable) return false;
    await setWorktreeOverride(repository, path, "executable", executable);
    return true;
  }

  function pickExecutable(repository: Repository, path: string) {
    void perform("Choosing executable…", async () => {
      await chooseExecutable(repository, path);
    });
  }

  function useAppExecutable(repository: Repository, path: string) {
    void perform(isDevApp ? "Switching to Rhizome Dev…" : "Using the app’s Rhizome…", async () => {
      await setWorktreeOverride(repository, path, isDevApp ? "dev-app" : "app", null);
    });
  }

  function restoreDefaultExecutable(repository: Repository, path: string) {
    void perform("Restoring repository default…", async () => {
      await setWorktreeOverride(repository, path, "default", null);
    });
  }

  async function refreshUpdateStatus() {
    const seen = updateMessages.current;
    const status = await request("update-status", {});
    if (seen === updateMessages.current) setUpdate(status);
  }

  async function loadInstallation() {
    const [info, linked] = await Promise.all([
      request("global-status", {}),
      request("cli-link-status", {}),
      refreshUpdateStatus(),
    ]);
    setGlobal(info);
    setLink(linked);
  }

  /** Manage installation and repairs: the app's own settings. */
  function openSettings() {
    showSettings("app");
  }

  function showSettings(tab: SettingsTab, target?: { repository: string; worktree: string }) {
    setSettingsTab(tab);
    setSettingsFor(target ?? null);
    setScopeView(null);
    setSettings(true);
    void perform("Checking Rhizome…", loadInstallation);
  }

  function installUpdate() {
    void perform("Restarting to update…", async () => {
      await request("install-update", {});
    });
  }

  function advancePin(repository: Repository, path: string, version: string) {
    const offer = found[repository.id]?.info?.worktrees.find((w) => w.path === path)?.pinOffer;
    if (!upgrade && offer?.state === "advance" && offer.available === version)
      setUpgrade({ repository, worktree: path, mode: { kind: "advance", offer } });
  }

  async function prepareUpgrade(repository: Repository, path: string) {
    const wt = found[repository.id]?.info?.worktrees.find((w) => w.path === path);
    if (wt?.authority === "local-override" || repository.executables?.[path]) {
      await request("set-local-override", {
        id: repository.id,
        worktree: path,
        mode: "default",
        executable: null,
      });
    }
    await discover(repository);
  }

  async function reopenUpgraded(repository: Repository, path: string) {
    if (target.current.worktree === path) {
      const problem = await openWorktree(repository.id, path, false, undefined, settings);
      if (problem) throw problem;
    } else if (["running", "starting"].includes(runtimes[path]?.state ?? "")) {
      await request("restart", { id: repository.id, worktree: path });
    }
  }

  function checkForAppUpdates() {
    void perform("Checking for updates…", async () =>
      setUpdate(await request("check-for-updates", {})),
    );
  }

  /** Says which `rzm` serves an externally managed worktree, and why. */
  function externalMenu(anchor: HTMLElement) {
    if (!selected || !worktree) return;
    const repository = selected;
    const path = worktree.path;
    const running = runtimes[path]?.executable;
    popup(
      [
        { label: "This worktree's binary manager is external.", disabled: true },
        {
          label: running ? `Running ${running}` : "No Rhizome is running for it.",
          disabled: true,
        },
        {
          label: repository.executables?.[path]
            ? "The app opens it with the executable you chose."
            : "Without a running Rhizome, the app opens it with its global Rhizome,",
          disabled: true,
        },
        ...(repository.executables?.[path]
          ? []
          : [{ label: "which can differ from the rzm your terminal runs.", disabled: true }]),
        { separator: true },
        ...(isDevApp
          ? [
              {
                label: "Test with Rhizome Dev",
                run: () => useAppExecutable(repository, path),
              },
            ]
          : []),
        { label: "Choose Executable…", run: () => pickExecutable(repository, path) },
      ],
      anchor,
    );
  }

  /** Offers explicit opt-in from a release-pinned repo opened in Rhizome Dev.app. */
  function devPinnedMenu(anchor: HTMLElement) {
    if (!selected || !worktree) return;
    const repository = selected;
    const path = worktree.path;
    const devLabel = global?.commit
      ? `Rhizome Dev (${global.commit}${global.dirty ? "+dirty" : ""})`
      : "Rhizome Dev";
    popup(
      [
        {
          label: `Running pinned release ${worktree.pinnedVersion}, not ${devLabel}.`,
          disabled: true,
        },
        {
          label: "Test with Rhizome Dev",
          run: () => useAppExecutable(repository, path),
        },
        { separator: true },
        {
          label: "Local override on this Mac only; .rhizome/config.yml stays pinned.",
          disabled: true,
        },
        {
          label: "Repository Settings…",
          run: () => showSettings("repository", { repository: repository.id, worktree: path }),
        },
      ],
      anchor,
    );
  }

  /** Shows active local override details and one-click revert back to the repo default. */
  function overrideMenu(anchor: HTMLElement) {
    if (!selected || !worktree?.override) return;
    const repository = selected;
    const path = worktree.path;
    const ov = worktree.override;
    const revertLabel =
      worktree.repoAuthority === "managed" && worktree.pinnedVersion
        ? `Switch back to pinned ${worktree.pinnedVersion}`
        : worktree.repoAuthority === "external"
          ? "Switch back to external rzm"
          : "Restore repository default";
    const activeDetail =
      ov.mode === "dev-app"
        ? `Running Rhizome Dev${worktree.selectedBuild?.commit ? ` (${worktree.selectedBuild.commit}${worktree.selectedBuild.dirty ? "+dirty" : ""})` : ""}`
        : ov.mode === "app"
          ? "Running the Rhizome app's bundled executable"
          : `Running ${ov.executable || ov.target || "custom executable"}`;
    const pinDetail =
      worktree.repoAuthority === "managed" && worktree.pinnedVersion
        ? `.rhizome/config.yml stays pinned to ${worktree.pinnedVersion}.`
        : worktree.repoAuthority === "external"
          ? "Overrides external binary manager on this Mac only."
          : "Local override on this Mac only.";
    popup(
      [
        { label: activeDetail, disabled: true },
        { label: pinDetail, disabled: true },
        { separator: true },
        {
          label: revertLabel,
          run: () => restoreDefaultExecutable(repository, path),
        },
        {
          label: "Repository Settings…",
          run: () => showSettings("repository", { repository: repository.id, worktree: path }),
        },
      ],
      anchor,
    );
  }

  /** Offers to move the worktree's pin to the app's Rhizome; see SPEC-0122 US4. */
  function pinMenu(anchor: HTMLElement) {
    const offer = worktree?.pinOffer;
    if (!selected || !worktree || !offer) return;
    const repository = selected;
    const path = worktree.path;
    const dismiss = {
      label: "Not Now",
      run: () =>
        void perform("Saving…", async () => {
          applyLibrary(
            await request("dismiss-pin-offer", { id: repository.id, version: offer.available }),
          );
        }),
    };
    if (offer.state !== "advance") {
      popup(
        [
          {
            label:
              offer.state === "incompatible"
                ? (offer.reason ?? `Rhizome ${offer.available} can't read this worktree's index`)
                : `This repository pins Rhizome ${offer.pinned}`,
            disabled: true,
          },
          ...(update?.state === "disabled"
            ? []
            : [{ label: "Check for App Updates", run: checkForAppUpdates }]),
          dismiss,
        ],
        anchor,
      );
      return;
    }
    popup(
      [
        {
          label: `Update to ${offer.available}`,
          run: () => advancePin(repository, path, offer.available),
        },
        dismiss,
        { separator: true },
        { label: `Changes .rhizome/config.yml from ${offer.pinned}`, disabled: true },
        ...(offer.caution ? [{ label: offer.caution, disabled: true }] : []),
      ],
      anchor,
    );
  }

  function repositoryMenu(repository: Repository, at: HTMLElement | { x: number; y: number }) {
    const info = found[repository.id]?.info;
    const path =
      (repository.id === selection.repository && selection.worktree) || info?.primary || undefined;
    const subject = info?.worktrees.find((w) => w.path === path);
    const setPrimary = (worktree: string | null) =>
      void perform("Saving primary worktree…", async () => {
        const saved = await request("set-primary", { id: repository.id, worktree });
        setLibrary(saved);
        await discover(repository);
      });
    const automatic = info?.worktrees.find((w) => w.path === info.defaultPrimary);
    const state = path ? runtimes[path]?.state : undefined;
    const name = subject ? ` for ${worktreeName(subject)}` : "";
    popup(
      [
        {
          label: "Open in Browser",
          disabled: !path,
          run: () =>
            path &&
            void perform("Opening in browser…", async () => {
              await request("open-in-browser", { id: repository.id, worktree: path });
            }),
        },
        {
          label: "Reveal in Finder",
          disabled: !path,
          run: () =>
            path &&
            void request("reveal", { worktree: path }).catch((cause) => setAlert(failure(cause))),
        },
        {
          label: "Repository Settings…",
          disabled: !path || !subject?.configured,
          run: () => {
            if (path) showSettings("repository", { repository: repository.id, worktree: path });
          },
        },
        { separator: true },
        {
          label: `Stop Rhizome${name}`,
          disabled: !path || !state || state === "stopped",
          run: () =>
            path &&
            void perform("Stopping Rhizome…", async () => {
              // A selection of this repository still discovering its
              // worktrees would otherwise reopen what this stops.
              if (target.current.repository === repository.id) {
                selecting.current += 1;
                target.current = { repository: repository.id, worktree: path, after: seen.current };
                setSelection({ repository: repository.id, worktree: path });
              }
              await request("stop", { worktree: path });
            }),
        },
        {
          label: `Restart Rhizome${name}`,
          disabled: state !== "running",
          run: () =>
            path &&
            void perform("Restarting Rhizome…", async () => {
              await request("restart", { id: repository.id, worktree: path });
            }),
        },
        { separator: true },
        {
          label: "Primary worktree",
          disabled: !info,
          items: [
            {
              label: `Automatic${automatic ? ` (${worktreeName(automatic)})` : ""}`,
              checked: !repository.primary,
              run: () => setPrimary(null),
            },
            { separator: true },
            ...(info?.worktrees ?? []).map((w) => ({
              label: `${worktreeName(w)} — ${basename(w.path)}`,
              checked: repository.primary === w.path,
              run: () => setPrimary(w.path),
            })),
          ],
        },
        {
          label: `Rhizome executable for ${subject ? worktreeName(subject) : "this worktree"}`,
          disabled: !path,
          items: [
            ...(isDevApp
              ? [
                  {
                    label: "Use Rhizome Dev",
                    checked: subject?.override?.mode === "dev-app",
                    run: () => path && useAppExecutable(repository, path),
                  },
                ]
              : []),
            { label: "Choose executable…", run: () => path && pickExecutable(repository, path) },
            {
              label: "Use configured selection",
              disabled:
                !path ||
                (subject?.authority !== "local-override" && !repository.executables?.[path]),
              run: () => path && restoreDefaultExecutable(repository, path),
            },
          ],
        },
        { separator: true },
        {
          label: "Remove from Library",
          run: () =>
            void perform("Removing repository…", async () => {
              applyLibrary(await request("remove", { id: repository.id }));
            }),
        },
      ],
      at,
    );
  }

  useEffect(() => {
    handler.current = (message) => {
      if (message.type === "open") {
        const expected = target.current;
        seen.current = Math.max(seen.current, message.generation);
        if (
          message.generation > expected.after &&
          message.repository === expected.repository &&
          message.worktree === expected.worktree
        )
          setOpen(message);
      } else if (message.type === "library") {
        applyLibrary(message.library);
      } else if (message.type === "select") {
        if ((message.started ?? Infinity) < chose.current) return;
        // A terminal's `rzm desktop` opens here; a finder left open would cover it.
        if (finder.shown) finder.close();
        setLibrary(message.library);
        void selectRepository(message.library, message.repository, message.worktree);
      } else if (message.type === "notice") {
        setNotice(message.message);
      } else if (message.type === "alert") {
        setAlert({
          code: message.code,
          message: message.message,
          repository: message.repository,
          worktree: message.worktree,
        });
      } else if (message.type === "presence") {
        setFound((current) => ({ ...current, ...message.repositories }));
        setRuntimes(message.runtimes);
      } else if (message.type === "page") {
        setPage(message.state);
      } else if (message.type === "update") {
        updateMessages.current += 1;
        setUpdate(message.status);
      } else if (message.type === "menu") {
        const run = menus.current[message.id] as (() => void) | undefined;
        menus.current = {};
        // A finder row's actions run on the window behind the finder.
        if (run && finder.shown) finder.close(true);
        run?.();
      } else if (message.type === "finder") {
        chooseInFinder(message);
      } else if (message.type === "repository-settings") {
        showSettings("repository", { repository: message.repository, worktree: message.worktree });
      } else if (message.type === "settings") {
        settingsHeard.current = true;
        setAppSettings(message.settings);
      } else if (message.type === "team") {
        teamProgress(message.url);
      } else if (message.type === "team-changed") {
        teamChanged();
        providerAccessChanged();
      } else if (message.type === "provider-access-changed") {
        providerAccessChanged();
      } else if (message.type === "chat-settings-changed") {
        chatSettingsChanged();
      } else if (message.type === "command") {
        const { command } = message;
        // A finder draws above the window, so it would cover what any other command shows.
        if (finder.shown && command !== "repositories" && command !== "worktrees")
          finder.close(true);
        if (command === "add-repository") addRepository();
        if (command === "repositories" || command === "worktrees")
          if (library) finder.open(command);
        if (command === "settings") showSettings(settingsTab);
        if (command === "focus-search") {
          searchField.current?.focus();
          searchField.current?.select();
        }
      }
    };
  });

  /** The repository tab: the worktree a menu chose, else the one the window
   * shows, once it is set up. */
  function repositoryTab() {
    const target =
      settingsFor ??
      (selection.repository && selection.worktree
        ? { repository: selection.repository, worktree: selection.worktree }
        : null);
    const repository = target && repositories.find((r) => r.id === target.repository);
    const worktree =
      repository && found[repository.id]?.info?.worktrees.find((w) => w.path === target.worktree);
    if (!target || !repository || !worktree?.configured) return undefined;
    return {
      name: repository.name,
      branch: worktreeName(worktree),
      changed: settingsChanged,
      content: (
        <RepositorySettings
          key={target.worktree}
          repository={target.repository}
          worktree={target.worktree}
          onChanged={setSettingsChanged}
          onEditRules={() => setScopeView({ ...target, fromSettings: true })}
          rhizome={{
            name: repository.name,
            worktree,
            chosen: repository.executables?.[target.worktree],
            bundledExecutables: repository.bundledExecutables,
            app: global,
            runtime: runtimes[target.worktree],
            onSelect: (executable, bundled) =>
              setWorktreeExecutable(repository, target.worktree, executable, bundled),
            onChoose: () => chooseExecutable(repository, target.worktree),
            onRestart: async () => {
              await request("restart", { id: repository.id, worktree: target.worktree });
            },
            onAdvance: async () => {
              if (worktree.pinOffer)
                advancePin(repository, target.worktree, worktree.pinOffer.available);
            },
          }}
          onProviderSettings={() => {
            setSettingsTab("app");
            requestAnimationFrame(() => {
              const title = document.getElementById("provider-access-title");
              const group = title?.closest("details");
              if (group) group.open = true;
              title?.scrollIntoView({ block: "start" });
            });
          }}
        />
      ),
    };
  }

  function scopePage(view: { repository: string; worktree: string }) {
    return (
      <ScopePage
        key={view.worktree}
        repository={view.repository}
        worktree={view.worktree}
        name={repositories.find((r) => r.id === view.repository)?.name ?? ""}
        onClose={() => setScopeView(null)}
        onManageInstallation={openSettings}
      />
    );
  }

  function content() {
    if (upgrade) {
      const upgradeWorktree = found[upgrade.repository.id]?.info?.worktrees.find(
        (w) => w.path === upgrade.worktree,
      );
      const canBindDevOverride =
        upgrade.mode.kind === "refresh" &&
        isDevApp &&
        !!global?.bundled &&
        upgradeWorktree?.authority === "global" &&
        !upgradeWorktree.pinnedVersion;
      return (
        <UpgradeSheet
          repository={upgrade.repository.id}
          worktree={upgrade.worktree}
          name={upgrade.repository.name}
          mode={upgrade.mode}
          pinnedVersion={upgradeWorktree?.pinnedVersion}
          canBindDevOverride={canBindDevOverride}
          devAppBuildId={global?.bundled ? global.bundledBuildId : undefined}
          onBindDevOverride={async () => {
            await setWorktreeOverride(upgrade.repository, upgrade.worktree, "dev-app", null, false);
          }}
          onPinned={() => prepareUpgrade(upgrade.repository, upgrade.worktree)}
          pinSaved={async () => {
            if (upgrade.mode.kind !== "advance") return false;
            const plain = (version?: string) => version?.replace(/^v/, "");
            const info = await discover(upgrade.repository);
            const pinned = info?.worktrees.find((w) => w.path === upgrade.worktree)?.pinnedVersion;
            return !!pinned && plain(pinned) === plain(upgrade.mode.offer.available);
          }}
          onRestart={() => reopenUpgraded(upgrade.repository, upgrade.worktree)}
          onApplied={() => {
            const { id } = upgrade.repository;
            const path = upgrade.worktree;
            void (async () => {
              await fileChecks.current.get(path);
              await checkFiles(id, path);
            })();
          }}
          onClose={() => setUpgrade(null)}
        />
      );
    }
    if (settings) {
      const page = (
        <Settings
          info={global}
          link={link}
          update={update}
          selected={library?.globalExecutable}
          busy={!!busy}
          providerRuntimes={Object.entries(runtimes).map(([path, runtime]) => {
            const repository = repositories.find(
              (repo) =>
                repo.root === path ||
                repo.acknowledged.includes(path) ||
                found[repo.id]?.info?.worktrees.some((worktree) => worktree.path === path),
            );
            const worktree =
              repository &&
              found[repository.id]?.info?.worktrees.find((item) => item.path === path);
            return {
              repository: repository?.id ?? "",
              name: repository
                ? `${repository.name} / ${worktree ? worktreeName(worktree) : basename(path)}`
                : basename(path),
              worktree: path,
              runtime,
            };
          })}
          onProviderRestart={async (repository, worktree) => {
            await request("restart", { id: repository, worktree });
          }}
          developmentBuilds={repositories.flatMap((repository) =>
            (found[repository.id]?.info?.worktrees ?? []).flatMap((w) =>
              w.executable
                ? [
                    {
                      repository: repository.name,
                      worktree: worktreeName(w),
                      executable: w.executable,
                    },
                  ]
                : [],
            ),
          )}
          onClose={() => setSettings(false)}
          tab={settingsTab}
          onTab={setSettingsTab}
          repository={repositoryTab()}
          appearance={appSettings}
          // The app's settings message, sent to every shell after each save
          // in save order, sets the settings; a reply can arrive out of order.
          onAppearance={(change) =>
            void request("set-settings", change).catch((cause) => setAlert(failure(cause)))
          }
          onRefresh={() => void perform("Checking Rhizome…", loadInstallation)}
          onLink={(action) =>
            void perform(
              action === "install" ? "Installing the command-line tool…" : "Removing…",
              async () =>
                setLink(
                  await request(action === "install" ? "cli-link-install" : "cli-link-remove", {}),
                ),
            )
          }
          onCheckUpdates={checkForAppUpdates}
          onInstallUpdate={installUpdate}
          onSelect={(executable) =>
            void perform("Saving executable…", async () => {
              setLibrary(await request("set-global-executable", { executable }));
              setGlobal(await request("global-status", {}));
            })
          }
          onPick={() =>
            void perform("Choosing executable…", async () => {
              const executable = await pickPath(false);
              if (!executable) return;
              setLibrary(await request("set-global-executable", { executable }));
              setGlobal(await request("global-status", {}));
            })
          }
        />
      );
      // Settings stays mounted, in the same place, under a rules page it
      // opened, so the repository tab keeps its unapplied changes.
      const rules = scopeView?.fromSettings ? scopeView : null;
      return (
        <>
          <div hidden={!!rules}>{page}</div>
          {rules && scopePage(rules)}
        </>
      );
    }
    if (scopeView) return scopePage(scopeView);
    if (loadError) {
      return (
        <Notice title="Could not load your repositories" failure={loadError}>
          <button className="primary" onClick={() => void load()}>
            Try again
          </button>
        </Notice>
      );
    }
    if (!library) return <Notice title="Loading your repositories…" />;
    if (repositories.length === 0) {
      return (
        <section className="start-project" aria-labelledby="start-title">
          <h1 id="start-title">See how your notes connect to your code</h1>
          <ul className="start-value">
            <li>Search notes and code in one place.</li>
            <li>Follow a note to the code it describes.</li>
          </ul>
          <button className="primary" disabled={!!busy} onClick={addRepository}>
            Open a Folder…
          </button>
          <p className="hint">
            Choose a project you already have, or make a new folder in the dialog. Adding a folder
            changes nothing in it. You choose what to set up next.
          </p>
        </section>
      );
    }
    if (!selected) return <Notice title="Choose a repository" />;
    if (selectedFound?.error && !selection.worktree) {
      return (
        <Notice title={`${selected.name} is unavailable`} failure={selectedFound.error}>
          <p className="path">{selected.root}</p>
          <div className="actions">
            <button
              className="primary"
              disabled={!!busy}
              onClick={() => void selectRepository(library, selected.id)}
            >
              Try again
            </button>
          </div>
        </Notice>
      );
    }
    if (!open) return null;
    if (open.step === "setup") {
      return (
        <SetupSheet
          key={open.worktree}
          repository={open.repository}
          worktree={open.worktree}
          onTrusted={() => void discover(selected)}
          onOpen={() => void openWorktree(open.repository, open.worktree)}
          onManageInstallation={openSettings}
        />
      );
    }
    const opening = worktree?.path === open.worktree ? worktree : undefined;
    const canUseApp =
      opening?.pinOffer?.state !== "incompatible" &&
      (open.code !== "missing_executable" || global?.bundled || !!global?.bundledPath);
    return (
      <OpenStatus
        state={open}
        busy={!!busy}
        onRetry={() => void openWorktree(open.repository, open.worktree)}
        onSkipSeed={() => void openWorktree(open.repository, open.worktree, true)}
        onTrust={() =>
          void perform("Trusting worktree…", async () => {
            const ticket = ++selecting.current;
            await request("trust", { id: open.repository, worktree: open.worktree });
            await openWorktree(open.repository, open.worktree, false, ticket);
          })
        }
        configuredDevelopment={
          opening?.authority === "development" && opening.configuredDevelopment
        }
        appAction={
          canUseApp
            ? {
                label: isDevApp ? "Use Rhizome Dev" : "Use the app’s Rhizome",
                run: () => useAppExecutable(selected, open.worktree),
              }
            : undefined
        }
        canCheckForUpdates={update?.state !== "disabled"}
        onChooseExecutable={() => selected && pickExecutable(selected, open.worktree)}
        onRestoreDefault={
          opening?.authority === "local-override"
            ? () => restoreDefaultExecutable(selected, open.worktree)
            : undefined
        }
        restoreDefaultLabel={
          opening?.repoAuthority === "managed" && opening.pinnedVersion
            ? `Switch back to pinned ${opening.pinnedVersion}`
            : "Restore repository default"
        }
        onManageInstallation={openSettings}
        upgrade={opening?.pinOffer?.state === "advance" ? opening.pinOffer.available : undefined}
        upgradeCaution={opening?.pinOffer?.caution}
        onUpgrade={(version) => selected && advancePin(selected, open.worktree, version)}
        onCheckForUpdates={checkForAppUpdates}
      />
    );
  }

  return (
    <div className="shell" data-macos={window.__RHIZOME_MACOS__ ?? false}>
      <div className="toolbar-viewport">
        <header className="toolbar" data-tauri-drag-region>
          <div className="toolbar-start" data-tauri-drag-region>
            {window.__RHIZOME_PLATFORM__ === "linux" && (
              <button
                className="icon-button"
                aria-label="Application menu"
                aria-haspopup="menu"
                onClick={(event) => {
                  const box = event.currentTarget.getBoundingClientRect();
                  void request("application-menu", { x: box.left, y: box.bottom });
                }}
              >
                <svg viewBox="0 0 16 16" aria-hidden="true">
                  <path d="M3 4h10M3 8h10M3 12h10" />
                </svg>
              </button>
            )}
            <button
              className="icon-button"
              aria-label={sidebarCollapsed ? "Show sidebar" : "Hide sidebar"}
              aria-pressed={sidebarCollapsed === false}
              title={`${sidebarCollapsed ? "Show" : "Hide"} sidebar (${isMacOS() ? "⌘B or ⌘\\" : "Ctrl+B or Ctrl+\\"})`}
              disabled={sidebarCollapsed === undefined}
              onClick={() => pageCommand({ command: "sidebar", collapsed: !sidebarCollapsed })}
            >
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <rect x="2" y="3" width="12" height="10" rx="1.5" />
                <path d="M6 3v10" />
              </svg>
            </button>
            {repositories.length > 0 && (
              <Switcher
                repository={selected}
                info={selectedFound?.info}
                worktree={worktree}
                onOpen={finder.open}
                onMenu={(at) => selected && repositoryMenu(selected, at)}
              />
            )}
            {(
              [
                ["back", "Back", "M10 3.5 5.5 8l4.5 4.5"],
                ["forward", "Forward", "M6 3.5 10.5 8 6 12.5"],
                ["reload", "Reload", "M12.5 8a4.5 4.5 0 1 1-1.3-3.2M12.5 2.5v2.8H9.7"],
              ] as const
            ).map(([to, label, path]) => (
              <button
                key={to}
                className="icon-button"
                aria-label={label}
                title={to === "reload" ? `Reload (${shortcut({ key: "R" }).label})` : label}
                disabled={covered || open?.step !== "ready"}
                onClick={() => void request("browse", { to }).catch(() => {})}
              >
                <svg viewBox="0 0 16 16" aria-hidden="true">
                  <path d={path} />
                </svg>
              </button>
            ))}
            {selected &&
              worktree?.configured &&
              worktree.trusted &&
              !worktree.trustRequired &&
              worktree.pinOffer?.state !== "advance" &&
              open?.step === "ready" &&
              !upgrade &&
              !!(
                filePlans[worktree.path]?.writes.files.length ||
                filePlans[worktree.path]?.writes.decisions?.length
              ) && (
                <button
                  className="toolbar-pill"
                  onClick={async () => {
                    const path = worktree.path;
                    // Files can change after the background check (an agent or
                    // terminal running `rzm init`), so review a fresh plan; the
                    // cached one would fail as stale. A failed check hides the
                    // pill, as the background check does.
                    const ticket = (fileCheckTickets.current.get(path) ?? 0) + 1;
                    fileCheckTickets.current.set(path, ticket);
                    const plan = await request("settings-report", {
                      id: selected.id,
                      worktree: path,
                    }).catch(() => undefined);
                    if (fileCheckTickets.current.get(path) !== ticket) return;
                    setFilePlans((plans) => ({ ...plans, [path]: plan }));
                    if (
                      plan &&
                      target.current.repository === selected.id &&
                      target.current.worktree === path &&
                      (plan.writes.files.length || plan.writes.decisions?.length)
                    )
                      setUpgrade(
                        (open) =>
                          open ?? {
                            repository: selected,
                            worktree: path,
                            mode: { kind: "refresh", plan },
                          },
                      );
                  }}
                >
                  Update Rhizome files
                </button>
              )}
            {worktree?.authority === "local-override" && worktree.override && (
              <button
                className="toolbar-pill"
                aria-haspopup="menu"
                title={
                  worktree.override.mode === "dev-app"
                    ? "This worktree uses Rhizome Dev via a local override on this machine."
                    : worktree.override.mode === "app"
                      ? "This worktree uses the Rhizome app's executable via a local override."
                      : `This worktree uses ${worktree.override.executable || worktree.override.target} via a local override.`
                }
                onClick={(e) => overrideMenu(e.currentTarget)}
              >
                {worktree.override.mode === "dev-app"
                  ? isDevApp
                    ? `Dev${worktree.selectedBuild?.commit ? ` · ${worktree.selectedBuild.commit.slice(0, 7)}` : ""}`
                    : "Using Rhizome Dev"
                  : worktree.override.mode === "app"
                    ? "App rzm"
                    : "Custom rzm"}
              </button>
            )}
            {isDevApp && worktree?.authority === "managed" && worktree.pinnedVersion && (
              <button
                className="toolbar-pill"
                aria-haspopup="menu"
                title={`This worktree is running its pinned release (${worktree.pinnedVersion}), not Rhizome Dev. Click to test with Rhizome Dev.`}
                onClick={(e) => devPinnedMenu(e.currentTarget)}
              >
                Pinned {worktree.pinnedVersion}
              </button>
            )}
            {worktree?.pinOffer && selected?.pinOfferDismissed !== worktree.pinOffer.available && (
              <button
                className="toolbar-pill"
                aria-haspopup="menu"
                title={
                  worktree.pinOffer.state === "advance"
                    ? `This worktree pins Rhizome ${worktree.pinOffer.pinned}; the app has ${worktree.pinOffer.available}.`
                    : worktree.pinOffer.state === "incompatible"
                      ? worktree.pinOffer.reason
                      : `This worktree pins Rhizome ${worktree.pinOffer.pinned}, newer than the app's ${worktree.pinOffer.available}.`
                }
                onClick={(e) => pinMenu(e.currentTarget)}
              >
                {worktree.pinOffer.state === "advance"
                  ? `Update to ${worktree.pinOffer.available}`
                  : worktree.pinOffer.state === "incompatible"
                    ? "Needs newer app"
                    : `Needs ${worktree.pinOffer.pinned}`}
              </button>
            )}
            {worktree?.authority === "external" && (
              <button
                className="toolbar-pill"
                aria-haspopup="menu"
                title={
                  runtimes[worktree.path]?.executable
                    ? `Running ${runtimes[worktree.path]?.executable}`
                    : "This worktree's binary manager is external."
                }
                onClick={(e) => externalMenu(e.currentTarget)}
              >
                External rzm
              </button>
            )}
          </div>
          {shown ? (
            <PageSections state={shown} onCommand={pageCommand} onMenu={popup} />
          ) : (
            <span data-tauri-drag-region />
          )}
          <div className="toolbar-end" data-tauri-drag-region>
            {(busy || notice) && <span className="busy">{busy || notice}</span>}
            {shown && <PageTools state={shown} searchRef={searchField} onCommand={pageCommand} />}
            {(link?.state === "other-bundle" || link?.state === "dangling") && !settings && (
              <button
                className="toolbar-pill"
                title={`${link.linkPath} points to ${link.target ?? "a Rhizome app that no longer exists"}.`}
                onClick={openSettings}
              >
                Repair rzm Command
              </button>
            )}
            {update?.state === "ready" && (
              <button
                className="toolbar-pill ready"
                title={`Rhizome ${update.version} is downloaded. Open repositories reopen after the restart.`}
                disabled={!!busy}
                onClick={installUpdate}
              >
                Restart to Update
              </button>
            )}
            <button
              className="icon-button"
              aria-label="Settings"
              aria-pressed={settings}
              onClick={() => {
                if (!settings) return showSettings(settingsTab);
                setSettings(false);
                setScopeView(null);
              }}
            >
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <circle cx="8" cy="8" r="2.2" />
                <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2M3.4 3.4l1.4 1.4M11.2 11.2l1.4 1.4M3.4 12.6l1.4-1.4M11.2 4.8l1.4-1.4" />
              </svg>
            </button>
            <button
              className="icon-button"
              aria-label={paneCollapsed ? "Show right pane" : "Hide right pane"}
              aria-pressed={paneCollapsed === false}
              title={`${paneCollapsed ? "Show" : "Hide"} right pane (]) · Chat (${isMacOS() ? "⌥⌘B" : "Ctrl+Alt+B"})`}
              disabled={paneCollapsed === undefined}
              onClick={() => pageCommand({ command: "pane" })}
            >
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <rect x="2" y="3" width="12" height="10" rx="1.5" />
                <path d="M10 3v10" />
              </svg>
            </button>
          </div>
        </header>
      </div>
      <main className="main">
        {alert && (
          <div className="alert" role="alert">
            <span>{alert.message}</span>
            {alert.code === "trust_required" && alert.repository && alert.worktree && (
              <button
                className="text-button"
                onClick={() => {
                  const target = { id: alert.repository!, worktree: alert.worktree! };
                  setAlert(null);
                  void request("trust", target)
                    .then(() => request("restart", target))
                    .catch((cause) => setAlert(failure(cause)));
                }}
              >
                Trust and restart
              </button>
            )}
            <button className="icon-button" aria-label="Dismiss" onClick={() => setAlert(null)}>
              ×
            </button>
          </div>
        )}
        <div className="content" ref={region}>
          {content()}
        </div>
      </main>
    </div>
  );
}
