use crate::{
    appearance,
    bridge::{self, Failure, Request},
    finder,
    menu::{self, MenuEntry},
    page,
    pane::Panes,
    pipeline,
    presence::Presence,
    security,
    setup::{ChangeInput, ScopeEdits, Secret, SettingsChoices, SetupChoices},
    state::{valid_id, Discovery, Library, Preferences},
    updater,
    windows::{self, Sessions},
    zoom,
};
use serde::Deserialize;
use serde_json::{json, Value};
use std::path::Path;
use tauri::{ipc::Channel, AppHandle, LogicalPosition, LogicalSize, Manager, Rect, State, Webview};
use tauri_plugin_opener::OpenerExt;
mod integration;
mod state;
pub use state::Desktop;

/// Saves the library and sends it to every window's shell, so a change made in
/// one window appears in all of them. Returns the snapshot the shells received.
pub fn save(app: &AppHandle, desktop: &Desktop, library: &Library) -> Result<Value, Failure> {
    let snapshot = desktop.store(library)?;
    announce(app, &snapshot);
    Ok(snapshot)
}

fn announce(app: &AppHandle, snapshot: &Value) {
    app.state::<Panes>()
        .broadcast(&json!({"type": "library", "library": snapshot}));
}

/// Merges library entries saved under another identity into the repositories
/// discovery resolved them to.
pub async fn adopt(app: &AppHandle, found: &[Discovery]) {
    let desktop = app.state::<Desktop>();
    let Ok((_lock, mut library)) = desktop.library().await else {
        return;
    };
    let mut changed = false;
    for found in found {
        changed |= library.adopt(found);
    }
    if changed && save(app, &desktop, &library).is_ok() {
        app.state::<Presence>().rediscover();
    }
}

pub fn discovery(value: &Value) -> Result<Discovery, Failure> {
    let found: Discovery = serde_json::from_value(value.clone())
        .map_err(|_| "Rhizome returned an invalid repository.".to_string())?;
    if !valid_id(&found.id) || !Path::new(&found.root).is_absolute() {
        return Err("Rhizome returned an invalid repository.".to_string().into());
    }
    Ok(found)
}

#[derive(Deserialize)]
#[serde(tag = "operation", rename_all = "kebab-case", deny_unknown_fields)]
pub enum Action {
    List,
    Discover {
        id: String,
    },
    Add {
        path: String,
    },
    Remove {
        id: String,
    },
    #[serde(rename_all = "camelCase")]
    SetPrimary {
        id: String,
        worktree: Option<String>,
    },
    SetExecutable {
        id: String,
        worktree: String,
        executable: Option<String>,
        #[serde(default)]
        bundled: bool,
    },
    SetLocalOverride {
        id: String,
        worktree: String,
        mode: String,
        executable: Option<String>,
    },
    SetGlobalExecutable {
        executable: Option<String>,
    },
    /// Returns this app's own bundled Rhizome path, independent of any global override.
    AppExecutable,
    GlobalStatus,
    CredentialStatus,
    CredentialImport {
        source: crate::credentials::Source,
    },
    CredentialCancel,
    ProviderPreferenceSet {
        provider: String,
        preference: String,
    },
    ProviderKeySet {
        provider: String,
        key: Secret,
    },
    ProviderKeyClear {
        provider: String,
    },
    ChatSettings {
        #[serde(default)]
        refresh: bool,
    },
    ChatSettingsSet {
        harness: String,
        enabled: bool,
    },
    /// Summarizes file decisions with the chat agent's small model.
    ChangeSummary {
        changes: Vec<ChangeInput>,
    },
    /// Opens a chat agent's install guide; the shell cannot open arbitrary URLs.
    OpenChatInstall {
        harness: String,
    },
    TeamStatus,
    TeamSignIn,
    TeamCancel,
    TeamSignOut,
    UpdateStatus,
    CheckForUpdates,
    RenderProfiling,
    Settings,
    SetSettings {
        theme: Option<appearance::Theme>,
        appearance: Option<appearance::Appearance>,
    },
    SetRenderProfiling {
        enabled: bool,
    },
    /// macOS and Linux: "Keep running in the menu bar" (the system tray on
    /// Linux) and "Launch at login". Null where there is no tray.
    MenuBarSettings,
    #[serde(rename_all = "camelCase")]
    #[cfg_attr(not(any(target_os = "macos", target_os = "linux")), allow(dead_code))]
    SetMenuBarSettings {
        keep_in_menu_bar: Option<bool>,
        launch_at_login: Option<bool>,
    },
    InstallUpdate,
    CliLinkStatus,
    CliLinkInstall,
    CliLinkRemove,
    DesktopIntegrationRemove,
    PinAdvance {
        id: String,
        worktree: String,
    },
    UpgradePlan {
        id: String,
        worktree: String,
    },
    DismissPinOffer {
        id: String,
        version: String,
    },
    Trust {
        id: String,
        worktree: String,
    },
    SetupReport {
        id: String,
        worktree: String,
        choices: Option<SetupChoices>,
    },
    Initialize {
        id: String,
        worktree: String,
        choices: SetupChoices,
        key: Option<Secret>,
    },
    SettingsReport {
        id: String,
        worktree: String,
        choices: Option<SettingsChoices>,
    },
    SettingsApply {
        id: String,
        worktree: String,
        choices: SettingsChoices,
    },
    Scope {
        id: String,
        worktree: String,
    },
    /// Reads a trusted worktree's notes in the app's own Rhizome; nothing is written.
    Preview {
        id: String,
        worktree: String,
    },
    ScopeEdit {
        id: String,
        worktree: String,
        edits: ScopeEdits,
    },
    /// `selection` numbers the user's choices in this window's shell.
    #[serde(rename_all = "camelCase")]
    Open {
        id: String,
        worktree: String,
        #[serde(default)]
        skip_seed: bool,
        selection: u64,
    },
    Deselect {
        selection: u64,
    },
    Restart {
        id: String,
        worktree: String,
    },
    Stop {
        worktree: String,
    },
    Reveal {
        worktree: String,
    },
    OpenInBrowser {
        id: String,
        worktree: String,
    },
    Browse {
        to: windows::Browse,
    },
    /// A toolbar control's command to the workspace page.
    Page(page::Command),
    #[serde(rename_all = "camelCase")]
    Session {
        repository: Option<String>,
        worktree: Option<String>,
    },
    Layout {
        x: f64,
        y: f64,
        width: f64,
        height: f64,
        covered: bool,
    },
    ApplicationMenu {
        x: f64,
        y: f64,
    },
    Menu {
        x: f64,
        y: f64,
        items: Vec<MenuEntry>,
    },
    /// From the shell: show the finder with this model, or hide it. A hide
    /// names the opening it closes, from the model's `opened` stamp.
    #[serde(rename_all = "camelCase")]
    Finder {
        model: Option<Value>,
        #[serde(default)]
        return_to_content: bool,
        #[serde(default)]
        opened: Option<f64>,
        #[serde(default)]
        to_shell: bool,
        /// Numbers each model the shell sends, so a late older one is dropped.
        #[serde(default)]
        revision: u64,
    },
    /// From the finder: the user's choice, naming the opening it was made in
    /// so a late one is dropped.
    FinderChoice {
        opened: f64,
        choice: finder::Choice,
    },
}

fn absolute_executable(value: &Option<String>) -> Result<(), String> {
    if let Some(path) = value {
        if !Path::new(path).is_absolute() || !Path::new(path).is_file() {
            return Err("Choose an existing Rhizome executable using its absolute path.".into());
        }
    }
    Ok(())
}

fn app_executable_path(sidecar: &Path) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    let sidecar = sidecar
        .canonicalize()
        .unwrap_or_else(|_| sidecar.to_path_buf());
    sidecar
        .to_str()
        .map(str::to_string)
        .ok_or_else(|| "Cannot represent the app's Rhizome executable path.".into())
}

fn absolute_worktree(path: &str) -> Result<(), String> {
    if !Path::new(path).is_absolute() {
        return Err("Choose a worktree using its absolute path.".into());
    }
    Ok(())
}

fn authorize(webview: &Webview) -> Result<(), Failure> {
    let location = webview.url().map_err(|e| e.to_string())?;
    if !security::shell_authorized(webview.label(), &location, cfg!(debug_assertions)) {
        return Err(Failure {
            code: "forbidden".into(),
            message: "Only the Rhizome desktop interface can manage Rhizome.".into(),
        });
    }
    Ok(())
}

/// Connects a window's shell to its progress, menu, and focus messages and
/// returns the layout and selection to restore.
#[tauri::command]
pub fn desktop_attach(
    app: AppHandle,
    webview: Webview,
    channel: Channel<Value>,
) -> Result<Value, Failure> {
    authorize(&webview)?;
    let window = webview.window();
    if webview.label() == finder::label(window.label()) {
        app.state::<Panes>()
            .with(window.label(), |pane| pane.attach_finder(channel));
        return Ok(Value::Null);
    }
    if let Some(presence) = app.state::<Presence>().published() {
        let _ = channel.send(presence);
    }
    app.state::<Panes>()
        .with(window.label(), |pane| pane.attach(channel));
    app.state::<Presence>().refresh();
    let mut session = app.state::<Sessions>().get(window.label());
    session.page = None;
    session.view_state.clear();
    Ok(json!(session))
}

#[tauri::command]
pub async fn desktop_request(
    app: AppHandle,
    webview: Webview,
    state: State<'_, Desktop>,
    action: Action,
) -> Result<Value, Failure> {
    authorize(&webview)?;
    let window = webview.window();
    match action {
        Action::List => {
            let (_lock, library) = state.library().await?;
            Ok(state.snapshot(&library))
        }
        Action::Discover { id } => {
            let repository = state.library().await?.1.repository(&id)?.clone();
            state
                .discover(&repository.root, repository.primary.as_deref())
                .await
        }
        Action::Add { path } => {
            let found = discovery(&state.discover(&path, None).await?)?;
            let (_lock, mut library) = state.library().await?;
            library.add(&found);
            let snapshot = save(&app, &state, &library)?;
            app.state::<Presence>().rediscover();
            Ok(json!({"library": snapshot, "id": found.id}))
        }
        Action::Remove { id } => {
            let (_lock, mut library) = state.library().await?;
            library.repositories.retain(|r| r.id != id);
            let snapshot = save(&app, &state, &library)?;
            app.state::<Presence>().rediscover();
            Ok(snapshot)
        }
        Action::SetPrimary { id, worktree } => {
            if let Some(path) = &worktree {
                absolute_worktree(path)?;
            }
            let (_lock, mut library) = state.library().await?;
            library.repository_mut(&id)?.primary = worktree;
            let snapshot = save(&app, &state, &library)?;
            app.state::<Presence>().rediscover();
            Ok(snapshot)
        }
        Action::SetExecutable {
            id,
            worktree,
            executable,
            bundled,
        } => {
            absolute_worktree(&worktree)?;
            absolute_executable(&executable)?;
            let (_lock, mut library) = state.library().await?;
            library.bundled_executables_tracked = true;
            let repository = library.repository_mut(&id)?;
            match executable {
                Some(_) if bundled => {
                    let current = app_executable_path(&bridge::sidecar()?)?;
                    repository.bundled_executables.insert(worktree.clone());
                    repository.executables.insert(worktree, current);
                }
                Some(executable) => {
                    repository.bundled_executables.remove(&worktree);
                    repository.executables.insert(worktree, executable);
                }
                None => {
                    repository.bundled_executables.remove(&worktree);
                    repository.executables.remove(&worktree);
                }
            }
            let snapshot = save(&app, &state, &library)?;
            app.state::<Presence>().refresh();
            Ok(snapshot)
        }
        Action::SetLocalOverride {
            id,
            worktree,
            mode,
            executable,
        } => {
            absolute_worktree(&worktree)?;
            if mode == "executable" {
                absolute_executable(&executable)?;
            }
            let override_req = bridge::LocalOverrideRequest { mode, executable };
            let result = worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "local-override-set",
                    r#override: Some(&override_req),
                    ..Request::default()
                },
            )
            .await?;
            // Clear any legacy library entry for this worktree so it never shadows the shared store.
            {
                let (_lock, mut library) = state.library().await?;
                if let Ok(repository) = library.repository_mut(&id) {
                    let removed_exe = repository.executables.remove(&worktree).is_some();
                    let removed_bundled = repository.bundled_executables.remove(&worktree);
                    if removed_exe || removed_bundled {
                        let _ = save(&app, &state, &library);
                    }
                }
            }
            app.state::<Presence>().rediscover();
            Ok(result)
        }
        Action::SetGlobalExecutable { executable } => {
            absolute_executable(&executable)?;
            let (_lock, mut library) = state.library().await?;
            library.global_executable = executable;
            let snapshot = save(&app, &state, &library)?;
            app.state::<Presence>().refresh();
            Ok(snapshot)
        }
        Action::AppExecutable => Ok(json!(app_executable_path(&bridge::sidecar()?)?)),
        Action::CredentialStatus => {
            bridge::call(
                &state.directory,
                Request {
                    operation: "credential-status",
                    ..Request::default()
                },
                bridge::TIMEOUT,
            )
            .await
        }
        Action::CredentialImport { source } => {
            let result = app
                .state::<crate::credentials::Imports>()
                .import(&state.directory, &source, window.label(), &state.global)
                .await;
            // Cancellation may race an already committed save. Every window
            // must refresh after either outcome.
            app.state::<Panes>()
                .broadcast(&json!({"type": "provider-access-changed"}));
            app.state::<Presence>().rediscover();
            result
        }
        Action::CredentialCancel => {
            app.state::<crate::credentials::Imports>()
                .cancel(Some(window.label()));
            Ok(Value::Null)
        }
        Action::ProviderPreferenceSet {
            provider,
            preference,
        } => {
            let result = crate::credentials::update(
                &state.directory,
                Request {
                    operation: "provider-preference-set",
                    provider: Some(&provider),
                    preference: Some(&preference),
                    ..Request::default()
                },
                &state.global,
            )
            .await;
            app.state::<Panes>()
                .broadcast(&json!({"type": "provider-access-changed"}));
            app.state::<Presence>().rediscover();
            result
        }
        Action::ProviderKeySet { provider, key } => {
            let result = crate::credentials::update(
                &state.directory,
                Request {
                    operation: "provider-key-set",
                    provider: Some(&provider),
                    key: Some(&key),
                    ..Request::default()
                },
                &state.global,
            )
            .await;
            app.state::<Panes>()
                .broadcast(&json!({"type": "provider-access-changed"}));
            app.state::<Presence>().rediscover();
            result
        }
        Action::ProviderKeyClear { provider } => {
            let result = crate::credentials::update(
                &state.directory,
                Request {
                    operation: "provider-key-clear",
                    provider: Some(&provider),
                    ..Request::default()
                },
                &state.global,
            )
            .await;
            app.state::<Panes>()
                .broadcast(&json!({"type": "provider-access-changed"}));
            app.state::<Presence>().rediscover();
            result
        }
        Action::ChatSettings { refresh } => {
            let report = bridge::call(
                &state.directory,
                Request {
                    operation: "chat-settings",
                    ..Request::default()
                },
                bridge::TIMEOUT,
            )
            .await?;
            if refresh {
                page::broadcast_setting(&app, page::Command::AgentRecheck {});
            }
            Ok(report)
        }
        Action::ChangeSummary { changes } => {
            bridge::call(
                &state.directory,
                Request {
                    operation: "change-summary",
                    changes: Some(&changes),
                    ..Request::default()
                },
                bridge::TIMEOUT,
            )
            .await
        }
        Action::ChatSettingsSet { harness, enabled } => {
            let result = crate::credentials::update(
                &state.directory,
                Request {
                    operation: "chat-settings-set",
                    harness: Some(&harness),
                    enabled: Some(enabled),
                    ..Request::default()
                },
                &state.global,
            )
            .await;
            if result.is_ok() {
                crate::page::agent_settings_changed(&app);
            }
            result
        }
        Action::OpenChatInstall { harness } => {
            let url = match harness.as_str() {
                "claude" => "https://docs.anthropic.com/en/docs/claude-code/setup",
                "codex" => "https://github.com/openai/codex",
                "antigravity" => "https://antigravity.google/docs/getting-started?tab=cli",
                _ => {
                    return Err("Choose Claude Code, Codex, or Antigravity."
                        .to_string()
                        .into())
                }
            };
            app.opener()
                .open_url(url, None::<&str>)
                .map_err(|e| e.to_string())?;
            Ok(Value::Null)
        }
        Action::TeamStatus => crate::team::status(&state.directory).await,
        Action::TeamSignIn => {
            let label = window.label().to_string();
            let progress = |mut message: Value| {
                message["type"] = "team".into();
                app.state::<Panes>().with(&label, |pane| pane.send(message));
            };
            let result = app
                .state::<crate::team::Team>()
                .sign_in(&state.directory, window.label(), &progress)
                .await;
            app.state::<Panes>()
                .broadcast(&json!({"type": "team-changed"}));
            result
        }
        Action::TeamCancel => {
            app.state::<crate::team::Team>()
                .cancel(Some(window.label()));
            Ok(Value::Null)
        }
        Action::TeamSignOut => {
            let result = crate::team::sign_out(&state.directory).await;
            app.state::<Panes>()
                .broadcast(&json!({"type": "team-changed"}));
            result
        }
        Action::GlobalStatus => {
            let global = state.library().await?.1.global_executable;
            bridge::call(
                &state.directory,
                Request {
                    operation: "global-status",
                    global_executable: global.as_deref(),
                    ..Request::default()
                },
                bridge::TIMEOUT,
            )
            .await
        }
        Action::UpdateStatus => Ok(json!(app.state::<updater::Updates>().status())),
        Action::RenderProfiling => Ok(json!(page::profiling_for(&app))),
        Action::Settings => Ok(json!(appearance::current(&state))),
        Action::SetSettings {
            theme,
            appearance: chosen,
        } => Ok(json!(appearance::update(&app, theme, chosen)?)),
        Action::SetRenderProfiling { enabled } => {
            {
                let _saving = state.preferences.lock().unwrap();
                let mut saved = Preferences::load(&state.directory);
                saved.render_profiling = enabled;
                saved.save(&state.directory)?;
            }
            Ok(json!(page::profiling_for(&app)))
        }
        #[cfg(any(target_os = "macos", target_os = "linux"))]
        Action::MenuBarSettings if crate::tray::available() => Ok(crate::quit::settings(&app)),
        Action::MenuBarSettings => Ok(Value::Null),
        #[cfg(any(target_os = "macos", target_os = "linux"))]
        Action::SetMenuBarSettings {
            keep_in_menu_bar,
            launch_at_login,
        } if crate::tray::available() => Ok(crate::quit::set_settings(
            &app,
            keep_in_menu_bar,
            launch_at_login,
        )?),
        Action::SetMenuBarSettings { .. } => Err(if cfg!(target_os = "linux") {
            "System tray settings are unavailable because no compatible system tray library was found."
        } else {
            "Menu bar settings are available only on macOS and Linux."
        }
        .to_string()
        .into()),
        Action::CheckForUpdates => Ok(json!(updater::check(&app).await)),
        Action::InstallUpdate => {
            updater::install(&app)?;
            Ok(Value::Null)
        }
        Action::CliLinkStatus => integration::run(&state, integration::Action::Status).await,
        Action::CliLinkInstall => integration::run(&state, integration::Action::Install).await,
        Action::CliLinkRemove => integration::run(&state, integration::Action::RemoveCli).await,
        Action::DesktopIntegrationRemove => {
            let removed = integration::run(&state, integration::Action::RemoveDesktop).await?;
            // The login entry starts the app this just removed.
            #[cfg(target_os = "linux")]
            crate::quit::remove_login_on_uninstall(&app)?;
            Ok(removed)
        }
        Action::PinAdvance { id, worktree } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "pin-advance",
                    ..Request::default()
                },
            )
            .await
        }
        Action::UpgradePlan { id, worktree } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "upgrade-plan",
                    ..Request::default()
                },
            )
            .await
        }
        Action::DismissPinOffer { id, version } => {
            let (_lock, mut library) = state.library().await?;
            library.repository_mut(&id)?.pin_offer_dismissed = Some(version);
            save(&app, &state, &library)
        }
        Action::Trust { id, worktree } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "trust",
                    ..Request::default()
                },
            )
            .await
        }
        Action::SetupReport {
            id,
            worktree,
            choices,
        } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "setup-report",
                    setup: choices.as_ref(),
                    ..Request::default()
                },
            )
            .await
        }
        Action::Initialize {
            id,
            worktree,
            choices,
            key,
        } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "initialize",
                    setup: Some(&choices),
                    key: key.as_ref(),
                    ..Request::default()
                },
            )
            .await
        }
        Action::SettingsReport {
            id,
            worktree,
            choices,
        } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "settings-report",
                    settings: choices.as_ref(),
                    ..Request::default()
                },
            )
            .await
        }
        Action::SettingsApply {
            id,
            worktree,
            choices,
        } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "settings-apply",
                    settings: Some(&choices),
                    ..Request::default()
                },
            )
            .await
        }
        Action::Scope { id, worktree } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "scope",
                    ..Request::default()
                },
            )
            .await
        }
        Action::Preview { id, worktree } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "preview",
                    ..Request::default()
                },
            )
            .await
        }
        Action::ScopeEdit {
            id,
            worktree,
            edits,
        } => {
            worktree_action(
                &state,
                &id,
                &worktree,
                Request {
                    operation: "scope-edit",
                    edits: Some(&edits),
                    ..Request::default()
                },
            )
            .await
        }
        Action::Open {
            id,
            worktree,
            skip_seed,
            selection,
        } => pipeline::open(app, window, id, worktree, skip_seed, selection).await,
        Action::Deselect { selection } => {
            pipeline::deselect(&app, &window, selection)?;
            Ok(Value::Null)
        }
        Action::Restart { id, worktree } => {
            absolute_worktree(&worktree)?;
            pipeline::restart(app, id, worktree, true).await?;
            Ok(Value::Null)
        }
        Action::Stop { worktree } => {
            absolute_worktree(&worktree)?;
            pipeline::stop(app, worktree).await?;
            Ok(Value::Null)
        }
        Action::Reveal { worktree } => {
            absolute_worktree(&worktree)?;
            app.opener()
                .reveal_item_in_dir(&worktree)
                .map_err(|e| e.to_string())?;
            Ok(Value::Null)
        }
        Action::OpenInBrowser { id, worktree } => {
            absolute_worktree(&worktree)?;
            // The page this window shows, else the runtime's home page, started
            // first when it is not running.
            let url = match windows::worktree_page_url(&window, &worktree) {
                Some(url) => url,
                None => {
                    pipeline::open_runtime(&app, &id, &worktree, false, false)
                        .await?
                        .ok_or("Rhizome did not start for this worktree.".to_string())?
                        .url
                }
            };
            app.state::<Presence>().refresh();
            app.opener()
                .open_url(url.as_str(), None::<&str>)
                .map_err(|e| e.to_string())?;
            Ok(Value::Null)
        }
        Action::Browse { to } => {
            windows::browse(&window, to)?;
            Ok(Value::Null)
        }
        Action::Page(page::Command::Sidebar { collapsed }) => {
            let toggles = app
                .state::<Panes>()
                .with(window.label(), page::toggles_sidebar)
                .unwrap_or(false);
            if toggles {
                page::set_sidebar(&app, collapsed)?;
            }
            Ok(Value::Null)
        }
        Action::Page(command) => {
            windows::page_command(&window, &command);
            Ok(Value::Null)
        }
        Action::Session {
            repository,
            worktree,
        } => {
            windows::capture_departure(&window, worktree.as_deref());
            app.state::<Sessions>()
                .set_target(&app, window.label(), repository, worktree);
            Ok(Value::Null)
        }
        Action::Layout {
            x,
            y,
            width,
            height,
            covered,
        } => {
            let zoom = zoom::factor(&app);
            let bounds = Rect {
                position: LogicalPosition::new(x * zoom, y * zoom).into(),
                size: LogicalSize::new((width * zoom).max(1.0), (height * zoom).max(1.0)).into(),
            };
            windows::layout(&window, bounds, covered)?;
            Ok(Value::Null)
        }
        Action::ApplicationMenu { x, y } => {
            let menu = app
                .menu()
                .ok_or_else(|| "Application menu is unavailable.".to_string())?;
            let zoom = zoom::factor(&app);
            window
                .popup_menu_at(&menu, LogicalPosition::new(x * zoom, y * zoom))
                .map_err(|e| e.to_string())?;
            Ok(Value::Null)
        }
        Action::Menu { x, y, items } => {
            let zoom = zoom::factor(&app);
            menu::popup(&window, x * zoom, y * zoom, &items)?;
            Ok(Value::Null)
        }
        Action::Finder {
            model,
            return_to_content,
            opened,
            to_shell,
            revision,
        } => {
            match model {
                Some(model) => finder::show(&window, model, revision, return_to_content)?,
                None => finder::hide(&window, opened, to_shell),
            }
            Ok(Value::Null)
        }
        Action::FinderChoice { opened, choice } => {
            finder::choose(&app, &window, Some(opened), choice);
            Ok(Value::Null)
        }
    }
}

/// Trust, setup, settings, scope, and preview act only on a current worktree of a saved
/// repository, so the shell cannot name an arbitrary folder.
async fn worktree_action(
    state: &Desktop,
    id: &str,
    worktree: &str,
    request: Request<'_>,
) -> Result<Value, Failure> {
    // Setup can save provider keys, so it shares the import's user-config lock.
    let _global = if request.operation == "initialize" {
        Some(state.global.lock().await)
    } else {
        None
    };
    let lock = state.worktree(worktree);
    let _serialized = lock.lock().await;
    let library = state.library().await?.1;
    let repository = library.repository(id)?;
    let found = discovery(
        &state
            .discover(&repository.root, repository.primary.as_deref())
            .await?,
    )?;
    if !found.worktrees.iter().any(|w| w.path == worktree) {
        return Err("This worktree is no longer part of the repository."
            .to_string()
            .into());
    }
    bridge::call(
        &state.directory,
        Request {
            folder: Some(worktree),
            executable: repository.executables.get(worktree).map(String::as_str),
            global_executable: library.global_executable.as_deref(),
            ..request
        },
        bridge::TIMEOUT,
    )
    .await
}

#[cfg(test)]
mod tests;
