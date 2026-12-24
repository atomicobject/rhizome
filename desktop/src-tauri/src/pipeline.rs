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
    collections::BTreeMap,
    future::Future,
    path::Path,
    sync::Mutex,
    time::{Duration, SystemTime, UNIX_EPOCH},
};
use tauri::{AppHandle, Manager, Window};
use tokio::sync::RwLock;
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
    windows::capture_departure(&window, Some(&worktree));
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
pub fn follow(app: &AppHandle, window: &str, generation: u64, opened: &Opened) {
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
    if let Err(failure) = show(
        &progress,
        &worktree,
        opened.url.clone(),
        opened.pid,
        opened.build_id.as_deref(),
        true,
    ) {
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
    restart_with(app, id, worktree, force, !force).await
}

/// Restarts a worktree's runtime only while it is still running headless,
/// optionally forcing replacement even when the new executable differs from
/// the running process's recorded executable (e.g. switching to a custom rzm).
pub async fn restart_running(
    app: AppHandle,
    id: String,
    worktree: String,
    replace: bool,
) -> Result<(), Failure> {
    restart_with(app, id, worktree, replace, true).await
}

async fn restart_with(
    app: AppHandle,
    id: String,
    worktree: String,
    replace: bool,
    only_running: bool,
) -> Result<(), Failure> {
    // A build change seen before the user stopped this runtime must not start
    // it again, so an automatic restart replaces only a running runtime.
    let Some(opened) = open_runtime(&app, &id, &worktree, replace, only_running).await? else {
        return Ok(());
    };
    app.state::<Presence>().refresh();
    if !opened.spawned {
        return Ok(());
    }
    for (window, generation) in app.state::<Panes>().showing(&worktree) {
        follow(&app, &window, generation, &opened);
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
        let stopped = bridge::call(
            &desktop.directory,
            Request {
                operation: "stop",
                folder: Some(&worktree),
                ..Request::default()
            },
            bridge::TIMEOUT,
        )
        .await;
        if stopped.is_ok() {
            app.state::<WindowRuntimes>().forget(&worktree).await;
        }
        stopped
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

/// A runtime the companion verified, after opening it or checking its status.
#[derive(Debug, PartialEq)]
pub struct Opened {
    pub url: Url,
    pub pid: i64,
    pub build_id: Option<String>,
    pub run_id: Option<String>,
    pub spawned: bool,
    /// `headless` or `attached`.
    pub mode: String,
}

/// The headless run each worktree last opened, if it reported an ID.
pub type HeadlessWorktrees = BTreeMap<String, Option<String>>;

/// Includes worktrees opened in windows that have since closed.
pub struct WindowRuntimes(RwLock<Option<Mutex<HeadlessWorktrees>>>);

impl Default for WindowRuntimes {
    fn default() -> Self {
        Self(RwLock::new(Some(Mutex::default())))
    }
}

impl WindowRuntimes {
    async fn open(
        &self,
        worktree: &str,
        open: impl Future<Output = Result<Opened, Failure>>,
    ) -> Result<Option<Opened>, Failure> {
        let guard = self.0.read().await;
        let Some(worktrees) = guard.as_ref() else {
            return Ok(None);
        };
        let opened = open.await?;
        Self::record(&mut worktrees.lock().unwrap(), worktree, &opened);
        Ok(Some(opened))
    }

    fn record(worktrees: &mut HeadlessWorktrees, worktree: &str, opened: &Opened) {
        if opened.mode == "headless" {
            worktrees.insert(worktree.into(), opened.run_id.clone());
        } else {
            worktrees.remove(worktree);
        }
    }

    async fn forget(&self, worktree: &str) {
        if let Some(worktrees) = self.0.read().await.as_ref() {
            worktrees.lock().unwrap().remove(worktree);
        }
    }

    /// Waits for bridge opens already in flight and fences any new ones.
    #[cfg(any(target_os = "macos", target_os = "linux", test))]
    async fn close(&self) -> HeadlessWorktrees {
        self.0
            .write()
            .await
            .take()
            .map(|worktrees| worktrees.into_inner().unwrap())
            .unwrap_or_default()
    }
}

/// Saves each page before sleeping its pane, so supervised runtimes can be
/// stopped without the supervisor relaunching them.
#[cfg(any(target_os = "macos", target_os = "linux"))]
pub async fn release_windows(app: &AppHandle) -> HeadlessWorktrees {
    let worktrees = app.state::<WindowRuntimes>().close().await;
    windows::quit(app);
    for label in app.state::<Panes>().sleep_all() {
        if let Some(window) = app.get_window(&label) {
            windows::blank(&window);
            let _ = windows::sync_visibility(&window);
        }
    }
    worktrees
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
    if only_running && !running_headless(&desktop, worktree).await {
        return Ok(None);
    }
    let request = Request {
        folder: Some(worktree),
        executable: repository.executables.get(worktree).map(String::as_str),
        global_executable: library.global_executable.as_deref(),
        restart: replace,
        ..Request::default()
    };
    app.state::<WindowRuntimes>()
        .open(worktree, verified(&desktop, request))
        .await
}

/// Opens the runtime of a repository's task checkout for the tray host,
/// starting it when needed. The library need not list the repository; when
/// it does, the worktree's chosen executable applies.
#[cfg_attr(not(any(target_os = "macos", target_os = "linux")), allow(dead_code))]
pub async fn hold(app: &AppHandle, worktree: &str) -> Result<Opened, Failure> {
    let desktop = app.state::<Desktop>();
    let library = desktop.library().await?.1;
    let executable = (library.repositories.iter())
        .find_map(|repository| repository.executables.get(worktree))
        .map(String::as_str);
    let lock = desktop.worktree(worktree);
    let _serialized = lock.lock().await;
    verified(
        &desktop,
        Request {
            folder: Some(worktree),
            executable,
            global_executable: library.global_executable.as_deref(),
            ..Request::default()
        },
    )
    .await
}

async fn verified(desktop: &Desktop, request: Request<'_>) -> Result<Opened, Failure> {
    let opened = bridge::call(
        &desktop.directory,
        Request {
            operation: "open",
            ..request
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
        build_id: opened["buildId"]
            .as_str()
            .filter(|id| !id.is_empty())
            .map(str::to_owned),
        run_id: opened["runId"]
            .as_str()
            .filter(|id| !id.is_empty())
            .map(str::to_owned),
        spawned: opened["spawned"].as_bool().unwrap_or(false),
        mode: opened["mode"].as_str().unwrap_or_default().to_string(),
    })
}

/// A build watcher may replace a running headless runtime.
async fn running_headless(desktop: &Desktop, worktree: &str) -> bool {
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
    .is_ok_and(|status| {
        let runtime = &status["runtimes"][worktree];
        runtime["state"] == "running" && runtime["mode"] == "headless"
    })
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
    windows::capture_departure(window, None);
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
    let opened = progress
        .app
        .state::<WindowRuntimes>()
        .open(worktree, verified(&desktop, request))
        .await?;
    drop(_serialized);
    let Some(opened) = opened else {
        return Ok(false);
    };
    show(
        progress,
        worktree,
        opened.url,
        opened.pid,
        opened.build_id.as_deref(),
        opened.spawned,
    )
}

/// Shows a verified runtime. Returns whether this generation now displays it.
fn show(
    progress: &Progress,
    worktree: &str,
    url: Url,
    pid: i64,
    build_id: Option<&str>,
    restarted: bool,
) -> Result<bool, Failure> {
    let app = &progress.app;
    let Some(window) = app.get_window(&progress.window) else {
        return Ok(false);
    };
    let load = app
        .state::<Panes>()
        .with(&progress.window, |pane| {
            pane.expect(progress.generation, &url, pid, build_id, restarted)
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn closing_windows_waits_for_an_in_flight_open_and_keeps_only_headless_worktrees() {
        tauri::async_runtime::block_on(async {
            let runtimes = std::sync::Arc::new(WindowRuntimes::default());
            let opened = |mode: &str| Opened {
                url: Url::parse("http://127.0.0.1:1111/").unwrap(),
                pid: 1,
                build_id: None,
                run_id: Some("opened-run".into()),
                spawned: true,
                mode: mode.into(),
            };
            runtimes
                .open("/terminal", async { Ok(opened("attached")) })
                .await
                .unwrap();
            runtimes
                .open("/stopped", async { Ok(opened("headless")) })
                .await
                .unwrap();
            runtimes.forget("/stopped").await;
            let (started, opening) = tokio::sync::oneshot::channel();
            let (finish, finishing) = tokio::sync::oneshot::channel();
            let opening_runtimes = runtimes.clone();
            let open = tauri::async_runtime::spawn(async move {
                opening_runtimes
                    .open("/window", async {
                        started.send(()).unwrap();
                        finishing.await.unwrap();
                        Ok(opened("headless"))
                    })
                    .await
                    .unwrap();
            });
            opening.await.unwrap();
            let closing = runtimes.close();
            tokio::pin!(closing);
            std::future::poll_fn(|cx| {
                assert!(closing.as_mut().poll(cx).is_pending());
                std::task::Poll::Ready(())
            })
            .await;
            finish.send(()).unwrap();
            open.await.unwrap();
            assert_eq!(
                closing.await,
                BTreeMap::from([("/window".into(), Some("opened-run".into()))])
            );
            assert!(runtimes
                .open("/late", async { panic!("opened during quit") })
                .await
                .unwrap()
                .is_none());
        });
    }
}
