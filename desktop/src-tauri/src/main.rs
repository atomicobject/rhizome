#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]
mod appearance;
mod bridge;
mod commands;
mod credentials;
mod finder;
mod host;
mod inbox;
mod installation;
#[cfg(target_os = "linux")]
mod linux_webviews;
#[cfg(any(target_os = "macos", target_os = "linux"))]
mod login;
mod menu;
mod page;
mod pane;
mod pipeline;
mod presence;
mod process;
#[cfg(any(target_os = "macos", target_os = "linux"))]
mod quit;
mod security;
mod sessions;
mod setup;
mod state;
mod tasks;
mod team;
mod terminal;
#[cfg(all(test, unix))]
mod test_support;
mod tray;
mod updater;
mod windows;
mod zoom;
use tauri::Manager;

fn main() {
    startup_stage("main");
    let context = tauri::generate_context!();
    startup_stage("context ready");
    let arguments = std::env::args_os().skip(1).collect::<Vec<_>>();
    let integration = if installation::install::requested(&arguments) {
        Some(installation::install::run(
            &context.config().identifier,
            &context.package_info().version.to_string(),
            &arguments,
        ))
    } else if installation::uninstall::requested(&arguments) {
        Some(installation::uninstall::run(
            &context.config().identifier,
            &arguments,
        ))
    } else {
        None
    };
    if let Some(result) = integration {
        if let Err(message) = result {
            eprintln!("Cannot change Rhizome desktop integration: {message}");
            std::process::exit(1);
        }
        return;
    }
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, args, _| {
            // A login launch while Rhizome already runs changes nothing.
            #[cfg(any(target_os = "macos", target_os = "linux"))]
            if login::requested(&args) {
                return;
            }
            if !terminal::handle(app, &args) && !updater::handle(app, &args, false) {
                windows::reopen(app);
            }
        }))
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .invoke_handler(tauri::generate_handler![
            commands::desktop_request,
            commands::desktop_attach
        ])
        .setup(|app| {
            startup_stage("setup started");
            installation::prepare(app.handle())?;
            startup_stage("installation prepared");
            let directory = state::data_directory(app.path().app_data_dir()?)?;
            std::fs::create_dir_all(&directory)?;
            let session = state::Session::load(&directory);
            app.manage(commands::Desktop::new(directory.clone()));
            app.manage(windows::Sessions::new(directory));
            app.manage(pane::Panes::default());
            app.manage(pipeline::WindowRuntimes::default());
            app.manage(presence::Presence::default());
            app.manage(terminal::Focus::default());
            app.manage(updater::Updates::default());
            app.manage(credentials::Imports::default());
            app.manage(team::Team::default());
            app.manage(inbox::Inbox::default());
            inbox::listen(app.handle());
            #[cfg(target_os = "linux")]
            {
                // Sets GTK's application name so the tray StatusNotifierItem
                // Title and native dialogs show "Rhizome" instead of the binary name.
                gtk::glib::set_application_name(&app.package_info().name);
                appearance::watch_omarchy(app.handle());
            }
            #[cfg(any(target_os = "macos", target_os = "linux"))]
            let tray_ready = {
                app.manage(host::Host::default());
                // Before the menu and windows, which depend on having a tray.
                tray::install(app.handle())?
            };
            #[cfg(not(any(target_os = "macos", target_os = "linux")))]
            let tray_ready = false;
            menu::install_menu(app.handle())?;
            let settings = appearance::current(&app.state::<commands::Desktop>());
            app.handle().set_theme(settings.native());
            let args = std::env::args().collect::<Vec<_>>();
            let restarted = updater::take_restart_marker();
            startup_stage("restoring windows");
            windows::restore(app.handle(), session, launch(&args, restarted, tray_ready))?;
            startup_stage("windows restored");
            terminal::handle(app.handle(), &args);
            updater::handle(app.handle(), &args, restarted);
            updater::start(app.handle());
            presence::start(app.handle().clone());
            #[cfg(any(target_os = "macos", target_os = "linux"))]
            if tray_ready {
                #[cfg(target_os = "linux")]
                quit::sync_login_at_startup(app.handle());
                host::start(app.handle().clone());
                // A launch that opened no window lives in the tray.
                quit::to_menu_bar(app.handle());
            }
            Ok(())
        })
        .build(context)
        .expect("Cannot launch Rhizome Desktop");
    startup_stage("app ready");
    app.run(|app, event| match event {
        #[cfg(target_os = "macos")]
        tauri::RunEvent::Reopen { .. } => windows::reopen(app),
        tauri::RunEvent::ExitRequested { code, api, .. }
            if keeps_running(code, tray::available()) =>
        {
            // The last window closed: Rhizome stays available from the tray.
            // Every other exit request proceeds.
            api.prevent_exit();
            #[cfg(any(target_os = "macos", target_os = "linux"))]
            quit::to_menu_bar(app);
        }
        // Quitting does not close windows one by one, so the session keeps them.
        tauri::RunEvent::ExitRequested { .. } => quitting(app),
        // The native terminate path: logout, restart, shutdown, Dock Quit, an
        // updater restart, and the end of every quit. It cannot be
        // prevented and never asks; scheduled task hosting stops here.
        tauri::RunEvent::Exit => {
            quitting(app);
            host::terminate(app);
        }
        _ => {}
    });
}

fn quitting(app: &tauri::AppHandle) {
    app.state::<credentials::Imports>().cancel(None);
    app.state::<team::Team>().cancel(None);
    windows::quit(app);
}

/// Only closing the last window, while a tray icon can bring Rhizome back,
/// leaves the app running; an exit the app or the OS requested is never
/// prevented (SPEC-0104 US7).
fn keeps_running(code: Option<i32>, tray_available: bool) -> bool {
    cfg!(any(target_os = "macos", target_os = "linux")) && tray_available && code.is_none()
}

/// After an updater restart, the windows that were open come back even when
/// the original process was launched with `--login` (`AppHandle::restart`
/// forwards the original arguments). Otherwise a login launch opens no window.
/// Without a tray icon, every launch opens windows, since nothing else could.
#[cfg_attr(
    not(any(target_os = "macos", target_os = "linux")),
    allow(unused_variables)
)]
fn launch(args: &[String], restarted: bool, tray_ready: bool) -> windows::Launch {
    if !tray_ready {
        return windows::Launch::Open;
    }
    if restarted {
        return windows::Launch::Restarted;
    }
    #[cfg(any(target_os = "macos", target_os = "linux"))]
    if login::requested(args) {
        return windows::Launch::Login;
    }
    windows::Launch::Open
}

/// `rfd` 0.16 passes GTK message-dialog text as a printf format string.
pub(crate) fn dialog_message(text: &str) -> String {
    if cfg!(target_os = "linux") {
        escape_gtk_format(text)
    } else {
        text.to_string()
    }
}

fn escape_gtk_format(text: &str) -> String {
    text.replace('%', "%%")
}

fn startup_stage(stage: &str) {
    if std::env::var_os("RHIZOME_DESKTOP_STARTUP_TRACE").is_none() {
        return;
    }
    static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    let elapsed = START.get_or_init(std::time::Instant::now).elapsed();
    eprintln!("Rhizome startup +{}ms: {stage}", elapsed.as_millis());
}

#[cfg(test)]
mod tests {
    #[test]
    fn only_the_last_window_closing_beside_a_tray_keeps_the_app_running() {
        assert_eq!(
            super::keeps_running(None, true),
            cfg!(any(target_os = "macos", target_os = "linux"))
        );
        assert!(!super::keeps_running(None, false));
        // app.exit, app.restart (the updater), and Quit Completely.
        for code in [0, 1, i32::MAX] {
            assert!(!super::keeps_running(Some(code), true));
        }
    }

    #[cfg(any(target_os = "macos", target_os = "linux"))]
    #[test]
    fn a_launch_stays_windowless_only_beside_a_tray() {
        use crate::windows::Launch;
        let plain = ["app".to_string()];
        let login = ["app".to_string(), "--login".to_string()];
        for (args, restarted, tray, expected) in [
            (&plain[..], false, true, Launch::Open),
            (&plain[..], true, true, Launch::Restarted),
            (&login[..], false, true, Launch::Login),
            (&login[..], true, true, Launch::Restarted),
            (&login[..], false, false, Launch::Open),
            (&login[..], true, false, Launch::Open),
            (&plain[..], true, false, Launch::Open),
        ] {
            assert_eq!(super::launch(args, restarted, tray), expected);
        }
    }

    #[test]
    fn gtk_dialog_messages_escape_percent_signs() {
        assert_eq!(
            super::escape_gtk_format("100% done in /tmp/%s/%n"),
            "100%% done in /tmp/%%s/%%n"
        );
        let sample = "task 50% failed: %s";
        if cfg!(target_os = "linux") {
            assert_eq!(super::dialog_message(sample), "task 50%% failed: %%s");
        } else {
            assert_eq!(super::dialog_message(sample), sample);
        }
    }
}
