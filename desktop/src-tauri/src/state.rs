use crate::{
    appearance::{Appearance, Theme},
    zoom::Zoom,
};
use serde::{de::DeserializeOwned, Deserialize, Serialize};
use std::{
    collections::{BTreeMap, BTreeSet},
    fs,
    io::Write,
    path::{Path, PathBuf},
};

const LIBRARY: &str = "library.json";
const LEGACY: &str = "folders.json";
const SESSION: &str = "session.json";
const PREFERENCES: &str = "preferences.json";

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Folder {
    pub id: String,
    pub path: String,
    pub name: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub executable: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub last_opened: Option<u64>,
}

/// The version 1 folder library, read only for migration.
#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Registry {
    pub version: u8,
    pub folders: Vec<Folder>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub global_executable: Option<String>,
}

/// A repository is identified by its canonical common Git directory, or by its
/// folder outside Git. Worktree paths key per-worktree settings.
#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Repository {
    pub id: String,
    pub root: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub primary: Option<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub executables: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "BTreeSet::is_empty")]
    pub bundled_executables: BTreeSet<String>,
    #[serde(default)]
    pub acknowledged: BTreeSet<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_opened: Option<u64>,
    /// The app version whose offer to advance this repository's pin was
    /// dismissed; a newer app offers again.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pin_offer_dismissed: Option<String>,
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Library {
    pub version: u8,
    pub repositories: Vec<Repository>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub global_executable: Option<String>,
    /// True once app-following choices are tracked explicitly in
    /// `Repository::bundled_executables`, so an explicit older companion image
    /// picked later is never silently rewritten on load.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub bundled_executables_tracked: bool,
    /// True once legacy per-worktree `executables` were migrated into the
    /// shared `~/.config/rhizome/local-overrides/` store.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub local_overrides_migrated: bool,
}

impl Default for Library {
    fn default() -> Self {
        Self {
            version: 3,
            repositories: vec![],
            global_executable: None,
            bundled_executables_tracked: false,
            local_overrides_migrated: false,
        }
    }
}

/// What the bridge reports about a repository: its identity and worktrees.
#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Discovery {
    pub id: String,
    pub root: String,
    pub name: String,
    pub primary: String,
    /// The vault's folder below each Git worktree root, for a subfolder vault.
    #[serde(default)]
    pub subpath: String,
    pub worktrees: Vec<DiscoveredWorktree>,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DiscoveredWorktree {
    pub path: String,
    #[serde(default)]
    pub configured: bool,
    #[serde(default)]
    pub trust_required: bool,
    #[serde(default)]
    pub has_database: bool,
    #[serde(default)]
    pub error: Option<String>,
}

pub enum Stored {
    Current(Library),
    Legacy(Registry),
}

fn read<T: DeserializeOwned>(file: &Path, label: &str) -> Result<Option<T>, String> {
    let data = match fs::read(file) {
        Ok(data) => data,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(format!("Cannot read {label}: {error}")),
    };
    serde_json::from_slice(&data)
        .map(Some)
        .map_err(|error| format!("{label} is invalid. Your file has been preserved: {error}"))
}

fn write<T: Serialize>(directory: &Path, name: &str, value: &T) -> Result<(), String> {
    fs::create_dir_all(directory).map_err(|e| format!("Cannot create app data: {e}"))?;
    let mut pending = tempfile::NamedTempFile::new_in(directory).map_err(|e| e.to_string())?;
    serde_json::to_writer_pretty(&mut pending, value).map_err(|e| e.to_string())?;
    pending.write_all(b"\n").map_err(|e| e.to_string())?;
    pending.as_file().sync_all().map_err(|e| e.to_string())?;
    pending
        .persist(directory.join(name))
        .map_err(|e| format!("Cannot save {name}: {e}"))?;
    Ok(())
}

fn absolute(path: &str) -> bool {
    Path::new(path).is_absolute()
}

impl Registry {
    fn validate(self) -> Result<Self, String> {
        if self.version != 1 {
            return Err(
                "Saved folders use an unsupported format. Your file has been preserved.".into(),
            );
        }
        if self
            .folders
            .iter()
            .any(|f| !absolute(&f.path) || !valid_id(&f.id))
        {
            return Err(
                "Saved folder has an invalid path or identifier. Your file has been preserved."
                    .into(),
            );
        }
        Ok(self)
    }
}

/// Where earlier app versions installed their managed `rzm`.
pub fn managed_executable() -> Option<PathBuf> {
    std::env::var_os("HOME").map(|home| Path::new(&home).join(".local/bin/rzm"))
}

impl Library {
    /// Reads `library.json`, falling back to a version 1 `folders.json` that the
    /// caller migrates. The legacy file is never modified.
    pub fn load(directory: &Path) -> Result<Stored, String> {
        if let Some(library) = read::<Self>(&directory.join(LIBRARY), "Saved repositories")? {
            let managed = managed_executable();
            return library
                .validate()
                .map(|library| library.upgrade(managed.as_deref()))
                .map(Stored::Current);
        }
        Ok(Stored::Legacy(
            read::<Registry>(&directory.join(LEGACY), "Saved folders")?
                .map(Registry::validate)
                .transpose()?
                .unwrap_or(Registry {
                    version: 1,
                    ..Registry::default()
                }),
        ))
    }

    /// Version 2 apps installed `~/.local/bin/rzm` and saved it as the global
    /// executable. Version 3 bundles its own, so that saved choice is cleared
    /// once; a choice saved by version 3 is kept.
    fn upgrade(mut self, managed: Option<&Path>) -> Self {
        if self.version == 2 {
            self.forget_managed_executable(managed);
            self.version = 3;
        }
        self
    }

    /// Resolves saved app companion paths to this launch's companion before
    /// the library is used by the shell, a window open, or the task host.
    pub fn follow_bundled_executable(&mut self, current: &str) {
        if !self.bundled_executables_tracked {
            for repository in &mut self.repositories {
                for (worktree, executable) in &repository.executables {
                    if crate::installation::same_image_store_choice(
                        Path::new(executable),
                        Path::new(current),
                    ) {
                        repository.bundled_executables.insert(worktree.clone());
                    }
                }
            }
            self.bundled_executables_tracked = true;
        }
        for repository in &mut self.repositories {
            for worktree in &repository.bundled_executables {
                repository
                    .executables
                    .insert(worktree.clone(), current.into());
            }
        }
    }

    /// Clears a global executable saved by the removed managed install.
    pub fn forget_managed_executable(&mut self, managed: Option<&Path>) {
        if managed.is_some_and(|m| self.global_executable.as_deref().map(Path::new) == Some(m)) {
            self.global_executable = None;
        }
    }

    fn validate(self) -> Result<Self, String> {
        if !matches!(self.version, 2 | 3) {
            return Err(
                "Saved repositories use an unsupported format. Your file has been preserved."
                    .into(),
            );
        }
        let paths_valid = |r: &Repository| {
            absolute(&r.root)
                && r.primary.as_deref().map_or(true, absolute)
                && r.executables
                    .iter()
                    .all(|(k, v)| absolute(k) && absolute(v))
                && r.bundled_executables.iter().all(|p| absolute(p))
                && r.acknowledged.iter().all(|p| absolute(p))
        };
        if self
            .repositories
            .iter()
            .any(|r| !valid_id(&r.id) || !paths_valid(r))
        {
            return Err(
                "Saved repository has an invalid path or identifier. Your file has been preserved."
                    .into(),
            );
        }
        Ok(self)
    }

    pub fn save(&self, directory: &Path) -> Result<(), String> {
        write(directory, LIBRARY, self)
    }

    pub fn repository(&self, id: &str) -> Result<&Repository, String> {
        self.repositories
            .iter()
            .find(|r| r.id == id)
            .ok_or_else(|| "This repository is no longer in your library.".into())
    }

    pub fn repository_mut(&mut self, id: &str) -> Result<&mut Repository, String> {
        self.repositories
            .iter_mut()
            .find(|r| r.id == id)
            .ok_or_else(|| "This repository is no longer in your library.".into())
    }

    /// Adds a newly discovered repository, acknowledging the worktrees present
    /// now. An existing entry with the same identity keeps its settings. Returns
    /// whether the library changed.
    pub fn add(&mut self, found: &Discovery) -> bool {
        if self.adopt(found) {
            return true;
        }
        if self.repositories.iter().any(|r| r.id == found.id) {
            return false;
        }
        self.repositories.push(Repository::discovered(found));
        true
    }

    /// Merges entries saved under another identity for one of the discovered
    /// repository's worktrees, such as a version 1 folder that was unavailable
    /// during migration, into that repository's entry, keeping their
    /// executables and recency. The merged entry takes the first one's place.
    /// Returns false when there is nothing to merge.
    pub fn adopt(&mut self, found: &Discovery) -> bool {
        let worktrees: BTreeSet<&str> = found.worktrees.iter().map(|w| w.path.as_str()).collect();
        let stale = |r: &Repository| r.id != found.id && worktrees.contains(r.root.as_str());
        if !self.repositories.iter().any(stale) {
            return false;
        }
        let at = self
            .repositories
            .iter()
            .position(|r| r.id == found.id || stale(r))
            .unwrap_or_default();
        let mut merged = self
            .repositories
            .iter()
            .find(|r| r.id == found.id)
            .cloned()
            .unwrap_or_else(|| Repository::discovered(found));
        for legacy in self.repositories.iter().filter(|r| stale(r)) {
            for (path, executable) in &legacy.executables {
                if let std::collections::btree_map::Entry::Vacant(entry) =
                    merged.executables.entry(path.clone())
                {
                    entry.insert(executable.clone());
                    if legacy.bundled_executables.contains(path) {
                        merged.bundled_executables.insert(path.clone());
                    }
                }
            }
            merged
                .acknowledged
                .extend(legacy.acknowledged.iter().cloned());
            merged.last_opened = merged.last_opened.max(legacy.last_opened);
            merged.primary = merged.primary.take().or_else(|| legacy.primary.clone());
        }
        self.repositories.retain(|r| r.id != found.id && !stale(r));
        self.repositories.insert(at, merged);
        true
    }
}

impl Repository {
    fn discovered(found: &Discovery) -> Self {
        Self {
            id: found.id.clone(),
            root: found.root.clone(),
            name: found.name.clone(),
            acknowledged: found.worktrees.iter().map(|w| w.path.clone()).collect(),
            ..Self::default()
        }
    }
}

/// Converts version 1 folders into repositories. Folders that resolve to one
/// repository merge; folders that cannot be resolved stay as their own entry.
pub fn migrate(legacy: Registry, found: &[Option<Discovery>]) -> Library {
    let mut library = Library {
        global_executable: legacy.global_executable,
        ..Library::default()
    };
    for (folder, found) in legacy.folders.into_iter().zip(found) {
        let identity = match found {
            Some(found) => found.clone(),
            None => Discovery {
                id: folder.id.clone(),
                root: folder.path.clone(),
                name: folder.name.clone(),
                primary: folder.path.clone(),
                subpath: String::new(),
                worktrees: vec![],
            },
        };
        library.add(&identity);
        let repository = library.repository_mut(&identity.id).unwrap();
        repository.acknowledged.insert(folder.path.clone());
        if let Some(executable) = folder.executable {
            repository.executables.insert(folder.path, executable);
        }
        repository.last_opened = repository.last_opened.max(folder.last_opened);
    }
    library
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WindowSession {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub x: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub y: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub width: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub height: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repository: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub worktree: Option<String>,
    #[serde(
        default,
        deserialize_with = "lenient",
        skip_serializing_if = "Option::is_none"
    )]
    pub page: Option<String>,
    #[serde(
        default,
        deserialize_with = "lenient",
        skip_serializing_if = "BTreeMap::is_empty"
    )]
    pub view_state: BTreeMap<String, String>,
}

/// The page and view state a window left in one worktree, restored when a
/// window next selects that worktree.
#[derive(Clone, Debug, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RememberedView {
    pub repository: String,
    pub worktree: String,
    #[serde(
        default,
        deserialize_with = "lenient",
        skip_serializing_if = "Option::is_none"
    )]
    pub page: Option<String>,
    #[serde(
        default,
        deserialize_with = "lenient",
        skip_serializing_if = "BTreeMap::is_empty"
    )]
    pub view_state: BTreeMap<String, String>,
}

#[derive(Debug, Default, Deserialize, Serialize)]
pub struct Session {
    pub windows: Vec<WindowSession>,
    /// The last window closed while no other was open, restored when the app
    /// next has no windows to restore.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub closed: Option<WindowSession>,
    /// `windows` were stashed by Quit Rhizome or kept from a launch that
    /// opened none, rather than open when this was saved.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub pending: bool,
    /// The view each worktree was last left with, least recent first.
    #[serde(
        default,
        deserialize_with = "lenient",
        skip_serializing_if = "Vec::is_empty"
    )]
    pub views: Vec<RememberedView>,
}

impl Session {
    /// An unreadable session restores one default window; it holds no user data.
    pub fn load(directory: &Path) -> Self {
        read(&directory.join(SESSION), "Session")
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn save(&self, directory: &Path) -> Result<(), String> {
        write(directory, SESSION, self)
    }
}

/// App preferences kept apart from `library.json`, whose strict format an older
/// app could not read after a downgrade. Unknown fields are ignored for the same
/// reason, and a field this app cannot read takes its default.
#[derive(Debug, Default, PartialEq, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Preferences {
    #[serde(deserialize_with = "lenient")]
    pub render_profiling: bool,
    #[serde(deserialize_with = "lenient", skip_serializing_if = "Option::is_none")]
    pub theme: Option<Theme>,
    #[serde(deserialize_with = "lenient")]
    pub appearance: Appearance,
    /// The workbench sidebar's state in every window (SPEC-0128).
    #[serde(deserialize_with = "lenient")]
    pub sidebar_collapsed: bool,
    /// macOS and Linux: Quit closes windows and keeps the tray host (SPEC-0104 US8).
    #[serde(deserialize_with = "lenient")]
    pub keep_in_menu_bar: On,
    #[serde(deserialize_with = "lenient")]
    pub launch_at_login: bool,
    /// The one-time notice that Quit Rhizome keeps the tray host.
    #[serde(deserialize_with = "lenient")]
    pub menu_bar_notice_shown: bool,
    /// The display size of every window.
    #[serde(deserialize_with = "lenient")]
    pub zoom: Zoom,
}

/// A setting that is on until the person turns it off.
#[derive(Clone, Copy, Debug, PartialEq, Deserialize, Serialize)]
#[serde(transparent)]
pub struct On(pub bool);

impl Default for On {
    fn default() -> Self {
        Self(true)
    }
}

/// Reads a field, or its default when the value is one a newer app wrote.
fn lenient<'de, D: serde::Deserializer<'de>, T: DeserializeOwned + Default>(
    deserializer: D,
) -> Result<T, D::Error> {
    let value = serde_json::Value::deserialize(deserializer)?;
    Ok(serde_json::from_value(value).unwrap_or_default())
}

impl Preferences {
    /// An unreadable file means the defaults; it holds nothing worth preserving.
    pub fn load(directory: &Path) -> Self {
        read(&directory.join(PREFERENCES), "Preferences")
            .ok()
            .flatten()
            .unwrap_or_default()
    }

    pub fn save(&self, directory: &Path) -> Result<(), String> {
        write(directory, PREFERENCES, self)
    }
}

pub fn valid_id(id: &str) -> bool {
    id.len() == 64 && id.bytes().all(|c| c.is_ascii_hexdigit())
}

pub fn data_directory(default: PathBuf) -> Result<PathBuf, String> {
    match std::env::var_os("RHIZOME_DESKTOP_DATA_DIR") {
        Some(value) => {
            let path = PathBuf::from(value);
            if !path.is_absolute() {
                return Err("RHIZOME_DESKTOP_DATA_DIR must be absolute.".into());
            }
            Ok(path)
        }
        None => Ok(default),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn folder(id: char, path: &str, executable: Option<&str>, last_opened: Option<u64>) -> Folder {
        Folder {
            id: id.to_string().repeat(64),
            path: path.into(),
            name: Path::new(path)
                .file_name()
                .unwrap()
                .to_str()
                .unwrap()
                .into(),
            executable: executable.map(Into::into),
            last_opened,
        }
    }

    fn discovery(id: char, root: &str, worktrees: &[&str]) -> Discovery {
        Discovery {
            id: id.to_string().repeat(64),
            root: root.into(),
            name: "project".into(),
            primary: worktrees[0].into(),
            subpath: String::new(),
            worktrees: worktrees
                .iter()
                .map(|p| DiscoveredWorktree {
                    path: (*p).into(),
                    configured: true,
                    trust_required: false,
                    has_database: false,
                    error: None,
                })
                .collect(),
        }
    }

    #[test]
    fn worktree_folders_merge_into_one_repository_when_migrating() {
        let legacy = Registry {
            version: 1,
            folders: vec![
                folder('a', "/work/project", None, Some(10)),
                folder('b', "/work/project-feature", Some("/tools/rzm"), Some(30)),
                folder('c', "/gone/notes", Some("/tools/old"), Some(20)),
            ],
            global_executable: Some("/usr/local/bin/rzm".into()),
        };
        let repo = discovery(
            'd',
            "/work/project/.git",
            &[
                "/work/project",
                "/work/project-feature",
                "/work/project-new",
            ],
        );
        let library = migrate(legacy, &[Some(repo.clone()), Some(repo), None]);
        assert_eq!(
            library.global_executable.as_deref(),
            Some("/usr/local/bin/rzm")
        );
        assert_eq!(library.repositories.len(), 2);
        let merged = &library.repositories[0];
        assert_eq!(merged.id, "d".repeat(64));
        assert_eq!(merged.root, "/work/project/.git");
        assert_eq!(merged.last_opened, Some(30));
        assert_eq!(
            merged.executables,
            BTreeMap::from([("/work/project-feature".into(), "/tools/rzm".into())])
        );
        assert!(merged.acknowledged.contains("/work/project-new"));
        let missing = &library.repositories[1];
        assert_eq!(missing.id, "c".repeat(64));
        assert_eq!(missing.root, "/gone/notes");
        assert_eq!(missing.executables["/gone/notes"], "/tools/old");
        assert_eq!(missing.last_opened, Some(20));
    }

    #[test]
    fn an_unavailable_legacy_folder_merges_once_it_resolves() {
        let legacy = Registry {
            version: 1,
            folders: vec![
                folder('a', "/work/project", None, Some(10)),
                folder('n', "/work/notes", None, Some(5)),
                folder('b', "/work/project-feature", Some("/tools/rzm"), Some(30)),
            ],
            global_executable: None,
        };
        let repo = discovery(
            'd',
            "/work/project/.git",
            &["/work/project", "/work/project-feature"],
        );
        let mut library = migrate(legacy, &[Some(repo.clone()), None, None]);
        assert_eq!(library.repositories.len(), 3);
        assert!(library.adopt(&repo));
        assert!(!library.adopt(&repo), "nothing is left to merge");
        let ids: Vec<_> = library.repositories.iter().map(|r| &r.id[..1]).collect();
        assert_eq!(ids, ["d", "n"]);
        let merged = &library.repositories[0];
        assert_eq!(merged.last_opened, Some(30));
        assert_eq!(merged.executables["/work/project-feature"], "/tools/rzm");
        assert!(merged.acknowledged.contains("/work/project-feature"));
    }

    #[test]
    fn adding_a_worktree_merges_its_unresolved_legacy_entry() {
        let mut library = migrate(
            Registry {
                version: 1,
                folders: vec![
                    folder('n', "/work/notes", None, None),
                    folder('b', "/work/project-feature", Some("/tools/rzm"), Some(30)),
                ],
                global_executable: None,
            },
            &[None, None],
        );
        let repo = discovery(
            'd',
            "/work/project/.git",
            &[
                "/work/project",
                "/work/project-feature",
                "/work/project-new",
            ],
        );
        assert!(library.add(&repo));
        assert_eq!(library.repositories.len(), 2);
        let merged = &library.repositories[1];
        assert_eq!(merged.id, "d".repeat(64));
        assert_eq!(merged.root, "/work/project/.git");
        assert_eq!(merged.last_opened, Some(30));
        assert_eq!(merged.executables["/work/project-feature"], "/tools/rzm");
        assert!(merged.acknowledged.contains("/work/project-new"));
        assert!(!library.add(&repo));
    }

    #[test]
    fn legacy_file_is_read_but_never_rewritten() {
        let directory = tempfile::tempdir().unwrap();
        let legacy = serde_json::json!({"version":1,"folders":[{"id":"a".repeat(64),"path":directory.path().join("project"),"name":"project","lastOpened":4}]}).to_string();
        fs::write(directory.path().join(LEGACY), &legacy).unwrap();
        let Stored::Legacy(registry) = Library::load(directory.path()).unwrap() else {
            panic!("expected the legacy library");
        };
        migrate(registry, &[None]).save(directory.path()).unwrap();
        assert_eq!(
            fs::read_to_string(directory.path().join(LEGACY)).unwrap(),
            legacy
        );
        let Stored::Current(library) = Library::load(directory.path()).unwrap() else {
            panic!("expected the migrated library");
        };
        assert_eq!(library.repositories[0].last_opened, Some(4));
    }

    #[test]
    fn adding_a_known_repository_keeps_its_settings() {
        let mut library = Library::default();
        let found = discovery('a', "/work/project/.git", &["/work/project"]);
        library.add(&found);
        library.repositories[0].primary = Some("/work/project".into());
        library.add(&discovery(
            'a',
            "/work/project/.git",
            &["/work/project", "/work/other"],
        ));
        assert_eq!(library.repositories.len(), 1);
        assert_eq!(
            library.repositories[0].primary.as_deref(),
            Some("/work/project")
        );
        assert!(!library.repositories[0].acknowledged.contains("/work/other"));
    }

    #[test]
    fn missing_repository_survives_save_and_reload() {
        let directory = tempfile::tempdir().unwrap();
        let missing = directory.path().join("no-longer-mounted").join("project");
        assert!(!missing.exists());
        let missing = missing.to_str().unwrap();
        let mut library = Library::default();
        library.add(&discovery('a', missing, &[missing]));
        library.save(directory.path()).unwrap();
        let Stored::Current(loaded) = Library::load(directory.path()).unwrap() else {
            panic!("expected the saved library");
        };
        assert_eq!(loaded.repositories, library.repositories);
    }

    #[test]
    fn saved_companion_images_follow_the_current_app_without_changing_other_choices() {
        let directory = tempfile::tempdir().unwrap();
        let images = directory.path().join("com.atomicobject.rhizome/images");
        let binary = if cfg!(windows) { "rzm.exe" } else { "rzm" };
        let current = images.join("a".repeat(64)).join(binary);
        let previous = images.join("b".repeat(64)).join(binary);
        let dev = directory
            .path()
            .join("com.atomicobject.rhizome.dev/images")
            .join("c".repeat(64))
            .join(binary);
        let custom = directory.path().join("custom").join(binary);
        let selection = |folder: &str, executable: &Path| {
            (
                directory.path().join(folder).to_str().unwrap().to_string(),
                executable.to_str().unwrap().to_string(),
            )
        };
        let mut library = Library {
            repositories: vec![Repository {
                executables: BTreeMap::from([
                    selection("app", &previous),
                    selection("dev", &dev),
                    selection("custom", &custom),
                ]),
                ..Repository::default()
            }],
            ..Library::default()
        };
        library.follow_bundled_executable(current.to_str().unwrap());
        assert_eq!(
            library.repositories[0].executables,
            BTreeMap::from([
                selection("app", &current),
                selection("dev", &dev),
                selection("custom", &custom),
            ])
        );
    }

    #[test]
    fn version_2_drops_only_the_managed_global_executable() {
        let managed = Path::new("/Users/u/.local/bin/rzm");
        let library = |version, global: &str| Library {
            version,
            global_executable: Some(global.into()),
            ..Library::default()
        };
        let upgraded = library(2, "/Users/u/.local/bin/rzm").upgrade(Some(managed));
        assert_eq!((upgraded.version, upgraded.global_executable), (3, None));
        let kept = library(2, "/opt/homebrew/bin/rzm").upgrade(Some(managed));
        assert_eq!(
            kept.global_executable.as_deref(),
            Some("/opt/homebrew/bin/rzm")
        );
        let chosen = library(3, "/Users/u/.local/bin/rzm").upgrade(Some(managed));
        assert_eq!(
            chosen.global_executable.as_deref(),
            Some("/Users/u/.local/bin/rzm")
        );
    }

    #[test]
    fn migrated_version_1_libraries_also_forget_the_managed_executable() {
        let managed = Path::new("/Users/u/.local/bin/rzm");
        let mut library = Library {
            global_executable: Some("/Users/u/.local/bin/rzm".into()),
            ..Library::default()
        };
        library.forget_managed_executable(Some(managed));
        assert_eq!(library.global_executable, None);
        let mut chosen = Library {
            global_executable: Some("/opt/homebrew/bin/rzm".into()),
            ..Library::default()
        };
        chosen.forget_managed_executable(Some(managed));
        assert_eq!(
            chosen.global_executable.as_deref(),
            Some("/opt/homebrew/bin/rzm")
        );
    }

    #[test]
    fn corruption_and_unknown_versions_are_not_overwritten() {
        for (name, contents) in [
            (LIBRARY, "broken"),
            (LIBRARY, "{\"version\":4,\"repositories\":[]}"),
            (LEGACY, "broken"),
            (LEGACY, "{\"version\":2,\"folders\":[]}"),
        ] {
            let directory = tempfile::tempdir().unwrap();
            let file = directory.path().join(name);
            fs::write(&file, contents).unwrap();
            assert!(
                Library::load(directory.path()).is_err(),
                "{name} {contents}"
            );
            assert_eq!(fs::read_to_string(file).unwrap(), contents);
        }
    }

    #[test]
    fn preferences_default_off_and_survive_save_and_reload() {
        let directory = tempfile::tempdir().unwrap();
        assert!(!Preferences::load(directory.path()).render_profiling);
        Preferences {
            render_profiling: true,
            ..Preferences::default()
        }
        .save(directory.path())
        .unwrap();
        assert!(Preferences::load(directory.path()).render_profiling);
        // A newer app's fields do not stop an older app from reading the file.
        fs::write(
            directory.path().join(PREFERENCES),
            "{\"renderProfiling\":true,\"later\":1}",
        )
        .unwrap();
        assert!(Preferences::load(directory.path()).render_profiling);
    }

    #[test]
    fn appearance_settings_tolerate_missing_unknown_and_newer_values() {
        let directory = tempfile::tempdir().unwrap();
        let file = directory.path().join(PREFERENCES);
        assert_eq!(Preferences::load(directory.path()), Preferences::default());
        fs::write(&file, r#"{"theme":"spruce","appearance":"dark","later":1}"#).unwrap();
        let saved = Preferences::load(directory.path());
        assert_eq!(
            (saved.theme, saved.appearance),
            (Some(Theme::Spruce), Appearance::Dark)
        );
        assert!(!saved.render_profiling);
        // A theme a newer app added falls back alone; the other fields stand.
        fs::write(
            &file,
            r#"{"theme":"teal","appearance":"light","renderProfiling":true}"#,
        )
        .unwrap();
        let saved = Preferences::load(directory.path());
        assert_eq!(
            saved,
            Preferences {
                render_profiling: true,
                appearance: Appearance::Light,
                ..Preferences::default()
            }
        );
    }

    #[test]
    fn the_menu_bar_keeps_rhizome_running_until_turned_off() {
        let directory = tempfile::tempdir().unwrap();
        let file = directory.path().join(PREFERENCES);
        let saved = Preferences::load(directory.path());
        assert!(saved.keep_in_menu_bar.0, "on by default");
        assert!(!saved.launch_at_login && !saved.menu_bar_notice_shown);
        Preferences {
            keep_in_menu_bar: On(false),
            ..Preferences::default()
        }
        .save(directory.path())
        .unwrap();
        assert!(!Preferences::load(directory.path()).keep_in_menu_bar.0);
        fs::write(&file, r#"{"keepInMenuBar":"no","launchAtLogin":true}"#).unwrap();
        let saved = Preferences::load(directory.path());
        assert!(
            saved.keep_in_menu_bar.0,
            "an unreadable value keeps the default"
        );
        assert!(saved.launch_at_login);
    }

    #[test]
    fn the_display_size_round_trips_and_an_unknown_one_is_actual_size() {
        let directory = tempfile::tempdir().unwrap();
        let file = directory.path().join(PREFERENCES);
        let zoom = Zoom::try_from(125).unwrap();
        Preferences {
            zoom,
            ..Preferences::default()
        }
        .save(directory.path())
        .unwrap();
        assert!(fs::read_to_string(&file).unwrap().contains("\"zoom\": 125"));
        assert_eq!(Preferences::load(directory.path()).zoom, zoom);
        for unknown in ["0", "101", "-50", "\"big\""] {
            fs::write(&file, format!(r#"{{"zoom":{unknown},"theme":"slate"}}"#)).unwrap();
            let saved = Preferences::load(directory.path());
            assert_eq!(
                (saved.zoom, saved.theme),
                (Zoom::default(), Some(Theme::Slate))
            );
        }
    }

    #[test]
    fn the_sidebar_preference_defaults_to_shown_and_round_trips() {
        let directory = tempfile::tempdir().unwrap();
        let file = directory.path().join(PREFERENCES);
        assert!(!Preferences::load(directory.path()).sidebar_collapsed);
        Preferences {
            sidebar_collapsed: true,
            ..Preferences::default()
        }
        .save(directory.path())
        .unwrap();
        assert!(fs::read_to_string(&file)
            .unwrap()
            .contains("\"sidebarCollapsed\": true"));
        assert!(Preferences::load(directory.path()).sidebar_collapsed);
        fs::write(&file, r#"{"sidebarCollapsed":"yes","theme":"slate"}"#).unwrap();
        let saved = Preferences::load(directory.path());
        assert_eq!(
            (saved.sidebar_collapsed, saved.theme),
            (false, Some(Theme::Slate))
        );
    }
}
