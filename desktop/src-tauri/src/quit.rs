//! Quitting on macOS and Linux (SPEC-0104 US8). Quit (⌘Q, Ctrl+Q) stashes the
//! window session, closes the windows, and keeps the tray host. Quit Rhizome
//! Completely asks whether to wait for or stop a running task, drains every
//! held runtime, stops the runtimes the app holds, and exits through the
//! normal terminate path. With "Keep running in the menu bar" (the system tray
//! on Linux) off, or no tray to run in, Quit quits completely.
use crate::{commands::Desktop, host, login, pipeline, state::Preferences, windows};
use serde_json::{json, Value};
use std::sync::atomic::{AtomicBool, Ordering};
use tauri::{
    menu::{MenuItem, Submenu},
    AppHandle, Manager, Wry,
};
use tauri_plugin_dialog::{
    DialogExt, MessageDialogButtons, MessageDialogKind, MessageDialogResult,
};

static WAITING: AtomicBool = AtomicBool::new(false);

/// Quit Completely is waiting for a run to finish.
pub fn waiting() -> bool {
    WAITING.load(Ordering::SeqCst)
}

fn preferences(app: &AppHandle) -> Preferences {
    Preferences::load(&app.state::<Desktop>().directory)
}

/// Changes a preference under the preferences lock and returns the result.
fn change(app: &AppHandle, f: impl FnOnce(&mut Preferences)) -> Result<Preferences, String> {
    let desktop = app.state::<Desktop>();
    let _saving = desktop.preferences.lock().unwrap();
    let mut saved = Preferences::load(&desktop.directory);
    f(&mut saved);
    saved.save(&desktop.directory)?;
    Ok(saved)
}

/// The last window closed: on macOS, Rhizome stays in the menu bar without a
/// Dock icon. Linux has no app icon to drop.
pub fn to_menu_bar(_app: &AppHandle) {
    #[cfg(target_os = "macos")]
    {
        let handle = _app.clone();
        let _ = _app.run_on_main_thread(move || {
            if handle.windows().is_empty() {
                let _ = handle.set_activation_policy(tauri::ActivationPolicy::Accessory);
            }
        });
    }
}

/// Whether Quit leaves Rhizome running in the tray.
fn keeps_running(app: &AppHandle) -> bool {
    crate::tray::available() && preferences(app).keep_in_menu_bar.0
}

const NOTICE: &str = if cfg!(target_os = "macos") {
    "Rhizome keeps running in the menu bar so scheduled tasks run on time, and your windows come back when you open it again. To stop it, choose Quit Rhizome Completely from the Rhizome menu or the menu bar icon."
} else {
    "Rhizome keeps running in the system tray so scheduled tasks run on time, and your windows come back when you open it again. To stop it, choose Quit Completely from the File menu or Quit Rhizome Completely from the system tray icon."
};

/// Quit. The first time, a notice explains that Rhizome keeps running.
pub fn quit(app: &AppHandle) {
    if !keeps_running(app) {
        return quit_completely(app);
    }
    let first = !preferences(app).menu_bar_notice_shown
        && change(app, |saved| saved.menu_bar_notice_shown = true).is_ok();
    if !first {
        return windows::stash(app);
    }
    let handle = app.clone();
    let mut dialog = app
        .dialog()
        .message(crate::dialog_message(NOTICE))
        .title("Rhizome is still running")
        .buttons(MessageDialogButtons::OkCustom("OK".into()));
    // A sheet on the window Quit came from, so Return dismisses it.
    if let Some(window) = windows::focused_window(app) {
        dialog = dialog.parent(&window);
    }
    dialog.show(move |_| windows::stash(&handle));
}

#[derive(Debug, PartialEq)]
enum Choice {
    Wait,
    Stop,
    Cancel,
}

/// Which quit question to ask.
#[derive(Clone, Copy, Debug, PartialEq)]
enum Question {
    /// Before draining: wait, stop, or keep Rhizome running.
    Quit,
    /// The drain found work the status had not shown; quitting has begun,
    /// so the only choice is wait or stop.
    Started,
    /// An earlier Quit Completely is waiting: stop now, or keep waiting.
    Waiting,
}

const WAIT: &str = "Wait";
const STOP: &str = "Stop Task";
const KEEP_WAITING: &str = "Keep Waiting";

/// Quit Rhizome Completely. The streamed status decides whether to ask
/// before draining; each runtime's drain answer then decides what to stop
/// or wait for, so a run that started since the last status, or one whose
/// stream dropped, is never left behind.
pub fn quit_completely(app: &AppHandle) {
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let asked = match waiting() {
            true => Question::Waiting,
            false => Question::Quit,
        };
        let running = app.state::<host::Host>().running();
        let mut choice = None;
        if !running.is_empty() {
            match ask(&app, &running, asked).await {
                Choice::Cancel => return,
                answer => choice = Some(answer),
            }
        }
        let first = !WAITING.swap(true, Ordering::SeqCst);
        crate::tray::refresh(&app);
        // No runtime joins the host while quitting, so the drain sees them all.
        host::freeze(&app).await;
        let busy = host::drain_all(&app).await;
        let started = host::Busy::describe(&busy);
        let stop = match choice {
            Some(answer) => answer == Choice::Stop,
            None if started.is_empty() => false,
            None => {
                let question = if first {
                    Question::Started
                } else {
                    Question::Waiting
                };
                match ask(&app, &started, question).await {
                    Choice::Cancel => return,
                    answer => answer == Choice::Stop,
                }
            }
        };
        if stop {
            host::stop_runs(&busy).await;
        }
        // A later Quit Completely only stops; the first one finishes.
        if !first {
            return;
        }
        if !stop {
            host::wait_idle(&busy).await;
        }
        let worktrees = pipeline::release_windows(&app).await;
        let failures = host::release_all(&app, worktrees).await;
        if let Some(message) = stop_problem(&failures) {
            eprintln!("{message}");
            let (dismissed, wait) = tokio::sync::oneshot::channel();
            let mut dialog = app
                .dialog()
                .message(crate::dialog_message(&message))
                .title("Quit Rhizome Completely")
                .kind(MessageDialogKind::Warning);
            if let Some(window) = windows::focused_window(&app) {
                dialog = dialog.parent(&window);
            }
            dialog.show(move |_| {
                let _ = dismissed.send(());
            });
            let _ = wait.await;
        }
        app.exit(0);
    });
}

fn stop_problem(failures: &[(String, String)]) -> Option<String> {
    if failures.is_empty() {
        return None;
    }
    let details = failures
        .iter()
        .map(|(worktree, error)| format!("{worktree}\n{error}"))
        .collect::<Vec<_>>()
        .join("\n\n");
    Some(format!(
        "Rhizome could not stop these worktree runtimes.\n\n{details}"
    ))
}

/// What the dialog says about the runs going on.
fn describe(running: &[(String, String)]) -> String {
    match running {
        [(repository, task)] => format!("{task} is running in {repository}."),
        runs => format!(
            "{} tasks are running: {}.",
            runs.len(),
            runs.iter()
                .map(|(repository, task)| format!("{task} in {repository}"))
                .collect::<Vec<_>>()
                .join(", ")
        ),
    }
}

fn question_buttons(question: Question, linux: bool) -> MessageDialogButtons {
    match question {
        Question::Quit => {
            MessageDialogButtons::YesNoCancelCustom(WAIT.into(), STOP.into(), "Cancel".into())
        }
        // On Linux GTK, dismissing a two-button dialog maps to the cancel
        // button's label, so keep Wait on Cancel and Stop on Ok. On macOS,
        // NSAlert makes the first button Return's default, so keep Wait first.
        Question::Started if linux => {
            MessageDialogButtons::OkCancelCustom(STOP.into(), WAIT.into())
        }
        Question::Started => MessageDialogButtons::OkCancelCustom(WAIT.into(), STOP.into()),
        Question::Waiting => MessageDialogButtons::OkCancelCustom(STOP.into(), KEEP_WAITING.into()),
    }
}

async fn ask(app: &AppHandle, running: &[(String, String)], question: Question) -> Choice {
    let (sent, chosen) = tokio::sync::oneshot::channel();
    let wait_or_stop = format!(
        "{} Wait for it to finish before quitting, or stop it now? A stopped run is recorded as stopped.",
        describe(running)
    );
    let message = match question {
        Question::Quit | Question::Started => wait_or_stop,
        Question::Waiting => format!(
            "{} Rhizome quits when it finishes. Stop it and quit now?",
            describe(running)
        ),
    };
    let mut dialog = app
        .dialog()
        .message(crate::dialog_message(&message))
        .title("Quit Rhizome Completely")
        .buttons(question_buttons(question, cfg!(target_os = "linux")));
    if let Some(window) = windows::focused_window(app) {
        dialog = dialog.parent(&window);
    }
    dialog.show_with_result(move |result| {
        let _ = sent.send(result);
    });
    choice_for(
        chosen.await.unwrap_or_default(),
        question,
        cfg!(target_os = "linux"),
    )
}

fn choice_for(result: MessageDialogResult, question: Question, linux: bool) -> Choice {
    match (result, question) {
        (MessageDialogResult::Custom(label), _) if label == WAIT => Choice::Wait,
        (MessageDialogResult::Custom(label), _) if label == STOP => Choice::Stop,
        (MessageDialogResult::Yes, Question::Quit) => Choice::Wait,
        (MessageDialogResult::No, Question::Quit)
        | (MessageDialogResult::Ok, Question::Waiting) => Choice::Stop,
        (MessageDialogResult::Ok, Question::Started) if linux => Choice::Stop,
        // Quitting has begun, so dismissing the question waits.
        (_, Question::Started) => Choice::Wait,
        _ => Choice::Cancel,
    }
}

/// The application menu's Quit Completely, last in the menu that holds it and
/// shown only while Quit keeps Rhizome running; otherwise Quit itself quits
/// completely.
struct QuitItems {
    menu: Submenu<Wry>,
    completely: MenuItem<Wry>,
}

pub fn manage_items(app: &AppHandle, menu: Submenu<Wry>, completely: MenuItem<Wry>) {
    app.manage(QuitItems { menu, completely });
    refresh_items(app);
}

fn refresh_items(app: &AppHandle) {
    let Some(items) = app.try_state::<QuitItems>() else {
        return;
    };
    let keep = keeps_running(app);
    let shown = (items.menu.items().unwrap_or_default().iter())
        .any(|item| item.id() == items.completely.id());
    if keep && !shown {
        let _ = items.menu.append(&items.completely);
    } else if !keep && shown {
        let _ = items.menu.remove(&items.completely);
    }
}

/// Keeps or drops Quit Completely in the application menu, and relabels the
/// tray's quit, after "Keep running in the menu bar" changes.
fn keep_changed(app: &AppHandle) {
    refresh_items(app);
    crate::tray::refresh(app);
}

fn settings_value(saved: &Preferences) -> Value {
    json!({
        "keepInMenuBar": saved.keep_in_menu_bar.0,
        "launchAtLogin": saved.launch_at_login,
    })
}

/// What Settings shows under Menu bar, or System tray on Linux.
pub fn settings(app: &AppHandle) -> Value {
    settings_value(&preferences(app))
}

/// Applies menu bar or system tray settings under the caller's preferences
/// lock, rolling back a login-item change if saving preferences fails.
fn apply_settings(
    directory: &std::path::Path,
    keep_in_menu_bar: Option<bool>,
    launch_at_login: Option<bool>,
    mut set_login: impl FnMut(bool) -> Result<(), String>,
) -> Result<(bool, Preferences), String> {
    let mut saved = Preferences::load(directory);
    let before_keep = saved.keep_in_menu_bar.0;
    let before_login = saved.launch_at_login;
    if let Some(enabled) = launch_at_login {
        set_login(enabled)?;
    }
    if let Some(keep) = keep_in_menu_bar {
        saved.keep_in_menu_bar.0 = keep;
    }
    if let Some(enabled) = launch_at_login {
        saved.launch_at_login = enabled;
    }
    if let Err(error) = saved.save(directory) {
        if let Some(enabled) = launch_at_login.filter(|&enabled| enabled != before_login) {
            let _ = set_login(!enabled);
        }
        return Err(error);
    }
    Ok((saved.keep_in_menu_bar.0 != before_keep, saved))
}

/// Saves a change from Settings under the preferences lock so the login item
/// and saved preference stay serialized and consistent.
pub fn set_settings(
    app: &AppHandle,
    keep_in_menu_bar: Option<bool>,
    launch_at_login: Option<bool>,
) -> Result<Value, String> {
    let desktop = app.state::<Desktop>();
    let (keep_toggled, saved) = {
        let _saving = desktop.preferences.lock().unwrap();
        let identifier = app.config().identifier.as_str();
        apply_settings(
            &desktop.directory,
            keep_in_menu_bar,
            launch_at_login,
            |enabled| login::set(identifier, enabled),
        )?
    };
    if keep_toggled {
        keep_changed(app);
    }
    Ok(settings_value(&saved))
}

/// Refreshes an enabled, owned Linux autostart entry at startup so moving the
/// AppImage keeps Launch at login working. Edited, symlinked, or live
/// other-installation entries are left untouched.
#[cfg(target_os = "linux")]
pub fn sync_login_at_startup(app: &AppHandle) {
    let desktop = app.state::<Desktop>();
    let _saving = desktop.preferences.lock().unwrap();
    if !Preferences::load(&desktop.directory).launch_at_login {
        return;
    }
    if let Err(error) = login::refresh_if_owned(&app.config().identifier) {
        eprintln!("Rhizome Desktop could not refresh the login item: {error}");
    }
}

/// Disables Launch at login when Linux desktop integration is removed. If
/// Launch at login was enabled, foreign or edited autostart files fail loudly
/// like the applications launcher; if it was never enabled, only an owned file
/// is removed and foreign files are left untouched.
#[cfg(target_os = "linux")]
pub fn remove_login_on_uninstall(app: &AppHandle) -> Result<(), String> {
    let desktop = app.state::<Desktop>();
    let _saving = desktop.preferences.lock().unwrap();
    let identifier = app.config().identifier.as_str();
    let saved = Preferences::load(&desktop.directory);
    if saved.launch_at_login {
        apply_settings(&desktop.directory, None, Some(false), |enabled| {
            login::set(identifier, enabled)
        })?;
        return Ok(());
    }
    login::remove_if_owned(identifier)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Mirrors `tauri-plugin-dialog`'s Linux mapping from raw GTK dialog
    /// responses (`Ok`, `Yes`, `No`, `Cancel`) to custom button labels.
    fn map_linux_result(
        raw: MessageDialogResult,
        buttons: MessageDialogButtons,
    ) -> MessageDialogResult {
        match (raw, buttons) {
            (MessageDialogResult::Ok, MessageDialogButtons::OkCustom(s)) => {
                MessageDialogResult::Custom(s)
            }
            (MessageDialogResult::Ok, MessageDialogButtons::OkCancelCustom(ok, _)) => {
                MessageDialogResult::Custom(ok)
            }
            (MessageDialogResult::Cancel, MessageDialogButtons::OkCancelCustom(_, cancel)) => {
                MessageDialogResult::Custom(cancel)
            }
            (MessageDialogResult::Yes, MessageDialogButtons::YesNoCancelCustom(yes, _, _)) => {
                MessageDialogResult::Custom(yes)
            }
            (MessageDialogResult::No, MessageDialogButtons::YesNoCancelCustom(_, no, _)) => {
                MessageDialogResult::Custom(no)
            }
            (
                MessageDialogResult::Cancel,
                MessageDialogButtons::YesNoCancelCustom(_, _, cancel),
            ) => MessageDialogResult::Custom(cancel),
            (other, _) => other,
        }
    }

    #[test]
    fn the_running_task_question_maps_each_answer() {
        let custom = |label: &str| MessageDialogResult::Custom(label.into());
        use Question::*;
        for linux in [false, true] {
            assert_eq!(choice_for(custom(WAIT), Quit, linux), Choice::Wait);
            assert_eq!(choice_for(custom(STOP), Quit, linux), Choice::Stop);
            assert_eq!(choice_for(custom("Cancel"), Quit, linux), Choice::Cancel);
            assert_eq!(
                choice_for(MessageDialogResult::Cancel, Quit, linux),
                Choice::Cancel
            );
            assert_eq!(
                choice_for(MessageDialogResult::Yes, Quit, linux),
                Choice::Wait
            );
            assert_eq!(
                choice_for(MessageDialogResult::No, Quit, linux),
                Choice::Stop
            );
            // A run the drain found after quitting began: wait or stop, never cancel.
            assert_eq!(choice_for(custom(STOP), Started, linux), Choice::Stop);
            assert_eq!(choice_for(custom(WAIT), Started, linux), Choice::Wait);
            assert_eq!(
                choice_for(MessageDialogResult::Cancel, Started, linux),
                Choice::Wait
            );
            // While already waiting, the question is only whether to stop.
            assert_eq!(choice_for(custom(STOP), Waiting, linux), Choice::Stop);
            assert_eq!(
                choice_for(MessageDialogResult::Ok, Waiting, linux),
                Choice::Stop
            );
            assert_eq!(
                choice_for(custom(KEEP_WAITING), Waiting, linux),
                Choice::Cancel
            );
        }

        // On macOS, the first button is Return's default, so Started keeps Wait first.
        assert!(matches!(
            question_buttons(Started, false),
            MessageDialogButtons::OkCancelCustom(ok, cancel) if ok == WAIT && cancel == STOP
        ));
        assert_eq!(
            choice_for(MessageDialogResult::Ok, Started, false),
            Choice::Wait
        );

        // On Linux GTK, dismissing a dialog produces Cancel, which Tauri maps
        // to the cancel button's label. Dismissing Started must wait, not stop.
        assert_eq!(
            choice_for(
                map_linux_result(MessageDialogResult::Cancel, question_buttons(Started, true)),
                Started,
                true,
            ),
            Choice::Wait
        );
        assert_eq!(
            choice_for(
                map_linux_result(MessageDialogResult::Ok, question_buttons(Started, true)),
                Started,
                true,
            ),
            Choice::Stop
        );
        assert_eq!(
            choice_for(
                map_linux_result(MessageDialogResult::Cancel, question_buttons(Quit, true)),
                Quit,
                true,
            ),
            Choice::Cancel
        );
        assert_eq!(
            choice_for(
                map_linux_result(MessageDialogResult::Cancel, question_buttons(Waiting, true)),
                Waiting,
                true,
            ),
            Choice::Cancel
        );
    }

    #[test]
    fn a_failed_preference_save_rolls_back_the_login_registration() {
        let dir = tempfile::tempdir().unwrap();
        let blocked = dir.path().join("not-a-directory");
        std::fs::write(&blocked, b"file").unwrap();
        let mut calls = vec![];
        let result = apply_settings(&blocked, None, Some(true), |enabled| {
            calls.push(enabled);
            Ok(())
        });
        assert!(result.is_err());
        assert_eq!(calls, vec![true, false]);

        // A successful save updates both login and preferences without rollback.
        let writable = tempfile::tempdir().unwrap();
        calls.clear();
        let (keep_toggled, saved) =
            apply_settings(writable.path(), Some(false), Some(true), |enabled| {
                calls.push(enabled);
                Ok(())
            })
            .unwrap();
        assert!(keep_toggled);
        assert!(!saved.keep_in_menu_bar.0);
        assert!(saved.launch_at_login);
        assert_eq!(calls, vec![true]);
    }

    #[test]
    fn stop_failures_name_each_worktree_and_its_error() {
        assert_eq!(stop_problem(&[]), None);
        let message = stop_problem(&[
            ("/work/notes".into(), "The process did not exit.".into()),
            ("/work/site".into(), "The companion did not respond.".into()),
        ])
        .unwrap();
        assert!(message.contains("/work/notes\nThe process did not exit."));
        assert!(message.contains("/work/site\nThe companion did not respond."));
    }

    #[test]
    fn the_question_names_each_running_task() {
        assert_eq!(
            describe(&[("notes".into(), "Daily digest".into())]),
            "Daily digest is running in notes."
        );
        assert_eq!(
            describe(&[
                ("notes".into(), "Daily digest".into()),
                ("site".into(), "Sync".into())
            ]),
            "2 tasks are running: Daily digest in notes, Sync in site."
        );
    }
}
