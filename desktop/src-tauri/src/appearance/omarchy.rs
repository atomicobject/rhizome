use super::{apply, hex, Desktop, Palette, Rgb};
use std::{
    fs::File,
    io::Read,
    os::unix::fs::{MetadataExt, OpenOptionsExt},
    path::{Path, PathBuf},
    time::Duration,
};
use tauri::{AppHandle, Manager};

pub(crate) fn read(path: &Path) -> Option<Palette> {
    let file = File::options()
        .read(true)
        .custom_flags(libc::O_NONBLOCK)
        .open(path)
        .ok()?;
    if !file.metadata().ok()?.is_file() {
        return None;
    }
    let mut text = String::new();
    const LIMIT: u64 = 64 * 1024;
    if file.take(LIMIT + 1).read_to_string(&mut text).ok()? > LIMIT as usize {
        return None;
    }
    let table = toml::from_str::<toml::Table>(&text).ok()?;
    let color = |key: &str| hex(table.get(key)?.as_str()?).map(Rgb);
    let background = color("background")?;
    let foreground = color("foreground")?;
    if background.contrast(foreground) < 4.5 {
        return None;
    }
    let dark = background.luminance() < foreground.luminance();
    let mode = match table.get("mode")?.as_str()? {
        "dark" if dark => tauri::Theme::Dark,
        "light" if !dark => tauri::Theme::Light,
        _ => return None,
    };
    Some(Palette::new(background, foreground, color("accent")?, mode))
}

// omarchy-theme-set removes the directory before renaming its replacement.
// Follow the path across replacements and tolerate one incomplete read.
#[derive(Default)]
struct Watch {
    palette: Option<Palette>,
    stamp: Option<(u64, i64, i64)>,
    missed: bool,
}

impl Watch {
    fn changed(&mut self, path: &Path) -> bool {
        // A stat is enough while the same file has not changed.
        let stamp = path
            .metadata()
            .ok()
            .map(|m| (m.ino(), m.ctime(), m.ctime_nsec()));
        if stamp.is_some() && stamp == self.stamp {
            return false;
        }
        let next = read(path);
        self.stamp = next.and(stamp);
        let missed = std::mem::replace(&mut self.missed, next.is_none());
        if next == self.palette || (next.is_none() && !missed) {
            return false;
        }
        self.palette = next;
        true
    }
}

fn palette_path(home: &Path) -> Option<PathBuf> {
    let state = home.join(".local/state/omarchy");
    state
        .is_dir()
        .then(|| state.join("current/theme/colors.toml"))
}

pub fn watch_omarchy(app: &AppHandle) {
    let Ok(home) = app.path().home_dir() else {
        return;
    };
    let Some(path) = palette_path(&home) else {
        return;
    };
    let mut watch = Watch::default();
    watch.changed(&path);
    *app.state::<Desktop>().omarchy.lock().unwrap() = watch.palette;
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        loop {
            tokio::time::sleep(Duration::from_secs(1)).await;
            if watch.changed(&path) {
                let palette = watch.palette;
                let handle = app.clone();
                if app
                    .run_on_main_thread(move || {
                        *handle.state::<Desktop>().omarchy.lock().unwrap() = palette;
                        apply(&handle);
                    })
                    .is_err()
                {
                    break;
                }
            }
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::appearance::{Appearance, Preferences, Settings, Theme};
    use serde_json::json;
    use std::fs;
    use tauri::window::Color;

    const DARK: &str = r##"
mode = "dark"
accent = "#FAA968"
background = "#05182e"
foreground = "#f6dcac"
selection = "#134e5a"
"##;

    #[test]
    fn only_valid_top_level_palette_values_reach_the_shell_and_page() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("colors.toml");
        fs::write(&file, DARK).unwrap();
        let settings = Settings::resolve(&Preferences::default(), read(&file));
        let palette = json!({"mode":"dark", "background":"#05182e", "foreground":"#f6dcac", "accent":"#faa968", "emphasis":"#faa968"});
        assert_eq!(
            json!(settings),
            json!({"theme":"omarchy", "appearance":"auto", "omarchy":palette})
        );
        assert_eq!(
            json!(settings.page_command()),
            json!({"command":"theme","theme":"omarchy","omarchy":palette})
        );
        let init = settings.page_init(42);
        assert!(init.contains("__RHIZOME_DESKTOP_THEME__ = \"omarchy\";"));
        assert!(init.contains("__RHIZOME_DESKTOP_THEME_AT__ = 42;"));
        assert!(init.contains(&format!("__RHIZOME_DESKTOP_OMARCHY__ = {palette};")));
        assert_eq!(settings.native(), Some(tauri::Theme::Dark));
        let background = Color(5, 24, 46, 255);
        assert_eq!(settings.colors(false), (background, background));

        for bad in [
            DARK.replace("dark", "auto"),
            DARK.replace("dark", "light"),
            DARK.replace("#FAA968", "#abc"),
            DARK.replace("#FAA968", "#+0a968"),
            DARK.replace("#05182e", " #05182e"),
            DARK.replace("#f6dcac", "#f6dcac; color:red"),
            DARK.replace("#f6dcac", "#05182e"),
            DARK.replace("#f6dcac", "#112233"),
            DARK.replace("accent", "other"),
            format!("[theme]\n{DARK}"),
            format!("{DARK}mode = 'dark'"),
            format!("{DARK}[invalid"),
        ] {
            fs::write(&file, &bad).unwrap();
            assert_eq!(read(&file), None, "{bad}");
        }
    }

    #[test]
    fn explicit_appearance_only_swaps_a_conflicting_followed_palette() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("colors.toml");
        fs::write(&file, DARK).unwrap();
        let mut saved = Preferences {
            theme: Some(Theme::Omarchy),
            appearance: Appearance::Light,
            ..Default::default()
        };
        let light = Settings::resolve(&saved, read(&file));
        assert_eq!(light.native(), Some(tauri::Theme::Light));
        let background = Color(246, 220, 172, 255);
        assert_eq!(light.colors(true), (background, background));
        assert_eq!(
            json!(light.page_command())["omarchy"],
            json!({"mode":"light", "background":"#f6dcac", "foreground":"#05182e", "accent":"#faa968", "emphasis":"#4e433f"})
        );
        saved.appearance = Appearance::Dark;
        assert_eq!(
            json!(Settings::resolve(&saved, read(&file)))["omarchy"]["background"],
            "#05182e"
        );
        fs::write(
            &file,
            r##"
mode = "light"
background = "#faf4ed"
foreground = "#575279"
accent = "#56949f"
"##,
        )
        .unwrap();
        let dark = Settings::resolve(&saved, read(&file));
        assert_eq!(dark.native(), Some(tauri::Theme::Dark));
        assert_eq!(json!(dark)["omarchy"]["background"], "#575279");
        for settings in [light, dark] {
            let p = settings.following().unwrap();
            assert!(p.accent.contrast(p.background) < 4.5);
            assert!(p.emphasis.contrast(p.background) >= 4.5);
        }
    }

    #[test]
    fn unrelated_saves_preserve_the_default_and_explicit_graphite_opts_out() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("colors.toml");
        fs::write(&file, DARK).unwrap();
        let mut saved = Preferences::load(dir.path());
        saved.sidebar_collapsed = true;
        saved.save(dir.path()).unwrap();
        let mut saved = Preferences::load(dir.path());
        assert_eq!(Settings::resolve(&saved, None).theme, Theme::Graphite);
        assert_eq!(Settings::resolve(&saved, read(&file)).theme, Theme::Omarchy);
        saved.theme = Some(Theme::Graphite);
        saved.save(dir.path()).unwrap();
        let settings = Settings::resolve(&Preferences::load(dir.path()), read(&file));
        assert_eq!(settings.native(), None);
        assert_eq!(json!(settings)["omarchy"]["accent"], "#faa968");
        assert_eq!(
            json!(settings.page_command()),
            json!({"command":"theme","theme":"graphite"})
        );
        assert!(!settings.page_init(1).contains("OMARCHY"));
    }

    #[test]
    fn directory_replacement_same_mode_changes_loss_and_recovery() {
        let dir = tempfile::tempdir().unwrap();
        assert!(palette_path(dir.path()).is_none());
        fs::create_dir_all(dir.path().join(".local/state/omarchy")).unwrap();
        let file = palette_path(dir.path()).unwrap();
        let theme = file.parent().unwrap();
        let saved = Preferences {
            theme: Some(Theme::Omarchy),
            ..Default::default()
        };
        let mut watch = Watch::default();
        assert!(!watch.changed(&file));
        fs::create_dir_all(theme).unwrap();
        fs::write(&file, DARK).unwrap();
        assert!(watch.changed(&file));
        assert!(!watch.changed(&file));
        fs::rename(theme, dir.path().join("old")).unwrap();
        assert!(!watch.changed(&file));
        assert_eq!(
            Settings::resolve(&saved, watch.palette).theme,
            Theme::Omarchy
        );
        fs::create_dir(theme).unwrap();
        fs::write(&file, DARK.replace("#FAA968", "#abcdef")).unwrap();
        assert!(watch.changed(&file));
        assert_eq!(
            json!(Settings::resolve(&saved, watch.palette))["omarchy"]["accent"],
            "#abcdef"
        );
        for invalid in [
            DARK.replace("#f6dcac", "#05182e"),
            DARK.replace("dark", "light"),
        ] {
            fs::remove_file(&file).unwrap();
            assert!(!watch.changed(&file));
            fs::write(&file, invalid).unwrap();
            assert!(watch.changed(&file));
            assert_eq!(
                json!(Settings::resolve(&saved, watch.palette)),
                json!({"theme":"graphite","appearance":"auto"})
            );
            fs::write(&file, DARK).unwrap();
            assert!(watch.changed(&file));
            assert_eq!(
                Settings::resolve(&saved, watch.palette).theme,
                Theme::Omarchy
            );
        }
    }
}
