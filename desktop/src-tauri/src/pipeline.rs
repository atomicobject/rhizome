use crate::{
    bridge::{self, Failure, Request},
    commands::{self, discovery, Desktop},
    pane::{Load, Panes},
    presence::{self, Presence},
    security,
    state::Library,
    windows::{self, Sessions},
};
use serde_json::{json, Value};
use std::{
    path::Path,
    time::{Duration, SystemTime, UNIX_EPOCH},
};
use tauri::{AppHandle, Manager, Window};
use url::Url;

const LOAD_TIMEOUT: Duration = Duration::from_secs(60);
/// How long a loaded page may stay hidden waiting for its first report, as a
/// runtime too old to report never sends one.
const REPORT_WAIT: Duration = Duration::from_secs(3);

fn now() -> Duration {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
}

pub fn started() -> u64 {
    now().as_millis() as u64
}

struct Progress {
    app: AppHandle,
    window: String,
    generation: u64,
}

impl Progress {
    fn current(&self) -> bool {
        self.app
            .state::<Panes>()
            .with(&self.window, |pane| pane.current(self.generation))
            .unwrap_or(false)
    }

    fn step(&self, step: &str, detail: Value) {
        self.app.state::<Panes>().with(&self.window, |pane| {
            pane.report(self.generation, step, detail)
        });
    }

    fn fail(&self, failure: &Failure) {
        self.step(
            "error",
            json!({"code": failure.code, "message": failure.message}),
        );
    }

    /// Shows the generation's first step and hides the content until it loads.
    fn begin(&self) {
        if let Some(window) = self.app.get_window(&self.window) {
            let _ = windows::sync_visibility(&window);
        }
        presence::publish(&self.app);
        self.step("checking", json!({}));
    }

    /// Ends the open steps and refreshes presence right away. An open that
    /// displays nothing clears the content view.
    fn settle(&self, keep: bool) {
        let cleared = self
            .app
            .state::<Panes>()
            .with(&self.window, |pane| pane.settle(self.generation, keep))
            .unwrap_or(false);
        if cleared {
            if let Some(window) = self.app.get_window(&self.window) {
                windows::blank(&window);
                let _ = windows::sync_visibility(&window);
            }
        }
        presence::publish(&self.app);
        self.app.state::<Presence>().refresh();
    }
}

/// Starts opening a worktree in one window and returns its generation. The
/// shell numbers each selection when the user makes it, so a selection that
/// arrives after a newer one is discarded rather than replacing it.
pub async fn open(
    app: AppHandle,
    window: Window,
    id: String,
    worktree: String,
    skip_seed: bool,
    selection: u64,
) -> Result<Value, Failure> {
    if !Path::new(&worktree).is_absolute() {
        return Err("Choose a worktree using its absolute path."
            .to_string()
            .into());
    }
    let (generation, cleared) = app
        .state::<Panes>()
        .with(window.label(), |pane| {
            let selected = pane.select(selection, started(), &id, &worktree)?;
            app.state::<Sessions>().set_target(
                &app,
                window.label(),
                Some(id.clone()),
                Some(worktree.clone()),
            );
            Some(selected)
        })
        .ok_or("This window has closed.".to_string())?
        .ok_or_else(|| Failure {
            code: "superseded".into(),
            message: "A newer selection replaced this one.".into(),
        })?;
    if cleared {
        windows::blank(&window);
    }
    let progress = Progress {
        app: app.clone(),
        window: window.label().into(),
        generation,
    };
    progress.begin();
    let (library, snapshot) = match remember(&app, &id, &worktree).await {
        Ok(remembered) => remembered,
        Err(failure) => {
            progress.fail(&failure);
            progress.settle(false);
            return Err(failure);
        }
    };
    let result = json!({"generation": generation, "library": snapshot});
    tauri::async_runtime::spawn(drive(progress, library, id, worktree, skip_seed, false));
    Ok(result)
}

/// Marks a worktree opened: acknowledged, and its repository most recent.
/// Returns the saved library and the snapshot shells received.
async fn remember(app: &AppHandle, id: &str, worktree: &str) -> Result<(Library, Value), Failure> {
    let desktop = app.state::<Desktop>();
    let (_lock, mut library) = desktop.library().await?;
    let repository = library.repository_mut(id)?;
    repository.acknowledged.insert(worktree.into());
    repository.last_opened = Some(now().as_secs());
    let snapshot = commands::save(app, &desktop, &library)?;
    Ok((library, snapshot))
}

/// Reopens the worktree `generation` displayed after its runtime stopped,
/// unless a newer open or a deselection replaced it. Trust and settings are
/// unchanged, so this starts the same runtime the user last opened.
pub fn relaunch(app: &AppHandle, window: &str, generation: u64) {
    reopen(app, window, generation, Some("stopped"));
}

/// Reopens the worktree a window targets as the app's own generation. With a
/// `reason` the shell shows a reconnect and a failure keeps supervision so the
/// supervisor retries; without one the open looks like the user's own.
fn reopen(app: &AppHandle, window: &str, generation: u64, reason: Option<&'static str>) {
    let Some(Some((generation, id, worktree))) = app.state::<Panes>().with(window, |pane| {
        let generation = pane.resume(generation, started(), reason)?;
        let (id, worktree) = pane.target();
        Some((generation, id, worktree))
    }) else {
        return;
    };
    let progress = Progress {
        app: app.clone(),
        window: window.into(),
        generation,
    };
    progress.begin();
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let library = app
            .state::<Desktop>()
            .library()
            .await
            .map(|(_, library)| library);
        match library {
            Ok(library) => drive(progress, library, id, worktree, false, reason.is_some()).await,
            Err(failure) => {
                progress.fail(&failure);
                progress.settle(reason.is_some());
            }
        }
    });
}

/// Moves the worktree `generation` displayed to the verified address of its
/// replacement runtime, unless a newer open or a deselection replaced it.
pub fn follow(app: &AppHandle, window: &str, generation: u64, url: Url, pid: i64) {
    let panes = app.state::<Panes>();
    let Some(worktree) = panes.with(window, |pane| pane.target().1) else {
        return;
    };
    let handle = app.get_window(window);
    let page = handle
        .as_ref()
        .and_then(|handle| windows::live_page(handle, &worktree));
    let Some(Some(generation)) = panes.with(window, |pane| {
        let generation = pane.resume(generation, started(), Some("moved"))?;
        app.state::<Sessions>()
            .update_view_state(app, window, &worktree, page, None);
        Some(generation)
    }) else {
        return;
    };
    let progress = Progress {
        app: app.clone(),
        window: window.into(),
        generation,
    };
    if let Some(handle) = handle {
        let _ = windows::sync_visibility(&handle);
    }
    if let Err(failure) = show(&progress, &worktree, url, pid, true) {
        progress.fail(&failure);
    }
    progress.settle(true);
}

/// Restarts a worktree's runtime and reloads every window showing it. Without
/// `force`, the runtime is replaced only when its build no longer matches the
/// worktree's selected executable, as after a development build changes.
pub async fn restart(
    app: AppHandle,
    id: String,
    worktree: String,
    force: bool,
) -> Result<(), Failure> {
    // A build change seen before the user stopped this runtime must not start
    // it again, so an automatic restart replaces only a running runtime.
    let Some(opened) = open_runtime(&app, &id, &worktree, force, !force).await? else {
        return Ok(());
    };
    app.state::<Presence>().refresh();
    if !opened.spawned {
        return Ok(());
    }
    let (url, pid) = (opened.url, opened.pid);
    for (window, generation) in app.state::<Panes>().showing(&worktree) {
        follow(&app, &window, generation, url.clone(), pid);
    }
    Ok(())
}

/// Stops a worktree's runtime because the user asked. Every window showing it
/// sleeps first, leaving the page so its event stream ends, and none relaunches
/// it until the user opens the worktree again.
pub async fn stop(app: AppHandle, worktree: String) -> Result<(), Failure> {
    let slept = app.state::<Panes>().sleep(&worktree);
    for (window, _, cleared) in &slept {
        if let (true, Some(window)) = (*cleared, app.get_window(window)) {
            windows::blank(&window);
            let _ = windows::sync_visibility(&window);
        }
    }
    presence::publish(&app);
    let desktop = app.state::<Desktop>();
    let stopped = {
        let lock = desktop.worktree(&worktree);
        let _serialized = lock.lock().await;
        bridge::call(
            &desktop.directory,
            Request {
                operation: "stop",
                folder: Some(&worktree),
                ..Request::default()
            },
            bridge::TIMEOUT,
        )
        .await
    };
    app.state::<Presence>().refresh();
    if stopped.is_err() {
        // The runtime still runs, so the windows that slept show it again.
        for (window, generation, _) in slept {
            reopen(&app, &window, generation, None);
        }
    }
    stopped.map(|_| ())
}

/// A runtime the companion opened and verified.
pub struct Opened {
    pub url: Url,
    pub pid: i64,
    pub spawned: bool,
    /// `headless` or `attached`.
    pub mode: String,
}

/// Opens `worktree`'s runtime through the companion, starting it when needed,
/// or replacing it when `replace` is set. With `only_running`, a runtime that
/// is not running when the worktree's lock is taken is left alone (`None`).
pub async fn open_runtime(
    app: &AppHandle,
    id: &str,
    worktree: &str,
    replace: bool,
    only_running: bool,
) -> Result<Option<Opened>, Failure> {
    let desktop = app.state::<Desktop>();
    let library = desktop.library().await?.1;
    let repository = library.repository(id)?;
    let lock = desktop.worktree(worktree);
    let _serialized = lock.lock().await;
    if only_running && !running(&desktop, worktree).await {
        return Ok(None);
    }
    let executable = repository.executables.get(worktree).map(String::as_str);
    verified(&desktop, &library, executable, worktree, replace)
        .await
        .map(Some)
}

/// Opens the runtime of a repository's task checkout for the menu bar host,
/// starting it when needed. The library need not list the repository; when
/// it does, the worktree's chosen executable applies.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub async fn hold(app: &AppHandle, worktree: &str) -> Result<Opened, Failure> {
    let desktop = app.state::<Desktop>();
    let library = desktop.library().await?.1;
    let executable = (library.repositories.iter())
        .find_map(|repository| repository.executables.get(worktree))
        .map(String::as_str);
    let lock = desktop.worktree(worktree);
    let _serialized = lock.lock().await;
    verified(&desktop, &library, executable, worktree, false).await
}

async fn verified(
    desktop: &Desktop,
    library: &Library,
    executable: Option<&str>,
    worktree: &str,
    replace: bool,
) -> Result<Opened, Failure> {
    let opened = bridge::call(
        &desktop.directory,
        Request {
            operation: "open",
            folder: Some(worktree),
            executable,
            global_executable: library.global_executable.as_deref(),
            restart: replace,
            ..Request::default()
        },
        bridge::TIMEOUT,
    )
    .await?;
    let url = security::runtime_url(
        opened["url"]
            .as_str()
            .ok_or("Rhizome returned no workspace address.".to_string())?,
    )?;
    let pid = opened["pid"]
        .as_i64()
        .ok_or("Rhizome returned no runtime process.".to_string())?;
    Ok(Opened {
        url,
        pid,
        spawned: opened["spawned"].as_bool().unwrap_or(false),
        mode: opened["mode"].as_str().unwrap_or_default().to_string(),
    })
}

/// Whether the companion verifies `worktree`'s runtime as running right now.
async fn running(desktop: &Desktop, worktree: &str) -> bool {
    let folders = [worktree.to_string()];
    bridge::call(
        &desktop.directory,
        Request {
            operation: "status",
            folders: Some(&folders),
            ..Request::default()
        },
        bridge::TIMEOUT,
    )
    .await
    .is_ok_and(|status| status["runtimes"][worktree]["state"] == "running")
}

/// Clears the page of the worktree `generation` gave up on, unless a newer
/// open or a deselection replaced that generation and now owns the view.
pub fn abandon(app: &AppHandle, window: &str, generation: u64) {
    let cleared = app
        .state::<Panes>()
        .with(window, |pane| pane.abandon(generation))
        .unwrap_or(false);
    if let (true, Some(window)) = (cleared, app.get_window(window)) {
        windows::blank(&window);
        let _ = windows::sync_visibility(&window);
    }
}

/// Clears a window's worktree selection. The content view leaves the runtime's
/// page, so its event stream no longer keeps that runtime alive, and the app
/// stops supervising it.
pub fn deselect(app: &AppHandle, window: &Window, selection: u64) -> Result<(), Failure> {
    let cleared = app
        .state::<Panes>()
        .with(window.label(), |pane| {
            if !pane.deselect(selection) {
                return false;
            }
            app.state::<Sessions>().deselect(app, window.label());
            true
        })
        .unwrap_or(false);
    if cleared {
        windows::blank(window);
        windows::sync_visibility(window)?;
        presence::publish(app);
    }
    Ok(())
}

/// Runs the open steps for a generation that has begun. A failed reconnect
/// keeps supervision so the supervisor retries it.
async fn drive(
    progress: Progress,
    library: Library,
    id: String,
    worktree: String,
    skip_seed: bool,
    reconnecting: bool,
) {
    let keep = match run(&progress, &library, &id, &worktree, skip_seed).await {
        Ok(shown) => shown,
        Err(failure) => {
            progress.fail(&failure);
            reconnecting
        }
    };
    progress.settle(keep);
}

async fn run(
    progress: &Progress,
    library: &Library,
    id: &str,
    worktree: &str,
    skip_seed: bool,
) -> Result<bool, Failure> {
    let desktop = progress.app.state::<Desktop>();
    let repository = library.repository(id)?;
    let request = Request {
        folder: Some(worktree),
        executable: repository.executables.get(worktree).map(String::as_str),
        global_executable: library.global_executable.as_deref(),
        ..Request::default()
    };
    let lock = desktop.worktree(worktree);
    let _serialized = lock.lock().await;
    if !progress.current() {
        return Ok(false);
    }
    let found = discovery(
        &desktop
            .discover(&repository.root, repository.primary.as_deref())
            .await?,
    )?;
    let entry = found.worktrees.iter().find(|w| w.path == worktree).ok_or(
        "This worktree is no longer part of the repository. Choose another worktree.".to_string(),
    )?;
    if let Some(error) = &entry.error {
        return Err(error.clone().into());
    }
    if !progress.current() {
        return Ok(false);
    }
    if !entry.configured {
        progress.step("setup", json!({}));
        return Ok(false);
    }
    if entry.trust_required {
        progress.step("trust", json!({}));
        return Ok(false);
    }
    let primary_indexed = found
        .worktrees
        .iter()
        .any(|w| w.path == found.primary && w.has_database);
    if !skip_seed && !entry.has_database && found.primary != worktree && primary_indexed {
        progress.step("seeding", json!({"primary": found.primary}));
        let seeded = bridge::call(
            &desktop.directory,
            Request {
                operation: "seed",
                primary: Some(&found.primary),
                ..request
            },
            bridge::SEED_TIMEOUT,
        )
        .await;
        match seeded {
            Err(failure) if failure.code != "seed_unsupported" => {
                progress.step(
                    "seed-error",
                    json!({"code": failure.code, "message": failure.message}),
                );
                return Ok(false);
            }
            _ if !progress.current() => return Ok(false),
            _ => {}
        }
    }
    if !progress.current() {
        return Ok(false);
    }
    progress.step("starting", json!({}));
    let opened = bridge::call(
        &desktop.directory,
        Request {
            operation: "open",
            ..request
        },
        bridge::TIMEOUT,
    )
    .await?;
    drop(_serialized);
    let url = security::runtime_url(
        opened["url"]
            .as_str()
            .ok_or("Rhizome returned no workspace address.".to_string())?,
    )?;
    let pid = opened["pid"]
        .as_i64()
        .ok_or("Rhizome returned no runtime process.".to_string())?;
    show(
        progress,
        worktree,
        url,
        pid,
        opened["spawned"].as_bool().unwrap_or(false),
    )
}

/// Shows a verified runtime. Returns whether this generation now displays it.
fn show(
    progress: &Progress,
    worktree: &str,
    url: Url,
    pid: i64,
    restarted: bool,
) -> Result<bool, Failure> {
    let app = &progress.app;
    let Some(window) = app.get_window(&progress.window) else {
        return Ok(false);
    };
    let load = app
        .state::<Panes>()
        .with(&progress.window, |pane| {
            pane.expect(progress.generation, &url, pid, restarted)
        })
        .unwrap_or(Load::Stale);
    match load {
        Load::Stale => return Ok(false),
        Load::Ready => {
            windows::sync_visibility(&window)?;
            progress.step("ready", json!({}));
        }
        Load::Navigate => {
            progress.step("loading", json!({}));
            let saved = app.state::<Sessions>().get(&progress.window);
            let page = saved
                .page
                .as_deref()
                .filter(|_| saved.worktree.as_deref() == Some(worktree));
            let target = security::join_page(&url, page);
            window
                .get_webview(&windows::content_label(&progress.window))
                .ok_or("This window has no content view.".to_string())?
                .navigate(target)
                .map_err(|e| e.to_string())?;
            let (app, window, generation) =
                (app.clone(), progress.window.clone(), progress.generation);
            tauri::async_runtime::spawn(async move {
                tokio::time::sleep(LOAD_TIMEOUT).await;
                app.state::<Panes>().with(&window, |pane| {
                    if pane.timed_out(generation) {
                        pane.report(generation, "error", json!({
                            "code": "load_timeout",
                            "message": "The workspace did not finish loading within a minute. Rhizome may have stopped; try again.",
                        }));
                    }
                });
            });
        }
    }
    Ok(true)
}

/// Notes that the content view began loading a page, so its finish counts.
pub fn navigation_started(app: &AppHandle, window: &str, url: &Url) {
    app.state::<Panes>()
        .with(window, |pane| pane.navigation_started(url));
}

/// Shows the content once the runtime's page finishes its first load and
/// reports, or after REPORT_WAIT for a page that never reports.
pub fn loaded(app: &AppHandle, window: &str, url: &Url) {
    let panes = app.state::<Panes>();
    let Some(Some(generation)) = panes.with(window, |pane| pane.loaded(url)) else {
        return;
    };
    if !panes
        .with(window, |pane| pane.awaiting_report(generation))
        .unwrap_or(false)
    {
        return reveal(app, window, generation);
    }
    let (app, window) = (app.clone(), window.to_string());
    tauri::async_runtime::spawn(async move {
        tokio::time::sleep(REPORT_WAIT).await;
        let overdue = app
            .state::<Panes>()
            .with(&window, |pane| pane.report_overdue(generation))
            .unwrap_or(false);
        if overdue {
            reveal(&app, &window, generation);
        }
    });
}

/// Shows the loaded runtime page of `generation` and tells the shell it is ready.
pub fn reveal(app: &AppHandle, window: &str, generation: u64) {
    if let Some(handle) = app.get_window(window) {
        let _ = windows::sync_visibility(&handle);
    }
    app.state::<Panes>()
        .with(window, |pane| pane.report(generation, "ready", json!({})));
    presence::publish(app);
}
