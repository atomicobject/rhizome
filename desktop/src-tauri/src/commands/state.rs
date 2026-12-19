use super::discovery;
use crate::{
    bridge::{self, Failure, Request},
    state::{managed_executable, migrate, Library, Stored},
};
use serde_json::{json, Value};
use std::{
    collections::HashMap,
    path::PathBuf,
    sync::{
        atomic::{AtomicU64, Ordering},
        Arc,
    },
};
use tokio::sync::{Mutex, MutexGuard};

/// Serializes library file updates, command-line link changes, and each worktree's
/// open, trust, and setup work. Different worktrees never wait on each other.
pub struct Desktop {
    pub directory: PathBuf,
    library: Mutex<()>,
    /// Counts library saves since launch. Shells apply a library snapshot only
    /// when its revision is newer than the one they hold, so a snapshot that
    /// arrives late cannot restore an entry a later save removed.
    revision: AtomicU64,
    pub(super) global: Mutex<()>,
    /// Serializes changes to the preferences file.
    pub preferences: std::sync::Mutex<()>,
    pub omarchy: std::sync::Mutex<Option<crate::appearance::Palette>>,
    // ponytail: one small lock per worktree ever touched, never pruned.
    worktrees: std::sync::Mutex<HashMap<String, Arc<Mutex<()>>>>,
}

impl Desktop {
    pub fn new(directory: PathBuf) -> Self {
        Self {
            directory,
            library: Mutex::default(),
            revision: AtomicU64::new(0),
            global: Mutex::default(),
            preferences: std::sync::Mutex::default(),
            omarchy: std::sync::Mutex::default(),
            worktrees: std::sync::Mutex::default(),
        }
    }

    pub fn worktree(&self, path: &str) -> Arc<Mutex<()>> {
        self.worktrees
            .lock()
            .unwrap()
            .entry(path.into())
            .or_default()
            .clone()
    }

    /// Loads the library, migrating a version 1 folder library on first use.
    /// Hold the returned guard while changing and saving the library.
    pub async fn library(&self) -> Result<(MutexGuard<'_, ()>, Library), Failure> {
        let guard = self.library.lock().await;
        let bundled = bridge::sidecar()
            .ok()
            .and_then(|sidecar| super::app_executable_path(&sidecar).ok());
        let (mut library, migrated) = match Library::load(&self.directory)? {
            Stored::Current(library) => (library, false),
            Stored::Legacy(legacy) if legacy.folders.is_empty() => {
                let mut library = Library {
                    global_executable: legacy.global_executable,
                    ..Library::default()
                };
                library.forget_managed_executable(managed_executable().as_deref());
                (library, false)
            }
            Stored::Legacy(legacy) => {
                let mut found = vec![];
                for folder in &legacy.folders {
                    found.push(match self.discover(&folder.path, None).await {
                        Ok(value) => Some(discovery(&value)?),
                        Err(failure) if failure.code == "desktop_error" => return Err(failure),
                        Err(_) => None,
                    });
                }
                let mut library = migrate(legacy, &found);
                library.forget_managed_executable(managed_executable().as_deref());
                (library, true)
            }
        };
        if let Some(bundled) = bundled.as_deref() {
            library.follow_bundled_executable(bundled);
        }
        let mut needs_save = migrated;
        if !library.local_overrides_migrated {
            let mut entries = vec![];
            for repo in &library.repositories {
                for (worktree, exe) in &repo.executables {
                    entries.push(bridge::MigrateOverrideEntry {
                        folder: worktree.clone(),
                        executable: exe.clone(),
                        bundled: repo.bundled_executables.contains(worktree),
                    });
                }
            }
            if entries.is_empty() {
                library.local_overrides_migrated = true;
                needs_save = true;
            } else if let Ok(response) = bridge::call(
                &self.directory,
                Request {
                    operation: "local-override-migrate",
                    migrate_overrides: Some(&entries),
                    ..Request::default()
                },
                bridge::TIMEOUT,
            )
            .await
            {
                let confirmed: std::collections::BTreeSet<String> = response
                    .get("migrated")
                    .and_then(|value| value.as_array())
                    .into_iter()
                    .flatten()
                    .filter_map(|value| value.as_str().map(String::from))
                    .collect();
                if !confirmed.is_empty() {
                    for repo in &mut library.repositories {
                        for path in &confirmed {
                            repo.executables.remove(path);
                            repo.bundled_executables.remove(path);
                        }
                    }
                    needs_save = true;
                }
                if library
                    .repositories
                    .iter()
                    .all(|repo| repo.executables.is_empty())
                {
                    library.local_overrides_migrated = true;
                    needs_save = true;
                }
            }
        }
        if needs_save {
            self.store(&library)?;
        }
        Ok((guard, library))
    }

    /// Writes the library under the next revision and returns the snapshot
    /// shells receive. Hold the library guard.
    pub(super) fn store(&self, library: &Library) -> Result<Value, Failure> {
        library.save(&self.directory)?;
        self.revision.fetch_add(1, Ordering::SeqCst);
        Ok(self.snapshot(library))
    }

    /// The library as shells receive it, with the revision of the last save.
    /// Hold the library guard, so the revision is the one that wrote it.
    pub fn snapshot(&self, library: &Library) -> Value {
        let mut snapshot = json!(library);
        snapshot["revision"] = self.revision.load(Ordering::SeqCst).into();
        snapshot
    }

    pub async fn discover(&self, path: &str, primary: Option<&str>) -> Result<Value, Failure> {
        bridge::call(
            &self.directory,
            Request {
                operation: "repository",
                folder: Some(path),
                primary,
                ..Request::default()
            },
            bridge::TIMEOUT,
        )
        .await
    }
}
