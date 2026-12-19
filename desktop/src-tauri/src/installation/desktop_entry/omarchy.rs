//! Omarchy redraws named SVG templates even while the application is closed.
use super::{ensure_icon, icon_bytes, snapshot, DEV};
use std::{path::Path, process::Command};

const REFRESH: &str = "/usr/bin/omarchy-theme-set-icons";

pub(super) fn name(identifier: &str) -> &'static str {
    if identifier == DEV {
        "rhizome-dev"
    } else {
        "rhizome"
    }
}

fn template(identifier: &str) -> String {
    let icon = include_str!("../../../../../docs/brand/rhizome-icon.svg")
        .replace(
            "#2a2724",
            r#"{{ icon_body }}" stroke="{{ icon_edge }}" stroke-width="10"#,
        )
        .replace("#f7f5f0", "{{ icon_main }}")
        .replace("#fd4f57", "{{ foreground }}");
    if identifier != DEV {
        return icon;
    }
    // Outlines keep the badge legible without relying on the dock's fonts.
    icon.replace("</svg>", r#"<g>
  <rect x="548" y="24" width="452" height="208" rx="52" fill="{{ foreground }}" stroke="{{ background }}" stroke-width="14"/>
  <path fill="{{ background }}" fill-rule="evenodd" d="M602 71h47q54 0 54 57t-54 57h-47z M632 96v64h15q25 0 25-32t-25-32z M718 71h87v25h-57v19h51v25h-51v20h57v25h-87z M817 71h33l24 79 24-79h33l-40 114h-34z"/>
</g></svg>"#)
}

fn active_set(current: &Path) -> Option<&'static str> {
    let bytes = snapshot(&current.join("icons.name"), 256)
        .ok()?
        .unwrap_or_default();
    match std::str::from_utf8(&bytes).ok()?.trim_end_matches('\n') {
        "" | "papercraft" => Some("papercraft"),
        "arcade" => Some("arcade"),
        _ => None,
    }
}

/// Returns whether Omarchy still needs to render our selected template.
fn install_files(home: &Path, identifier: &str) -> Result<bool, String> {
    let icon = name(identifier);
    let fallback = home.join(format!(
        ".local/share/icons/hicolor/128x128/apps/{icon}.png"
    ));
    ensure_icon(&fallback, icon_bytes(identifier)?)?;

    let svg = template(identifier);
    let current = home.join(".local/state/omarchy/current");
    let active = active_set(&current);
    let mut selected = false;
    for set in ["papercraft", "arcade"] {
        let dir = home.join(".config/omarchy/icons").join(set);
        let target = dir.join(format!("{icon}.svg.tpl"));
        if dir.is_symlink()
            || dir.join(".git").exists()
            || dir.join(format!("{icon}.svg")).symlink_metadata().is_ok()
        {
            continue;
        }
        if ensure_icon(&target, svg.as_bytes()).is_ok() && active == Some(set) {
            selected = true;
        }
    }
    let link = home.join(format!(
        ".local/share/icons/hicolor/scalable/apps/{icon}.svg"
    ));
    // A missing target of Omarchy's own link needs a retry. Leave even
    // dangling user links in place.
    let rendered = current.join(format!("icons/{icon}.svg"));
    Ok(selected
        && !link.exists()
        && (!link.is_symlink() || link.read_link().is_ok_and(|p| p == rendered)))
}

pub(super) fn install(home: &Path, identifier: &str) -> bool {
    let current = home.join(".local/state/omarchy/current");
    if !current.join("icons.revision").is_file() || !Path::new(REFRESH).is_file() {
        return false;
    }
    let Ok(needs_refresh) = install_files(home, identifier) else {
        return false;
    };
    if needs_refresh {
        // The renderer also refreshes other apps. Leave their icons alone
        // while a theme is missing, malformed, or being replaced.
        let home = home.to_owned();
        std::thread::spawn(move || {
            #[cfg(target_os = "linux")]
            if crate::appearance::read_omarchy_palette(&current.join("theme/colors.toml")).is_none()
            {
                return;
            }
            let _ = Command::new(REFRESH)
                .env_clear()
                .env("PATH", "/usr/bin:/bin")
                .env("HOME", &home)
                .env("OMARCHY_PATH", "/usr/share/omarchy")
                .current_dir(&home)
                .status();
        });
    }
    true
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::installation::desktop_entry::RELEASE;
    use std::fs;

    #[test]
    fn themed_sets_use_the_brand_mark_and_keep_a_stock_fallback() {
        let temp = tempfile::tempdir().unwrap();
        let home = temp.path();
        assert!(!install(home, DEV));
        assert!(!home.join(".config/omarchy").exists());
        for id in [DEV, RELEASE] {
            assert!(install_files(home, id).unwrap());
            let icon = name(id);
            let fallback = home.join(format!(
                ".local/share/icons/hicolor/128x128/apps/{icon}.png"
            ));
            assert_eq!(fs::read(fallback).unwrap(), icon_bytes(id).unwrap());
            for set in ["papercraft", "arcade"] {
                let file = home.join(format!(".config/omarchy/icons/{set}/{icon}.svg.tpl"));
                let svg = fs::read_to_string(file).unwrap();
                assert!(svg.contains("{{ icon_main }}"));
                assert!(svg.contains("{{ icon_body }}"));
                assert!(!svg.contains("#fd4f57"));
                assert_eq!(svg.contains("fill-rule=\"evenodd\""), id == DEV);
            }
        }
        assert!(!home.join(".config/omarchy/icons/original").exists());
    }

    #[test]
    fn retry_a_missing_render_only_for_our_active_template() {
        let temp = tempfile::tempdir().unwrap();
        let home = temp.path();
        let current = home.join(".local/state/omarchy/current");
        fs::create_dir_all(current.join("icons")).unwrap();
        let set = current.join("icons.name");
        assert!(install_files(home, DEV).unwrap());
        assert!(install_files(home, DEV).unwrap());
        for inactive in ["original", "mine"] {
            fs::write(&set, inactive).unwrap();
            assert!(!install_files(home, DEV).unwrap());
        }
        fs::write(&set, "arcade\n").unwrap();
        let rendered = current.join("icons/rhizome-dev.svg");
        let link = home.join(".local/share/icons/hicolor/scalable/apps/rhizome-dev.svg");
        fs::create_dir_all(link.parent().unwrap()).unwrap();
        std::os::unix::fs::symlink(&rendered, &link).unwrap();
        assert!(install_files(home, DEV).unwrap());
        fs::write(&rendered, "<svg/>").unwrap();
        assert!(!install_files(home, DEV).unwrap());
        fs::remove_file(&link).unwrap();
        std::os::unix::fs::symlink(home.join("my-own-icon"), &link).unwrap();
        assert!(!install_files(home, DEV).unwrap());
    }

    #[test]
    fn user_templates_static_art_and_foreign_fallbacks_win() {
        let temp = tempfile::tempdir().unwrap();
        let home = temp.path();
        let sets = home.join(".config/omarchy/icons");
        for set in ["papercraft", "arcade"] {
            fs::create_dir_all(sets.join(set)).unwrap();
        }
        let custom = sets.join("papercraft/rhizome-dev.svg.tpl");
        fs::write(&custom, "mine").unwrap();
        fs::write(sets.join("arcade/rhizome-dev.svg"), "mine").unwrap();
        assert!(!install_files(home, DEV).unwrap());
        assert_eq!(fs::read_to_string(custom).unwrap(), "mine");
        assert!(!sets.join("arcade/rhizome-dev.svg.tpl").exists());
        let png = home.join(".local/share/icons/hicolor/128x128/apps/rhizome.png");
        fs::write(&png, b"foreign").unwrap();
        assert!(install_files(home, RELEASE).is_err());
        assert_eq!(fs::read(&png).unwrap(), b"foreign");
    }
}
