//! The saved window session: each open window's layout and selection, the
//! windows Quit Rhizome stashed, the last window closed (SPEC-0104 US8), and
//! the view each worktree was last left with.
use crate::state::{RememberedView, Session, WindowSession};
use std::{
    collections::BTreeMap,
    path::PathBuf,
    sync::{
        atomic::{AtomicBool, Ordering},
        Mutex,
    },
    time::Duration,
};
use tauri::{AppHandle, Manager, Window};

/// Each open window's layout and selection, saved so a relaunch restores them.
/// Quitting keeps every window; only closing a window removes it. Quit
/// Rhizome stashes them instead, and the next window opener resumes them.
pub struct Sessions {
    directory: PathBuf,
    windows: Mutex<BTreeMap<u64, WindowSession>>,
    /// Windows to restore when the app next opens one: stashed by Quit
    /// Rhizome, or kept by a launch that opened none. Saved as the session
    /// until then, so quitting before that keeps them.
    stashed: Mutex<Vec<WindowSession>>,
    closed: Mutex<Option<WindowSession>>,
    /// The page and view state each repository worktree was last left with,
    /// least recent first. A window that selects the worktree again starts
    /// from it; geometry stays with each window.
    remembered: Mutex<Vec<RememberedView>>,
    /// Held from snapshot to write, so a delayed save cannot replace a newer
    /// snapshot, such as one written when a window closed.
    writing: Mutex<()>,
    quitting: AtomicBool,
    dirty: AtomicBool,
}

/// How many worktrees keep a remembered view. Each holds at most an 8 KiB page
/// and 32 KiB of view state, and the session is rewritten on every change.
const REMEMBERED: usize = 32;

pub fn number(window: &str) -> Option<u64> {
    window.strip_prefix("window-")?.parse().ok()
}

/// How the app was started.
#[cfg_attr(not(any(target_os = "macos", target_os = "linux")), allow(dead_code))]
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Launch {
    /// By the person: restore the session, or open one window.
    Open,
    /// At login: tray only; the session waits for Open Rhizome.
    Login,
    /// By the updater: reopen windows that were open, but never force one.
    Restarted,
}

impl Launch {
    /// Whether this launch opens windows from `session`.
    pub fn opens(self, session: &Session) -> bool {
        match self {
            Launch::Open => true,
            Launch::Login => false,
            Launch::Restarted => !session.pending && !session.windows.is_empty(),
        }
    }
}

impl Sessions {
    pub fn new(directory: PathBuf) -> Self {
        Self {
            directory,
            windows: Mutex::default(),
            stashed: Mutex::default(),
            closed: Mutex::default(),
            remembered: Mutex::default(),
            writing: Mutex::default(),
            quitting: AtomicBool::new(false),
            dirty: AtomicBool::new(false),
        }
    }

    /// Takes the saved session at launch and returns the windows to open.
    /// A launch that opens none keeps the session's windows pending.
    pub fn begin(&self, session: Session, launch: Launch) -> Vec<WindowSession> {
        let opens = launch.opens(&session);
        let Session {
            windows,
            closed,
            views,
            ..
        } = session;
        *self.closed.lock().unwrap() = closed.clone();
        *self.remembered.lock().unwrap() = views;
        if !opens {
            *self.stashed.lock().unwrap() = windows;
            return vec![];
        }
        match windows.is_empty() {
            true => vec![closed.unwrap_or_default()],
            false => windows,
        }
    }

    pub fn get(&self, window: &str) -> WindowSession {
        number(window)
            .and_then(|n| self.windows.lock().unwrap().get(&n).cloned())
            .unwrap_or_default()
    }

    pub fn update(&self, app: &AppHandle, window: &str, f: impl FnOnce(&mut WindowSession)) {
        if self.apply(window, f) {
            self.schedule(app);
        }
    }

    fn apply(&self, window: &str, f: impl FnOnce(&mut WindowSession)) -> bool {
        let Some(n) = number(window) else {
            return false;
        };
        f(self.windows.lock().unwrap().entry(n).or_default());
        true
    }

    pub fn set_target(
        &self,
        app: &AppHandle,
        window: &str,
        repository: Option<String>,
        worktree: Option<String>,
    ) {
        if self.retarget(window, |_| (repository, worktree)) {
            self.schedule(app);
        }
    }

    /// Moves a window to another repository and worktree, remembering the
    /// view it leaves. The window takes the view another open window shows
    /// there, else the one last left there, else none.
    fn retarget(
        &self,
        window: &str,
        target: impl FnOnce(&WindowSession) -> (Option<String>, Option<String>),
    ) -> bool {
        let Some(n) = number(window) else {
            return false;
        };
        let mut windows = self.windows.lock().unwrap();
        let Some(saved) = windows.get(&n) else {
            return false;
        };
        let (repository, worktree) = target(saved);
        if saved.repository == repository && saved.worktree == worktree {
            return false;
        }
        let mut remembered = self.remembered.lock().unwrap();
        let next = view_for(&windows, &remembered, repository, worktree);
        remember_last(&mut remembered, &windows, n, saved);
        let saved = windows.get_mut(&n).unwrap();
        saved.repository = next.repository;
        saved.worktree = next.worktree;
        saved.page = next.page;
        saved.view_state = next.view_state;
        true
    }

    pub fn for_target(&self, repository: String, worktree: Option<String>) -> WindowSession {
        let windows = self.windows.lock().unwrap();
        view_for(
            &windows,
            &self.remembered.lock().unwrap(),
            Some(repository),
            worktree,
        )
    }

    pub fn update_view_state(
        &self,
        app: &AppHandle,
        window: &str,
        worktree: &str,
        page: Option<String>,
        view_state: Option<BTreeMap<String, String>>,
    ) {
        if self.change(window, |saved| {
            update_view_state(saved, worktree, page, view_state)
        }) {
            self.schedule(app);
        }
    }

    pub fn deselect(&self, app: &AppHandle, window: &str) {
        if self.retarget(window, |saved| (saved.repository.clone(), None)) {
            self.schedule(app);
        }
    }

    fn change(&self, window: &str, f: impl FnOnce(&mut WindowSession) -> bool) -> bool {
        number(window).is_some_and(|n| self.windows.lock().unwrap().get_mut(&n).is_some_and(f))
    }

    /// Forgets a closed window, remembering the view it leaves. The last one is
    /// kept, with its geometry, for the next window opened without a saved
    /// layout.
    pub fn close(&self, window: &str, snapshot: WindowSnapshot) {
        if self.quitting.load(Ordering::SeqCst) {
            return;
        }
        let Some(n) = number(window) else {
            return;
        };
        let mut windows = self.windows.lock().unwrap();
        if let Some(mut saved) = windows.remove(&n) {
            snapshot.apply(&mut saved);
            remember_last(&mut self.remembered.lock().unwrap(), &windows, n, &saved);
            if windows.is_empty() {
                *self.closed.lock().unwrap() = Some(saved);
            }
        }
        drop(windows);
        self.save();
    }

    /// The layout for a window opened when none remain.
    pub fn last_closed(&self) -> WindowSession {
        self.closed.lock().unwrap().clone().unwrap_or_default()
    }

    /// Saves every open window, with its current geometry, before exit.
    /// Stashed windows stay in the session too.
    pub fn quit(&self, snapshots: impl IntoIterator<Item = (String, WindowSnapshot)>) {
        self.quitting.store(true, Ordering::SeqCst);
        self.capture(snapshots);
        self.save();
    }

    pub fn cancel_quit(&self) {
        self.quitting.store(false, Ordering::SeqCst);
        self.save();
    }

    /// Quit Rhizome: saves every open window, with its geometry, as the
    /// session to resume, and stops tracking them as open, so closing them
    /// next keeps them. The app is not quitting.
    #[cfg_attr(not(any(target_os = "macos", target_os = "linux")), allow(dead_code))]
    pub fn stash(&self, snapshots: impl IntoIterator<Item = (String, WindowSnapshot)>) {
        self.capture(snapshots);
        let open = std::mem::take(&mut *self.windows.lock().unwrap());
        self.stashed.lock().unwrap().extend(open.into_values());
        self.save();
    }

    fn capture(&self, snapshots: impl IntoIterator<Item = (String, WindowSnapshot)>) {
        let mut windows = self.windows.lock().unwrap();
        for (window, snapshot) in snapshots {
            if let Some(saved) = number(&window).and_then(|n| windows.get_mut(&n)) {
                snapshot.apply(saved);
            }
        }
    }

    /// Takes the windows waiting to be resumed.
    pub fn unstash(&self) -> Vec<WindowSession> {
        std::mem::take(&mut *self.stashed.lock().unwrap())
    }

    pub fn save(&self) {
        let _writing = self.writing.lock().unwrap();
        self.dirty.store(false, Ordering::SeqCst);
        let open: Vec<_> = self.windows.lock().unwrap().values().cloned().collect();
        let mut windows = self.stashed.lock().unwrap().clone();
        let pending = open.is_empty() && !windows.is_empty();
        windows.extend(open);
        let closed = self.closed.lock().unwrap().clone();
        let _ = Session {
            windows,
            closed,
            pending,
            views: self.remembered.lock().unwrap().clone(),
        }
        .save(&self.directory);
    }

    fn schedule(&self, app: &AppHandle) {
        if self.dirty.swap(true, Ordering::SeqCst) {
            return;
        }
        let app = app.clone();
        tauri::async_runtime::spawn(async move {
            tokio::time::sleep(Duration::from_millis(500)).await;
            let sessions = app.state::<Sessions>();
            if sessions.dirty.load(Ordering::SeqCst) && !sessions.quitting.load(Ordering::SeqCst) {
                sessions.save();
            }
        });
    }
}

fn view_for(
    windows: &BTreeMap<u64, WindowSession>,
    remembered: &[RememberedView],
    repository: Option<String>,
    worktree: Option<String>,
) -> WindowSession {
    let mut next = WindowSession {
        repository,
        worktree,
        ..Default::default()
    };
    if let (Some(repo), Some(path)) = (&next.repository, &next.worktree) {
        if let Some(open) = windows.values().find(|w| {
            w.repository == next.repository
                && w.worktree == next.worktree
                && (w.page.is_some() || !w.view_state.is_empty())
        }) {
            next.page.clone_from(&open.page);
            next.view_state.clone_from(&open.view_state);
        } else if let Some(view) = remembered
            .iter()
            .find(|v| v.repository == *repo && v.worktree == *path)
        {
            next.page.clone_from(&view.page);
            next.view_state.clone_from(&view.view_state);
        }
    }
    next
}

fn remember_last(
    views: &mut Vec<RememberedView>,
    windows: &BTreeMap<u64, WindowSession>,
    leaving: u64,
    saved: &WindowSession,
) {
    if windows.iter().any(|(id, w)| {
        *id != leaving && w.repository == saved.repository && w.worktree == saved.worktree
    }) {
        return;
    }
    let (Some(repository), Some(worktree)) = (&saved.repository, &saved.worktree) else {
        return;
    };
    if saved.page.is_none() && saved.view_state.is_empty() {
        return;
    }
    views.retain(|view| view.repository != *repository || view.worktree != *worktree);
    views.push(RememberedView {
        repository: repository.clone(),
        worktree: worktree.clone(),
        page: saved.page.clone(),
        view_state: saved.view_state.clone(),
    });
    let excess = views.len().saturating_sub(REMEMBERED);
    views.drain(..excess);
}

fn update_view_state(
    saved: &mut WindowSession,
    worktree: &str,
    page: Option<String>,
    view_state: Option<BTreeMap<String, String>>,
) -> bool {
    if saved.worktree.as_deref() != Some(worktree) {
        return false;
    }
    let mut changed = false;
    if let Some(page) = page.filter(|page| saved.page.as_ref() != Some(page)) {
        saved.page = Some(page);
        changed = true;
    }
    if let Some(view_state) = view_state.filter(|view_state| &saved.view_state != view_state) {
        saved.view_state = view_state;
        changed = true;
    }
    changed
}

/// Live state, when available. A page belongs to the worktree it was read from.
#[derive(Default)]
pub struct WindowSnapshot {
    pub geometry: Option<Geometry>,
    pub page: Option<(String, String)>,
}

impl WindowSnapshot {
    fn apply(self, saved: &mut WindowSession) {
        if let Some(geometry) = self.geometry {
            geometry.apply(saved);
        }
        if let Some((worktree, page)) = self.page {
            update_view_state(saved, &worktree, Some(page), None);
        }
    }
}

/// A window's logical position and inner size.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Geometry {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
}

impl Geometry {
    pub fn read(window: &Window) -> Option<Self> {
        if window.is_minimized().unwrap_or(false) {
            return None;
        }
        let scale = window.scale_factor().ok()?;
        let position = window.outer_position().ok()?.to_logical::<f64>(scale);
        let size = window.inner_size().ok()?.to_logical::<f64>(scale);
        Some(Self {
            x: position.x,
            y: position.y,
            width: size.width,
            height: size.height,
        })
    }

    pub fn apply(self, saved: &mut WindowSession) {
        saved.x = Some(self.x);
        saved.y = Some(self.y);
        saved.width = Some(self.width);
        saved.height = Some(self.height);
    }
}

#[cfg(test)]
#[path = "sessions_tests.rs"]
mod tests;
