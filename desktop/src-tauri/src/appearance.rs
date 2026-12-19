//! The theme and the light or dark appearance (SPEC-0126 US1, US2, US12). Both
//! are app-wide settings kept in the lenient preferences file. Appearance is
//! applied natively, so every webview's `prefers-color-scheme` follows it; the
//! theme reaches each shell as a message and each workspace page as a page
//! command. Windows and webviews take the theme's colours as their backgrounds,
//! so nothing flashes white before a page paints.
use crate::{
    commands::Desktop,
    page,
    pane::Panes,
    state::Preferences,
    windows::{content_label, shell_label},
};
use serde::{Deserialize, Serialize};
use serde_json::json;
use tauri::{
    menu::{CheckMenuItem, IsMenuItem, Submenu},
    window::Color,
    AppHandle, Manager, Window, Wry,
};

#[cfg(target_os = "linux")]
mod omarchy;
#[cfg(target_os = "linux")]
pub(crate) use omarchy::read as read_omarchy_palette;
#[cfg(target_os = "linux")]
pub use omarchy::watch_omarchy;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Theme {
    #[default]
    Graphite,
    Slate,
    Spruce,
    Oxblood,
    Indigo,
    Omarchy,
}

impl Theme {
    const PRESETS: [(Theme, &'static str); 5] = [
        (Theme::Graphite, "Graphite"),
        (Theme::Slate, "Slate"),
        (Theme::Spruce, "Spruce"),
        (Theme::Oxblood, "Oxblood"),
        (Theme::Indigo, "Indigo"),
    ];

    fn id(self) -> String {
        json!(self).as_str().unwrap_or_default().to_string()
    }
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Appearance {
    /// Follows the active Omarchy palette or the operating system.
    #[default]
    Auto,
    Light,
    Dark,
}

impl Appearance {
    const ALL: [(Appearance, &'static str); 3] = [
        (Appearance::Auto, "Match System"),
        (Appearance::Light, "Light"),
        (Appearance::Dark, "Dark"),
    ];

    pub fn native(self) -> Option<tauri::Theme> {
        match self {
            Appearance::Auto => None,
            Appearance::Light => Some(tauri::Theme::Light),
            Appearance::Dark => Some(tauri::Theme::Dark),
        }
    }

    fn id(self) -> String {
        json!(self).as_str().unwrap_or_default().to_string()
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize)]
#[serde(into = "String")]
struct Rgb(Color);

impl From<Rgb> for String {
    fn from(Rgb(Color(r, g, b, _)): Rgb) -> Self {
        format!("#{r:02x}{g:02x}{b:02x}")
    }
}

impl Rgb {
    fn luminance(self) -> f64 {
        fn linear(byte: u8) -> f64 {
            let c = f64::from(byte) / 255.0;
            if c <= 0.04045 {
                c / 12.92
            } else {
                ((c + 0.055) / 1.055).powf(2.4)
            }
        }
        let Color(r, g, b, _) = self.0;
        0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b)
    }

    fn contrast(self, other: Rgb) -> f64 {
        let (a, b) = (self.luminance(), other.luminance());
        (a.max(b) + 0.05) / (a.min(b) + 0.05)
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize)]
pub struct Palette {
    background: Rgb,
    foreground: Rgb,
    accent: Rgb,
    emphasis: Rgb,
    mode: tauri::Theme,
}

impl Palette {
    fn new(background: Rgb, foreground: Rgb, accent: Rgb, mode: tauri::Theme) -> Self {
        // Keep the original accent for tints. For text and controls, mix in
        // only as much ink as needed for AA with room for the hover tint.
        let Color(r, g, b, _) = accent.0;
        let Color(fr, fg, fb, _) = foreground.0;
        let emphasis = (0..10u16)
            .map(|n| {
                let mix = |a: u8, f: u8| ((u16::from(a) * (10 - n) + u16::from(f) * n) / 10) as u8;
                Rgb(Color(mix(r, fr), mix(g, fg), mix(b, fb), 255))
            })
            .find(|c| c.contrast(background) >= 5.5)
            .unwrap_or(foreground);
        Self {
            background,
            foreground,
            accent,
            emphasis,
            mode,
        }
    }
}

/// What the shell and its Settings show.
#[derive(Clone, Copy, Debug, Default, PartialEq, Serialize)]
pub struct Settings {
    theme: Theme,
    appearance: Appearance,
    #[serde(skip_serializing_if = "Option::is_none")]
    omarchy: Option<Palette>,
}

impl Settings {
    fn resolve(saved: &Preferences, mut omarchy: Option<Palette>) -> Self {
        let theme = match (saved.theme, &mut omarchy) {
            (None | Some(Theme::Omarchy), Some(palette)) => {
                if let Some(mode) = saved.appearance.native().filter(|m| *m != palette.mode) {
                    *palette =
                        Palette::new(palette.foreground, palette.background, palette.accent, mode);
                }
                Theme::Omarchy
            }
            (None | Some(Theme::Omarchy), None) => Theme::Graphite,
            (Some(preset), _) => preset,
        };
        Self {
            theme,
            appearance: saved.appearance,
            omarchy,
        }
    }

    fn following(self) -> Option<Palette> {
        self.omarchy.filter(|_| self.theme == Theme::Omarchy)
    }

    pub fn native(self) -> Option<tauri::Theme> {
        self.following()
            .map(|p| p.mode)
            .or_else(|| self.appearance.native())
    }

    pub fn page_command(self) -> page::Command {
        page::Command::Theme {
            theme: self.theme,
            omarchy: self.following(),
        }
    }

    pub fn page_init(self, timestamp: u128) -> String {
        let mut script = format!(
            "window.__RHIZOME_DESKTOP_THEME__ = {}; window.__RHIZOME_DESKTOP_THEME_AT__ = {timestamp};",
            json!(self.theme)
        );
        if let Some(palette) = self.following() {
            script.push_str(&format!(
                " window.__RHIZOME_DESKTOP_OMARCHY__ = {};",
                json!(palette)
            ));
        }
        script
    }

    pub fn colors(self, dark: bool) -> (Color, Color) {
        if let Some(palette) = self.following() {
            return (palette.background.0, palette.background.0);
        }
        preset_colors(self.theme, dark)
    }
}

pub fn current(desktop: &Desktop) -> Settings {
    let saved = Preferences::load(&desktop.directory);
    settings(desktop, &saved)
}

pub fn settings(desktop: &Desktop, saved: &Preferences) -> Settings {
    Settings::resolve(saved, *desktop.omarchy.lock().unwrap())
}

/// Saves a change to either setting and applies it to every window.
pub fn update(
    app: &AppHandle,
    theme: Option<Theme>,
    appearance: Option<Appearance>,
) -> Result<Settings, String> {
    let desktop = app.state::<Desktop>();
    // Applying waits on the main thread, so the lock covers only the file.
    // Each save queues its apply on the main thread, which runs tasks in
    // order, and the apply reads what is saved by then: when two windows
    // change settings together, the last save is the last applied.
    let settings = {
        let _saving = desktop.preferences.lock().unwrap();
        let mut saved = Preferences::load(&desktop.directory);
        let omarchy = *desktop.omarchy.lock().unwrap();
        if theme == Some(Theme::Omarchy) && omarchy.is_none() {
            return Err("Omarchy is unavailable.".into());
        }
        saved.theme = theme.or(saved.theme);
        saved.appearance = appearance.unwrap_or(saved.appearance);
        saved.save(&desktop.directory)?;
        Settings::resolve(&saved, omarchy)
    };
    let handle = app.clone();
    app.run_on_main_thread(move || apply(&handle))
        .map_err(|error| error.to_string())?;
    Ok(settings)
}

/// Read the latest settings on the main thread after a save or palette change.
fn apply(app: &AppHandle) {
    let desktop = app.state::<Desktop>();
    let settings = {
        let _saving = desktop.preferences.lock().unwrap();
        current(&desktop)
    };
    app.set_theme(settings.native());
    for window in app.windows().values() {
        paint(window, settings);
        page::send_setting(window, &settings.page_command());
    }
    check_menu(app, settings);
    app.state::<Panes>()
        .broadcast(&json!({"type": "settings", "settings": settings}));
}

const TOKENS: &str = include_str!("../../../web/src/tokens.css");

/// The light and dark values of `name: light-dark(#rrggbb, #rrggbb)` in the
/// first rule of `tokens.css` whose selector ends with `selector`.
// ponytail: reads the token file's own format; the test fails if it changes.
fn token(selector: &str, name: &str) -> Option<(Color, Color)> {
    let rule = TOKENS
        .split(&format!("{selector} {{"))
        .nth(1)?
        .split('}')
        .next()?;
    let pair = rule
        .split(&format!("{name}: light-dark("))
        .nth(1)?
        .split(')')
        .next()?;
    let (light, dark) = pair.split_once(',')?;
    Some((hex(light.trim())?, hex(dark.trim())?))
}

fn hex(value: &str) -> Option<Color> {
    let digits = value.strip_prefix('#')?;
    if digits.len() != 6 || !digits.bytes().all(|c| c.is_ascii_hexdigit()) {
        return None;
    }
    let channel = |at: usize| u8::from_str_radix(digits.get(at..at + 2)?, 16).ok();
    Some(Color(channel(0)?, channel(2)?, channel(4)?, 255))
}

/// The theme's top-bar colour and the content panel colour for an appearance.
fn preset_colors(theme: Theme, dark: bool) -> (Color, Color) {
    let pick = |pair: Option<(Color, Color)>| {
        pair.map(|(light, dark_value)| if dark { dark_value } else { light })
    };
    let chrome = pick(token(
        &format!(":root[data-theme=\"{}\"]", theme.id()),
        "--chrome-top",
    ));
    let surface = pick(token(":root", "--surface"));
    (
        chrome.unwrap_or(Color(59, 57, 54, 255)),
        surface.unwrap_or(Color(255, 255, 255, 255)),
    )
}

/// Whether a window renders dark: its own effective appearance.
pub fn dark(window: &Window) -> bool {
    window.theme().is_ok_and(|t| t == tauri::Theme::Dark)
}

/// Gives a window and its webviews the theme's background colours. Always a
/// colour: a webview given none falls back to white.
pub fn paint(window: &Window, settings: Settings) {
    let (chrome, surface) = settings.colors(dark(window));
    let _ = window.set_background_color(Some(chrome));
    if let Some(shell) = window.get_webview(&shell_label(window.label())) {
        let _ = shell.set_background_color(Some(chrome));
    }
    if let Some(content) = window.get_webview(&content_label(window.label())) {
        let _ = content.set_background_color(Some(surface));
    }
}

/// The View menu's Appearance and Theme submenus. Item ids carry the choice.
pub fn submenus(app: &AppHandle) -> tauri::Result<(Submenu<Wry>, Submenu<Wry>)> {
    let settings = current(&app.state::<Desktop>());
    let mut checks = vec![];
    let mut appearance = vec![];
    for (value, label) in Appearance::ALL {
        let id = format!("appearance:{}", value.id());
        let item = CheckMenuItem::with_id(
            app,
            &id,
            label,
            true,
            value == settings.appearance,
            None::<&str>,
        )?;
        appearance.push(item.clone());
        checks.push((id, item));
    }
    let mut theme = vec![];
    for (value, label) in Theme::PRESETS {
        let id = format!("theme:{}", value.id());
        let item =
            CheckMenuItem::with_id(app, &id, label, true, value == settings.theme, None::<&str>)?;
        theme.push(item.clone());
        checks.push((id, item));
    }
    let omarchy = CheckMenuItem::with_id(
        app,
        "theme:omarchy",
        "Follow Omarchy",
        true,
        settings.theme == Theme::Omarchy,
        None::<&str>,
    )?;
    if settings.omarchy.is_some() {
        theme.push(omarchy.clone());
    }
    fn refs(items: &[CheckMenuItem<Wry>]) -> Vec<&dyn IsMenuItem<Wry>> {
        items.iter().map(|i| i as &dyn IsMenuItem<Wry>).collect()
    }
    let theme = Submenu::with_items(app, "Theme", true, &refs(&theme))?;
    app.manage(MenuChecks {
        checks,
        theme: theme.clone(),
        omarchy,
    });
    Ok((
        Submenu::with_items(app, "Appearance", true, &refs(&appearance))?,
        theme,
    ))
}

struct MenuChecks {
    checks: Vec<(String, CheckMenuItem<Wry>)>,
    theme: Submenu<Wry>,
    omarchy: CheckMenuItem<Wry>,
}

/// Marks the chosen appearance and theme; a click toggles only its own item.
fn check_menu(app: &AppHandle, settings: Settings) {
    let chosen = [
        format!("appearance:{}", settings.appearance.id()),
        format!("theme:{}", settings.theme.id()),
    ];
    if let Some(checks) = app.try_state::<MenuChecks>() {
        let listed = checks.theme.get("theme:omarchy").is_some();
        if settings.omarchy.is_some() && !listed {
            let _ = checks.theme.append(&checks.omarchy);
        } else if settings.omarchy.is_none() && listed {
            let _ = checks.theme.remove(&checks.omarchy);
        }
        let _ = checks.omarchy.set_checked(settings.theme == Theme::Omarchy);
        for (id, item) in &checks.checks {
            let _ = item.set_checked(chosen.contains(id));
        }
    }
}

/// Handles an Appearance or Theme menu item. Returns false for other items.
pub fn menu_event(app: &AppHandle, id: &str) -> bool {
    let Some((theme, appearance)) = menu_choice(id) else {
        return false;
    };
    let saved = (theme.is_some() || appearance.is_some()).then(|| update(app, theme, appearance));
    // The click toggled its own item; put the checks back on what is saved.
    if !matches!(saved, Some(Ok(_))) {
        check_menu(app, current(&app.state::<Desktop>()));
    }
    if let (Some(Err(message)), Some(window)) = (saved, crate::windows::focused_window(app)) {
        app.state::<Panes>().deliver(
            window.label(),
            json!({"type": "alert", "code": "desktop_error", "message": message}),
        );
    }
    true
}

/// The setting an Appearance or Theme item id names; `None` for other items.
fn menu_choice(id: &str) -> Option<(Option<Theme>, Option<Appearance>)> {
    match id.split_once(':')? {
        ("theme", value) => Some((serde_json::from_value(json!(value)).ok(), None)),
        ("appearance", value) => Some((None, serde_json::from_value(json!(value)).ok())),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn menu_items_name_the_setting_they_choose() {
        assert_eq!(
            menu_choice("theme:spruce"),
            Some((Some(Theme::Spruce), None))
        );
        assert_eq!(
            menu_choice("appearance:auto"),
            Some((None, Some(Appearance::Auto)))
        );
        assert_eq!(
            menu_choice("theme:omarchy"),
            Some((Some(Theme::Omarchy), None))
        );
        assert_eq!(menu_choice("theme:teal"), Some((None, None)));
        assert_eq!(menu_choice("popup:window-1:m3"), None);
        assert_eq!(menu_choice("settings"), None);
    }

    #[test]
    fn every_theme_has_chrome_and_surface_colours_in_both_appearances() {
        for (theme, _) in Theme::PRESETS {
            let selector = format!(":root[data-theme=\"{}\"]", theme.id());
            assert!(token(&selector, "--chrome-top").is_some(), "{theme:?}");
        }
        assert!(token(":root", "--surface").is_some());
        assert_eq!(
            preset_colors(Theme::Spruce, false),
            (Color(0x28, 0x3f, 0x3d, 255), Color(255, 255, 255, 255))
        );
        assert_eq!(
            preset_colors(Theme::Spruce, true),
            (Color(0x1a, 0x2a, 0x28, 255), Color(0x1c, 0x1b, 0x1a, 255))
        );
    }

    #[test]
    fn settings_ids_round_trip_through_menu_ids() {
        assert_eq!(Theme::Oxblood.id(), "oxblood");
        assert_eq!(Appearance::Auto.id(), "auto");
        assert_eq!(Appearance::Dark.native(), Some(tauri::Theme::Dark));
        assert_eq!(Appearance::Auto.native(), None);
    }
}
