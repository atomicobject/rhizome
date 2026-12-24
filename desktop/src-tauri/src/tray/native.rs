//! Draws the tray model as a macOS status item or a Linux StatusNotifierItem
//! and carries out its commands.
use super::{model, tomorrow, Entry, Model};
use crate::{commands::Desktop, host::Host, state::Preferences, windows};
use std::{
    sync::{
        atomic::{AtomicBool, Ordering},
        Mutex,
    },
    time::Duration,
};
use tauri::{
    image::Image,
    menu::{IsMenuItem, Menu, MenuItem, MenuItemKind, PredefinedMenuItem, Submenu},
    tray::TrayIconBuilder,
    AppHandle, Manager, Wry,
};
use tauri_plugin_dialog::DialogExt;

static AVAILABLE: AtomicBool = AtomicBool::new(false);
const REQUEST: Duration = Duration::from_secs(10);

/// The model the menu shows now. `drawing` serializes redraws; it is never
/// taken on the main thread, which builds the menu items.
struct Shown {
    model: Mutex<Model>,
    drawing: Mutex<()>,
}

/// The tray icon is up, so Rhizome can run without a window.
pub fn available() -> bool {
    AVAILABLE.load(Ordering::SeqCst)
}

/// The tray icon's id and image.
#[cfg(target_os = "macos")]
fn icon(_app: &AppHandle) -> (&'static str, &'static [u8]) {
    ("host", include_bytes!("../../icons/menu-bar-template.png"))
}

/// The PNG app icon for Linux tray and About dialog.
#[cfg(target_os = "linux")]
pub fn app_icon(app: &AppHandle) -> &'static [u8] {
    if app.config().identifier.ends_with(".dev") {
        include_bytes!("../../icons-dev/128x128.png")
    } else {
        include_bytes!("../../icons/128x128.png")
    }
}

/// Linux names the icon's file and D-Bus item after the id, so Rhizome and
/// Rhizome Dev need their own. It cannot recolor a template image for the
/// panel, so it shows the app icon.
#[cfg(target_os = "linux")]
fn icon(app: &AppHandle) -> (&'static str, &'static [u8]) {
    let id = if app.config().identifier.ends_with(".dev") {
        "rhizome-dev"
    } else {
        "rhizome"
    };
    (id, app_icon(app))
}

/// tray-icon panics when it can load neither of these libraries.
#[cfg(target_os = "linux")]
fn indicator_library() -> bool {
    [c"libayatana-appindicator3.so.1", c"libappindicator3.so.1"]
        .iter()
        .any(|name| {
            // SAFETY: the name is a C string, and the handle is closed once.
            unsafe {
                let library = libc::dlopen(name.as_ptr(), libc::RTLD_LAZY);
                if library.is_null() {
                    return false;
                }
                libc::dlclose(library);
            }
            true
        })
}

/// Puts up the tray icon. Returns false on a Linux desktop that cannot show
/// one, where Rhizome runs only while a window is open.
pub fn install(app: &AppHandle) -> tauri::Result<bool> {
    #[cfg(target_os = "linux")]
    if !indicator_library() {
        eprintln!("Rhizome Desktop has no system tray icon: install libayatana-appindicator3.");
        return Ok(false);
    }
    match build(app) {
        Ok(()) => {}
        Err(error) if cfg!(target_os = "linux") => {
            eprintln!("Rhizome Desktop has no system tray icon: {error}");
            return Ok(false);
        }
        Err(error) => return Err(error),
    }
    AVAILABLE.store(true, Ordering::SeqCst);
    Ok(true)
}

fn build(app: &AppHandle) -> tauri::Result<()> {
    let model = current(app);
    let (id, image) = icon(app);
    // Some Linux panels show no icon until it has a menu.
    TrayIconBuilder::with_id(id)
        .icon(Image::from_bytes(image)?)
        .icon_as_template(cfg!(target_os = "macos"))
        .tooltip(&app.package_info().name)
        .menu(&menu(app, &model)?)
        .show_menu_on_left_click(true)
        .on_menu_event(|app, event| dispatch(app, event.id().as_ref()))
        .build(app)?;
    app.manage(Shown {
        model: Mutex::new(model),
        drawing: Mutex::default(),
    });
    Ok(())
}

fn current(app: &AppHandle) -> Model {
    let host = app.state::<Host>();
    let keep = Preferences::load(&app.state::<Desktop>().directory)
        .keep_in_menu_bar
        .0;
    model(
        &host.views(),
        host.listing_problem().as_deref(),
        keep,
        crate::quit::waiting(),
        chrono::Local::now(),
    )
}

/// Redraws the menu when what it shows changed. An unchanged menu is left
/// alone, so a status update does not close it while it is open.
pub fn refresh(app: &AppHandle) {
    let (Some(tray), Some(shown)) = (app.tray_by_id(icon(app).0), app.try_state::<Shown>()) else {
        return;
    };
    let _drawing = shown.drawing.lock().unwrap();
    let next = current(app);
    if *shown.model.lock().unwrap() == next {
        return;
    }
    match menu(app, &next) {
        Ok(menu) => {
            let _ = tray.set_menu(Some(menu));
            let _ = tray.set_title(next.title.as_deref());
            *shown.model.lock().unwrap() = next;
        }
        Err(error) => eprintln!("Rhizome Desktop could not draw the tray menu: {error}"),
    }
}

fn menu(app: &AppHandle, model: &Model) -> tauri::Result<Menu<Wry>> {
    let items = items(app, &model.entries)?;
    let items: Vec<&dyn IsMenuItem<Wry>> =
        items.iter().map(|i| i as &dyn IsMenuItem<Wry>).collect();
    Menu::with_items(app, &items)
}

fn items(app: &AppHandle, entries: &[Entry]) -> tauri::Result<Vec<MenuItemKind<Wry>>> {
    let mut built = vec![];
    for entry in entries {
        built.push(match entry {
            Entry::Separator => MenuItemKind::Predefined(PredefinedMenuItem::separator(app)?),
            Entry::Text(text) => {
                MenuItemKind::MenuItem(MenuItem::new(app, text, false, None::<&str>)?)
            }
            Entry::Item { id, label } => {
                MenuItemKind::MenuItem(MenuItem::with_id(app, id, label, true, None::<&str>)?)
            }
            Entry::Submenu {
                label,
                items: children,
            } => {
                let children = items(app, children)?;
                let children: Vec<&dyn IsMenuItem<Wry>> =
                    children.iter().map(|c| c as &dyn IsMenuItem<Wry>).collect();
                MenuItemKind::Submenu(Submenu::with_items(app, label, true, &children)?)
            }
        });
    }
    Ok(built)
}

/// Brings Rhizome forward: the stashed windows, else an open or new window.
pub fn open(app: &AppHandle) {
    #[cfg(target_os = "macos")]
    let _ = app.show();
    windows::reopen(app);
}

fn dispatch(app: &AppHandle, id: &str) {
    let Some(action) = id.strip_prefix("tray:") else {
        return;
    };
    match action {
        "open" => open(app),
        "quit" => crate::quit::quit_completely(app),
        "resume" => each(app, "resume tasks", |api| async move {
            api.resume(REQUEST).await
        }),
        "pause-hour" => {
            let until = (chrono::Local::now() + chrono::Duration::hours(1)).to_rfc3339();
            each(app, "pause tasks", move |api| {
                let until = until.clone();
                async move { api.pause(&until, REQUEST).await }
            });
        }
        "pause-tomorrow" => {
            if let Some(until) = tomorrow(chrono::Local::now()) {
                each(app, "pause tasks", move |api| {
                    let until = until.clone();
                    async move { api.pause(&until, REQUEST).await }
                });
            }
        }
        run => {
            let index = run
                .strip_prefix("run:")
                .and_then(|n| n.parse::<usize>().ok());
            let chosen = index.and_then(|n| {
                app.state::<Shown>()
                    .model
                    .lock()
                    .unwrap()
                    .runs
                    .get(n)
                    .cloned()
            });
            let Some((key, task)) = chosen else {
                return;
            };
            let Some(api) = app.state::<Host>().api(&key) else {
                return;
            };
            let app = app.clone();
            tauri::async_runtime::spawn(async move {
                if let Err(message) = api.run_now(&task, REQUEST).await {
                    tell(&app, format!("Rhizome could not run {task}: {message}"));
                }
            });
        }
    }
}

/// Sends one request to every hosted runtime, reporting the first failure.
fn each<F, Fut>(app: &AppHandle, what: &'static str, request: F)
where
    F: Fn(crate::host::Api) -> Fut + Send + 'static,
    Fut: std::future::Future<Output = Result<(), String>> + Send,
{
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        for api in app.state::<Host>().apis() {
            if let Err(message) = request(api).await {
                tell(&app, format!("Rhizome could not {what}: {message}"));
                return;
            }
        }
    });
}

fn tell(app: &AppHandle, message: String) {
    app.dialog()
        .message(crate::quit::dialog_message(&message))
        .title("Rhizome")
        .show(|_| {});
}
