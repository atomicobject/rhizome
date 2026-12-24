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
pub fn set(identifier: &str, enabled: bool) -> Result<(), String> {
    use crate::installation;
    let config = std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .filter(|path| path.is_absolute());
    let config = match config {
        Some(path) => path,
        None => installation::account_home()?.join(".config"),
    };
    let executable = match enabled {
        true => Some(installation::durable_executable()?),
        false => None,
    };
    set_autostart_in(&config.join("autostart"), identifier, executable.as_deref())
}

/// Writes the autostart entry that launches `executable`, or removes it for
/// `None`.
#[cfg(any(target_os = "linux", test))]
fn set_autostart_in(
    autostart: &Path,
    identifier: &str,
    executable: Option<&Path>,
) -> Result<(), String> {
    use crate::installation::{executable_value, string_value};
    use std::{fs, io::Write, os::unix::fs::PermissionsExt};
    let path = autostart.join(format!("{identifier}.desktop"));
    let Some(executable) = executable else {
        return remove(&path);
    };
    let (name, icon) = match identifier.ends_with(".dev") {
        true => ("Rhizome Dev", "rhizome-dev"),
        false => ("Rhizome", "rhizome"),
    };
    // As in the applications-menu launcher, env takes a path GIO would refuse
    // as the command itself.
    let entry = format!(
        "[Desktop Entry]\nType=Application\nName={name}\nComment=Run Rhizome scheduled tasks in the background\nExec=/usr/bin/env -- {} {ARGUMENT}\nTryExec={}\nIcon={icon}\nTerminal=false\nX-GNOME-Autostart-enabled=true\n",
        executable_value(executable)?,
        string_value(&executable.to_string_lossy()),
    );
    let write = || -> std::io::Result<()> {
        fs::create_dir_all(autostart)?;
        let mut staged = tempfile::NamedTempFile::new_in(autostart)?;
        staged.write_all(entry.as_bytes())?;
        staged
            .as_file()
            .set_permissions(fs::Permissions::from_mode(0o644))?;
        staged.as_file().sync_all()?;
        staged.persist(&path)?;
        Ok(())
    };
    write().map_err(|e| format!("Cannot add the login item: {e}"))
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
            set_autostart_in(&autostart, identifier, Some(executable)).unwrap();
            set_autostart_in(&autostart, identifier, Some(executable)).unwrap();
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
"#
                )
            );
            let mode = std::fs::metadata(&path).unwrap().permissions().mode();
            assert_eq!(mode & 0o777, 0o644);
            set_autostart_in(&autostart, identifier, None).unwrap();
            assert!(!path.exists());
            set_autostart_in(&autostart, identifier, None).unwrap();
        }
        assert_eq!(std::fs::read_dir(&autostart).unwrap().count(), 0);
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
