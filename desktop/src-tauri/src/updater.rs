//! Self-update from the GitHub release feed. The app checks at launch and every
//! day, downloads in the background, and installs only when the user restarts
//! it, from the shell's control, the menu, or `rzm update`, which launches the
//! app with `--install-update`. Rhizome Dev never updates itself.
use crate::{pane::Panes, windows};
use serde::Serialize;
use serde_json::json;
use std::{sync::Mutex, time::Duration};
use tauri::{AppHandle, Manager, Runtime};
use tauri_plugin_dialog::{DialogExt, MessageDialogButtons};
use tauri_plugin_updater::{Update, UpdaterBuilder, UpdaterExt};

#[cfg(target_os = "macos")]
#[path = "updater/macos.rs"]
mod macos;

const INTERVAL: Duration = Duration::from_secs(24 * 60 * 60);
const CHECK_TIMEOUT: Duration = Duration::from_secs(30);
const DOWNLOAD_TIMEOUT: Duration = Duration::from_secs(30 * 60);
const INSTALL_ARGUMENT: &str = "--install-update";
/// Set before handing off to the installer. The relaunched process
/// inherits it along with the original arguments, so a carried-over
/// `--install-update` is not mistaken for a new request.
const RESTARTED: &str = "RHIZOME_UPDATE_RESTARTED";

#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(tag = "state", rename_all = "kebab-case")]
pub enum Status {
    Disabled,
    Idle,
    Checking,
    Current { version: String },
    Downloading { version: String },
    Ready { version: String },
    Failed { message: String },
}

pub struct Updates {
    status: Mutex<Status>,
    ready: Mutex<Option<(Update, Vec<u8>)>>,
    running: tokio::sync::Mutex<()>,
}

impl Default for Updates {
    fn default() -> Self {
        Self {
            status: Mutex::new(Status::Idle),
            ready: Mutex::new(None),
            running: tokio::sync::Mutex::new(()),
        }
    }
}

impl Updates {
    pub fn status(&self) -> Status {
        self.status.lock().unwrap().clone()
    }
}

/// Rhizome Dev (the `.dev` identifier) and local builds (version 0.0.0) never
/// update; only a release build replaces itself.
pub fn enabled(identifier: &str, version: &str) -> bool {
    !identifier.ends_with(".dev") && version != "0.0.0"
}

pub fn enabled_for(app: &AppHandle) -> bool {
    enabled(
        &app.config().identifier,
        &app.package_info().version.to_string(),
    )
}

fn set<R: Runtime>(app: &AppHandle<R>, status: Status) {
    *app.state::<Updates>().status.lock().unwrap() = status.clone();
    app.state::<Panes>()
        .broadcast(&json!({"type": "update", "status": status}));
}

/// Starts the launch check and the daily schedule.
pub fn start(app: &AppHandle) {
    if !enabled_for(app) {
        set(app, Status::Disabled);
        return;
    }
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        loop {
            check(&app).await;
            tokio::time::sleep(INTERVAL).await;
        }
    });
}

/// Checks the feed and downloads a newer verified release, keeping it ready
/// for a restart. A failure leaves the app as it is.
pub async fn check(app: &AppHandle) -> Status {
    if !enabled_for(app) {
        return Status::Disabled;
    }
    check_with_timeouts(app, app.updater_builder(), CHECK_TIMEOUT, DOWNLOAD_TIMEOUT).await
}

async fn check_with_timeouts<R: Runtime>(
    app: &AppHandle<R>,
    builder: UpdaterBuilder,
    check_timeout: Duration,
    download_timeout: Duration,
) -> Status {
    let updates = app.state::<Updates>();
    let _running = updates.running.lock().await;
    set(app, Status::Checking);
    let status = match download(app, builder, check_timeout, download_timeout).await {
        Ok(status) => status,
        // A verified download stays installable when refreshing the feed or
        // fetching a newer release fails.
        Err(error) => match updates.ready.lock().unwrap().as_ref() {
            Some((ready, _)) => Status::Ready {
                version: ready.version.clone(),
            },
            None => Status::Failed {
                message: error.to_string(),
            },
        },
    };
    set(app, status.clone());
    status
}

/// Reads the feed every time, so a postponed download is replaced when a newer
/// release appears and dropped when the feed no longer offers it.
async fn download<R: Runtime>(
    app: &AppHandle<R>,
    builder: UpdaterBuilder,
    check_timeout: Duration,
    download_timeout: Duration,
) -> tauri_plugin_updater::Result<Status> {
    let Some(mut update) = builder
        .timeout(check_timeout)
        .configure_client(move |client| {
            client
                .connect_timeout(check_timeout)
                .read_timeout(check_timeout)
        })
        .build()?
        .check()
        .await?
    else {
        app.state::<Updates>().ready.lock().unwrap().take();
        return Ok(Status::Current {
            version: app.package_info().version.to_string(),
        });
    };
    let version = update.version.clone();
    let cached = app
        .state::<Updates>()
        .ready
        .lock()
        .unwrap()
        .as_ref()
        .map(|(ready, _)| ready.version.clone());
    if cached.as_deref() == Some(version.as_str()) {
        return Ok(Status::Ready { version });
    }
    set(
        app,
        Status::Downloading {
            version: version.clone(),
        },
    );
    // The plugin does not carry the builder's timeout into the download.
    update.timeout = Some(download_timeout);
    // Download verifies the signature against the embedded public key.
    let bytes = update.download(|_, _| {}, || {}).await?;
    *app.state::<Updates>().ready.lock().unwrap() = Some((update, bytes));
    Ok(Status::Ready { version })
}

/// Installs the downloaded release and relaunches, restoring the windows.
/// Restored windows and task hosts go through the new companion's normal
/// open, which checks any surviving runtime against the selected build.
pub fn install(app: &AppHandle) -> Result<(), String> {
    crate::installation::prepare_update()?;
    let ready = app.state::<Updates>().ready.lock().unwrap().take();
    let Some((update, bytes)) = ready else {
        return Err("No downloaded update is ready to install.".into());
    };
    app.state::<crate::credentials::Imports>().cancel(None);
    app.state::<crate::team::Team>().cancel(None);
    // Windows installation exits the process before this function returns.
    windows::quit(app);
    if let Err(error) =
        install_handoff(|| install_update(&update, &bytes, &app.config().identifier))
    {
        app.state::<windows::Sessions>().cancel_quit();
        let message = format!("Cannot install Rhizome {}: {error}", update.version);
        set(
            app,
            Status::Failed {
                message: message.clone(),
            },
        );
        return Err(message);
    }
    app.restart();
}

fn install_update(update: &Update, bytes: &[u8], identifier: &str) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        update.verify(bytes).map_err(|error| error.to_string())?;
        if macos::install(bytes, identifier, &update.version)? == macos::Outcome::Installed {
            return Ok(());
        }
    }
    #[cfg(not(target_os = "macos"))]
    let _ = identifier;
    update.install(bytes).map_err(|error| error.to_string())
}

fn install_handoff<E>(install: impl FnOnce() -> Result<(), E>) -> Result<(), E> {
    let previous = std::env::var_os(RESTARTED);
    std::env::set_var(RESTARTED, "1");
    let result = install();
    if result.is_err() {
        match previous {
            Some(value) => std::env::set_var(RESTARTED, value),
            None => std::env::remove_var(RESTARTED),
        }
    }
    result
}

fn requested(args: &[String], restarted: bool) -> bool {
    !restarted && args.iter().any(|arg| arg == INSTALL_ARGUMENT)
}

/// Reads and clears the restart marker; call once at launch.
pub fn take_restart_marker() -> bool {
    let restarted = std::env::var_os(RESTARTED).is_some();
    std::env::remove_var(RESTARTED);
    restarted
}

/// Handles `--install-update` from `rzm update`: an explicit request to update
/// now. Without a newer verified release it does nothing.
pub fn handle(app: &AppHandle, args: &[String], restarted: bool) -> bool {
    if !requested(args, restarted) {
        return false;
    }
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        if let Status::Ready { .. } = check(&app).await {
            let _ = install(&app);
        }
    });
    true
}

/// "Check for Updates…": checks now and reports the outcome in a dialog.
pub fn check_from_menu(app: &AppHandle) {
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let message = match check(&app).await {
            Status::Ready { version } => {
                let restart = app.clone();
                app.dialog()
                    .message(crate::dialog_message(&format!(
                        "Rhizome {version} is ready. Restart now to finish updating? Open repositories reopen after the restart."
                    )))
                    .title("Rhizome Updates")
                    .buttons(MessageDialogButtons::OkCancelCustom(
                        "Restart Now".into(),
                        "Later".into(),
                    ))
                    .show(move |confirmed| {
                        if confirmed {
                            let _ = install(&restart);
                        }
                    });
                return;
            }
            Status::Current { version } => format!("Rhizome {version} is up to date."),
            Status::Failed { message } => format!("Rhizome could not check for updates: {message}"),
            Status::Disabled => {
                "This development build does not update itself. Rhizome Dev is updated with make desktop-install-dev.".into()
            }
            Status::Idle | Status::Checking | Status::Downloading { .. } => return,
        };
        app.dialog()
            .message(crate::dialog_message(&message))
            .title("Rhizome Updates")
            .show(|_| {});
    });
}

#[cfg(test)]
#[path = "updater/tests.rs"]
mod tests;

#[cfg(test)]
#[path = "updater/handoff_tests.rs"]
mod handoff_tests;

#[cfg(test)]
mod status_tests {
    use super::*;

    #[test]
    fn only_release_builds_update() {
        assert!(enabled("com.atomicobject.rhizome", "0.51.0"));
        assert!(!enabled("com.atomicobject.rhizome.dev", "0.51.0"));
        assert!(!enabled("com.atomicobject.rhizome", "0.0.0"));
    }

    #[test]
    fn only_the_exact_argument_requests_an_install() {
        let args = |list: &[&str]| list.iter().map(|a| a.to_string()).collect::<Vec<_>>();
        assert!(requested(&args(&["Rhizome", "--install-update"]), false));
        assert!(!requested(&args(&["Rhizome", "--open", "/work"]), false));
        assert!(!requested(
            &args(&["Rhizome", "--install-update=now"]),
            false
        ));
        // The relaunch after an install keeps the argument but is not a request.
        assert!(!requested(&args(&["Rhizome", "--install-update"]), true));
    }

    #[test]
    fn status_serializes_for_the_shell() {
        assert_eq!(
            serde_json::to_value(Status::Ready {
                version: "0.51.0".into()
            })
            .unwrap(),
            json!({"state": "ready", "version": "0.51.0"})
        );
        assert_eq!(
            serde_json::to_value(Status::Disabled).unwrap(),
            json!({"state": "disabled"})
        );
    }
}
