//! The workspace page's controls in the shell toolbar (SPEC-0119). The content
//! view has no native permissions, so the page reports its state through its
//! document title, and the app sends it commands as `rhizome:desktop` events.
use crate::{
    appearance::{Palette, Theme},
    commands::Desktop,
    pane::Pane,
    security,
    state::Preferences,
    updater,
};
use serde::{Deserialize, Serialize};
use serde_json::json;
use std::collections::BTreeMap;
use tauri::{AppHandle, Manager, Runtime, Window};
use url::Url;

/// Marks the content view and its support for acknowledging task batches.
pub const MARKER: &str =
    "window.__RHIZOME_DESKTOP__ = true; window.__RHIZOME_DESKTOP_TASK_ACK__ = true;";

/// Tells the content view that this host delivers live saved view state on demand.
pub const VIEW_STATE_HOST: &str = "window.__RHIZOME_DESKTOP_VIEW_STATE_HOST__ = true;";

/// Keep runtime content readable when the compositor gives Linux a very narrow
/// window. This is presentation-only and also works with older pinned runtimes.
#[cfg(target_os = "linux")]
pub const LINUX_SCROLL_CANVAS: &str = r#"
(() => {
  const install = () => {
    const style = document.createElement('style');
    style.textContent = 'html { overflow-x: auto !important; } .app-shell { min-width: 480px !important; }';
    document.head.append(style);
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', install, { once: true });
  else install();
})();
"#;

/// Pinches arrive as Ctrl+wheel (linux_webviews.rs). One that nothing on the
/// page handles must not scroll it. The blocking listener is added only while
/// Ctrl+wheel arrives, since it makes every scroll wait for the page.
#[cfg(target_os = "linux")]
pub const PINCH_GUARD: &str = r#"
(() => {
  const hold = event => {
    if (event.ctrlKey) event.preventDefault();
    else window.removeEventListener('wheel', hold);
  };
  window.addEventListener('wheel', event => {
    if (event.ctrlKey) window.addEventListener('wheel', hold, { passive: false });
  }, { capture: true, passive: true });
})();
"#;

/// Turns on the web UI's React render regions (SPEC-0116). They add noticeable
/// render time, so a release build adds this only when the user asks.
pub const RENDER_PROFILING: &str = "window.__RHIZOME_RENDER_PROFILING__ = true;";

/// Whether new content views record render timings. `always` marks Rhizome Dev
/// and local builds, the ones that never update themselves.
#[derive(Debug, PartialEq, Serialize)]
pub struct Profiling {
    pub enabled: bool,
    pub always: bool,
}

pub fn profiling(identifier: &str, version: &str, chosen: bool) -> Profiling {
    let always = !updater::enabled(identifier, version);
    Profiling {
        enabled: always || chosen,
        always,
    }
}

pub fn profiling_for(app: &AppHandle) -> Profiling {
    let chosen = Preferences::load(&app.state::<Desktop>().directory).render_profiling;
    profiling(
        &app.config().identifier,
        &app.package_info().version.to_string(),
        chosen,
    )
}

const PREFIX: &str = "rhizome-desktop:";
const VIEW_STATE_REQUEST: &str = "rhizome-desktop:view-state";
const SEARCH_LIMIT: usize = 500;
const ACTIVITY_ITEMS_LIMIT: usize = 8;
const ACTIVITY_ID_LIMIT: usize = 120;
const ACTIVITY_TITLE_LIMIT: usize = 120;
const ACTIVITY_DETAIL_LIMIT: usize = 240;
/// Bounds a title before it is parsed; real reports stay far below it.
const TITLE_LIMIT: usize = 64 * 1024;
const VIEW_STATE_BYTES_LIMIT: usize = 32 * 1024;

pub fn needs_full_title(title: &str) -> bool {
    // Conversion from WebKit's native title can be empty when truncation splits a surrogate pair.
    title.is_empty()
        || title.strip_prefix(PREFIX).is_some_and(|payload| {
            payload.starts_with('{')
                && serde_json::from_str::<serde::de::IgnoredAny>(payload).is_err()
        })
}

pub fn full_title_script(pane: &Pane) -> Option<String> {
    if !on_runtime_document(pane) {
        return None;
    }
    let origin = pane.document.as_ref()?.origin().ascii_serialization();
    Some(format!(
        "location.origin === {} ? document.title.slice(0, {}) : null",
        json!(origin),
        TITLE_LIMIT + 1
    ))
}

fn view_state_key(key: &str) -> bool {
    matches!(
        key,
        "rhizome:notes:search-tab-sequence" | "rhizome:notes:right-rail:tab:v1"
    ) || [
        "rhizome:notes:tabs:v3:",
        "rhizome:notes:home:v1:",
        "rhizome:view:transient:v3:",
        "rhizome:ontology-properties:details:v1:",
        "rhizome:ontology-properties:empty:v1:",
    ]
    .iter()
    .any(|prefix| key.starts_with(prefix))
}

pub fn valid_view_state(entries: &BTreeMap<String, String>) -> bool {
    entries.keys().all(|key| view_state_key(key))
        && entries
            .iter()
            .map(|(key, value)| key.len() + value.len())
            .sum::<usize>()
            <= VIEW_STATE_BYTES_LIMIT
}

pub fn sanitize_view_state(entries: &BTreeMap<String, String>) -> BTreeMap<String, String> {
    let mut remaining = VIEW_STATE_BYTES_LIMIT;
    entries
        .iter()
        .filter(|(key, value)| {
            let bytes = key.len() + value.len();
            if !view_state_key(key) || bytes > remaining {
                return false;
            }
            remaining -= bytes;
            true
        })
        .map(|(key, value)| (key.clone(), value.clone()))
        .collect()
}

#[derive(Clone, Debug, PartialEq, Deserialize, Serialize)]
pub struct ActivityItem {
    id: String,
    title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    detail: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Deserialize, Serialize)]
pub struct Activity {
    count: u32,
    #[serde(default)]
    items: Vec<ActivityItem>,
}

impl Activity {
    fn valid(&self) -> bool {
        self.count > 0
            && self.items.len() <= ACTIVITY_ITEMS_LIMIT
            && self.items.iter().all(|item| {
                !item.id.trim().is_empty()
                    && item.id.chars().count() <= ACTIVITY_ID_LIMIT
                    && !item.title.trim().is_empty()
                    && item.title.chars().count() <= ACTIVITY_TITLE_LIMIT
                    && item.detail.as_ref().map_or(true, |detail| {
                        detail.chars().count() <= ACTIVITY_DETAIL_LIMIT
                    })
            })
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Deserialize, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Section {
    Notes,
    Ontology,
    Explorer,
    Agent,
    Tasks,
    Graphql,
}

#[derive(Clone, Copy, Debug, PartialEq, Deserialize, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum Health {
    NeverChecked,
    Running,
    CurrentClean,
    CurrentIssues,
    Incomplete,
    Failed,
    Stale,
}

/// The page state the toolbar shows. `issues` and `health` are present on Notes.
#[derive(Debug, PartialEq, Deserialize, Serialize)]
pub struct Report {
    #[serde(skip_serializing)]
    v: u8,
    #[serde(default, skip_serializing)]
    revision: Option<u64>,
    section: Section,
    search: String,
    #[serde(default, skip_serializing)]
    location: Option<String>,
    #[serde(default, rename = "viewState", skip_serializing)]
    view_state: Option<BTreeMap<String, String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    issues: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    health: Option<Health>,
    /// The workbench sidebar's state, once the app has sent the page its choice.
    #[serde(
        default,
        rename = "sidebarCollapsed",
        skip_serializing_if = "Option::is_none"
    )]
    sidebar_collapsed: Option<bool>,
    /// How many times the page itself toggled the sidebar (⌘\). Replies to
    /// the app's commands leave it unchanged.
    #[serde(
        default,
        rename = "sidebarToggles",
        skip_serializing_if = "Option::is_none"
    )]
    sidebar_toggles: Option<u32>,
    #[serde(
        default,
        rename = "paneCollapsed",
        skip_serializing_if = "Option::is_none"
    )]
    pane_collapsed: Option<bool>,
    /// Select for chat, where the page offers it; the toolbar draws its button.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pick: Option<PickState>,
    /// Whether the custom view on screen has the whole window; absent unless
    /// one is shown, so the toolbar draws Full window only then.
    #[serde(
        default,
        rename = "fullWindow",
        skip_serializing_if = "Option::is_none"
    )]
    full_window: Option<bool>,
    /// The page's latest Tasks request, numbered by the page. Rust acts on
    /// each new number once and validates what it names (tasks.rs).
    #[serde(default, skip_serializing)]
    request: Option<Request>,
    /// The repository's task items that need the person (crate::inbox).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    tasks: Option<crate::inbox::Tasks>,
    /// Non-blocking background processes active in the workspace.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    activity: Option<Activity>,
}

/// Select for chat's state: on while picking, disabled while the page is edited.
#[derive(Clone, Copy, Debug, PartialEq, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct PickState {
    on: bool,
    disabled: bool,
}

/// A Tasks page request: only these two, never a command or URL.
#[derive(Clone, Debug, PartialEq, Deserialize)]
pub struct Request {
    pub n: u32,
    #[serde(flatten)]
    pub ask: Ask,
}

#[derive(Clone, Debug, PartialEq, Deserialize)]
#[serde(tag = "action", rename_all = "camelCase")]
pub enum Ask {
    /// Opens an item's worktree in a new window.
    OpenTaskWorktree {
        path: String,
    },
    /// Opens Terminal running `rzm tasks start <item>`.
    StartTask {
        item: String,
    },
    OpenRepositorySettings,
}

/// Reads a page title as a report, only from a page on the verified runtime
/// origin. Any other title, such as an HTML viewer page's, yields `None`.
pub fn decode(title: &str, page: &Url, runtime: Option<&Url>) -> Option<Report> {
    let runtime = runtime?;
    if !security::same_origin(runtime, page) || title.len() > TITLE_LIMIT {
        return None;
    }
    let mut report: Report = serde_json::from_str(title.strip_prefix(PREFIX)?).ok()?;
    if let Some(raw) = &report.location {
        let location = security::relative_page(raw)?;
        if !security::same_origin(runtime, &runtime.join(&location).ok()?) {
            return None;
        }
        report.location = Some(location);
    }
    (report.v == 1
        && report.search.chars().count() <= SEARCH_LIMIT
        && report.view_state.as_ref().map_or(true, valid_view_state)
        && report
            .tasks
            .as_ref()
            .map_or(true, crate::inbox::Tasks::valid)
        && report.activity.as_ref().map_or(true, Activity::valid))
    .then_some(report)
}

/// A new document is loading in the content view; it has reported nothing yet.
/// Tracking the document here keeps the title handler from querying the
/// webview from inside its own callback.
pub fn loading(pane: &mut Pane, url: &Url) {
    pane.document = Some(url.clone());
    pane.reported = false;
    pane.section = None;
    pane.sidebar = None;
    pane.sidebar_toggles = None;
    pane.right_pane_collapsed = None;
    pane.graphql = false;
    pane.requests = None;
    pane.tasks = None;
    pane.tasks_reported = false;
    pane.send(json!({"type": "page", "state": null}));
}

/// Relays the current document's title to the shell as its page state.
/// Returns whether this is the document's first valid report, and the sidebar
/// state when the page itself toggled it since its last report (⌘\ in the
/// page). Only the page's own toggle count marks a toggle: a late reply to an
/// earlier app command must not undo a newer choice.
pub fn titled(pane: &mut Pane, title: &str) -> (bool, Option<bool>, Option<ViewReport>) {
    let runtime = pane.expected.read().unwrap().clone();
    let Some(report) = pane
        .document
        .as_ref()
        .and_then(|document| decode(title, document, runtime.as_ref()))
    else {
        return (false, None, None);
    };
    let first = !pane.reported;
    pane.reported = true;
    pane.section = Some(report.section);
    let previous_toggles = pane.sidebar_toggles;
    pane.sidebar = report.sidebar_collapsed;
    pane.sidebar_toggles = report.sidebar_toggles;
    pane.right_pane_collapsed = report.pane_collapsed;
    pane.graphql = report.section == Section::Graphql;
    asked(pane, report.request.as_ref());
    pane.tasks = report.tasks.clone();
    let toggled = match (previous_toggles, pane.sidebar_toggles) {
        (Some(before), Some(now)) if now > before => pane.sidebar,
        _ => None,
    };
    pane.send(json!({"type": "page", "state": report}));
    let view = Some(ViewReport {
        // Explicit `viewState: {}` clears stored entries; omitting `viewState`
        // (older runtimes or a full title budget) keeps the last snapshot.
        view_state: report.view_state,
        location: report.location,
        task_revision: report.revision.filter(|_| {
            report
                .tasks
                .as_ref()
                .is_some_and(|tasks| !tasks.items.is_empty())
        }),
    });
    (first, toggled, view)
}

pub struct ViewReport {
    pub location: Option<String>,
    pub view_state: Option<BTreeMap<String, String>>,
    pub task_revision: Option<u64>,
}

/// Whether a verified runtime document is requesting the window's latest saved view state.
pub fn requests_view_state(pane: &Pane, title: &str) -> bool {
    title == VIEW_STATE_REQUEST && on_runtime_document(pane)
}

/// Holds a request newer than the document's last, for the caller to take. A
/// document's first report only sets the count, so a late title from an
/// earlier document never repeats its request.
fn asked(pane: &mut Pane, request: Option<&Request>) {
    let n = request.map_or(0, |r| r.n);
    match pane.requests {
        Some(before) if n > before => {
            pane.asked = request.map(|r| r.ask.clone());
            pane.requests = Some(n);
        }
        Some(_) => {}
        None => pane.requests = Some(n),
    }
}

/// Whether the shown page can toggle its sidebar: a runtime page that took
/// the app's sidebar command, in a section other than GraphQL.
pub fn toggles_sidebar(pane: &mut Pane) -> bool {
    on_runtime(pane) && pane.sidebar.is_some() && !pane.graphql
}

pub fn toggles_pane(pane: &mut Pane) -> bool {
    on_runtime(pane) && pane.right_pane_collapsed.is_some()
}

/// Section switching and Keyboard Shortcuts require a visible workspace report.
pub fn workspace_ready(pane: &mut Pane) -> bool {
    on_runtime(pane) && pane.reported
}

/// Whether the shown page is on Notes and can switch note tabs with ⌘1–⌘9.
/// Disabled while the repository/worktree finder is open so the finder keeps ⌘1–⌘9.
pub fn selects_note_tab(pane: &mut Pane) -> bool {
    on_runtime(pane) && !pane.finder_open && pane.section == Some(Section::Notes)
}

/// Hands a runtime document an app setting (theme, sidebar). A page that is
/// loading or covered still takes it.
pub fn send_setting<R: Runtime>(window: &Window<R>, command: &Command) {
    let shown = window
        .app_handle()
        .state::<crate::pane::Panes>()
        .with(window.label(), |pane| on_runtime_document(pane))
        .unwrap_or(false);
    let content = window.get_webview(&crate::windows::content_label(window.label()));
    if let (true, Some(content), Some(script)) = (shown, content, command.script()) {
        let _ = content.eval(script);
    }
}

/// Saves the app-wide sidebar state and hands it to every window's page; the
/// pages' reports then update each toolbar.
pub fn set_sidebar(app: &AppHandle, collapsed: bool) -> Result<(), String> {
    let desktop = app.state::<Desktop>();
    // As with the theme (appearance::update): the lock covers only the file,
    // each save queues its send on the main thread, which runs tasks in order,
    // and the send reads what is saved by then. When two windows toggle
    // together, every page ends with the last saved choice.
    {
        let _saving = desktop.preferences.lock().unwrap();
        let mut saved = Preferences::load(&desktop.directory);
        saved.sidebar_collapsed = collapsed;
        saved.save(&desktop.directory)?;
    }
    let handle = app.clone();
    app.run_on_main_thread(move || {
        let desktop = handle.state::<Desktop>();
        let collapsed = {
            let _saving = desktop.preferences.lock().unwrap();
            Preferences::load(&desktop.directory).sidebar_collapsed
        };
        for window in handle.windows().values() {
            send_setting(window, &Command::Sidebar { collapsed });
        }
        crate::menu::refresh_panels(&handle);
    })
    .map_err(|error| error.to_string())
}

/// Tells every window that the chat settings changed: its shell, so an open
/// Settings shows them, and its page.
pub fn agent_settings_changed<R: Runtime>(app: &AppHandle<R>) {
    app.state::<crate::pane::Panes>()
        .broadcast(&json!({"type": "chat-settings-changed"}));
    broadcast_setting(app, Command::AgentSettings {});
}

pub fn broadcast_setting<R: Runtime>(app: &AppHandle<R>, command: Command) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        for window in handle.windows().values() {
            send_setting(window, &command);
        }
    });
}

/// Applies a page's report that the user toggled its sidebar, unless the app
/// already holds that state.
pub fn sidebar_reported(app: &AppHandle, collapsed: bool) {
    let saved = Preferences::load(&app.state::<Desktop>().directory).sidebar_collapsed;
    if saved != collapsed {
        let _ = set_sidebar(app, collapsed);
    }
}

/// Whether a visible content view shows a document on the verified runtime origin.
pub fn on_runtime(pane: &Pane) -> bool {
    pane.visible() && on_runtime_document(pane)
}

/// Whether the content view's document is on the verified runtime origin,
/// even while it loads or the shell covers it. Only the theme command, which
/// carries only a theme name and validated colours, is sent on this looser gate.
pub fn on_runtime_document(pane: &Pane) -> bool {
    let runtime = pane.expected.read().unwrap();
    matches!((runtime.as_ref(), pane.document.as_ref()),
        (Some(runtime), Some(document)) if security::same_origin(runtime, document))
}

/// Hands ⌘K to a page that shows its own header, as a runtime older than this
/// contract does; the menu shortcut would otherwise swallow it.
pub const LEGACY_SEARCH: &str =
    "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true }))";

/// A toolbar control's command to the page.
#[derive(Debug, PartialEq, Deserialize, Serialize)]
#[serde(tag = "command", rename_all = "lowercase", deny_unknown_fields)]
pub enum Command {
    Section {
        section: Section,
    },
    Search {
        query: String,
    },
    Issues,
    Shortcuts,
    /// Toggles the floating background activity popover in the page.
    Activity,
    /// Opens the page's note and file finder (⌘P).
    Find,
    Pane {},
    Chat {},
    /// Turns Select for chat on or off.
    Pick {},
    /// Gives the custom view on screen the whole window, or returns it.
    #[serde(rename = "full-window")]
    FullWindow {},
    /// The chrome theme, sent by the app rather than a toolbar control.
    #[serde(skip_deserializing)]
    Theme {
        theme: Theme,
        #[serde(skip_serializing_if = "Option::is_none")]
        omarchy: Option<Palette>,
    },
    /// Shows or hides the workbench sidebar. From the shell it asks the app to
    /// store the state and send it to every window's page.
    Sidebar {
        collapsed: bool,
    },
    /// Opens a task's page, after a click on its notification. Only the app
    /// sends it.
    #[serde(skip_deserializing)]
    Task {
        task: String,
    },
    /// Acknowledges the task items accepted from this document title.
    #[serde(skip_deserializing, rename = "task-batch-received")]
    TaskBatchReceived {
        revision: u64,
    },
    /// Tells the page that Settings changed the chat agent, so it reads the
    /// chat settings again. Only the app sends it.
    #[serde(skip_deserializing, rename = "agent-settings")]
    AgentSettings {},
    #[serde(skip_deserializing, rename = "agent-recheck")]
    AgentRecheck {},
    /// Delivers the window's latest saved view state to a fresh runtime origin.
    /// Only the app sends it.
    #[serde(skip_deserializing, rename = "view-state")]
    ViewState {
        worktree: String,
        entries: BTreeMap<String, String>,
    },
}

impl Command {
    /// The script that hands the command to the page, or `None` for a search
    /// longer than a report may carry.
    pub fn script(&self) -> Option<String> {
        if let Command::Search { query } = self {
            if query.chars().count() > SEARCH_LIMIT {
                return None;
            }
        }
        let detail = serde_json::to_string(self).ok()?;
        Some(format!(
            "window.dispatchEvent(new CustomEvent('rhizome:desktop', {{ detail: {detail} }}))"
        ))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn a_chat_settings_change_reaches_every_shell() {
        let app = tauri::test::mock_builder()
            .manage(crate::pane::Panes::default())
            .build(tauri::test::mock_context(tauri::test::noop_assets()))
            .unwrap();
        let (sent, received) = std::sync::mpsc::channel();
        for window in ["main", "second"] {
            let sent = sent.clone();
            let mut pane = Pane::default();
            pane.attach(tauri::ipc::Channel::new(move |body| {
                if let tauri::ipc::InvokeResponseBody::Json(text) = body {
                    sent.send(serde_json::from_str::<serde_json::Value>(&text).unwrap())
                        .unwrap();
                }
                Ok(())
            }));
            app.state::<crate::pane::Panes>()
                .insert(window.into(), pane);
        }

        agent_settings_changed(app.handle());

        assert_eq!(
            received.try_iter().collect::<Vec<_>>(),
            vec![json!({"type": "chat-settings-changed"}); 2]
        );
    }

    #[test]
    fn render_profiling_is_always_on_in_dev_and_local_builds_and_chosen_in_releases() {
        let release = "com.atomicobject.rhizome";
        let on = |always| Profiling {
            enabled: true,
            always,
        };
        assert_eq!(
            profiling("com.atomicobject.rhizome.dev", "0.52.0", false),
            on(true)
        );
        assert_eq!(profiling(release, "0.0.0", false), on(true));
        assert_eq!(profiling(release, "0.52.0", true), on(false));
        assert_eq!(
            profiling(release, "0.52.0", false),
            Profiling {
                enabled: false,
                always: false
            }
        );
    }

    fn runtime() -> Url {
        "http://127.0.0.1:4100/".parse().unwrap()
    }

    fn page(path: &str) -> Url {
        runtime().join(path).unwrap()
    }

    #[test]
    fn decodes_a_report_from_the_runtime_page() {
        let title = r#"rhizome-desktop:{"v":1,"section":"notes","search":"meetings","issues":37,"health":"current_issues"}"#;
        let report = decode(title, &page("/notes"), Some(&runtime())).unwrap();
        assert_eq!(
            serde_json::to_value(&report).unwrap(),
            json!({"section": "notes", "search": "meetings", "issues": 37, "health": "current_issues"})
        );
        let title =
            r#"rhizome-desktop:{"v":1,"section":"graphql","search":"","issues":null,"later":true}"#;
        let report = decode(title, &page("/graphql"), Some(&runtime())).unwrap();
        assert_eq!(
            serde_json::to_value(&report).unwrap(),
            json!({"section": "graphql", "search": ""})
        );
        let title = r#"rhizome-desktop:{"v":1,"section":"tasks","search":""}"#;
        let report = decode(title, &page("/tasks/nightly"), Some(&runtime())).unwrap();
        assert_eq!(
            serde_json::to_value(&report).unwrap(),
            json!({"section": "tasks", "search": ""})
        );
    }

    #[test]
    fn verified_page_reports_persist_view_state_without_relaying_it() {
        let (mut pane, received) = shown_pane();
        loading(&mut pane, &page("/notes"));
        let title = r##"rhizome-desktop:{"v":1,"section":"notes","search":"","location":"/notes?q=plan#summary","viewState":{"rhizome:notes:tabs:v3:/repo":"[{\"path\":\"docs/Two \u0020spaces.md\"}]","rhizome:notes:right-rail:tab:v1":"chat"}}"##;
        let (_, _, view) = titled(&mut pane, title);
        let view = view.unwrap();
        assert_eq!(view.location.as_deref(), Some("/notes?q=plan#summary"));
        let entries = view.view_state.unwrap();
        assert_eq!(entries.len(), 2);
        assert_eq!(
            entries["rhizome:notes:tabs:v3:/repo"],
            r#"[{"path":"docs/Two  spaces.md"}]"#
        );
        assert_eq!(
            received.try_iter().last().unwrap(),
            json!({"type": "page", "state": {"section": "notes", "search": ""}})
        );

        let cleared = r#"rhizome-desktop:{"v":1,"section":"notes","search":"","location":"/notes","viewState":{}}"#;
        assert_eq!(
            titled(&mut pane, cleared).2.unwrap().view_state,
            Some(BTreeMap::new())
        );
        let omitted =
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","location":"/notes"}"#;
        assert_eq!(titled(&mut pane, omitted).2.unwrap().view_state, None);
        let legacy = r#"rhizome-desktop:{"v":1,"section":"notes","search":""}"#;
        assert_eq!(titled(&mut pane, legacy).2.unwrap().view_state, None);
    }

    #[test]
    fn rejects_invalid_report_locations_and_view_state() {
        let mut report = json!({"v": 1, "section": "notes", "search": ""});
        for bad in [
            "//evil.test/",
            "https://evil.test/",
            "/notes\n",
            &format!("/{}", "a".repeat(8192)),
        ] {
            report["location"] = json!(bad);
            assert!(decode(
                &format!("{PREFIX}{report}"),
                &page("/notes"),
                Some(&runtime())
            )
            .is_none());
        }
        report["location"] = json!("/notes");
        let many: BTreeMap<_, _> = (0..40)
            .map(|n| {
                (
                    format!("rhizome:ontology-properties:details:v1:docs/{n}.md"),
                    "true".to_owned(),
                )
            })
            .collect();
        report["viewState"] = json!(many);
        assert_eq!(
            decode(
                &format!("{PREFIX}{report}"),
                &page("/notes"),
                Some(&runtime())
            )
            .unwrap()
            .view_state
            .unwrap()
            .len(),
            40
        );
        for bad in [
            json!({"": "empty key"}),
            json!({"rhizome:notes:right-rail:tab:v1:extra": "chat"}),
            json!({"rhizome:notes:tabs:v3:/repo": 42}),
            json!({"rhizome:notes:tabs:v3:/repo": "é".repeat(16384)}),
        ] {
            report["viewState"] = bad;
            assert!(decode(
                &format!("{PREFIX}{report}"),
                &page("/notes"),
                Some(&runtime())
            )
            .is_none());
        }
    }

    #[test]
    fn filters_saved_view_state_to_allowed_keys_and_payload_limits() {
        let mut entries: BTreeMap<_, _> = (0..40)
            .map(|n| {
                (
                    format!("rhizome:ontology-properties:empty:v1:{n}"),
                    "true".to_owned(),
                )
            })
            .collect();
        entries.insert("auth-token".to_owned(), "unused".to_owned());
        entries.insert(
            "rhizome:notes:tabs:v3:/repo".to_owned(),
            "a".repeat(VIEW_STATE_BYTES_LIMIT),
        );
        entries.insert(
            "rhizome:notes:home:v1:/repo".to_owned(),
            "/notes".to_owned(),
        );

        let sanitized = sanitize_view_state(&entries);
        assert!(valid_view_state(&sanitized));
        assert_eq!(sanitized.len(), 41);
        assert_eq!(sanitized["rhizome:notes:home:v1:/repo"], "/notes");
        assert!(!sanitized.contains_key("auth-token"));
        assert!(!sanitized.contains_key("rhizome:notes:tabs:v3:/repo"));
    }

    #[test]
    fn only_verified_runtime_documents_may_request_saved_view_state() {
        let (mut pane, _received) = shown_pane();
        loading(&mut pane, &page("/notes"));
        assert!(requests_view_state(&pane, VIEW_STATE_REQUEST));
        assert!(!requests_view_state(&pane, "Rhizome"));

        let viewer: Url = "http://0123456789abcdef0123456789abcdef.localhost:4100/"
            .parse()
            .unwrap();
        loading(&mut pane, &viewer);
        assert!(!requests_view_state(&pane, VIEW_STATE_REQUEST));

        let script = Command::ViewState {
            worktree: "/repo".into(),
            entries: BTreeMap::from([("rhizome:notes:right-rail:tab:v1".into(), "outline".into())]),
        }
        .script()
        .unwrap();
        assert!(script.contains(r#""command":"view-state""#));
        assert!(script.contains(r#""worktree":"/repo""#));
    }

    #[test]
    fn rejects_reports_it_cannot_trust() {
        let valid = r#"rhizome-desktop:{"v":1,"section":"notes","search":""}"#;
        let viewer: Url = "http://0123456789abcdef0123456789abcdef.localhost:4100/"
            .parse()
            .unwrap();
        assert!(decode(valid, &viewer, Some(&runtime())).is_none());
        assert!(decode(valid, &page("/notes"), None).is_none());
        let huge = format!(
            r#"rhizome-desktop:{{"v":1,"section":"tasks","search":"","request":{{"n":2,"action":"openTaskWorktree","path":"/{}"}}}}"#,
            "a".repeat(TITLE_LIMIT)
        );
        assert!(decode(&huge, &page("/tasks"), Some(&runtime())).is_none());
        let long = format!(
            r#"rhizome-desktop:{{"v":1,"section":"notes","search":"{}"}}"#,
            "a".repeat(501)
        );
        for title in [
            "Rhizome · vault",
            "",
            r#"rhizome-desktop:{"v":2,"section":"notes","search":""}"#,
            r#"rhizome-desktop:{"v":1,"section":"settings","search":""}"#,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","issues":-1}"#,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","health":"great"}"#,
            &long,
        ] {
            assert!(
                decode(title, &page("/notes"), Some(&runtime())).is_none(),
                "{title}"
            );
        }
    }

    /// A pane showing `runtime`'s page whose shell messages land in the receiver.
    fn shown_pane() -> (Pane, std::sync::mpsc::Receiver<serde_json::Value>) {
        let (sent, received) = std::sync::mpsc::channel();
        let mut pane = Pane::default();
        pane.attach(tauri::ipc::Channel::new(move |body| {
            if let tauri::ipc::InvokeResponseBody::Json(text) = body {
                sent.send(serde_json::from_str(&text).unwrap()).unwrap();
            }
            Ok(())
        }));
        let generation = pane.select(1, 1, "r", "/w").unwrap().0;
        pane.expect(generation, &runtime(), 1, None, true);
        pane.navigation_started(&page("/notes"));
        pane.loaded(&page("/notes"));
        // Its first report revealed it (crate::windows).
        pane.first_report();
        (pane, received)
    }

    #[test]
    fn relays_titles_and_commands_only_for_the_runtime_document() {
        let (mut pane, received) = shown_pane();
        let report = r#"rhizome-desktop:{"v":1,"section":"agent","search":""}"#;
        let viewer: Url = "http://0123456789abcdef0123456789abcdef.localhost:4100/"
            .parse()
            .unwrap();
        let page_states = || {
            received
                .try_iter()
                .filter(|m| m["type"] == "page")
                .map(|m| m["state"].clone())
                .collect::<Vec<_>>()
        };
        page_states();

        loading(&mut pane, &viewer);
        titled(&mut pane, report);
        assert_eq!(page_states(), vec![json!(null)]);
        assert!(full_title_script(&pane).is_none());
        assert!(!on_runtime(&pane));
        assert!(!pane.reported);

        loading(&mut pane, &page("/agent"));
        assert!(!titled(&mut pane, "Rhizome · vault").0);
        assert!(!pane.reported, "an older runtime's title is not a report");
        assert!(
            titled(&mut pane, report).0,
            "the first report takes the theme"
        );
        assert!(pane.reported);
        assert!(
            !titled(&mut pane, report).0,
            "later reports do not resend it"
        );
        assert_eq!(
            page_states(),
            vec![
                json!(null),
                json!({"section": "agent", "search": ""}),
                json!({"section": "agent", "search": ""})
            ]
        );
        assert!(on_runtime(&pane));
        pane.cover(true);
        assert!(!on_runtime(&pane));
        assert!(
            on_runtime_document(&pane),
            "a covered page still takes the theme"
        );
        loading(&mut pane, &viewer);
        assert!(!on_runtime_document(&pane));
    }

    #[test]
    fn a_truncated_title_keeps_the_selector_and_shortcuts_until_the_full_report_arrives() {
        let (mut pane, received) = shown_pane();
        loading(&mut pane, &page("/notes"));
        let initial = r#"rhizome-desktop:{"v":1,"section":"notes","search":""}"#;
        titled(&mut pane, initial);
        assert!(workspace_ready(&mut pane));
        assert!(selects_note_tab(&mut pane));
        let _ = received.try_iter().last();

        let location = format!("/notes?note=reports/{}.html", "long-".repeat(220));
        let full = format!(
            r#"rhizome-desktop:{{"v":1,"section":"notes","search":"","location":"{location}"}}"#,
        );
        let clipped = &full[..1000];
        assert!(needs_full_title(clipped));
        assert!(!needs_full_title(&full));
        assert!(!needs_full_title(VIEW_STATE_REQUEST));
        assert!(full_title_script(&pane).is_some());
        assert!(titled(&mut pane, clipped).2.is_none());
        assert!(received.try_recv().is_err());
        assert!(workspace_ready(&mut pane));
        assert!(selects_note_tab(&mut pane));

        let restored = titled(&mut pane, &full).2.unwrap();
        assert_eq!(restored.location.as_deref(), Some(location.as_str()));
        assert_eq!(
            received.try_recv().unwrap()["state"],
            json!({"section": "notes", "search": ""}),
        );
    }

    #[test]
    fn an_empty_native_title_can_recover_the_first_report() {
        let (mut pane, _received) = shown_pane();
        loading(&mut pane, &page("/notes"));

        assert!(needs_full_title(""));
        assert!(full_title_script(&pane).is_some());
        assert!(!workspace_ready(&mut pane));

        let full = r#"rhizome-desktop:{"v":1,"section":"notes","search":"","location":"/notes"}"#;
        assert!(titled(&mut pane, full).0);
        assert!(workspace_ready(&mut pane));
        assert!(selects_note_tab(&mut pane));
    }

    #[test]
    fn reports_carry_the_sidebar_state_when_the_page_has_one() {
        let title =
            r#"rhizome-desktop:{"v":1,"section":"explorer","search":"","sidebarCollapsed":true}"#;
        let report = decode(title, &page("/explorer"), Some(&runtime())).unwrap();
        assert_eq!(report.sidebar_collapsed, Some(true));
        assert_eq!(
            serde_json::to_value(&report).unwrap(),
            json!({"section": "explorer", "search": "", "sidebarCollapsed": true})
        );
        let title = r#"rhizome-desktop:{"v":1,"section":"explorer","search":""}"#;
        let report = decode(title, &page("/explorer"), Some(&runtime())).unwrap();
        assert_eq!(report.sidebar_collapsed, None);
        let title =
            r#"rhizome-desktop:{"v":1,"section":"explorer","search":"","sidebarCollapsed":"no"}"#;
        assert!(decode(title, &page("/explorer"), Some(&runtime())).is_none());
    }

    #[test]
    fn right_pane_controls_require_a_report_from_the_visible_runtime_including_graphql() {
        let (mut pane, received) = shown_pane();
        loading(&mut pane, &page("/graphql"));
        assert!(!toggles_pane(&mut pane));
        for collapsed in [true, false] {
            let title = format!(
                r#"rhizome-desktop:{{"v":1,"section":"graphql","search":"","paneCollapsed":{collapsed}}}"#
            );
            let report = decode(&title, &page("/graphql"), Some(&runtime())).unwrap();
            assert_eq!(report.pane_collapsed, Some(collapsed));
            titled(&mut pane, &title);
            assert_eq!(pane.right_pane_collapsed, Some(collapsed));
            assert!(toggles_pane(&mut pane));
            assert!(!toggles_sidebar(&mut pane));
            assert_eq!(
                received.try_iter().last().unwrap()["state"],
                json!({"section": "graphql", "search": "", "paneCollapsed": collapsed})
            );
        }
        pane.cover(true);
        assert!(!toggles_pane(&mut pane));
        pane.cover(false);
        assert!(toggles_pane(&mut pane));
        loading(&mut pane, &page("/notes"));
        assert_eq!(pane.right_pane_collapsed, None);
        assert!(!toggles_pane(&mut pane));
        let legacy = r#"rhizome-desktop:{"v":1,"section":"notes","search":""}"#;
        titled(&mut pane, legacy);
        assert!(!toggles_pane(&mut pane));
        let malformed =
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","paneCollapsed":"yes"}"#;
        assert!(decode(malformed, &page("/notes"), Some(&runtime())).is_none());
        titled(&mut pane, malformed);
        assert!(!toggles_pane(&mut pane));
        let viewer: Url = "http://0123456789abcdef0123456789abcdef.localhost:4100/"
            .parse()
            .unwrap();
        loading(&mut pane, &viewer);
        let title =
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","paneCollapsed":false}"#;
        titled(&mut pane, title);
        assert!(!toggles_pane(&mut pane));
    }

    #[test]
    fn page_tools_reach_the_toolbar_and_malformed_ones_are_refused() {
        let (mut pane, received) = shown_pane();
        loading(&mut pane, &page("/notes"));
        let title = r#"rhizome-desktop:{"v":1,"section":"notes","search":"","pick":{"on":true,"disabled":false},"fullWindow":false}"#;
        titled(&mut pane, title);
        assert_eq!(
            received.try_iter().last().unwrap()["state"],
            json!({"section": "notes", "search": "", "pick": {"on": true, "disabled": false}, "fullWindow": false})
        );
        for malformed in [
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","pick":{"on":true}}"#,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","pick":{"on":true,"disabled":false,"x":1}}"#,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","fullWindow":"yes"}"#,
        ] {
            assert!(decode(malformed, &page("/notes"), Some(&runtime())).is_none());
        }
    }

    #[test]
    fn workspace_and_tab_commands_follow_visible_workspace_section_and_finder() {
        let (mut pane, _received) = shown_pane();
        loading(&mut pane, &page("/notes"));
        assert!(!workspace_ready(&mut pane));
        assert!(!selects_note_tab(&mut pane));

        titled(
            &mut pane,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":""}"#,
        );
        assert!(workspace_ready(&mut pane));
        assert!(selects_note_tab(&mut pane));

        // While the finder overlay is open, ⌘1–⌘9 belongs to the finder.
        pane.finder_open = true;
        assert!(workspace_ready(&mut pane));
        assert!(!selects_note_tab(&mut pane));
        pane.finder_open = false;
        assert!(selects_note_tab(&mut pane));

        // Non-Notes sections allow section switching but have no note tabs.
        titled(
            &mut pane,
            r#"rhizome-desktop:{"v":1,"section":"agent","search":""}"#,
        );
        assert!(workspace_ready(&mut pane));
        assert!(!selects_note_tab(&mut pane));

        // Covered windows disable both.
        pane.cover(true);
        assert!(!workspace_ready(&mut pane));
        assert!(!selects_note_tab(&mut pane));
    }

    #[test]
    fn keeps_the_documents_task_items_and_relays_only_their_count() {
        let (mut pane, received) = shown_pane();
        let title = r#"rhizome-desktop:{"v":1,"revision":11,"section":"notes","search":"","tasks":{"needs":2,"items":[{"id":"8","task":"flaky","state":"ready","text":"x"}]}}"#;
        loading(&mut pane, &page("/notes"));
        let (_, _, report) = titled(&mut pane, title);
        assert_eq!(report.unwrap().task_revision, Some(11));
        assert_eq!(pane.tasks.as_ref().map(|t| t.needs), Some(2));
        assert_eq!(
            received.try_iter().last().unwrap()["state"],
            json!({"section": "notes", "search": "", "tasks": {"needs": 2}})
        );
        pane.tasks_reported = true;
        loading(&mut pane, &page("/notes"));
        assert_eq!(pane.tasks, None, "a new document has reported nothing");
        assert!(!pane.tasks_reported);
        let unbounded = r#"rhizome-desktop:{"v":1,"section":"notes","search":"","tasks":{"needs":0,"items":[{"id":"8","task":"flaky","state":"ready"}]}}"#;
        assert!(decode(unbounded, &page("/notes"), Some(&runtime())).is_none());
    }

    #[test]
    fn only_a_change_the_page_made_counts_as_a_sidebar_toggle() {
        let (mut pane, _received) = shown_pane();
        let report = |section: &str, sidebar: Option<(bool, u32)>| {
            let sidebar = sidebar
                .map(|(c, n)| format!(r#","sidebarCollapsed":{c},"sidebarToggles":{n}"#))
                .unwrap_or_default();
            format!(r#"rhizome-desktop:{{"v":1,"section":"{section}","search":""{sidebar}}}"#)
        };
        loading(&mut pane, &page("/notes"));
        let (first, toggled, _) = titled(&mut pane, &report("notes", None));
        assert_eq!((first, toggled), (true, None));
        assert!(!toggles_sidebar(&mut pane), "no sidebar command yet");
        // The page's echo of the app's command is not a toggle.
        assert_eq!(
            titled(&mut pane, &report("notes", Some((false, 0)))).1,
            None
        );
        assert!(toggles_sidebar(&mut pane));
        // Late replies to two quick app commands change the value but not the
        // page's own count, so neither undoes the newer choice.
        assert_eq!(titled(&mut pane, &report("notes", Some((true, 0)))).1, None);
        assert_eq!(
            titled(&mut pane, &report("notes", Some((false, 0)))).1,
            None
        );
        // ⌘\ in the page raises its count.
        assert_eq!(
            titled(&mut pane, &report("notes", Some((true, 1)))).1,
            Some(true)
        );
        assert_eq!(titled(&mut pane, &report("notes", Some((true, 1)))).1, None);
        assert_eq!(
            titled(&mut pane, &report("graphql", Some((true, 1)))).1,
            None
        );
        assert!(!toggles_sidebar(&mut pane), "GraphQL has no sidebar");
        assert!(titled(&mut pane, &report("agent", Some((true, 1))))
            .1
            .is_none());
        assert!(toggles_sidebar(&mut pane));
        pane.cover(true);
        assert!(!toggles_sidebar(&mut pane));
        pane.cover(false);
        // A new document starts its own count.
        loading(&mut pane, &page("/notes"));
        assert!(!toggles_sidebar(&mut pane));
        let (first, toggled, _) = titled(&mut pane, &report("notes", Some((false, 0))));
        assert_eq!((first, toggled), (true, None));
    }

    #[test]
    fn each_new_tasks_request_is_taken_once_and_never_from_a_first_report() {
        let (mut pane, received) = shown_pane();
        let report = |request: &str| {
            format!(r#"rhizome-desktop:{{"v":1,"section":"tasks","search":""{request}}}"#)
        };
        let start = |n: u32| format!(r#","request":{{"n":{n},"action":"startTask","item":"8"}}"#);
        loading(&mut pane, &page("/tasks"));
        // A late title from an earlier document only sets the count.
        titled(&mut pane, &report(&start(4)));
        assert_eq!(pane.asked.take(), None);
        titled(&mut pane, &report(&start(4)));
        assert_eq!(pane.asked.take(), None, "a repeated report asks nothing");
        titled(&mut pane, &report(&start(5)));
        assert_eq!(pane.asked.take(), Some(Ask::StartTask { item: "8".into() }));
        let open = r#","request":{"n":6,"action":"openTaskWorktree","path":"/r/w"}"#;
        titled(&mut pane, &report(open));
        assert_eq!(
            pane.asked.take(),
            Some(Ask::OpenTaskWorktree {
                path: "/r/w".into()
            })
        );
        // The shell never sees the request.
        let last = received.try_iter().last().unwrap();
        assert_eq!(last["state"], json!({"section": "tasks", "search": ""}));
        // A new document counts from its own first report.
        loading(&mut pane, &page("/tasks"));
        titled(&mut pane, &report(""));
        titled(&mut pane, &report(&start(1)));
        assert_eq!(pane.asked.take(), Some(Ask::StartTask { item: "8".into() }));
        for unknown in [
            r#","request":{"n":2,"action":"exec","command":"ls"}"#,
            r#","request":{"n":2,"action":"startTask"}"#,
        ] {
            titled(&mut pane, &report(unknown));
            assert_eq!(pane.asked.take(), None, "{unknown}");
        }
    }

    #[test]
    fn serializes_commands_into_a_fixed_event() {
        let command: Command =
            serde_json::from_value(json!({"command": "search", "query": "a'b\"</script>"}))
                .unwrap();
        assert_eq!(
            command.script().unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"search","query":"a'b\"</script>"} }))"#
        );
        assert_eq!(
            serde_json::from_value::<Command>(json!({"command": "section", "section": "tasks"}))
                .unwrap(),
            Command::Section {
                section: Section::Tasks
            }
        );
        let command: Command =
            serde_json::from_value(json!({"command": "section", "section": "ontology"})).unwrap();
        assert_eq!(
            command,
            Command::Section {
                section: Section::Ontology
            }
        );
        let long = Command::Search {
            query: "a".repeat(501),
        };
        assert!(long.script().is_none());
        assert_eq!(
            Command::Theme {
                theme: Theme::Indigo,
                omarchy: None
            }
            .script()
            .unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"theme","theme":"indigo"} }))"#
        );
        assert_eq!(
            serde_json::from_value::<Command>(json!({"command": "find"})).unwrap(),
            Command::Find
        );
        assert_eq!(
            serde_json::from_value::<Command>(json!({"command": "activity"})).unwrap(),
            Command::Activity
        );
        assert_eq!(
            Command::Activity.script().unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"activity"} }))"#
        );
        let sidebar: Command =
            serde_json::from_value(json!({"command": "sidebar", "collapsed": true})).unwrap();
        assert_eq!(sidebar, Command::Sidebar { collapsed: true });
        for (command, expected) in [
            ("shortcuts", Command::Shortcuts),
            ("pane", Command::Pane {}),
            ("chat", Command::Chat {}),
            ("pick", Command::Pick {}),
            ("full-window", Command::FullWindow {}),
        ] {
            let decoded: Command = serde_json::from_value(json!({"command": command})).unwrap();
            assert_eq!(decoded, expected);
            assert_eq!(
                serde_json::to_value(&decoded).unwrap(),
                json!({"command": command})
            );
            assert_eq!(
                decoded.script().unwrap(),
                format!(
                    "window.dispatchEvent(new CustomEvent('rhizome:desktop', {{ detail: {{\"command\":\"{command}\"}} }}))"
                )
            );
        }
        assert_eq!(
            sidebar.script().unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"sidebar","collapsed":true} }))"#
        );
        assert_eq!(
            Command::Task {
                task: "docs-drift".into()
            }
            .script()
            .unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"task","task":"docs-drift"} }))"#
        );
        assert_eq!(
            Command::AgentSettings {}.script().unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"agent-settings"} }))"#
        );
        assert_eq!(
            Command::AgentRecheck {}.script().unwrap(),
            r#"window.dispatchEvent(new CustomEvent('rhizome:desktop', { detail: {"command":"agent-recheck"} }))"#
        );
        for invalid in [
            json!({"command": "pane", "collapsed": true}),
            json!({"command": "chat", "tab": "chat"}),
            json!({"command": "sidebar"}),
            json!({"command": "sidebar", "collapsed": "yes"}),
            json!({"command": "sidebar", "collapsed": true, "width": 300}),
            // The shell cannot send the theme command; the app sends it from settings.
            json!({"command": "theme", "theme": "indigo"}),
            // Nor can it open a task; the app does after a notification click.
            json!({"command": "task", "task": "docs-drift"}),
            // Nor tell pages the chat settings changed; the app does after a save.
            json!({"command": "agent-settings"}),
            json!({"command": "agent-recheck"}),
            json!({"command": "section", "section": "settings"}),
            json!({"command": "navigate", "url": "https://example.com"}),
            json!({"command": "search"}),
        ] {
            assert!(serde_json::from_value::<Command>(invalid).is_err());
        }
    }

    #[test]
    fn decodes_valid_background_activity_and_rejects_invalid() {
        let origin = Url::parse("http://127.0.0.1:41234").unwrap();
        let page = Url::parse("http://127.0.0.1:41234/notes").unwrap();
        let valid = r#"rhizome-desktop:{"v":1,"section":"notes","search":"","activity":{"count":1,"items":[{"id":"index","title":"Indexing","detail":"Updating index…"}]}}"#;
        let report = decode(valid, &page, Some(&origin)).unwrap();
        assert_eq!(
            serde_json::to_value(report).unwrap(),
            json!({
                "section": "notes",
                "search": "",
                "activity": {
                    "count": 1,
                    "items": [{"id": "index", "title": "Indexing", "detail": "Updating index…"}]
                }
            })
        );
        for bad in [
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","activity":{"count":0,"items":[]}}"#,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","activity":{"count":1,"items":[{"id":"","title":"Indexing"}]}}"#,
            r#"rhizome-desktop:{"v":1,"section":"notes","search":"","activity":{"count":1,"items":[{"id":"index","title":"   "}]}}"#,
        ] {
            assert!(decode(bad, &page, Some(&origin)).is_none(), "{bad}");
        }
    }
}
