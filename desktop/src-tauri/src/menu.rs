//! The application menu bar and the shell's native popup menus.
use crate::{
    appearance,
    commands::Desktop,
    finder, page,
    pane::Panes,
    state::{Preferences, WindowSession},
    windows::{
        browse, content_label, create_from_event, focused_window, page_command, shell_label,
        visible_page_url, Browse, Sessions,
    },
    zoom::{self, Step},
};
use serde::Deserialize;
use serde_json::json;
use tauri::{
    menu::{
        CheckMenuItem, IsMenuItem, Menu, MenuItem, MenuItemKind, PredefinedMenuItem, Submenu,
        HELP_SUBMENU_ID,
    },
    AppHandle, LogicalPosition, Manager, Window, Wry,
};
use tauri_plugin_clipboard_manager::ClipboardExt;
use tauri_plugin_dialog::DialogExt;
use tauri_plugin_opener::OpenerExt;

#[cfg(any(windows, test))]
#[path = "windows_keyboard.rs"]
mod windows_keyboard;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum TabTarget {
    Index(usize),
    Last,
}

#[cfg(target_os = "macos")]
const SECTION_SHORTCUTS: [(&str, &str, &str, page::Section); 6] = [
    ("section-notes", "Notes", "Alt+Cmd+1", page::Section::Notes),
    (
        "section-ontology",
        "Ontology",
        "Alt+Cmd+2",
        page::Section::Ontology,
    ),
    (
        "section-explorer",
        "Explorer",
        "Alt+Cmd+3",
        page::Section::Explorer,
    ),
    ("section-agent", "Agent", "Alt+Cmd+4", page::Section::Agent),
    ("section-tasks", "Tasks", "Alt+Cmd+5", page::Section::Tasks),
    (
        "section-graphql",
        "GraphQL",
        "Alt+Cmd+6",
        page::Section::Graphql,
    ),
];

// Ctrl+Alt is AltGr on many Windows layouts, so Windows uses Ctrl+Shift;
// its WebView2 key handling matches the digit key, not the shifted symbol.
#[cfg(not(any(target_os = "macos", target_os = "linux")))]
const SECTION_SHORTCUTS: [(&str, &str, &str, page::Section); 6] = [
    (
        "section-notes",
        "Notes",
        "Ctrl+Shift+1",
        page::Section::Notes,
    ),
    (
        "section-ontology",
        "Ontology",
        "Ctrl+Shift+2",
        page::Section::Ontology,
    ),
    (
        "section-explorer",
        "Explorer",
        "Ctrl+Shift+3",
        page::Section::Explorer,
    ),
    (
        "section-agent",
        "Agent",
        "Ctrl+Shift+4",
        page::Section::Agent,
    ),
    (
        "section-tasks",
        "Tasks",
        "Ctrl+Shift+5",
        page::Section::Tasks,
    ),
    (
        "section-graphql",
        "GraphQL",
        "Ctrl+Shift+6",
        page::Section::Graphql,
    ),
];

// GTK matches the shifted keyval (`!`), so Ctrl+Shift+1 never reaches a
// `1` accelerator; Linux uses Ctrl+Alt.
#[cfg(target_os = "linux")]
const SECTION_SHORTCUTS: [(&str, &str, &str, page::Section); 6] = [
    ("section-notes", "Notes", "Ctrl+Alt+1", page::Section::Notes),
    (
        "section-ontology",
        "Ontology",
        "Ctrl+Alt+2",
        page::Section::Ontology,
    ),
    (
        "section-explorer",
        "Explorer",
        "Ctrl+Alt+3",
        page::Section::Explorer,
    ),
    ("section-agent", "Agent", "Ctrl+Alt+4", page::Section::Agent),
    ("section-tasks", "Tasks", "Ctrl+Alt+5", page::Section::Tasks),
    (
        "section-graphql",
        "GraphQL",
        "Ctrl+Alt+6",
        page::Section::Graphql,
    ),
];

const TAB_SHORTCUTS: [(&str, &str, &str, TabTarget); 9] = [
    ("tab-1", "Tab 1", "CmdOrCtrl+1", TabTarget::Index(0)),
    ("tab-2", "Tab 2", "CmdOrCtrl+2", TabTarget::Index(1)),
    ("tab-3", "Tab 3", "CmdOrCtrl+3", TabTarget::Index(2)),
    ("tab-4", "Tab 4", "CmdOrCtrl+4", TabTarget::Index(3)),
    ("tab-5", "Tab 5", "CmdOrCtrl+5", TabTarget::Index(4)),
    ("tab-6", "Tab 6", "CmdOrCtrl+6", TabTarget::Index(5)),
    ("tab-7", "Tab 7", "CmdOrCtrl+7", TabTarget::Index(6)),
    ("tab-8", "Tab 8", "CmdOrCtrl+8", TabTarget::Index(7)),
    ("tab-last", "Last Tab", "CmdOrCtrl+9", TabTarget::Last),
];

const SHORTCUTS: &[(&str, &str)] = &[
    ("settings", "CmdOrCtrl+,"),
    ("new-window", "CmdOrCtrl+N"),
    ("close-tab", "CmdOrCtrl+W"),
    ("close-window", "CmdOrCtrl+Shift+W"),
    ("copy-url", "CmdOrCtrl+Shift+C"),
    ("search", "CmdOrCtrl+K"),
    ("repositories", "CmdOrCtrl+O"),
    ("worktrees", "CmdOrCtrl+Shift+O"),
    ("find", "CmdOrCtrl+P"),
    ("reload", "CmdOrCtrl+R"),
    ("zoom-in", "CmdOrCtrl+="),
    ("zoom-out", "CmdOrCtrl+-"),
    ("zoom-reset", "CmdOrCtrl+0"),
    ("sidebar", SIDEBAR_SHORTCUT),
    ("chat", "Alt+CmdOrCtrl+B"),
    ("fullscreen", "F11"),
    (SECTION_SHORTCUTS[0].0, SECTION_SHORTCUTS[0].2),
    (SECTION_SHORTCUTS[1].0, SECTION_SHORTCUTS[1].2),
    (SECTION_SHORTCUTS[2].0, SECTION_SHORTCUTS[2].2),
    (SECTION_SHORTCUTS[3].0, SECTION_SHORTCUTS[3].2),
    (SECTION_SHORTCUTS[4].0, SECTION_SHORTCUTS[4].2),
    (SECTION_SHORTCUTS[5].0, SECTION_SHORTCUTS[5].2),
    (TAB_SHORTCUTS[0].0, TAB_SHORTCUTS[0].2),
    (TAB_SHORTCUTS[1].0, TAB_SHORTCUTS[1].2),
    (TAB_SHORTCUTS[2].0, TAB_SHORTCUTS[2].2),
    (TAB_SHORTCUTS[3].0, TAB_SHORTCUTS[3].2),
    (TAB_SHORTCUTS[4].0, TAB_SHORTCUTS[4].2),
    (TAB_SHORTCUTS[5].0, TAB_SHORTCUTS[5].2),
    (TAB_SHORTCUTS[6].0, TAB_SHORTCUTS[6].2),
    (TAB_SHORTCUTS[7].0, TAB_SHORTCUTS[7].2),
    (TAB_SHORTCUTS[8].0, TAB_SHORTCUTS[8].2),
];

fn section_for_id(id: &str) -> Option<page::Section> {
    SECTION_SHORTCUTS
        .iter()
        .find(|(name, _, _, _)| *name == id)
        .map(|(_, _, _, section)| *section)
}

fn tab_for_id(id: &str) -> Option<TabTarget> {
    TAB_SHORTCUTS
        .iter()
        .find(|(name, _, _, _)| *name == id)
        .map(|(_, _, _, target)| *target)
}

struct ShortcutItems(Vec<MenuItem<Wry>>);

fn shortcut_enabled(app: &AppHandle, id: &str) -> bool {
    app.state::<ShortcutItems>()
        .0
        .iter()
        .find(|item| item.id().as_ref() == id)
        .is_some_and(|item| item.is_enabled().unwrap_or(false))
}

pub fn install_shortcuts(_view: &tauri::Webview) -> tauri::Result<()> {
    #[cfg(windows)]
    windows_keyboard::install(_view)?;
    Ok(())
}

/// A native popup entry. The shell supplies its own item identifiers, which
/// return to that shell when chosen. Native menus draw above the content view.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct MenuEntry {
    #[serde(default)]
    id: String,
    #[serde(default)]
    label: String,
    #[serde(default)]
    accelerator: Option<String>,
    #[serde(default)]
    checked: Option<bool>,
    #[serde(default)]
    disabled: bool,
    #[serde(default)]
    separator: bool,
    #[serde(default)]
    items: Vec<MenuEntry>,
}

fn menu_items(
    app: &AppHandle,
    window: &str,
    entries: &[MenuEntry],
) -> tauri::Result<Vec<MenuItemKind<Wry>>> {
    let mut items = vec![];
    for entry in entries {
        let id = format!("popup:{window}:{}", entry.id);
        items.push(if entry.separator {
            MenuItemKind::Predefined(PredefinedMenuItem::separator(app)?)
        } else if !entry.items.is_empty() {
            let children = menu_items(app, window, &entry.items)?;
            let children: Vec<&dyn IsMenuItem<Wry>> =
                children.iter().map(|c| c as &dyn IsMenuItem<Wry>).collect();
            MenuItemKind::Submenu(Submenu::with_items(
                app,
                &entry.label,
                !entry.disabled,
                &children,
            )?)
        } else if let Some(checked) = entry.checked {
            MenuItemKind::Check(CheckMenuItem::with_id(
                app,
                id,
                &entry.label,
                !entry.disabled,
                checked,
                entry.accelerator.as_deref(),
            )?)
        } else {
            MenuItemKind::MenuItem(MenuItem::with_id(
                app,
                id,
                &entry.label,
                !entry.disabled,
                entry.accelerator.as_deref(),
            )?)
        });
    }
    Ok(items)
}

pub fn popup(window: &Window, x: f64, y: f64, entries: &[MenuEntry]) -> Result<(), String> {
    let app = window.app_handle();
    let items = menu_items(app, window.label(), entries).map_err(|e| e.to_string())?;
    let items: Vec<&dyn IsMenuItem<Wry>> =
        items.iter().map(|i| i as &dyn IsMenuItem<Wry>).collect();
    let menu = Menu::with_items(app, &items).map_err(|e| e.to_string())?;
    window
        .popup_menu_at(&menu, LogicalPosition::new(x, y))
        .map_err(|e| e.to_string())
}

/// Asks the web UI to close its active note tab; the Home tab stays open.
fn close_active_tab(window: &Window) {
    if visible_page_url(window).is_none() {
        return;
    }
    if let Some(content) = window.get_webview(&content_label(window.label())) {
        let _ = content.eval("window.dispatchEvent(new CustomEvent('rhizome:close-tab'))");
    }
}

fn select_tab_script(target: TabTarget) -> String {
    let index = match target {
        TabTarget::Index(i) => i.to_string(),
        TabTarget::Last => "\"last\"".to_string(),
    };
    format!(
        "window.dispatchEvent(new CustomEvent('rhizome:select-tab', {{ detail: {{ index: {index} }} }}))"
    )
}

/// Asks the Notes workspace to activate the given 0-based tab or the last tab.
fn select_tab(window: &Window, target: TabTarget) {
    if visible_page_url(window).is_none() {
        return;
    }
    if let Some(content) = window.get_webview(&content_label(window.label())) {
        let _ = content.eval(select_tab_script(target));
    }
}

/// Focuses the toolbar's search field, or the page's own field when the page
/// shows its own header and the toolbar has none.
fn focus_search(window: &Window) {
    let reported = window
        .app_handle()
        .state::<Panes>()
        .with(window.label(), |pane| pane.reported)
        .unwrap_or(false);
    if !reported {
        if let (Some(_), Some(content)) = (
            visible_page_url(window),
            window.get_webview(&content_label(window.label())),
        ) {
            let _ = content.set_focus();
            let _ = content.eval(page::LEGACY_SEARCH);
        }
        return;
    }
    // The search field is in the shell, which may not hold focus.
    if let Some(shell) = window.get_webview(&shell_label(window.label())) {
        let _ = shell.set_focus();
    }
    window
        .app_handle()
        .state::<Panes>()
        .with(window.label(), |pane| {
            pane.send(json!({"type": "command", "command": "focus-search"}))
        });
}

/// Closes the window's repository or worktree finder, if open, before an
/// action on the window behind it; the shell hears that it closed.
fn dismiss_finder(window: &Window) {
    let app = window.app_handle();
    let open = app
        .state::<Panes>()
        .with(window.label(), |pane| pane.finder_open)
        .unwrap_or(false);
    if open {
        finder::choose(app, window, None, finder::Choice::Close);
    }
}

/// Give the page focus so the dialog receives keystrokes even when the
/// menu was opened from the shell.
fn open_page_dialog(window: &Window, command: page::Command) {
    dismiss_finder(window);
    if visible_page_url(window).is_none() {
        return;
    }
    if let Some(content) = window.get_webview(&content_label(window.label())) {
        let _ = content.set_focus();
    }
    page_command(window, &command);
}

fn copy_page_url(window: &Window) -> Result<(), String> {
    let url = visible_page_url(window).ok_or("No Rhizome page is open in this window.")?;
    window
        .app_handle()
        .clipboard()
        .write_text(url.as_str())
        .map_err(|e| format!("Cannot copy the address: {e}"))
}

const SIDEBAR_SHORTCUT: &str = "CmdOrCtrl+B";
/// ⌥⌘Q: no system shortcut, and Quit Rhizome keeps ⌘Q.
#[cfg(any(target_os = "macos", test))]
const QUIT_COMPLETELY: &str = "Alt+CmdOrCtrl+Q";

fn sidebar_label(collapsed: bool) -> &'static str {
    if collapsed {
        "Show Sidebar"
    } else {
        "Hide Sidebar"
    }
}

struct SidebarItem(MenuItem<Wry>);
struct ChatItem(MenuItem<Wry>);
struct WorkspaceItems(Vec<MenuItem<Wry>>);
struct TabItems(Vec<MenuItem<Wry>>);

/// Refreshes the panel controls for the focused window's reported capabilities.
pub fn refresh_panels(app: &AppHandle) {
    let Some(item) = app.try_state::<SidebarItem>() else {
        return;
    };
    let collapsed = Preferences::load(&app.state::<Desktop>().directory).sidebar_collapsed;
    let enabled = focused_window(app)
        .and_then(|window| {
            app.state::<Panes>()
                .with(window.label(), page::toggles_sidebar)
        })
        .unwrap_or(false);
    let _ = item.0.set_text(sidebar_label(collapsed));
    let _ = item.0.set_enabled(enabled);
    if let Some(item) = app.try_state::<ChatItem>() {
        let enabled = focused_window(app)
            .and_then(|window| {
                app.state::<Panes>()
                    .with(window.label(), page::toggles_pane)
            })
            .unwrap_or(false);
        let _ = item.0.set_enabled(enabled);
    }
    if let Some(items) = app.try_state::<WorkspaceItems>() {
        let enabled = focused_window(app)
            .and_then(|window| {
                app.state::<Panes>()
                    .with(window.label(), page::workspace_ready)
            })
            .unwrap_or(false);
        for item in &items.0 {
            let _ = item.set_enabled(enabled);
        }
    }
    if let Some(items) = app.try_state::<TabItems>() {
        let enabled = focused_window(app)
            .and_then(|window| {
                app.state::<Panes>()
                    .with(window.label(), page::selects_note_tab)
            })
            .unwrap_or(false);
        for item in &items.0 {
            let _ = item.set_enabled(enabled);
        }
    }
}

/// macOS matches the typed character, so ⌘+ (⇧⌘=, or the number pad's plus)
/// needs its own item beside ⌘=.
const ZOOM_IN_PLUS: &str = "zoom-in-plus";

/// Keeps the second Zoom In out of the menu; its key still works.
#[cfg(target_os = "macos")]
fn hide_zoom_in_plus() {
    use objc2_app_kit::NSApplication;
    use objc2_foundation::MainThreadMarker;
    let Some(menu) =
        MainThreadMarker::new().and_then(|main| NSApplication::sharedApplication(main).mainMenu())
    else {
        return;
    };
    for item in menu.itemArray().iter().filter_map(|item| item.submenu()) {
        for item in item.itemArray().iter() {
            if item.title().to_string() == "Zoom In" && item.keyEquivalent().to_string() == "+" {
                item.setAllowsKeyEquivalentWhenHidden(true);
                item.setHidden(true);
            }
        }
    }
}

fn change_zoom(app: &AppHandle, step: Step, window: Option<Window>) {
    if let (Err(message), Some(window)) = (zoom::change(app, step), window) {
        app.state::<Panes>().deliver(
            window.label(),
            json!({"type": "alert", "code": "desktop_error", "message": message}),
        );
    }
}

fn toggle_sidebar(app: &AppHandle, window: Option<Window>) {
    let Some(window) = window else {
        return;
    };
    let toggles = app
        .state::<Panes>()
        .with(window.label(), page::toggles_sidebar)
        .unwrap_or(false);
    if !toggles {
        return;
    }
    let collapsed = Preferences::load(&app.state::<Desktop>().directory).sidebar_collapsed;
    if let Err(message) = page::set_sidebar(app, !collapsed) {
        app.state::<Panes>().deliver(
            window.label(),
            json!({"type": "alert", "code": "desktop_error", "message": message}),
        );
    }
}

fn command(app: &AppHandle, name: &str, window: Option<Window>) {
    match window {
        Some(window) => {
            app.state::<Panes>().with(window.label(), |pane| {
                pane.send(json!({"type": "command", "command": name}))
            });
        }
        None => {
            if !crate::windows::resume_from_event(app) {
                create_from_event(app, WindowSession::default());
            }
        }
    }
}

pub fn install_menu(app: &AppHandle) -> tauri::Result<()> {
    let mut shortcuts = Vec::new();
    let mut item = |id: &str, label: &str, enabled: bool| -> tauri::Result<MenuItem<Wry>> {
        let accelerator = SHORTCUTS
            .iter()
            .find(|(name, _)| *name == id)
            .map(|(_, key)| *key);
        let item = MenuItem::with_id(app, id, label, enabled, accelerator)?;
        shortcuts.push(item.clone());
        Ok(item)
    };
    let settings = item("settings", "Settings…", true)?;
    let updates = MenuItem::with_id(
        app,
        "check-updates",
        "Check for Updates…",
        crate::updater::enabled_for(app),
        None::<&str>,
    )?;
    let new_window = item("new-window", "New Window", true)?;
    let close_tab = item("close-tab", "Close Tab", true)?;
    let close_window = item("close-window", "Close Window", true)?;
    let copy_url = item("copy-url", "Copy Page URL", true)?;
    let search = item("search", "Search This Project", true)?;
    // Add Repository has no shortcut: ⌘O switches repositories (SPEC-0126).
    let add = MenuItem::with_id(app, "add-repository", "Add Repository…", true, None::<&str>)?;
    let repositories = item("repositories", "Switch Repository…", true)?;
    let worktrees = item("worktrees", "Switch Worktree…", true)?;
    let find = item("find", "Go to Note or File…", true)?;
    let (appearance_menu, theme_menu) = appearance::submenus(app)?;
    // GTK does not implement the predefined quit, minimize, maximize, or
    // fullscreen items, and Windows needs fullscreen and minimize routed
    // through dispatch, so those platforms use ordinary items. macOS has
    // its own quits (SPEC-0104 US8).
    #[cfg(windows)]
    let quit = PredefinedMenuItem::quit(app, None)?;
    #[cfg(target_os = "macos")]
    let name = &app.package_info().name;
    #[cfg(target_os = "macos")]
    let quit = MenuItem::with_id(
        app,
        "quit",
        format!("Quit {name}"),
        true,
        Some("CmdOrCtrl+Q"),
    )?;
    #[cfg(target_os = "macos")]
    let quit_completely = MenuItem::with_id(
        app,
        "quit-completely",
        format!("Quit {name} Completely"),
        true,
        Some(QUIT_COMPLETELY),
    )?;
    #[cfg(target_os = "linux")]
    let quit = MenuItem::with_id(app, "quit", "Quit", true, Some("Ctrl+Q"))?;
    let app_menu = Submenu::with_items(
        app,
        &app.package_info().name,
        true,
        &[
            &PredefinedMenuItem::about(app, None, None)?,
            &updates,
            &PredefinedMenuItem::separator(app)?,
            &settings,
            &PredefinedMenuItem::separator(app)?,
            #[cfg(not(windows))]
            &PredefinedMenuItem::hide(app, None)?,
            #[cfg(not(windows))]
            &PredefinedMenuItem::hide_others(app, None)?,
            #[cfg(not(windows))]
            &PredefinedMenuItem::show_all(app, None)?,
            #[cfg(not(windows))]
            &PredefinedMenuItem::separator(app)?,
            &quit,
            #[cfg(target_os = "macos")]
            &quit_completely,
        ],
    )?;
    #[cfg(target_os = "macos")]
    crate::quit::manage_items(app, app_menu.clone(), quit_completely);
    let file_menu = Submenu::with_items(
        app,
        "File",
        true,
        &[
            &new_window,
            &repositories,
            &worktrees,
            &add,
            &PredefinedMenuItem::separator(app)?,
            &close_tab,
            &close_window,
        ],
    )?;
    let edit_menu = Submenu::with_items(
        app,
        "Edit",
        true,
        &[
            &PredefinedMenuItem::undo(app, None)?,
            &PredefinedMenuItem::redo(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::cut(app, None)?,
            &PredefinedMenuItem::copy(app, None)?,
            &PredefinedMenuItem::paste(app, None)?,
            &PredefinedMenuItem::select_all(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &find,
            &search,
            &copy_url,
        ],
    )?;
    let reload = item("reload", "Reload Page", true)?;
    // No shortcuts: the editor uses Cmd-[ and Cmd-] for indentation.
    let back = MenuItem::with_id(app, "back", "Back", true, None::<&str>)?;
    let forward = MenuItem::with_id(app, "forward", "Forward", true, None::<&str>)?;
    let sidebar = item(
        "sidebar",
        sidebar_label(Preferences::load(&app.state::<Desktop>().directory).sidebar_collapsed),
        false,
    )?;
    app.manage(SidebarItem(sidebar.clone()));
    let chat = item("chat", "Show Chat", false)?;
    app.manage(ChatItem(chat.clone()));
    #[cfg(target_os = "macos")]
    let fullscreen = PredefinedMenuItem::fullscreen(app, None)?;
    #[cfg(not(target_os = "macos"))]
    let fullscreen = item("fullscreen", "Toggle Full Screen", true)?;
    let zoom_in = item("zoom-in", "Zoom In", true)?;
    #[cfg(target_os = "macos")]
    let zoom_in_plus = MenuItem::with_id(
        app,
        ZOOM_IN_PLUS,
        "Zoom In",
        true,
        Some("CmdOrCtrl+NumpadAdd"),
    )?;
    let zoom_out = item("zoom-out", "Zoom Out", true)?;
    let zoom_reset = item("zoom-reset", "Actual Size", true)?;
    let view_menu = Submenu::with_items(
        app,
        "View",
        true,
        &[
            &reload,
            &back,
            &forward,
            &PredefinedMenuItem::separator(app)?,
            &appearance_menu,
            &theme_menu,
            &PredefinedMenuItem::separator(app)?,
            &zoom_in,
            #[cfg(target_os = "macos")]
            &zoom_in_plus,
            &zoom_out,
            &zoom_reset,
            &PredefinedMenuItem::separator(app)?,
            &sidebar,
            &chat,
            &fullscreen,
        ],
    )?;
    let section_items: Vec<MenuItem<Wry>> = SECTION_SHORTCUTS
        .iter()
        .map(|(id, label, _, _)| item(id, label, false))
        .collect::<tauri::Result<_>>()?;
    let tab_items: Vec<MenuItem<Wry>> = TAB_SHORTCUTS
        .iter()
        .map(|(id, label, _, _)| item(id, label, false))
        .collect::<tauri::Result<_>>()?;
    app.manage(TabItems(tab_items.clone()));
    let go_separator = PredefinedMenuItem::separator(app)?;
    let mut go_items: Vec<&dyn IsMenuItem<Wry>> =
        Vec::with_capacity(section_items.len() + 1 + tab_items.len());
    go_items.extend(section_items.iter().map(|i| i as &dyn IsMenuItem<Wry>));
    go_items.push(&go_separator);
    go_items.extend(tab_items.iter().map(|i| i as &dyn IsMenuItem<Wry>));
    let go_menu = Submenu::with_items(app, "Go", true, &go_items)?;
    let minimize = PredefinedMenuItem::minimize(app, None)?;
    #[cfg(not(target_os = "macos"))]
    let minimize = MenuItem::with_id(app, "minimize", minimize.text()?, true, None::<&str>)?;
    #[cfg(not(target_os = "linux"))]
    let maximize = PredefinedMenuItem::maximize(app, None)?;
    #[cfg(target_os = "linux")]
    let maximize = MenuItem::with_id(app, "maximize", "Maximize", true, None::<&str>)?;
    let window_menu = Submenu::with_items(app, "Window", true, &[&minimize, &maximize])?;
    let release_notes =
        MenuItem::with_id(app, "release-notes", "Release Notes", true, None::<&str>)?;
    let keyboard_shortcuts =
        MenuItem::with_id(app, "shortcuts", "Keyboard Shortcuts", false, None::<&str>)?;
    let help_menu = Submenu::with_id_and_items(
        app,
        HELP_SUBMENU_ID,
        "Help",
        true,
        &[&keyboard_shortcuts, &release_notes],
    )?;
    let mut workspace_items = section_items;
    workspace_items.push(keyboard_shortcuts);
    app.manage(WorkspaceItems(workspace_items));
    app.set_menu(Menu::with_items(
        app,
        &[
            &app_menu,
            &file_menu,
            &edit_menu,
            &view_menu,
            &go_menu,
            &window_menu,
            &help_menu,
        ],
    )?)?;
    #[cfg(target_os = "macos")]
    hide_zoom_in_plus();
    app.manage(ShortcutItems(shortcuts));
    app.on_menu_event(|app, event| dispatch(app, event.id().as_ref(), focused_window(app)));
    Ok(())
}

fn dispatch(app: &AppHandle, id: &str, window: Option<Window>) {
    if SHORTCUTS.iter().any(|(name, _)| *name == id) && !shortcut_enabled(app, id) {
        return;
    }
    if let Some((window, item)) = id
        .strip_prefix("popup:")
        .and_then(|rest| rest.split_once(':'))
    {
        app.state::<Panes>().with(window, |pane| {
            pane.send(json!({"type": "menu", "id": item}))
        });
        return;
    }
    if appearance::menu_event(app, id) {
        return;
    }
    if let Some(section) = section_for_id(id) {
        if let Some(window) = window {
            dismiss_finder(&window);
            page_command(&window, &page::Command::Section { section });
        }
        return;
    }
    if let Some(target) = tab_for_id(id) {
        if let Some(window) = window {
            dismiss_finder(&window);
            select_tab(&window, target);
        }
        return;
    }
    match id {
        "new-window" => {
            if crate::windows::resume_from_event(app) {
                return;
            }
            let session = match app.windows().is_empty() {
                true => app.state::<Sessions>().last_closed(),
                false => WindowSession::default(),
            };
            create_from_event(app, session);
        }
        "add-repository" | "repositories" | "worktrees" | "settings" => command(app, id, window),
        "find" => {
            if let Some(window) = window {
                open_page_dialog(&window, page::Command::Find);
            }
        }
        "shortcuts" => {
            if let Some(window) = window {
                open_page_dialog(&window, page::Command::Shortcuts);
            }
        }
        "check-updates" => crate::updater::check_from_menu(app),
        "release-notes" => {
            if let Err(error) = app.opener().open_url(
                "https://github.com/atomicobject/rhizome/releases?q=draft%3Afalse",
                None::<&str>,
            ) {
                app.dialog()
                    .message(format!("Could not open release notes: {error}"))
                    .title("Rhizome")
                    .show(|_| {});
            }
        }
        "sidebar" => toggle_sidebar(app, window),
        "zoom-in" | ZOOM_IN_PLUS => change_zoom(app, Step::In, window),
        "zoom-out" => change_zoom(app, Step::Out, window),
        "zoom-reset" => change_zoom(app, Step::Reset, window),
        "chat" => {
            if let Some(window) = window {
                dismiss_finder(&window);
                page_command(&window, &page::Command::Chat {});
            }
        }
        "search" => {
            if let Some(window) = window {
                dismiss_finder(&window);
                focus_search(&window);
            }
        }
        "close-tab" => {
            if let Some(window) = window {
                dismiss_finder(&window);
                close_active_tab(&window);
            }
        }
        "close-window" => {
            if let Some(window) = window {
                let _ = window.close();
            }
        }
        "copy-url" => {
            if let Some(window) = window {
                let message = match copy_page_url(&window) {
                    Ok(()) => json!({"type": "notice", "message": "Copied the page URL"}),
                    Err(message) => {
                        json!({"type": "alert", "code": "desktop_error", "message": message})
                    }
                };
                app.state::<Panes>()
                    .with(window.label(), |pane| pane.send(message));
            }
        }
        "reload" | "back" | "forward" => {
            let to = match id {
                "reload" => Browse::Reload,
                "back" => Browse::Back,
                _ => Browse::Forward,
            };
            if let Some(window) = window {
                dismiss_finder(&window);
                let _ = browse(&window, to);
            }
        }
        #[cfg(target_os = "linux")]
        "quit" => app.exit(0),
        #[cfg(target_os = "macos")]
        "quit" => crate::quit::quit(app),
        #[cfg(target_os = "macos")]
        "quit-completely" => crate::quit::quit_completely(app),
        #[cfg(not(target_os = "macos"))]
        "minimize" => {
            if let Some(window) = window {
                let _ = window.minimize();
            }
        }
        #[cfg(target_os = "linux")]
        "maximize" => {
            if let Some(window) = window {
                let _ = if window.is_maximized().unwrap_or(false) {
                    window.unmaximize()
                } else {
                    window.maximize()
                };
            }
        }
        #[cfg(not(target_os = "macos"))]
        "fullscreen" => {
            if let Some(window) = window {
                let _ = window
                    .is_fullscreen()
                    .and_then(|value| window.set_fullscreen(!value));
            }
        }
        _ => {}
    }
}

#[cfg(test)]
#[path = "menu_tests.rs"]
mod tests;
