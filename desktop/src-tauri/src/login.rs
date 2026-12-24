//! Launch at login (SPEC-0104 US8). A per-user LaunchAgent on macOS, or an XDG
//! autostart entry on Linux, starts the app with `--login`, so it opens no
//! window and keeps the saved session for the next Open. A LaunchAgent works
//! the same for the signed release and for development builds, and it can pass
//! that argument; `SMAppService.mainApp` cannot, so a login launch would look
//! like the person's own.
use std::path::{Path, PathBuf};

pub const ARGUMENT: &str = "--login";

pub fn requested(args: &[String]) -> bool {
    args.iter().any(|arg| arg == ARGUMENT)
}

/// Registers or removes the login item for this app's executable.
#[cfg(target_os = "macos")]
pub fn set(identifier: &str, enabled: bool) -> Result<(), String> {
    let home = std::env::var_os("HOME").ok_or("Cannot find your home folder.")?;
    let agents = PathBuf::from(home).join("Library/LaunchAgents");
    let executable = std::env::current_exe().map_err(|e| e.to_string())?;
    set_in(&agents, identifier, enabled, &executable)
}

#[cfg(target_os = "linux")]
fn autostart_directory() -> Result<PathBuf, String> {
    use crate::installation;
    let config = std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .filter(|path| path.is_absolute());
    let config = match config {
        Some(path) => path,
        None => installation::account_home()?.join(".config"),
    };
    Ok(config.join("autostart"))
}

#[cfg(target_os = "linux")]
pub fn set(identifier: &str, enabled: bool) -> Result<(), String> {
    let autostart = autostart_directory()?;
    let executable = crate::installation::durable_executable()?;
    set_autostart_in(&autostart, identifier, &executable, enabled)
}

/// Removes this app's own autostart entry during uninstall, leaving edited or
/// foreign entries untouched without failing.
#[cfg(target_os = "linux")]
pub fn remove_if_owned(identifier: &str) -> Result<(), String> {
    let autostart = autostart_directory()?;
    let executable = crate::installation::durable_executable()?;
    remove_owned_autostart_in(&autostart, identifier, &executable)
}

/// Refreshes an existing owned autostart entry on startup (for example after
/// moving the AppImage), leaving absent, edited, symlinked, or live
/// other-installation entries untouched.
#[cfg(target_os = "linux")]
pub fn refresh_if_owned(identifier: &str) -> Result<(), String> {
    let autostart = autostart_directory()?;
    let executable = crate::installation::durable_executable()?;
    refresh_owned_autostart_in(&autostart, identifier, &executable)
}

#[cfg(any(target_os = "linux", test))]
fn autostart_entry(identifier: &str, executable: &Path) -> Result<String, String> {
    use crate::installation::{executable_value, string_value};
    let (name, icon) = match identifier.ends_with(".dev") {
        true => ("Rhizome Dev", "rhizome-dev"),
        false => ("Rhizome", "rhizome"),
    };
    // As in the applications-menu launcher, env takes a path GIO would refuse
    // as the command itself.
    Ok(format!(
        "[Desktop Entry]\nType=Application\nName={name}\nComment=Run Rhizome scheduled tasks in the background\nExec=/usr/bin/env -- {} {ARGUMENT}\nTryExec={}\nIcon={icon}\nTerminal=false\nX-GNOME-Autostart-enabled=true\nX-Rhizome-Identifier={identifier}\n",
        executable_value(executable)?,
        string_value(&executable.to_string_lossy()),
    ))
}

#[cfg(any(target_os = "linux", test))]
fn decode_string_value(encoded: &str) -> Option<String> {
    let mut decoded = String::with_capacity(encoded.len());
    let mut chars = encoded.chars();
    while let Some(ch) = chars.next() {
        if ch == '\\' {
            match chars.next() {
                Some('\\') => decoded.push('\\'),
                _ => return None,
            }
        } else {
            decoded.push(ch);
        }
    }
    Some(decoded)
}

/// Owned if it matches this executable's exact entry, or if it matches an
/// earlier Rhizome autostart entry whose `TryExec` file is now missing (for
/// example after moving the AppImage). Live installations and edited entries
/// stay protected.
#[cfg(any(target_os = "linux", test))]
fn owned_autostart(bytes: &[u8], identifier: &str, expected: &str) -> bool {
    if bytes == expected.as_bytes() {
        return true;
    }
    let Ok(text) = std::str::from_utf8(bytes) else {
        return false;
    };
    let Some(raw_try_exec) = text.lines().find_map(|line| line.strip_prefix("TryExec=")) else {
        return false;
    };
    let Some(old_path) = decode_string_value(raw_try_exec) else {
        return false;
    };
    let old_path = Path::new(&old_path);
    autostart_entry(identifier, old_path).is_ok_and(|entry| entry.as_bytes() == bytes)
        && std::fs::symlink_metadata(old_path)
            .is_err_and(|error| error.kind() == std::io::ErrorKind::NotFound)
}

#[cfg(any(target_os = "linux", test))]
fn write_autostart_entry(
    autostart: &Path,
    path: &Path,
    expected: &str,
    before: Option<&[u8]>,
) -> Result<(), String> {
    use crate::installation::{snapshot, ENTRY_LIMIT};
    use std::{fs, io::Write, os::unix::fs::PermissionsExt};
    fs::create_dir_all(autostart).map_err(|e| format!("Cannot add the login item: {e}"))?;
    let mut staged = tempfile::NamedTempFile::new_in(autostart)
        .map_err(|e| format!("Cannot add the login item: {e}"))?;
    staged
        .write_all(expected.as_bytes())
        .map_err(|e| format!("Cannot add the login item: {e}"))?;
    staged
        .as_file()
        .set_permissions(fs::Permissions::from_mode(0o644))
        .map_err(|e| format!("Cannot add the login item: {e}"))?;
    staged
        .as_file()
        .sync_all()
        .map_err(|e| format!("Cannot add the login item: {e}"))?;
    if snapshot(path, ENTRY_LIMIT)?.as_deref() != before {
        return Err(
            "The login item changed during installation. It was left in place; try again.".into(),
        );
    }
    if before.is_some() {
        staged
            .persist(path)
            .map_err(|e| format!("Cannot add the login item: {e}"))?;
    } else {
        staged
            .persist_noclobber(path)
            .map_err(|e| format!("Cannot add the login item: {e}"))?;
    }
    Ok(())
}

/// Writes this app's autostart entry when `enabled`, or removes it when false.
/// Foreign, edited, or other live-installation entries are left untouched.
#[cfg(any(target_os = "linux", test))]
fn set_autostart_in(
    autostart: &Path,
    identifier: &str,
    executable: &Path,
    enabled: bool,
) -> Result<(), String> {
    use crate::installation::{foreign_entry, snapshot, ENTRY_LIMIT};
    let path = autostart.join(format!("{identifier}.desktop"));
    let expected = autostart_entry(identifier, executable)?;
    let before = snapshot(&path, ENTRY_LIMIT)?;
    if let Some(bytes) = before.as_deref() {
        if !owned_autostart(bytes, identifier, &expected) {
            return Err(foreign_entry(&path));
        }
    }
    if !enabled {
        let Some(before) = before else {
            return Ok(());
        };
        if snapshot(&path, ENTRY_LIMIT)?.as_ref() != Some(&before) {
            return Err(
                "The login item changed during removal. It was left in place; try again.".into(),
            );
        }
        return remove(&path);
    }
    if before.as_deref() == Some(expected.as_bytes()) {
        return Ok(());
    }
    write_autostart_entry(autostart, &path, &expected, before.as_deref())
}

#[cfg(any(target_os = "linux", test))]
fn refresh_owned_autostart_in(
    autostart: &Path,
    identifier: &str,
    executable: &Path,
) -> Result<(), String> {
    use crate::installation::{snapshot, ENTRY_LIMIT};
    let path = autostart.join(format!("{identifier}.desktop"));
    let expected = autostart_entry(identifier, executable)?;
    let before = match snapshot(&path, ENTRY_LIMIT) {
        Ok(Some(bytes)) if owned_autostart(&bytes, identifier, &expected) => bytes,
        // Absent, symlink, oversized, or edited/foreign: leave untouched.
        Ok(_) | Err(_) => return Ok(()),
    };
    if before.as_slice() == expected.as_bytes() {
        return Ok(());
    }
    write_autostart_entry(autostart, &path, &expected, Some(&before))
}

#[cfg(any(target_os = "linux", test))]
fn remove_owned_autostart_in(
    autostart: &Path,
    identifier: &str,
    executable: &Path,
) -> Result<(), String> {
    use crate::installation::{snapshot, ENTRY_LIMIT};
    let path = autostart.join(format!("{identifier}.desktop"));
    let expected = autostart_entry(identifier, executable)?;
    let before = match snapshot(&path, ENTRY_LIMIT) {
        Ok(Some(bytes)) if owned_autostart(&bytes, identifier, &expected) => bytes,
        // Absent, symlink, oversized, or edited/foreign: leave untouched.
        Ok(_) | Err(_) => return Ok(()),
    };
    if snapshot(&path, ENTRY_LIMIT)?.as_ref() != Some(&before) {
        return Err(
            "The login item changed during removal. It was left in place; try again.".into(),
        );
    }
    remove(&path)
}

fn remove(path: &Path) -> Result<(), String> {
    match std::fs::remove_file(path) {
        Err(error) if error.kind() != std::io::ErrorKind::NotFound => {
            Err(format!("Cannot remove the login item: {error}"))
        }
        _ => Ok(()),
    }
}

#[cfg(target_os = "macos")]
fn set_in(agents: &Path, identifier: &str, enabled: bool, executable: &Path) -> Result<(), String> {
    let label = format!("{identifier}.login");
    let path = agents.join(format!("{label}.plist"));
    if !enabled {
        return remove(&path);
    }
    let text = |s: &str| plist::Value::String(s.into());
    let mut agent = plist::Dictionary::new();
    agent.insert("Label".into(), text(&label));
    agent.insert(
        "ProgramArguments".into(),
        plist::Value::Array(vec![text(&executable.to_string_lossy()), text(ARGUMENT)]),
    );
    agent.insert("RunAtLoad".into(), plist::Value::Boolean(true));
    agent.insert("LimitLoadToSessionType".into(), text("Aqua"));
    agent.insert("ProcessType".into(), text("Interactive"));
    agent.insert(
        "AssociatedBundleIdentifiers".into(),
        plist::Value::Array(vec![text(identifier)]),
    );
    std::fs::create_dir_all(agents).map_err(|e| format!("Cannot add the login item: {e}"))?;
    plist::Value::Dictionary(agent)
        .to_file_xml(&path)
        .map_err(|e| format!("Cannot add the login item: {e}"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_login_argument_marks_a_login_launch() {
        assert!(requested(&["app".into(), ARGUMENT.into()]));
        assert!(!requested(&["app".into(), "--open".into()]));
    }

    #[test]
    fn the_autostart_entry_starts_this_executable_in_the_tray_and_can_be_removed() {
        use std::os::unix::fs::PermissionsExt;
        let config = tempfile::tempdir().unwrap();
        let autostart = config.path().join("autostart");
        let executable = Path::new("/home/user/Apps/Rhi \"zome\" $5 100%.AppImage");
        for (identifier, name, icon) in [
            ("com.example.app", "Rhizome", "rhizome"),
            ("com.example.app.dev", "Rhizome Dev", "rhizome-dev"),
        ] {
            set_autostart_in(&autostart, identifier, executable, true).unwrap();
            set_autostart_in(&autostart, identifier, executable, true).unwrap();
            let path = autostart.join(format!("{identifier}.desktop"));
            assert_eq!(
                std::fs::read_to_string(&path).unwrap(),
                format!(
                    r#"[Desktop Entry]
Type=Application
Name={name}
Comment=Run Rhizome scheduled tasks in the background
Exec=/usr/bin/env -- "/home/user/Apps/Rhi \\"zome\\" \\$5 100%%.AppImage" --login
TryExec=/home/user/Apps/Rhi "zome" $5 100%.AppImage
Icon={icon}
Terminal=false
X-GNOME-Autostart-enabled=true
X-Rhizome-Identifier={identifier}
"#
                )
            );
            let mode = std::fs::metadata(&path).unwrap().permissions().mode();
            assert_eq!(mode & 0o777, 0o644);
            set_autostart_in(&autostart, identifier, executable, false).unwrap();
            assert!(!path.exists());
            set_autostart_in(&autostart, identifier, executable, false).unwrap();
        }
        assert_eq!(std::fs::read_dir(&autostart).unwrap().count(), 0);
    }

    #[test]
    fn foreign_edited_or_symlinked_autostart_entries_are_preserved() {
        use std::os::unix::fs::symlink;
        let config = tempfile::tempdir().unwrap();
        let autostart = config.path().join("autostart");
        let identifier = "com.example.app";
        let path = autostart.join(format!("{identifier}.desktop"));
        let first = config.path().join("Rhizome-a.AppImage");
        let second = config.path().join("Rhizome-b.AppImage");
        std::fs::write(&first, b"first app").unwrap();
        std::fs::write(&second, b"second app").unwrap();

        // Another live installation's entry is left alone on enable, disable, and uninstall.
        set_autostart_in(&autostart, identifier, &first, true).unwrap();
        let original = std::fs::read(&path).unwrap();
        assert!(set_autostart_in(&autostart, identifier, &second, true).is_err());
        assert!(set_autostart_in(&autostart, identifier, &second, false).is_err());
        remove_owned_autostart_in(&autostart, identifier, &second).unwrap();
        assert_eq!(std::fs::read(&path).unwrap(), original);

        // An edited entry is left alone on enable, disable, and uninstall.
        let edited = b"[Desktop Entry]\nName=User autostart\n";
        std::fs::write(&path, edited).unwrap();
        assert!(set_autostart_in(&autostart, identifier, &first, true).is_err());
        assert!(set_autostart_in(&autostart, identifier, &first, false).is_err());
        remove_owned_autostart_in(&autostart, identifier, &first).unwrap();
        assert_eq!(std::fs::read(&path).unwrap(), edited);

        // A symlink is foreign and neither the link nor its target is touched.
        std::fs::remove_file(&path).unwrap();
        let target = config.path().join("foreign.desktop");
        std::fs::write(&target, b"foreign").unwrap();
        symlink(&target, &path).unwrap();
        assert!(set_autostart_in(&autostart, identifier, &first, true).is_err());
        assert!(set_autostart_in(&autostart, identifier, &first, false).is_err());
        remove_owned_autostart_in(&autostart, identifier, &first).unwrap();
        assert_eq!(std::fs::read_link(&path).unwrap(), target);
        assert_eq!(std::fs::read(&target).unwrap(), b"foreign");

        // An owned entry is removed by uninstall cleanup.
        std::fs::remove_file(&path).unwrap();
        set_autostart_in(&autostart, identifier, &first, true).unwrap();
        remove_owned_autostart_in(&autostart, identifier, &first).unwrap();
        assert!(!path.exists());
    }

    #[test]
    fn moved_appimage_autostart_entry_can_be_updated_disabled_and_removed() {
        let config = tempfile::tempdir().unwrap();
        let autostart = config.path().join("autostart");
        let identifier = "com.example.app";
        let path = autostart.join(format!("{identifier}.desktop"));
        let old = config.path().join("Downloads/Rhi\\zome.AppImage");
        let moved = config.path().join("Applications/Rhizome.AppImage");
        std::fs::create_dir_all(old.parent().unwrap()).unwrap();
        std::fs::create_dir_all(moved.parent().unwrap()).unwrap();
        std::fs::write(&old, b"app").unwrap();

        // Register from old path, then move the AppImage to the new path.
        set_autostart_in(&autostart, identifier, &old, true).unwrap();
        std::fs::rename(&old, &moved).unwrap();

        // Re-enabling from the moved path updates the stale autostart entry.
        set_autostart_in(&autostart, identifier, &moved, true).unwrap();
        assert_eq!(
            std::fs::read_to_string(&path).unwrap(),
            autostart_entry(identifier, &moved).unwrap()
        );

        // Disabling from the moved path removes a stale entry too.
        std::fs::write(&path, autostart_entry(identifier, &old).unwrap()).unwrap();
        set_autostart_in(&autostart, identifier, &moved, false).unwrap();
        assert!(!path.exists());

        // Uninstall cleanup also removes a stale entry after a move.
        std::fs::write(&path, autostart_entry(identifier, &old).unwrap()).unwrap();
        remove_owned_autostart_in(&autostart, identifier, &moved).unwrap();
        assert!(!path.exists());

        // Startup refresh updates a stale owned entry after a move, without
        // recreating an absent file or overwriting edited/live entries.
        refresh_owned_autostart_in(&autostart, identifier, &moved).unwrap();
        assert!(!path.exists());
        std::fs::write(&path, autostart_entry(identifier, &old).unwrap()).unwrap();
        refresh_owned_autostart_in(&autostart, identifier, &moved).unwrap();
        assert_eq!(
            std::fs::read_to_string(&path).unwrap(),
            autostart_entry(identifier, &moved).unwrap()
        );
        let edited = b"[Desktop Entry]\nName=User autostart\n";
        std::fs::write(&path, edited).unwrap();
        refresh_owned_autostart_in(&autostart, identifier, &moved).unwrap();
        assert_eq!(std::fs::read(&path).unwrap(), edited);

        let other = config.path().join("Other/Rhizome.AppImage");
        std::fs::create_dir_all(other.parent().unwrap()).unwrap();
        std::fs::write(&other, b"other live app").unwrap();
        let other_entry = autostart_entry(identifier, &other).unwrap();
        std::fs::write(&path, &other_entry).unwrap();
        refresh_owned_autostart_in(&autostart, identifier, &moved).unwrap();
        assert_eq!(std::fs::read_to_string(&path).unwrap(), other_entry);
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn the_login_item_starts_this_executable_menu_bar_only_and_can_be_removed() {
        let agents = tempfile::tempdir().unwrap();
        let executable = Path::new("/Applications/Rhizome.app/Contents/MacOS/rhizome-desktop");
        set_in(agents.path(), "com.example.app", true, executable).unwrap();
        let path = agents.path().join("com.example.app.login.plist");
        let agent = plist::Value::from_file(&path).unwrap();
        let agent = agent.as_dictionary().unwrap();
        assert_eq!(
            agent["ProgramArguments"],
            plist::Value::Array(vec![
                plist::Value::String(executable.to_string_lossy().into()),
                plist::Value::String("--login".into()),
            ])
        );
        assert_eq!(agent["RunAtLoad"], plist::Value::Boolean(true));
        set_in(agents.path(), "com.example.app", false, executable).unwrap();
        assert!(!path.exists());
        set_in(agents.path(), "com.example.app", false, executable).unwrap();
    }
}
