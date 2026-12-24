import { Channel, invoke } from "@tauri-apps/api/core";
import { open } from "@tauri-apps/plugin-dialog";
import type { DesktopTheme } from "../../web/src/lib/desktopTheme";

declare global {
  interface Window {
    /** The native shell platform; runtime content never receives this. */
    __RHIZOME_PLATFORM__?: "macos" | "linux" | "windows";
    /** Marks the web UI's content view; read by the shared appearance module. */
    __RHIZOME_DESKTOP__?: boolean;
    /** Set by the finder overlay's initialization script. */
    __RHIZOME_FINDER__?: boolean;
    /** The app's settings when this shell's window opened, for its first paint. */
    __RHIZOME_SHELL_SETTINGS__?: AppSettings;
    /** Native window chrome needs space for the macOS traffic lights. */
    __RHIZOME_MACOS__?: boolean;
  }
}

export interface Repository {
  id: string;
  root: string;
  name: string;
  primary?: string;
  executables?: Record<string, string>;
  bundledExecutables?: string[];
  acknowledged: string[];
  lastOpened?: number;
  /** The app version whose pin offer was dismissed; a newer app offers again. */
  pinOfferDismissed?: string;
}
export interface Library {
  version: 3;
  repositories: Repository[];
  globalExecutable?: string;
  /** Counts library saves since the app launched; a higher revision is newer. */
  revision: number;
}
export interface BuildIdentity {
  version: string;
  channel: "dev" | "release";
  commit?: string;
  dirty?: boolean;
  branch?: string;
  buildId?: string;
}
export interface LocalOverrideInfo {
  mode: "dev-app" | "app" | "executable";
  appRoot?: string;
  executable?: string;
  target?: string;
  missing?: boolean;
}
export interface LocalOverrideResult {
  folder: Worktree;
  revertNotice?: string;
  devFilesWritten?: boolean;
  writtenBy?: { version?: string; channel?: string; commit?: string };
}
export interface Worktree {
  path: string;
  branch?: string;
  head?: string;
  main?: boolean;
  configured: boolean;
  hasDatabase: boolean;
  trusted: boolean;
  trustRequired: boolean;
  authority?: "managed" | "development" | "global" | "external" | "local-override";
  /** What .rhizome/config.yml or the source checkout selects underneath a local override. */
  repoAuthority?: "managed" | "development" | "global" | "external";
  sourceCheckout?: boolean;
  configuredDevelopment?: boolean;
  /** The pin from .rhizome/config.yml, even when no update is offered. */
  pinnedVersion?: string;
  /** The local build a developer override or local-override selects. */
  executable?: string;
  override?: LocalOverrideInfo;
  selectedBuild?: BuildIdentity;
  /** Present when a managed pin differs from the app's Rhizome. */
  pinOffer?: PinOffer;
  error?: string;
}
export interface PinOffer {
  /**
   * `advance`: the pin is older than the app; `app-older`: the app is older;
   * `incompatible`: the app is newer but cannot read the worktree's index.
   */
  state: "advance" | "app-older" | "incompatible";
  pinned: string;
  available: string;
  /** Why an `incompatible` offer cannot advance. */
  reason?: string;
  /** What the app could not check about an `advance`. */
  caution?: string;
}
export interface Discovery {
  id: string;
  root: string;
  name: string;
  git: boolean;
  defaultBranch?: string;
  /** The vault's folder below each Git worktree root, for a subfolder vault. */
  subpath?: string;
  defaultPrimary: string;
  primary: string;
  worktrees: Worktree[];
}
export interface CredentialSource {
  account: string;
  environment: string;
  keys: string[];
}
/** `rzm auth status --json`, and sign-in's result (SPEC-0129 US5). */
export interface TeamStatus {
  signed_in: boolean;
  email?: string;
  origin?: string;
  session_expires_at?: string;
}
export type Provider = "voyage" | "typesafe";
export type ProviderPreference = "" | "server" | "key";
/** Non-secret report from the same resolver that constructs provider clients. */
export interface ProviderReport {
  provider: Provider;
  preference?: Exclude<ProviderPreference, "">;
  source: "direct" | "team" | "bundle" | "none";
  key?: "flag" | "environment" | "saved";
  envName?: string;
  saved: boolean;
  origin?: string;
  reason?: string;
}
export interface RuntimeReport {
  provider: Provider;
  active?: ProviderReport;
  next: ProviderReport;
  restartRequired: boolean;
}
export interface CredentialStatus {
  source?: CredentialSource;
  available: boolean;
  ready: string[];
  providers?: ProviderReport[];
}
export interface GlobalInfo {
  /** This app's bundled rzm, even when a global override is selected. */
  bundledPath?: string;
  bundledVersion?: string;
  bundledBuildId?: string;
  bundledBuild?: BuildIdentity;
  path: string;
  version: string;
  channel?: "dev" | "release";
  commit?: string;
  branch?: string;
  dirty?: boolean;
  isDevApp?: boolean;
  buildId?: string;
  build?: BuildIdentity;
  /** True when the global executable is the one inside this app. */
  bundled: boolean;
}
export type LinkState =
  | "absent"
  | "installed"
  | "other-bundle"
  | "dangling"
  | "foreign"
  | "unsupported";
export interface LinkInfo {
  linkPath: string;
  state: LinkState;
  target?: string;
  desktopIntegrationError?: string;
  /** What the user's login shell runs for `rzm`. */
  shell: { path?: string; version?: string; isApp: boolean; error?: string };
}
export type UpdateStatus =
  | { state: "disabled" | "idle" | "checking" }
  | { state: "current" | "downloading" | "ready"; version: string }
  | { state: "failed"; message: string };
/** macOS and Linux: what Quit does, and whether Rhizome starts at login. Null without a tray. */
export interface MenuBarSettings {
  keepInMenuBar: boolean;
  launchAtLogin: boolean;
}
/** Whether new content views record render timings; `always` in Rhizome Dev. */
export interface RenderProfiling {
  enabled: boolean;
  always: boolean;
}
export interface Failure {
  code: string;
  message: string;
}
/** A failure about a worktree may name it, so the banner can act on it. */
export interface Alert extends Failure {
  repository?: string;
  worktree?: string;
}
export interface WindowSession {
  repository?: string;
  worktree?: string;
}
export type Step =
  | "checking"
  | "trust"
  | "setup"
  | "seeding"
  | "starting"
  | "loading"
  | "ready"
  /** The user stopped this worktree's runtime; opening it again starts it. */
  | "sleeping"
  | "error"
  | "seed-error";
export interface OpenState {
  type: "open";
  generation: number;
  started: number;
  repository: string;
  worktree: string;
  step: Step;
  code?: string;
  message?: string;
  primary?: string;
  /** Set when the app, not the user, began this open. */
  reconnecting?: "stopped" | "moved";
}
export type RuntimeState = "running" | "starting" | "stopped";
export interface Runtime {
  version?: string;
  buildId?: string;
  build?: BuildIdentity;
  providerAccess?: RuntimeReport[];
  state: RuntimeState;
  mode: "headless" | "attached" | null;
  /** The `rzm` the runtime's manifest records, whoever started it. */
  executable?: string;
}
export interface Presence {
  type: "presence";
  repositories: Record<string, { info?: Discovery; error?: Failure }>;
  runtimes: Record<string, Runtime>;
}
export type Message =
  | OpenState
  | Presence
  | { type: "library"; library: Library }
  /** A worktree opened from the terminal, chosen in this window; `started`
   * is when the terminal asked, in milliseconds since the epoch. */
  | { type: "select"; library: Library; repository: string; worktree: string; started?: number }
  | ({ type: "alert" } & Alert)
  /** A brief confirmation, such as after Copy Page URL. */
  | { type: "notice"; message: string }
  | { type: "repository-settings"; repository: string; worktree: string }
  | { type: "menu"; id: string }
  | { type: "update"; status: UpdateStatus }
  | {
      type: "command";
      command: "add-repository" | "settings" | "focus-search" | "repositories" | "worktrees";
    }
  /** The finder's choice, relayed by the app. */
  | ({ type: "finder" } & FinderChoice)
  | { type: "settings"; settings: AppSettings }
  /** Sign-in progress: the address the CLI opened in the browser. */
  | { type: "team"; event: "authorize_url"; url: string }
  /** A sign-in or sign-out changed the shared account. */
  | { type: "team-changed" }
  | { type: "provider-access-changed" }
  | { type: "chat-settings-changed" }
  /** The workspace page's reported state, or null when no page has reported. */
  | { type: "page"; state: PageState | null };
/** Auto follows the selected Omarchy palette or the operating system. */
export type AppearanceChoice = "auto" | "light" | "dark";
export type AppSettings = DesktopTheme & { appearance: AppearanceChoice };
export type SettingsChange = Partial<Pick<AppSettings, "theme" | "appearance">>;
export type FinderMode = "repositories" | "worktrees";
/** One finder row: a repository, or one worktree of the current repository. */
export interface FinderRow {
  repository: string;
  /** A worktree row's path; a repository row opens its primary worktree. */
  worktree?: string;
  title: string;
  detail: string;
  runtime: "running" | "starting" | "stopped" | "sleeping";
  /** A worktree the user has not opened yet. */
  fresh?: boolean;
  primary?: boolean;
  /** What this window shows. */
  current?: boolean;
}
/** What the shell asks the finder to show. `opened` changes for each new
 * opening, so the finder starts a fresh query then but not on live updates. */
export interface FinderModel {
  mode: FinderMode;
  opened: number;
  settings: AppSettings;
  rows: FinderRow[];
  /** Why there are no rows, as when worktree discovery failed. */
  error?: string;
}
export type FinderChoice =
  | { choice: "close" }
  | { choice: "add" }
  | { choice: "open"; repository: string; worktree: string | null; newWindow: boolean }
  | { choice: "menu"; repository: string; x: number; y: number };
export type PageSection = "notes" | "ontology" | "explorer" | "agent" | "tasks" | "graphql";
/** What the toolbar's page controls show; see SPEC-0119. */
export interface PageState {
  section: PageSection;
  search: string;
  /** Present on Notes once validation has run. */
  issues?: number;
  health?:
    | "never_checked"
    | "running"
    | "current_clean"
    | "current_issues"
    | "incomplete"
    | "failed"
    | "stale";
  /** The workbench sidebar's state, once the app has sent the page its choice. */
  sidebarCollapsed?: boolean;
  /** How many times the page itself toggled it; the app reads it, not the shell. */
  sidebarToggles?: number;
  /** The right pane's state, owned by the page. */
  paneCollapsed?: boolean;
  /** Select for chat; absent where the page offers no picking. */
  pick?: { on: boolean; disabled: boolean };
  /** Whether the custom view on screen has the whole window; absent unless one is shown. */
  fullWindow?: boolean;
  /** The repository's open task items that need the person; the app keeps the items. */
  tasks?: { needs: number };
  /** Non-blocking background processes active in the workspace. */
  activity?: { count: number; items: { id: string; title: string; detail?: string }[] };
}
export type PageCommand =
  | { command: "section"; section: PageSection }
  | { command: "search"; query: string }
  | { command: "issues" }
  | { command: "shortcuts" }
  | { command: "activity" }
  | { command: "find" }
  | { command: "pane" }
  | { command: "chat" }
  | { command: "pick" }
  | { command: "full-window" }
  /** Asks the app to store the sidebar state and send it to every window's page. */
  | { command: "sidebar"; collapsed: boolean };
/** Choices a setup sheet passes to `rzm init`; see SPEC-0118. */
export interface SetupChoices {
  workflow: string;
  addons: string[];
  agents: string[];
  search: string;
  skip: string[];
  keepIndexed: string[];
  includeIgnored: string[];
}
export interface ScopeRule {
  /** default is the built-in list. */
  layer: "default" | "gitignore" | "rhizome" | "config";
  source?: string;
  line?: number;
  pattern: string;
  /** The folder a nested .gitignore applies to. */
  folder?: string;
  /** Why init suggested skipping the path. */
  reason?: string;
  included?: boolean;
  /** A rule setup will write. */
  planned?: boolean;
}
export interface Scope {
  builtInApplies: boolean;
  rules: ScopeRule[];
  keepIndexed: string[];
}
export interface ScopeEdits {
  skip: string[];
  removeRules: string[];
  includeIgnored: string[];
}
export interface SearchProvider {
  id: string;
  label: string;
  ready: boolean;
  key?: string;
  keyLabel?: string;
  teamKey?: boolean;
  hint?: string;
}
export interface SetupDecision {
  path: string;
  kind: "edited" | "unknown" | "remove";
  from?: string;
  copies?: string[];
  diff?: string;
}
/** What each file decision would change, from the chat agent's small model. */
export interface ChangeSummaries {
  provider: ChatHarness;
  model?: string;
  summaries: { path: string; summary: string }[];
}
/** `rzm init --check --json`: what setup would do, and every choice it offers.
 * For a set-up folder, the settings the given choices would leave. */
export interface SetupPlan {
  root: string;
  name: string;
  configured: boolean;
  findings: { docs: string; code: string; skip?: string };
  workflow: string;
  workflows: { id: string; label: string; description: string; recommended: boolean }[];
  addons: {
    id: string;
    label: string;
    description: string;
    defaultFor: string[];
    enabled: boolean;
  }[];
  /** Older reports omit whether shared guidance is enabled without a named agent. */
  agentFiles?: boolean;
  agents: { id: string; label: string; enabled: boolean; detected?: "marker" | "installed" }[];
  search: { provider: string; ready: boolean; hint?: string; providers: SearchProvider[] };
  ignoredRepositories: { path: string; included: boolean; source?: string; line?: number }[];
  pin: string;
  writer?: BuildIdentity;
  scope: Scope;
  /** `kept`: files someone edited that a change leaves as they are (set-up folders only). */
  writes: {
    summary: string[];
    files: string[];
    kept?: string[];
    decisions?: SetupDecision[];
    decisionSnapshot?: string;
    planDigest?: string;
  };
}
/** Changes to a set-up repository. Omitted fields leave a setting as it is. */
export interface SettingsChoices {
  workflow?: string;
  agents?: string[];
  search?: string;
  addAddons?: string[];
  removeAddons?: string[];
  decisionSnapshot?: string;
  planDigest?: string;
  expectedBuildId?: string;
  take?: string[];
  keep?: string[];
}
/** `rzm init --json`: what setup wrote. */
export interface SetupResult {
  root: string;
  created: string[];
  updated: string[];
  summary: string[];
  commit: string[];
  warnings: string[];
  kept: string[];
  decisions?: SetupDecision[];
  savedKey?: string;
  searchHint?: string;
  pin: { version?: string; error?: string };
}
export type ChatHarness = "claude" | "codex" | "antigravity";
export interface ChatModel {
  id: string;
  displayName: string;
  default?: boolean;
}
export interface ChatHarnessStatus {
  installed: boolean;
  version?: string;
  loggedIn: boolean;
  account?: string;
  models?: ChatModel[];
  lastError?: string;
  loginHint?: string;
}
/** The person's chat agent choice and what each agent reports (SPEC-0140). */
export interface ChatSettingsReport {
  settings: {
    harness?: ChatHarness;
    harnesses: Partial<Record<ChatHarness, { model?: string; disabled?: boolean }>>;
  };
  resolved: { harness?: ChatHarness; model?: string; reason: string };
  harnesses: { kind: ChatHarness; status: ChatHarnessStatus }[];
}
export interface MenuEntry {
  id?: string;
  label?: string;
  accelerator?: string;
  checked?: boolean;
  disabled?: boolean;
  separator?: boolean;
  items?: MenuEntry[];
}
export type PopupItem = Omit<MenuEntry, "id" | "items"> & {
  run?: () => void;
  items?: PopupItem[];
};
/** A link from a previewed note to another file in the same folder. */
export interface PreviewLink {
  path: string;
  kind: "note" | "code";
  /** Requested line. A missing snippet means that line could not be shown. */
  line?: number;
  snippet?: string;
}
export interface PreviewNote {
  /** Relative to the snapshot root, with forward slashes. */
  path: string;
  title: string;
  text: string;
  /** `text` is only the start of the note. */
  clipped?: boolean;
  linksClipped?: boolean;
  links?: PreviewLink[];
}
/** A read-only snapshot of a trusted worktree's notes, kept only in memory. */
export interface ProjectSnapshot {
  root: string;
  notes: PreviewNote[];
  /** A limit or a read error left the scan incomplete. */
  truncated?: boolean;
}
type Results = {
  "provider-preference-set": CredentialStatus;
  "provider-key-set": CredentialStatus;
  "provider-key-clear": CredentialStatus;
  "credential-status": CredentialStatus;
  "credential-import": CredentialStatus;
  "credential-cancel": null;
  "chat-settings": ChatSettingsReport;
  "change-summary": ChangeSummaries;
  "chat-settings-set": ChatSettingsReport;
  "open-chat-install": null;
  "team-status": TeamStatus;
  "team-sign-in": TeamStatus;
  "team-cancel": null;
  "team-sign-out": { signed_out: boolean; remote_revoked: boolean };
  list: Library;
  discover: Discovery;
  add: { library: Library; id: string };
  remove: Library;
  "set-primary": Library;
  "set-executable": Library;
  "set-local-override": LocalOverrideResult;
  "set-global-executable": Library;
  "app-executable": string;
  "global-status": GlobalInfo;
  "update-status": UpdateStatus;
  "check-for-updates": UpdateStatus;
  "install-update": null;
  "render-profiling": RenderProfiling;
  "set-render-profiling": RenderProfiling;
  "menu-bar-settings": MenuBarSettings | null;
  "set-menu-bar-settings": MenuBarSettings;
  "cli-link-status": LinkInfo;
  "cli-link-install": LinkInfo;
  "cli-link-remove": LinkInfo;
  "desktop-integration-remove": LinkInfo;
  "pin-advance": unknown;
  "upgrade-plan": SetupPlan;
  "dismiss-pin-offer": Library;
  trust: unknown;
  "setup-report": SetupPlan;
  initialize: { result: SetupResult; folder: unknown };
  "settings-report": SetupPlan;
  "settings-apply": SetupResult;
  scope: Scope & { root: string };
  "scope-edit": Scope & { root: string };
  preview: ProjectSnapshot;
  open: { generation: number; library: Library };
  deselect: null;
  restart: null;
  stop: null;
  reveal: null;
  "open-in-browser": null;
  browse: null;
  page: null;
  session: null;
  layout: null;
  "application-menu": null;
  menu: null;
  finder: null;
  "finder-choice": null;
  settings: AppSettings;
  "set-settings": AppSettings;
};
type Args = {
  "provider-preference-set": { provider: Provider; preference: ProviderPreference };
  "provider-key-set": { provider: Provider; key: string };
  "provider-key-clear": { provider: Provider };
  "credential-status": Record<string, never>;
  "credential-import": { source: CredentialSource };
  "credential-cancel": Record<string, never>;
  "chat-settings": Record<string, never>;
  "change-summary": { changes: { path: string; kind: string; diff?: string }[] };
  /** Turns a chat agent on or off; one that is off leaves chat's model picker. */
  "chat-settings-set": { harness: ChatHarness; enabled: boolean };
  "open-chat-install": { harness: ChatHarness };
  "team-status": Record<string, never>;
  "team-sign-in": Record<string, never>;
  "team-cancel": Record<string, never>;
  "team-sign-out": Record<string, never>;
  list: Record<string, never>;
  discover: { id: string };
  add: { path: string };
  remove: { id: string };
  "set-primary": { id: string; worktree: string | null };
  "set-executable": { id: string; worktree: string; executable: string | null; bundled?: boolean };
  "set-local-override": {
    id: string;
    worktree: string;
    mode: "dev-app" | "app" | "executable" | "default";
    executable?: string | null;
  };
  "set-global-executable": { executable: string | null };
  "app-executable": Record<string, never>;
  "global-status": Record<string, never>;
  "update-status": Record<string, never>;
  "check-for-updates": Record<string, never>;
  "install-update": Record<string, never>;
  "render-profiling": Record<string, never>;
  "set-render-profiling": { enabled: boolean };
  "menu-bar-settings": Record<string, never>;
  "set-menu-bar-settings": Partial<MenuBarSettings>;
  "cli-link-status": Record<string, never>;
  "cli-link-install": Record<string, never>;
  "cli-link-remove": Record<string, never>;
  "desktop-integration-remove": Record<string, never>;
  "pin-advance": { id: string; worktree: string };
  "upgrade-plan": { id: string; worktree: string };
  "dismiss-pin-offer": { id: string; version: string };
  trust: { id: string; worktree: string };
  /** Without choices, the report uses Rhizome's recommendations. */
  "setup-report": { id: string; worktree: string; choices?: SetupChoices };
  /** A key is sent only here, never with a report. */
  initialize: { id: string; worktree: string; choices: SetupChoices; key?: string };
  /** Without choices, the report is the repository's settings as they are. */
  "settings-report": { id: string; worktree: string; choices?: SettingsChoices };
  "settings-apply": { id: string; worktree: string; choices: SettingsChoices };
  scope: { id: string; worktree: string };
  "scope-edit": { id: string; worktree: string; edits: ScopeEdits };
  /** Needs trust; reads notes in the app's own Rhizome and writes nothing. */
  preview: { id: string; worktree: string };
  /** `selection` numbers the user's choices in this window, oldest first. */
  open: { id: string; worktree: string; skipSeed?: boolean; selection: number };
  deselect: { selection: number };
  restart: { id: string; worktree: string };
  stop: { worktree: string };
  reveal: { worktree: string };
  "open-in-browser": { id: string; worktree: string };
  browse: { to: "back" | "forward" | "reload" };
  page: PageCommand;
  session: { repository: string | null; worktree: string | null };
  layout: { x: number; y: number; width: number; height: number; covered: boolean };
  "application-menu": { x: number; y: number };
  menu: { x: number; y: number; items: MenuEntry[] };
  /** Shows the finder with `model`, or hides it with null. */
  finder: {
    model: FinderModel | null;
    returnToContent?: boolean;
    opened?: number;
    toShell?: boolean;
    revision?: number;
  };
  "finder-choice": { opened: number; choice: FinderChoice };
  settings: Record<string, never>;
  "set-settings": SettingsChange;
};
export function request<K extends keyof Results>(operation: K, args: Args[K]): Promise<Results[K]> {
  return invoke("desktop_request", { action: { operation, ...args } });
}
export function attach(onMessage: (message: Message) => void): Promise<WindowSession> {
  const channel = new Channel<Message>();
  channel.onmessage = onMessage;
  return invoke("desktop_attach", { channel });
}
/** Connects the finder overlay to the models its window's shell sends. */
/** `onModel` receives null when the finder closes. */
export function attachFinder(onModel: (model: FinderModel | null) => void): Promise<null> {
  const channel = new Channel<FinderModel | null>();
  channel.onmessage = onModel;
  return invoke("desktop_attach", { channel });
}
export async function pickPath(directory: boolean): Promise<string | null> {
  const value = await open({
    directory,
    multiple: false,
    title: directory ? "Open a folder" : "Choose a Rhizome executable",
  });
  return typeof value === "string" ? value : null;
}
export function failure(error: unknown): Failure {
  if (typeof error === "object" && error !== null && "message" in error) {
    return {
      code: "code" in error && typeof error.code === "string" ? error.code : "desktop_error",
      message: String(error.message),
    };
  }
  return { code: "desktop_error", message: String(error) };
}
