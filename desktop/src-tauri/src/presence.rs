use crate::{
    bridge::{self, Failure, RepositoryRef, Request},
    commands::{self, discovery, Desktop},
    pane::{Panes, Supervise},
    pipeline,
    state::{Discovery, Library},
};
use serde::Deserialize;
use serde_json::{json, Value};
use std::{
    collections::{BTreeMap, BTreeSet},
    future::Future,
    sync::{
        atomic::{AtomicBool, Ordering},
        Mutex,
    },
    time::{Duration, Instant, SystemTime},
};
use tauri::{AppHandle, Manager};
use tokio::sync::Notify;

const POLL: Duration = Duration::from_secs(3);
/// Between polls while nothing is changing. Focus, library changes, and opens
/// still poll at once through `refresh`.
const IDLE: Duration = Duration::from_secs(20);
const DISCOVERY: Duration = Duration::from_secs(30);
const TIMEOUT: Duration = Duration::from_secs(20);

#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub enum State {
    Running,
    Starting,
    Stopped,
}

/// A worktree's runtime as the bridge verified it. `url` is present only for
/// a running runtime whose identity and loopback origin were checked.
#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct Runtime {
    pub state: State,
    #[serde(default)]
    pub mode: Option<String>,
    #[serde(default)]
    pub pid: Option<i64>,
    #[serde(default)]
    pub run_id: Option<String>,
    #[serde(default)]
    pub url: Option<String>,
    #[serde(default)]
    pub version: Option<String>,
    #[serde(default)]
    pub build_id: Option<String>,
    #[serde(default)]
    pub build: Option<Value>,
    #[serde(default)]
    pub provider_access: Option<Vec<Value>>,
    /// The executable the runtime's manifest records, so the shell can say
    /// which `rzm` serves a worktree.
    #[serde(default)]
    pub executable: Option<String>,
}

#[derive(Default, Deserialize)]
struct Status {
    #[serde(default)]
    repositories: Vec<Found>,
    runtimes: BTreeMap<String, Runtime>,
}

#[derive(Deserialize)]
struct Found {
    repository: Option<Value>,
    error: Option<Failure>,
}

#[derive(Default)]
struct Snapshot {
    /// Library repository id to `{"info": discovery}` or `{"error": failure}`.
    repositories: BTreeMap<String, Value>,
    runtimes: BTreeMap<String, Runtime>,
    discovered: Option<Instant>,
    published: Option<Value>,
}

/// An executable's size and modification time; `None` while missing.
type Stamp = Option<(u64, SystemTime)>;

fn stamp(path: &str) -> Stamp {
    let metadata = std::fs::metadata(path).ok()?;
    Some((metadata.len(), metadata.modified().ok()?))
}

#[derive(Default)]
struct Build {
    stamp: Stamp,
    changed: bool,
}

/// Records each selected executable's stamp and returns the builds that changed
/// and then held still for a poll, so a build still being written waits. A
/// build seen for the first time is the one already running.
fn settled(builds: &mut BTreeMap<String, Build>, current: BTreeMap<String, Stamp>) -> Vec<String> {
    builds.retain(|path, _| current.contains_key(path));
    let mut ready = vec![];
    for (path, stamp) in current {
        let build = builds.entry(path.clone()).or_insert(Build {
            stamp,
            changed: false,
        });
        if build.stamp != stamp {
            build.stamp = stamp;
            build.changed = true;
        } else if build.changed && stamp.is_some() {
            build.changed = false;
            ready.push(path);
        }
    }
    ready
}

#[derive(Clone, PartialEq, Eq)]
struct BuildTarget {
    repository: String,
    authority: Option<String>,
    executable: String,
    development: bool,
    switched: bool,
}

fn same_executable(a: &str, b: &str) -> bool {
    a == b
        || std::fs::canonicalize(a)
            .ok()
            .zip(std::fs::canonicalize(b).ok())
            .is_some_and(|(a, b)| a == b)
}

/// The app-wide view of repositories and runtimes. One loop polls it for every
/// window, so status polls never overlap and one bridge process serves a tick.
pub struct Presence {
    wake: Notify,
    discover: AtomicBool,
    snapshot: Mutex<Snapshot>,
    /// Builds that discovered worktrees select, by executable path.
    builds: Mutex<BTreeMap<String, Build>>,
    /// Last observed (authority, selected executable path) per worktree so
    /// switching overrides/authority or updating an immutable image triggers a
    /// headless restart.
    selected_paths: Mutex<BTreeMap<String, (Option<String>, String)>>,
    /// Worktrees whose runtime was starting when its selected build changed.
    waiting: Mutex<BTreeMap<String, BuildTarget>>,
}

impl Default for Presence {
    fn default() -> Self {
        Self {
            wake: Notify::new(),
            discover: AtomicBool::new(true),
            snapshot: Mutex::default(),
            builds: Mutex::default(),
            selected_paths: Mutex::default(),
            waiting: Mutex::default(),
        }
    }
}

impl Presence {
    /// Polls status soon. Requests during a poll coalesce into one more poll.
    pub fn refresh(&self) {
        self.wake.notify_one();
    }

    /// Rediscovers worktrees on the next poll, and polls soon.
    pub fn rediscover(&self) {
        self.discover.store(true, Ordering::SeqCst);
        self.refresh();
    }

    /// The last message sent to shells, for a shell that attaches later.
    pub fn published(&self) -> Option<Value> {
        self.snapshot.lock().unwrap().published.clone()
    }

    pub fn runtimes(&self) -> BTreeMap<String, Runtime> {
        self.snapshot.lock().unwrap().runtimes.clone()
    }

    /// Polls until woken or the interval the last poll returned elapses.
    async fn run<F: Future<Output = Duration>>(&self, mut poll: impl FnMut() -> F) {
        loop {
            let interval = poll().await;
            let _ = tokio::time::timeout(interval, self.wake.notified()).await;
        }
    }

    /// The short interval while a runtime is starting, a pane is opening or
    /// recovering (`settling`), or a changed build waits to restart; else idle.
    fn interval(&self, settling: bool) -> Duration {
        let starting =
            (self.snapshot.lock().unwrap().runtimes.values()).any(|r| r.state == State::Starting);
        let rebuilding = self.builds.lock().unwrap().values().any(|b| b.changed)
            || !self.waiting.lock().unwrap().is_empty();
        if settling || starting || rebuilding {
            POLL
        } else {
            IDLE
        }
    }

    /// Running headless worktrees whose selected executable changed and
    /// settled since the last poll, as (repository id, worktree path, switched).
    /// `switched` is true when authority or executable path changed (requiring
    /// forced replacement of a running headless runtime).
    fn rebuilt(&self, library: &Library, bundled: Option<&str>) -> Vec<(String, String, bool)> {
        let (targets, runtimes) = {
            let snapshot = self.snapshot.lock().unwrap();
            let mut targets = BTreeMap::new();
            for repository in &library.repositories {
                let Some(worktrees) = snapshot
                    .repositories
                    .get(&repository.id)
                    .and_then(|entry| entry["info"]["worktrees"].as_array())
                else {
                    continue;
                };
                for worktree in worktrees {
                    let Some(path) = worktree["path"].as_str() else {
                        continue;
                    };
                    let authority = worktree["authority"].as_str();
                    let selected = worktree["executable"]
                        .as_str()
                        .or_else(|| repository.executables.get(path).map(String::as_str))
                        .or_else(|| match authority {
                            Some("global") => library.global_executable.as_deref().or(bundled),
                            // A managed pin can use the bundle when its version matches.
                            // The runtime's executable below tells us which one it used.
                            Some("managed") => bundled,
                            _ => None,
                        });
                    if let Some(executable) = selected {
                        targets.insert(
                            path.to_string(),
                            BuildTarget {
                                repository: repository.id.clone(),
                                authority: authority.map(String::from),
                                executable: executable.into(),
                                development: matches!(
                                    authority,
                                    Some("development") | Some("local-override")
                                ),
                                switched: false,
                            },
                        );
                    }
                }
            }
            (targets, snapshot.runtimes.clone())
        };
        let current: BTreeMap<_, _> = targets
            .values()
            .map(|target| &target.executable)
            .collect::<BTreeSet<_>>()
            .into_iter()
            .map(|executable| (executable.clone(), stamp(executable)))
            .collect();
        let ready = settled(&mut self.builds.lock().unwrap(), current);
        let mut selected_paths = self.selected_paths.lock().unwrap();
        selected_paths.retain(|path, _| targets.contains_key(path));
        let mut waiting = self.waiting.lock().unwrap();
        for (path, target) in &targets {
            let selection = (target.authority.clone(), target.executable.clone());
            let path_switched = match selected_paths.get(path) {
                Some((prev_auth, prev_exe))
                    if prev_auth != &target.authority
                        || !same_executable(prev_exe, &target.executable) =>
                {
                    selected_paths.insert(path.clone(), selection);
                    true
                }
                None => {
                    selected_paths.insert(path.clone(), selection);
                    false
                }
                _ => false,
            };
            if ready.contains(&target.executable) || path_switched {
                let was_switched = waiting.get(path).is_some_and(|existing| existing.switched);
                let mut queued = target.clone();
                queued.switched = path_switched || was_switched;
                waiting.insert(path.clone(), queued);
            }
        }
        drop(selected_paths);
        let mut rebuilt = vec![];
        waiting.retain(|path, target| {
            let still_same = targets.get(path).is_some_and(|current| {
                current.repository == target.repository
                    && current.authority == target.authority
                    && current.executable == target.executable
                    && current.development == target.development
            });
            if !still_same {
                return false;
            }
            let Some(runtime) = runtimes.get(path) else {
                return false;
            };
            if runtime.state == State::Starting {
                return true;
            }
            if runtime.state == State::Running
                && runtime.mode.as_deref() == Some("headless")
                && (target.switched
                    || target.development
                    || runtime
                        .executable
                        .as_deref()
                        .map_or(true, |actual| same_executable(actual, &target.executable)))
            {
                rebuilt.push((target.repository.clone(), path.clone(), target.switched));
            }
            false
        });
        rebuilt
    }

    fn discovery_due(&self) -> bool {
        let stale = self
            .snapshot
            .lock()
            .unwrap()
            .discovered
            .map_or(true, |at| at.elapsed() >= DISCOVERY);
        self.discover.swap(false, Ordering::SeqCst) || stale
    }

    /// Worktrees of saved repositories from the last discovery.
    fn worktrees(&self, library: &Library) -> BTreeSet<String> {
        let snapshot = self.snapshot.lock().unwrap();
        library
            .repositories
            .iter()
            .filter_map(|r| snapshot.repositories.get(&r.id))
            .filter_map(|found| found["info"]["worktrees"].as_array())
            .flatten()
            .filter_map(|w| w["path"].as_str().map(String::from))
            .collect()
    }

    fn record(&self, library: &Library, discovered: bool, status: Status) {
        let mut snapshot = self.snapshot.lock().unwrap();
        if discovered {
            snapshot.repositories = library
                .repositories
                .iter()
                .zip(status.repositories)
                .map(|(repository, found)| {
                    let entry = match (found.repository, found.error) {
                        (Some(info), _) => match discovery(&info) {
                            Ok(_) => json!({ "info": info }),
                            Err(failure) => json!({ "error": failure }),
                        },
                        (None, error) => json!({ "error": error.unwrap_or_else(|| {
                            Failure::from("Rhizome returned no repository.".to_string())
                        }) }),
                    };
                    (repository.id.clone(), entry)
                })
                .collect();
            snapshot.discovered = Some(Instant::now());
        }
        snapshot.runtimes = status.runtimes;
    }

    /// Returns the shell message when it differs from the last one sent. A
    /// worktree some window is opening shows as starting until it runs.
    fn changed(&self, opening: &BTreeSet<String>) -> Option<Value> {
        let mut snapshot = self.snapshot.lock().unwrap();
        let mut runtimes = serde_json::Map::new();
        for (path, runtime) in &snapshot.runtimes {
            let state = match runtime.state {
                State::Running => "running",
                State::Starting => "starting",
                State::Stopped if opening.contains(path) => "starting",
                State::Stopped => "stopped",
            };
            runtimes.insert(
                path.clone(),
                json!({ "state": state, "mode": runtime.mode, "version": runtime.version, "buildId": runtime.build_id, "build": runtime.build, "providerAccess": runtime.provider_access, "executable": runtime.executable }),
            );
        }
        for path in opening {
            runtimes
                .entry(path.clone())
                .or_insert_with(|| json!({ "state": "starting", "mode": null }));
        }
        let message = json!({
            "type": "presence",
            "repositories": snapshot.repositories,
            "runtimes": runtimes,
        });
        if snapshot.published.as_ref() == Some(&message) {
            return None;
        }
        snapshot.published = Some(message.clone());
        Some(message)
    }
}

/// Starts the app-wide presence loop: every few seconds while something is
/// changing and a window is visible, less often while idle, and soon after a
/// focus, library change, or completed open.
pub fn start(app: AppHandle) {
    tauri::async_runtime::spawn(async move {
        let presence = app.state::<Presence>();
        presence
            .run(|| async {
                poll(&app).await;
                presence.interval(app.state::<Panes>().settling())
            })
            .await;
    });
}

/// Sends changed presence to every shell.
pub fn publish(app: &AppHandle) {
    let panes = app.state::<Panes>();
    if let Some(message) = app.state::<Presence>().changed(&panes.opening()) {
        panes.broadcast(&message);
    }
}

async fn poll(app: &AppHandle) {
    let visible = app
        .windows()
        .values()
        .any(|w| w.is_visible().unwrap_or(false) && !w.is_minimized().unwrap_or(false));
    if !visible {
        return;
    }
    let presence = app.state::<Presence>();
    let desktop = app.state::<Desktop>();
    let Ok(library) = desktop.library().await.map(|(_, library)| library) else {
        return;
    };
    let discover = presence.discovery_due();
    let repositories: Vec<RepositoryRef> = if discover {
        library
            .repositories
            .iter()
            .map(|r| RepositoryRef {
                folder: r.root.clone(),
                primary: r.primary.clone(),
            })
            .collect()
    } else {
        vec![]
    };
    let mut folders = app.state::<Panes>().displayed();
    if !discover {
        folders.extend(presence.worktrees(&library));
    }
    let folders: Vec<String> = folders.into_iter().collect();
    let status = if repositories.is_empty() && folders.is_empty() {
        Ok(Status::default())
    } else {
        bridge::call(
            &desktop.directory,
            Request {
                operation: "status",
                folders: Some(&folders),
                repositories: Some(&repositories),
                ..Request::default()
            },
            TIMEOUT,
        )
        .await
        .and_then(|value| {
            serde_json::from_value::<Status>(value)
                .map_err(|_| Failure::from("Rhizome returned an invalid status.".to_string()))
        })
    };
    let Ok(status) = status else {
        if discover {
            presence.discover.store(true, Ordering::SeqCst);
        }
        return;
    };
    // Entries saved under another identity, such as a version 1 folder that
    // was unavailable when the library migrated, merge once they resolve.
    let resolved: Vec<Discovery> = library
        .repositories
        .iter()
        .zip(&status.repositories)
        .filter_map(|(repository, found)| {
            let found = discovery(found.repository.as_ref()?).ok()?;
            (found.id != repository.id).then_some(found)
        })
        .collect();
    presence.record(&library, discover, status);
    publish(app);
    let runtimes = presence.runtimes();
    for (window, action) in app.state::<Panes>().supervise(&runtimes) {
        match action {
            Supervise::Relaunch(generation) => pipeline::relaunch(app, &window, generation),
            Supervise::Follow(generation, opened) => {
                pipeline::follow(app, &window, generation, &opened)
            }
            Supervise::GaveUp(generation) => pipeline::abandon(app, &window, generation),
        }
    }
    let bundled = bridge::sidecar().ok();
    for (id, worktree, switched) in
        presence.rebuilt(&library, bundled.as_deref().and_then(|p| p.to_str()))
    {
        let app = app.clone();
        tauri::async_runtime::spawn(async move {
            let name = worktree.clone();
            if let Err(failure) =
                pipeline::restart_running(app.clone(), id.clone(), worktree, switched).await
            {
                let alert = if failure.code == "trust_required" {
                    // The shell offers to trust the worktree and restart it.
                    let folder = std::path::Path::new(&name)
                        .file_name()
                        .map_or(name.clone(), |f| f.to_string_lossy().into_owned());
                    json!({
                        "type": "alert",
                        "code": failure.code,
                        "message": format!("{folder} has a new Rhizome build. Trust this worktree to restart Rhizome on it."),
                        "repository": id,
                        "worktree": name,
                    })
                } else {
                    json!({
                        "type": "alert",
                        "code": failure.code,
                        "message": format!("Could not restart {name} on its new build: {}", failure.message),
                    })
                };
                app.state::<Panes>().broadcast(&alert);
            }
        });
    }
    if !resolved.is_empty() {
        commands::adopt(app, &resolved).await;
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::state::Repository;
    use std::sync::{
        atomic::{AtomicUsize, Ordering::SeqCst},
        Arc,
    };

    fn running(origin: &str) -> Runtime {
        Runtime {
            state: State::Running,
            mode: Some("headless".into()),
            pid: Some(4),
            run_id: None,
            url: Some(origin.into()),
            version: None,
            build_id: None,
            build: None,
            provider_access: None,
            executable: None,
        }
    }

    #[test]
    fn build_and_provider_reports_survive_presence_and_old_runtimes_remain_unknown() {
        let old: Runtime =
            serde_json::from_value(json!({"state":"running","mode":"headless"})).unwrap();
        assert_eq!(old.provider_access, None);
        assert_eq!(old.build_id, None);
        let reports = json!([{"provider":"voyage","active":{"provider":"voyage","source":"team","saved":false},"next":{"provider":"voyage","source":"direct","saved":true},"restartRequired":true}]);
        let runtime: Runtime = serde_json::from_value(
            json!({"state":"running","version":"v1.2.3","buildId":"build123","providerAccess":reports}),
        )
        .unwrap();
        let presence = Presence::default();
        presence
            .snapshot
            .lock()
            .unwrap()
            .runtimes
            .insert("/work/project".into(), runtime);
        let message = presence.changed(&BTreeSet::new()).unwrap();
        assert_eq!(message["runtimes"]["/work/project"]["version"], "v1.2.3");
        assert_eq!(message["runtimes"]["/work/project"]["buildId"], "build123");
        assert_eq!(
            message["runtimes"]["/work/project"]["providerAccess"],
            reports
        );
    }

    #[test]
    fn shells_hear_only_changes() {
        let directory = tempfile::tempdir().unwrap();
        let path = |name| directory.path().join(name).to_str().unwrap().to_string();
        let (project, feature, new) = (path("project"), path("feature"), path("new"));
        let root = directory.path().join("project").join(".git");
        let presence = Presence::default();
        let none = BTreeSet::new();
        let library = Library {
            repositories: vec![Repository {
                id: "a".repeat(64),
                root: root.to_str().unwrap().into(),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let status = |state| Status {
            repositories: vec![Found {
                repository: Some(json!({
                    "id": "a".repeat(64), "root": root, "name": "project",
                    "primary": project,
                    "worktrees": [{"path": project}, {"path": feature}],
                })),
                error: None,
            }],
            runtimes: BTreeMap::from([
                (project.clone(), state),
                (feature.clone(), running("http://127.0.0.1:2/")),
            ]),
        };
        presence.record(&library, true, status(running("http://127.0.0.1:1/")));
        assert_eq!(
            presence.worktrees(&library),
            BTreeSet::from([feature.clone(), project.clone()])
        );
        let first = presence.changed(&none).unwrap();
        assert_eq!(first["runtimes"][&project]["state"], "running");
        assert!(first["repositories"]["a".repeat(64)]["info"].is_object());
        assert!(
            first.to_string().find("127.0.0.1").is_none(),
            "shells receive state, not addresses"
        );
        assert_eq!(presence.changed(&none), None);

        presence.record(&library, false, status(running("http://127.0.0.1:9/")));
        assert_eq!(
            presence.changed(&none),
            None,
            "a new address alone is not shown"
        );

        let stopped = Runtime {
            state: State::Stopped,
            mode: None,
            pid: None,
            run_id: None,
            url: None,
            version: None,
            build_id: None,
            build: None,
            provider_access: None,
            executable: None,
        };
        presence.record(&library, false, status(stopped));
        let opening = BTreeSet::from([project.clone(), new.clone()]);
        let message = presence.changed(&opening).unwrap();
        assert_eq!(message["runtimes"][&project]["state"], "starting");
        assert_eq!(message["runtimes"][&new]["state"], "starting");
        let message = presence.changed(&none).unwrap();
        assert_eq!(message["runtimes"][&project]["state"], "stopped");
        assert_eq!(presence.published(), Some(message));
    }

    #[test]
    fn a_changed_build_restarts_once_it_holds_still() {
        let mut builds = BTreeMap::new();
        let at = |n: u64| Some((n, SystemTime::UNIX_EPOCH + Duration::from_secs(n)));
        let poll = |builds: &mut BTreeMap<String, Build>, stamp: Stamp| {
            settled(builds, BTreeMap::from([("/rzm".to_string(), stamp)]))
        };
        assert!(
            poll(&mut builds, at(1)).is_empty(),
            "first sight is the running build"
        );
        assert!(poll(&mut builds, at(1)).is_empty());
        assert!(poll(&mut builds, at(2)).is_empty(), "still being written");
        assert!(poll(&mut builds, None).is_empty(), "replaced mid-build");
        assert!(poll(&mut builds, at(3)).is_empty());
        assert_eq!(poll(&mut builds, at(3)), vec!["/rzm".to_string()]);
        assert!(
            poll(&mut builds, at(3)).is_empty(),
            "restarts once per build"
        );
        assert!(settled(&mut builds, BTreeMap::new()).is_empty());
        assert!(builds.is_empty(), "forgets builds no worktree uses");
    }

    #[test]
    fn a_rebuilt_runtime_still_starting_is_restarted_once_it_runs() {
        let library = Library {
            repositories: vec![Repository {
                id: "a".repeat(64),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let directory = tempfile::tempdir().unwrap();
        let executable = directory.path().join("rzm");
        std::fs::write(&executable, b"old").unwrap();
        let presence = Presence::default();
        let set = |state| {
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories = BTreeMap::from([(
                "a".repeat(64),
                json!({"info": {"worktrees": [{"path": "/w", "executable": executable}]}}),
            )]);
            snapshot.runtimes = BTreeMap::from([(
                "/w".to_string(),
                Runtime {
                    state,
                    mode: Some("headless".into()),
                    pid: Some(1),
                    run_id: None,
                    url: None,
                    version: None,
                    build_id: None,
                    build: None,
                    provider_access: None,
                    executable: None,
                },
            )]);
        };
        set(State::Running);
        assert!(
            presence.rebuilt(&library, None).is_empty(),
            "first sight is the running build"
        );
        std::fs::write(&executable, b"new build").unwrap();
        assert!(
            presence.rebuilt(&library, None).is_empty(),
            "waits for the build to hold still"
        );
        set(State::Starting);
        assert!(
            presence.rebuilt(&library, None).is_empty(),
            "a starting runtime is not replaced yet"
        );
        set(State::Running);
        assert_eq!(
            presence.rebuilt(&library, None),
            vec![("a".repeat(64), "/w".to_string(), false)]
        );
        assert!(presence.rebuilt(&library, None).is_empty());
    }

    #[test]
    fn a_shared_build_restarts_each_running_worktree_once() {
        let library = Library {
            repositories: vec![Repository {
                id: "a".repeat(64),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let directory = tempfile::tempdir().unwrap();
        let executable = directory.path().join("rzm");
        std::fs::write(&executable, b"old").unwrap();
        let presence = Presence::default();
        let set = |second| {
            let runtime = |state| Runtime {
                state,
                mode: Some("headless".into()),
                pid: Some(1),
                run_id: None,
                url: None,
                version: None,
                build_id: None,
                build: None,
                provider_access: None,
                executable: None,
            };
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories = BTreeMap::from([(
                "a".repeat(64),
                json!({"info": {"worktrees": [
                    {"path": "/a", "executable": executable},
                    {"path": "/b", "executable": executable},
                ]}}),
            )]);
            snapshot.runtimes = BTreeMap::from([
                ("/a".to_string(), runtime(State::Running)),
                ("/b".to_string(), runtime(second)),
            ]);
        };
        set(State::Running);
        presence.rebuilt(&library, None);
        std::fs::write(&executable, b"new build").unwrap();
        presence.rebuilt(&library, None);
        set(State::Starting);
        let id = "a".repeat(64);
        assert_eq!(
            presence.rebuilt(&library, None),
            vec![(id.clone(), "/a".to_string(), false)]
        );
        assert!(
            presence.rebuilt(&library, None).is_empty(),
            "the running one is not reopened"
        );
        set(State::Running);
        assert_eq!(
            presence.rebuilt(&library, None),
            vec![(id, "/b".to_string(), false)]
        );
    }

    #[test]
    fn a_changed_selected_or_bundled_build_restarts_only_matching_headless_runtimes() {
        let directory = tempfile::tempdir().unwrap();
        let bundled = directory.path().join("bundled-rzm");
        let chosen = directory.path().join("chosen-rzm");
        for executable in [&bundled, &chosen] {
            std::fs::write(executable, b"old").unwrap();
        }
        let bundled = bundled.to_str().unwrap();
        let chosen = chosen.to_str().unwrap();
        let id = "b".repeat(64);
        let library = Library {
            repositories: vec![Repository {
                id: id.clone(),
                executables: BTreeMap::from([
                    ("/chosen".into(), chosen.into()),
                    ("/shim".into(), chosen.into()),
                ]),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let presence = Presence::default();
        {
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories.insert(
                id.clone(),
                json!({"info": {"worktrees": [
                    {"path": "/bundled", "authority": "global"},
                    {"path": "/chosen", "authority": "managed"},
                    {"path": "/attached", "authority": "global"},
                    {"path": "/shim", "authority": "managed"},
                    {"path": "/pinned", "authority": "managed"},
                    {"path": "/stopped", "authority": "global"},
                ]}}),
            );
            for (path, state, mode, executable) in [
                ("/bundled", State::Running, "headless", bundled),
                ("/chosen", State::Running, "headless", chosen),
                ("/attached", State::Running, "attached", bundled),
                ("/shim", State::Running, "headless", "/real/rzm"),
                ("/pinned", State::Running, "headless", "/pin/rzm"),
                ("/stopped", State::Stopped, "headless", bundled),
            ] {
                snapshot.runtimes.insert(
                    path.into(),
                    Runtime {
                        state,
                        mode: Some(mode.into()),
                        executable: Some(executable.into()),
                        ..running("http://127.0.0.1:1/")
                    },
                );
            }
        }

        assert!(presence.rebuilt(&library, Some(bundled)).is_empty());
        for executable in [bundled, chosen] {
            std::fs::write(executable, b"updated build").unwrap();
        }
        assert!(presence.rebuilt(&library, Some(bundled)).is_empty());
        assert_eq!(
            presence.rebuilt(&library, Some(bundled)),
            vec![
                (id.clone(), "/bundled".into(), false),
                (id, "/chosen".into(), false),
            ]
        );
        assert!(presence.rebuilt(&library, Some(bundled)).is_empty());
    }

    #[cfg(unix)]
    #[test]
    fn a_development_symlink_target_change_reopens_the_worktree() {
        let directory = tempfile::tempdir().unwrap();
        let previous = directory.path().join("previous-rzm");
        let updated = directory.path().join("updated-rzm");
        let selected = directory.path().join("rzm");
        let replacement_link = directory.path().join("rzm-next");
        std::fs::write(&previous, b"old").unwrap();
        std::fs::write(&updated, b"updated build").unwrap();
        std::os::unix::fs::symlink(&previous, &selected).unwrap();
        std::os::unix::fs::symlink(&updated, &replacement_link).unwrap();
        let id = "a".repeat(64);
        let library = Library {
            repositories: vec![Repository {
                id: id.clone(),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let presence = Presence::default();
        {
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories.insert(
                id.clone(),
                json!({"info": {"worktrees": [
                    {"path": "/w", "authority": "development", "executable": selected}
                ]}}),
            );
            snapshot.runtimes.insert(
                "/w".into(),
                Runtime {
                    executable: Some(previous.to_str().unwrap().into()),
                    ..running("http://127.0.0.1:1/")
                },
            );
        }
        assert!(presence.rebuilt(&library, None).is_empty());
        std::fs::rename(replacement_link, selected).unwrap();
        assert!(presence.rebuilt(&library, None).is_empty());
        assert_eq!(
            presence.rebuilt(&library, None),
            vec![(id, "/w".into(), false)]
        );
        assert!(presence.rebuilt(&library, None).is_empty());
    }

    #[test]
    fn polls_quickly_only_while_something_is_changing() {
        let presence = Presence::default();
        assert_eq!(presence.interval(false), IDLE);
        assert_eq!(
            presence.interval(true),
            POLL,
            "a pane is opening or recovering"
        );

        let runtime = |state| Runtime {
            state,
            mode: Some("headless".into()),
            pid: Some(1),
            run_id: None,
            url: None,
            version: None,
            build_id: None,
            build: None,
            provider_access: None,
            executable: None,
        };
        let set = |state| {
            presence.snapshot.lock().unwrap().runtimes =
                BTreeMap::from([("/w".to_string(), runtime(state))]);
        };
        set(State::Starting);
        assert_eq!(presence.interval(false), POLL, "a runtime is starting");
        set(State::Running);
        assert_eq!(presence.interval(false), IDLE);

        let at = Some((1, SystemTime::UNIX_EPOCH));
        let mut builds = presence.builds.lock().unwrap();
        settled(&mut builds, BTreeMap::from([("/rzm".to_string(), at)]));
        settled(&mut builds, BTreeMap::from([("/rzm".to_string(), None)]));
        drop(builds);
        assert_eq!(presence.interval(false), POLL, "a build is changing");
        let mut builds = presence.builds.lock().unwrap();
        settled(&mut builds, BTreeMap::from([("/rzm".to_string(), at)]));
        settled(&mut builds, BTreeMap::from([("/rzm".to_string(), at)]));
        drop(builds);
        assert_eq!(presence.interval(false), IDLE, "the build settled");

        (presence.waiting.lock().unwrap()).insert(
            "/w".into(),
            BuildTarget {
                repository: "a".repeat(64),
                authority: None,
                executable: "/rzm".into(),
                development: false,
                switched: false,
            },
        );
        assert_eq!(presence.interval(false), POLL, "a rebuilt runtime waits");
    }

    #[test]
    fn polls_never_overlap_and_requests_coalesce() {
        let presence = Arc::new(Presence::default());
        let (active, peak, polls) = (
            Arc::new(AtomicUsize::new(0)),
            Arc::new(AtomicUsize::new(0)),
            Arc::new(AtomicUsize::new(0)),
        );
        for _ in 0..5 {
            presence.refresh();
        }
        let (a, p, n) = (active.clone(), peak.clone(), polls.clone());
        let looped = presence.clone();
        tauri::async_runtime::block_on(async move {
            let poller = tokio::time::timeout(
                Duration::from_millis(300),
                looped.run(move || {
                    let (a, p, n) = (a.clone(), p.clone(), n.clone());
                    async move {
                        p.fetch_max(a.fetch_add(1, SeqCst) + 1, SeqCst);
                        n.fetch_add(1, SeqCst);
                        tokio::time::sleep(Duration::from_millis(20)).await;
                        a.fetch_sub(1, SeqCst);
                        Duration::from_secs(3600)
                    }
                }),
            );
            let waker = presence.clone();
            let wakes = tauri::async_runtime::spawn(async move {
                tokio::time::sleep(Duration::from_millis(100)).await;
                for _ in 0..50 {
                    waker.refresh();
                    tokio::time::sleep(Duration::from_millis(2)).await;
                }
            });
            let _ = poller.await;
            let _ = wakes.await;
        });
        assert_eq!(peak.load(SeqCst), 1);
        let polls = polls.load(SeqCst);
        // Initial poll plus one coalesced follow-up before the wakes, then at
        // most one poll per 20 ms during ~100 ms of rapid wakes.
        assert!((4..=12).contains(&polls), "{polls}");
    }

    #[test]
    fn switching_selected_executable_path_restarts_running_headless_runtime() {
        let library = Library {
            repositories: vec![Repository {
                id: "a".repeat(64),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let directory = tempfile::tempdir().unwrap();
        let exe_a = directory.path().join("rzm-a");
        let exe_b = directory.path().join("rzm-b");
        std::fs::write(&exe_a, b"v1").unwrap();
        std::fs::write(&exe_b, b"v2").unwrap();
        let presence = Presence::default();
        let set_exec = |exe: &std::path::Path| {
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories = BTreeMap::from([(
                "a".repeat(64),
                json!({"info": {"worktrees": [{"path": "/w", "authority": "local-override", "executable": exe}]}}),
            )]);
            snapshot.runtimes =
                BTreeMap::from([("/w".to_string(), running("http://127.0.0.1:1/"))]);
        };
        set_exec(&exe_a);
        assert!(
            presence.rebuilt(&library, None).is_empty(),
            "first observation records baseline selected path"
        );
        set_exec(&exe_b);
        assert_eq!(
            presence.rebuilt(&library, None),
            vec![("a".repeat(64), "/w".to_string(), true)],
            "switching selected path triggers a forced replacement restart"
        );
        assert!(
            presence.rebuilt(&library, None).is_empty(),
            "restarts only once for the switched path"
        );
    }

    #[test]
    fn clearing_bundled_dev_override_to_managed_pin_restarts_headless_runtime() {
        let library = Library {
            repositories: vec![Repository {
                id: "a".repeat(64),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let directory = tempfile::tempdir().unwrap();
        let bundled = directory.path().join("dev-rzm");
        std::fs::write(&bundled, b"dev").unwrap();
        let bundled_str = bundled.to_str().unwrap();
        let presence = Presence::default();
        let mut dev_runtime = running("http://127.0.0.1:1/");
        dev_runtime.executable = Some(bundled_str.to_string());
        {
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories = BTreeMap::from([(
                "a".repeat(64),
                json!({"info": {"worktrees": [{"path": "/w", "authority": "local-override", "executable": bundled_str}]}}),
            )]);
            snapshot.runtimes = BTreeMap::from([("/w".to_string(), dev_runtime.clone())]);
        }
        assert!(presence.rebuilt(&library, Some(bundled_str)).is_empty());

        // `rzm use default` clears the local override back to managed (no explicit worktree executable).
        {
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories = BTreeMap::from([(
                "a".repeat(64),
                json!({"info": {"worktrees": [{"path": "/w", "authority": "managed"}]}}),
            )]);
            snapshot.runtimes = BTreeMap::from([("/w".to_string(), dev_runtime)]);
        }
        assert_eq!(
            presence.rebuilt(&library, Some(bundled_str)),
            vec![("a".repeat(64), "/w".to_string(), true)],
            "authority change from local-override to managed must force-replace the headless runtime"
        );
    }

    #[test]
    fn rebuilding_while_starting_preserves_forced_switch_flag() {
        let library = Library {
            repositories: vec![Repository {
                id: "a".repeat(64),
                ..Repository::default()
            }],
            ..Library::default()
        };
        let directory = tempfile::tempdir().unwrap();
        let exe_a = directory.path().join("rzm-a");
        let exe_b = directory.path().join("rzm-b");
        std::fs::write(&exe_a, b"v1").unwrap();
        std::fs::write(&exe_b, b"v2").unwrap();
        let presence = Presence::default();
        let set = |exe: &std::path::Path, state: State| {
            let mut rt = running("http://127.0.0.1:1/");
            rt.state = state;
            let mut snapshot = presence.snapshot.lock().unwrap();
            snapshot.repositories = BTreeMap::from([(
                "a".repeat(64),
                json!({"info": {"worktrees": [{"path": "/w", "authority": "local-override", "executable": exe}]}}),
            )]);
            snapshot.runtimes = BTreeMap::from([("/w".to_string(), rt)]);
        };
        set(&exe_a, State::Running);
        assert!(presence.rebuilt(&library, None).is_empty());

        // Switch to exe_b while runtime is Starting -> queues switched=true.
        set(&exe_b, State::Starting);
        assert!(presence.rebuilt(&library, None).is_empty());

        // Rebuild exe_b while still Starting -> must NOT clear switched=true.
        std::fs::write(&exe_b, b"v2-rebuilt").unwrap();
        assert!(presence.rebuilt(&library, None).is_empty());
        assert!(presence.rebuilt(&library, None).is_empty());

        set(&exe_b, State::Running);
        assert_eq!(
            presence.rebuilt(&library, None),
            vec![("a".repeat(64), "/w".to_string(), true)],
            "rebuild during Starting must preserve switched=true"
        );
    }
}
