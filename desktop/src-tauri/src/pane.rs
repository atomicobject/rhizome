use crate::{
    pipeline::Opened,
    presence::{Runtime, State},
    security,
};
use serde_json::{json, Value};
use std::{
    collections::{BTreeMap, BTreeSet, HashMap},
    sync::{Arc, Mutex, RwLock},
};
use tauri::ipc::Channel;
use url::Url;

/// Consecutive relaunches without a completed page load before the pane gives
/// up. Counting attempts rather than a time window still stops a runtime whose
/// every attempt takes as long as the page-load timeout.
const RELAUNCHES: u8 = 3;
/// Consecutive stopped observations before relaunching, so a runtime being
/// replaced by `rzm start` is not raced by a new headless one.
const STOPPED_POLLS: u8 = 2;

/// The verified runtime a pane displays.
#[derive(Clone, Debug, PartialEq)]
pub struct Shown {
    pub pid: i64,
    pub origin: Url,
    pub build_id: Option<String>,
}

impl Shown {
    fn matches(&self, origin: &Url, pid: i64, build_id: Option<&str>) -> bool {
        security::same_origin(&self.origin, origin)
            && self.build_id.as_deref() == build_id
            && (self.pid == pid || build_id.is_some())
    }
}

/// One window's content state. Every open starts a new generation; work from
/// an older generation can no longer report progress or navigate the content.
#[derive(Default)]
pub struct Pane {
    generation: u64,
    /// The newest user selection begun, numbered by the shell when the user
    /// made it, so a selection that reaches the pane late cannot win.
    selection: u64,
    started: u64,
    repository: String,
    worktree: String,
    pending: Option<u64>,
    /// The pending load's own navigation began, so a finished load is it and
    /// not an earlier page of the same origin completing late.
    navigated: bool,
    /// A load that outlived its timeout; its page may still finish.
    overdue: Option<u64>,
    ready: bool,
    /// The generation whose page finished loading but has not reported yet.
    /// Its content stays hidden until the page reports, so the shell's
    /// opening notice gives way to a drawn page rather than one filling in.
    unreported: Option<u64>,
    covered: bool,
    opening: bool,
    /// Why the app, not the user, began the current generation.
    reconnecting: Option<&'static str>,
    /// Set while the pane displays a runtime the app keeps available.
    supervised: Option<Shown>,
    stopped: u8,
    /// Relaunches since the last completed page load.
    failures: u8,
    /// The runtime whose page last finished loading in the content view.
    page: Option<Shown>,
    /// The content view's current top-level document, from its last page load.
    pub document: Option<Url>,
    /// The current document reported page state, so the toolbar shows its controls.
    pub reported: bool,
    /// The current document's last reported section.
    pub section: Option<crate::page::Section>,
    /// The current document's last reported sidebar state, how many times the
    /// page itself had toggled it then, and whether it shows a section without
    /// a sidebar (GraphQL).
    pub sidebar: Option<bool>,
    pub sidebar_toggles: Option<u32>,
    pub graphql: bool,
    /// The page owns the right pane; absence means it cannot take its commands.
    pub right_pane_collapsed: Option<bool>,
    /// The current document's last Tasks request number, from its first
    /// report on, and a newer request the title handler has yet to take.
    pub requests: Option<u32>,
    pub asked: Option<crate::page::Ask>,
    /// The current document's last reported task items, and whether it has
    /// reported any, so its first report notifies nothing (crate::inbox).
    pub tasks: Option<crate::inbox::Tasks>,
    pub tasks_reported: bool,
    pub expected: Arc<RwLock<Option<Url>>>,
    pub channel: Option<Channel<Value>>,
    /// A message for a shell that has not attached yet.
    held: Option<Value>,
    /// The finder overlay (⌘O, ⇧⌘O), with the latest model for a recreated view.
    finder: Option<Channel<Value>>,
    finder_model: Option<Value>,
    /// The finder is on screen; Esc returns focus to the content view when
    /// `return_to_content`, else to the shell.
    pub finder_open: bool,
    pub return_to_content: bool,
    /// The shell stamps each finder opening; these are the one on screen and
    /// the newest that has closed. Requests race, so an update for an opening
    /// that has closed arrives late and is dropped.
    finder_opening: f64,
    finder_closed: f64,
    /// The shell numbers each finder model it sends, so an older update that
    /// arrives after a newer one is dropped.
    finder_revision: u64,
}

pub enum Load {
    Stale,
    Ready,
    Navigate,
}

/// What the supervisor does for a displayed worktree after a status poll. Each
/// action names the generation it was computed for and is dropped when a
/// newer open or a deselection replaced that generation before it runs.
#[derive(Debug, PartialEq)]
pub enum Supervise {
    Relaunch(u64),
    Follow(u64, Opened),
    GaveUp(u64),
}

impl Pane {
    /// A shell attached, as after its webview loaded; it numbers selections
    /// and finder models from the start again.
    pub fn attach(&mut self, channel: Channel<Value>) {
        self.channel = Some(channel);
        self.selection = 0;
        self.finder_revision = 0;
        if let Some(message) = self.held.take() {
            self.send(message);
        }
    }

    /// The finder overlay attached. Unlike the shell's, its attach keeps the
    /// selection count, since it makes no selections of its own.
    pub fn attach_finder(&mut self, channel: Channel<Value>) {
        if let Some(model) = &self.finder_model {
            let _ = channel.send(model.clone());
        }
        self.finder = Some(channel);
    }

    /// The native view closed; an opening already queued keeps its latest model.
    pub fn detach_finder(&mut self) {
        self.finder = None;
    }

    /// Takes the shell's `revision`th model, for finder opening `opened`.
    /// Returns whether it starts an opening, which takes focus, or None when
    /// it arrived late and the finder stays as it is.
    pub fn open_finder(
        &mut self,
        model: Value,
        opened: f64,
        revision: u64,
        return_to_content: bool,
    ) -> Option<bool> {
        // A late update for an opening that closed or that a newer one
        // replaced, or older than one already shown.
        if opened <= self.finder_closed
            || opened < self.finder_opening
            || revision <= self.finder_revision
        {
            return None;
        }
        let starts = !self.finder_open || opened != self.finder_opening;
        if !self.finder_open {
            self.return_to_content = return_to_content;
        }
        self.finder_open = true;
        self.finder_opening = opened;
        self.finder_revision = revision;
        self.show_finder(model);
        Some(starts)
    }

    /// Whether finder opening `opened` is the one on screen.
    pub fn finder_shows(&self, opened: f64) -> bool {
        self.finder_open && self.finder_opening == opened
    }

    /// Closes finder opening `opening`, or the one on screen. Returns whether
    /// this closed the finder: a late close for an older opening leaves a newer
    /// one open.
    pub fn close_finder(&mut self, opening: Option<f64>) -> bool {
        let closing = opening.unwrap_or(self.finder_opening);
        self.finder_closed = self.finder_closed.max(closing);
        let closed = closing >= self.finder_opening && std::mem::take(&mut self.finder_open);
        if closed {
            // Cleared now, so the next opening never shows this one's last frame.
            self.show_finder(Value::Null);
        }
        closed
    }

    /// Hands the finder the model the shell built, now or when it attaches.
    fn show_finder(&mut self, model: Value) {
        self.finder_model = Some(model.clone());
        if let Some(channel) = &self.finder {
            let _ = channel.send(model);
        }
    }

    /// Sends a message now, or when the shell attaches, as after a launch.
    pub fn deliver(&mut self, message: Value) {
        match &self.channel {
            Some(_) => self.send(message),
            None => self.held = Some(message),
        }
    }

    /// Starts the generation for a user's selection. Returns `None` when a
    /// newer selection already began, else the generation and whether the
    /// content view holds another worktree's page and must be cleared. A
    /// user's open ends supervision and its relaunch history.
    pub fn select(
        &mut self,
        selection: u64,
        started: u64,
        repository: &str,
        worktree: &str,
    ) -> Option<(u64, bool)> {
        if selection < self.selection {
            return None;
        }
        self.selection = selection;
        let blank = self.worktree != worktree && self.unload();
        self.supervised = None;
        self.failures = 0;
        Some((self.restart(started, repository, worktree, None), blank))
    }

    /// Starts the app's own generation for the target `generation` displayed,
    /// keeping supervision. `reason` names why the shell sees a reconnect;
    /// `None` reopens quietly, as after a stop that failed. Returns `None`
    /// when that generation was replaced.
    pub fn resume(
        &mut self,
        generation: u64,
        started: u64,
        reason: Option<&'static str>,
    ) -> Option<u64> {
        if !self.current(generation) || self.worktree.is_empty() {
            return None;
        }
        let (repository, worktree) = self.target();
        Some(self.restart(started, &repository, &worktree, reason))
    }

    fn restart(
        &mut self,
        started: u64,
        repository: &str,
        worktree: &str,
        reconnecting: Option<&'static str>,
    ) -> u64 {
        self.generation += 1;
        self.started = started;
        self.repository = repository.into();
        self.worktree = worktree.into();
        self.pending = None;
        self.overdue = None;
        self.ready = false;
        self.opening = true;
        self.stopped = 0;
        self.reconnecting = reconnecting;
        self.generation
    }

    /// Clears the target for a selection without a worktree. Returns whether
    /// it applied and the caller must clear the content view.
    pub fn deselect(&mut self, selection: u64) -> bool {
        if selection < self.selection {
            return false;
        }
        self.selection = selection;
        self.repository.clear();
        self.worktree.clear();
        self.idle();
        self.unload();
        true
    }

    /// Starts a generation with nothing opening, loading, or supervised.
    fn idle(&mut self) {
        self.generation += 1;
        self.pending = None;
        self.overdue = None;
        self.ready = false;
        self.opening = false;
        self.reconnecting = None;
        self.supervised = None;
        self.stopped = 0;
        self.failures = 0;
    }

    /// Puts a pane targeting `worktree` to sleep after the user stopped its
    /// runtime: a new generation the supervisor leaves alone, so nothing
    /// relaunches the runtime until the user opens the worktree again. Returns
    /// `None` for a pane targeting another worktree, else the sleeping
    /// generation and whether the caller must clear the content view.
    pub fn sleep(&mut self, worktree: &str) -> Option<(u64, bool)> {
        if self.worktree != worktree {
            return None;
        }
        self.idle();
        let cleared = self.unload();
        self.report(self.generation, "sleeping", json!({}));
        Some((self.generation, cleared))
    }

    /// Whether the content view holds a loaded page of `worktree`'s runtime.
    pub fn shows(&self, worktree: &str) -> bool {
        self.worktree == worktree && self.ready
    }

    /// Forgets the content view's page and allowed origin. Returns whether the
    /// view may hold a runtime page, which the caller then navigates away from
    /// so its event streams stop keeping that runtime alive.
    fn unload(&mut self) -> bool {
        self.page = None;
        self.expected.write().unwrap().take().is_some()
    }

    /// Ends the open steps. `keep` retains supervision: the open displayed a
    /// runtime, or a reconnect attempt failed and will be retried. Returns
    /// whether the content view must be cleared because nothing is displayed.
    pub fn settle(&mut self, generation: u64, keep: bool) -> bool {
        if !self.current(generation) {
            return false;
        }
        self.opening = false;
        if keep {
            return false;
        }
        self.supervised = None;
        self.unload()
    }

    pub fn target(&self) -> (String, String) {
        (self.repository.clone(), self.worktree.clone())
    }

    /// The generation displaying or loading `worktree`'s runtime. An open still
    /// under way waits on the worktree's lock and reaches the new runtime itself.
    pub fn showing(&self, worktree: &str) -> Option<u64> {
        (self.worktree == worktree && self.supervised.is_some() && !self.opening)
            .then_some(self.generation)
    }

    /// Opening or loading; the supervisor leaves such a pane alone.
    pub fn busy(&self) -> bool {
        self.opening || self.pending.is_some()
    }

    /// Opening, loading, or recovering a supervised runtime, so status polls
    /// stay frequent until it settles.
    pub fn settling(&self) -> bool {
        self.busy() || (self.supervised.is_some() && (!self.ready || self.stopped > 0))
    }

    /// Decides how to keep a displayed worktree available after a status poll.
    /// `elsewhere` means another window is opening the same worktree.
    pub fn observe(&mut self, status: Option<&Runtime>, elsewhere: bool) -> Option<Supervise> {
        if self.busy() || self.supervised.is_none() {
            return None;
        }
        let state = status.map(|s| s.state);
        if state != Some(State::Stopped) || elsewhere {
            self.stopped = 0;
        }
        match state {
            Some(State::Running) => {
                let runtime = status?;
                let origin = security::runtime_url(runtime.url.as_deref()?).ok()?;
                let pid = runtime.pid?;
                let shown = self.supervised.as_mut()?;
                if self.ready && shown.matches(&origin, pid, runtime.build_id.as_deref()) {
                    // The loaded UI can reconnect to another process of the same build.
                    shown.pid = pid;
                    return None;
                }
                if !self.ready && !self.allow_relaunch() {
                    return Some(self.give_up());
                }
                Some(Supervise::Follow(
                    self.generation,
                    Opened {
                        url: origin,
                        pid,
                        build_id: runtime.build_id.clone(),
                        run_id: runtime.run_id.clone(),
                        mode: runtime.mode.clone().unwrap_or_default(),
                        spawned: false,
                    },
                ))
            }
            Some(State::Stopped) if !elsewhere => {
                self.stopped += 1;
                if self.stopped < STOPPED_POLLS {
                    return None;
                }
                if !self.allow_relaunch() {
                    return Some(self.give_up());
                }
                self.stopped = 0;
                Some(Supervise::Relaunch(self.generation))
            }
            _ => None,
        }
    }

    fn allow_relaunch(&mut self) -> bool {
        if self.failures >= RELAUNCHES {
            return false;
        }
        self.failures += 1;
        true
    }

    /// Stops supervising after repeated failures. The view keeps its page and
    /// allowed origin until the caller runs `abandon`, so a newer selection
    /// made in between still clears the page itself.
    fn give_up(&mut self) -> Supervise {
        self.supervised = None;
        self.reconnecting = None;
        self.ready = false;
        self.report(
            self.generation,
            "error",
            json!({
                "code": "runtime_stopped",
                "message": "Rhizome stopped and did not stay running after 3 restarts. Check the worktree’s Rhizome log, then try again.",
            }),
        );
        Supervise::GaveUp(self.generation)
    }

    /// Unloads the page `generation` gave up on. Returns whether the caller
    /// must clear the content view; a newer generation owns the view instead.
    pub fn abandon(&mut self, generation: u64) -> bool {
        self.current(generation) && self.unload()
    }

    pub fn current(&self, generation: u64) -> bool {
        self.generation == generation
    }

    /// Reuses a loaded page only when it belongs to the same runtime build
    /// and the open did not restart it.
    pub fn expect(
        &mut self,
        generation: u64,
        url: &Url,
        pid: i64,
        build_id: Option<&str>,
        restarted: bool,
    ) -> Load {
        if !self.current(generation) {
            return Load::Stale;
        }
        self.unreported = None;
        let shown = Shown {
            pid,
            origin: url.clone(),
            build_id: build_id.map(str::to_owned),
        };
        self.supervised = Some(shown.clone());
        *self.expected.write().unwrap() = Some(url.clone());
        let reuse = !restarted
            && self
                .page
                .as_ref()
                .is_some_and(|page| page.matches(url, pid, build_id));
        if reuse {
            self.page = Some(shown);
            self.ready = true;
            self.failures = 0;
            Load::Ready
        } else {
            self.page = None;
            self.pending = Some(generation);
            self.navigated = false;
            Load::Navigate
        }
    }

    /// Records that the content view began loading a page of the expected
    /// runtime, after the pending load's navigation was issued.
    pub fn navigation_started(&mut self, url: &Url) {
        let expected = self.expected.read().unwrap();
        let loading = self.pending.is_some() || self.overdue == Some(self.generation);
        if loading
            && expected
                .as_ref()
                .is_some_and(|o| security::same_origin(o, url))
        {
            self.navigated = true;
        }
    }

    /// Completes the pending load when the page that finished is the runtime's.
    /// A load that already timed out still completes its own generation.
    pub fn loaded(&mut self, url: &Url) -> Option<u64> {
        let generation = self
            .pending
            .or(self.overdue.filter(|g| *g == self.generation))?;
        let origin = self.expected.read().unwrap().clone()?;
        if !self.navigated || !security::same_origin(&origin, url) {
            return None;
        }
        self.pending = None;
        self.overdue = None;
        self.ready = true;
        self.unreported = (!self.reported).then_some(generation);
        self.failures = 0;
        self.page = self.supervised.clone();
        Some(generation)
    }

    /// Whether the loaded page of `generation` still waits for its first report.
    pub fn awaiting_report(&self, generation: u64) -> bool {
        self.unreported == Some(generation)
    }

    /// The current document reported for the first time; returns the
    /// generation this shows, when its content waited for that report.
    pub fn first_report(&mut self) -> Option<u64> {
        self.unreported.take()
    }

    /// Stops waiting for `generation`'s page to report, as for a runtime too
    /// old to report; returns whether it was still waiting.
    pub fn report_overdue(&mut self, generation: u64) -> bool {
        let waiting = self.awaiting_report(generation);
        if waiting {
            self.unreported = None;
        }
        waiting
    }
    pub fn timed_out(&mut self, generation: u64) -> bool {
        let expired = self.pending == Some(generation);
        if expired {
            self.pending = None;
            self.overdue = Some(generation);
        }
        expired
    }

    pub fn cover(&mut self, covered: bool) {
        self.covered = covered;
    }

    pub fn visible(&self) -> bool {
        self.ready && !self.covered && self.unreported.is_none()
    }

    pub fn send(&self, message: Value) {
        if let Some(channel) = &self.channel {
            let _ = channel.send(message);
        }
    }

    /// Reports an open step to the shell unless a newer open replaced it.
    pub fn report(&self, generation: u64, step: &str, detail: Value) {
        if !self.current(generation) {
            return;
        }
        let mut message = json!({
            "type": "open",
            "generation": generation,
            "started": self.started,
            "repository": self.repository,
            "worktree": self.worktree,
            "step": step,
        });
        if let Some(reason) = self.reconnecting {
            message["reconnecting"] = reason.into();
        }
        if let (Some(message), Value::Object(detail)) = (message.as_object_mut(), detail) {
            message.extend(detail);
        }
        self.send(message);
    }
}

#[derive(Default)]
pub struct Panes(Mutex<HashMap<String, Pane>>);

impl Panes {
    pub fn with<T>(&self, window: &str, f: impl FnOnce(&mut Pane) -> T) -> Option<T> {
        self.0.lock().unwrap().get_mut(window).map(f)
    }

    pub fn insert(&self, window: String, pane: Pane) {
        self.0.lock().unwrap().insert(window, pane);
    }

    pub fn deliver(&self, window: &str, message: Value) {
        self.with(window, |pane| pane.deliver(message));
    }

    pub fn remove(&self, window: &str) {
        self.0.lock().unwrap().remove(window);
    }

    /// Each window's repository and its reported count of task items that
    /// need the person.
    pub fn task_needs(&self) -> Vec<(String, u32)> {
        self.0
            .lock()
            .unwrap()
            .values()
            .filter_map(|pane| Some((pane.target().0, pane.tasks.as_ref()?.needs)))
            .collect()
    }

    pub fn broadcast(&self, message: &Value) {
        for pane in self.0.lock().unwrap().values() {
            pane.send(message.clone());
        }
    }

    /// Puts every pane targeting `worktree` to sleep. Returns each window with
    /// its sleeping generation and whether its content view must be cleared.
    pub fn sleep(&self, worktree: &str) -> Vec<(String, u64, bool)> {
        self.0
            .lock()
            .unwrap()
            .iter_mut()
            .filter_map(|(window, pane)| {
                let (generation, cleared) = pane.sleep(worktree)?;
                Some((window.clone(), generation, cleared))
            })
            .collect()
    }

    /// Fences every open and returns the views that need to leave their runtime pages.
    #[cfg(any(target_os = "macos", target_os = "linux"))]
    pub fn sleep_all(&self) -> Vec<String> {
        let mut panes = self.0.lock().unwrap();
        let mut cleared = vec![];
        for (window, pane) in panes.iter_mut().filter(|(_, p)| !p.worktree.is_empty()) {
            let worktree = pane.worktree.clone();
            if let Some((_, true)) = pane.sleep(&worktree) {
                cleared.push(window.clone());
            }
        }
        cleared
    }

    /// Windows displaying `worktree`'s runtime, with their generations.
    pub fn showing(&self, worktree: &str) -> Vec<(String, u64)> {
        self.0
            .lock()
            .unwrap()
            .iter()
            .filter_map(|(window, pane)| Some((window.clone(), pane.showing(worktree)?)))
            .collect()
    }

    /// Worktrees some window is opening or loading.
    pub fn opening(&self) -> BTreeSet<String> {
        busy(&self.0.lock().unwrap())
    }

    /// Worktrees some window shows or is opening; their status is always polled.
    pub fn displayed(&self) -> BTreeSet<String> {
        self.0
            .lock()
            .unwrap()
            .values()
            .filter(|p| !p.worktree.is_empty())
            .map(|p| p.worktree.clone())
            .collect()
    }

    pub fn settling(&self) -> bool {
        self.0.lock().unwrap().values().any(Pane::settling)
    }

    pub fn supervise(&self, runtimes: &BTreeMap<String, Runtime>) -> Vec<(String, Supervise)> {
        let mut panes = self.0.lock().unwrap();
        let busy = busy(&panes);
        panes
            .iter_mut()
            .filter_map(|(window, pane)| {
                let elsewhere = busy.contains(&pane.worktree);
                pane.observe(runtimes.get(&pane.worktree), elsewhere)
                    .map(|action| (window.clone(), action))
            })
            .collect()
    }
}

fn busy(panes: &HashMap<String, Pane>) -> BTreeSet<String> {
    panes
        .values()
        .filter(|p| p.busy())
        .map(|p| p.worktree.clone())
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn url(raw: &str) -> Url {
        Url::parse(raw).unwrap()
    }

    /// The content view starts and finishes loading `page`, which reports
    /// as a current runtime page does.
    fn finish(pane: &mut Pane, page: &Url) -> Option<u64> {
        pane.navigation_started(page);
        pane.reported = true;
        pane.loaded(page)
    }

    /// Starts a user's open as the shell's `selection`th choice.
    fn open(pane: &mut Pane, selection: u64, worktree: &str) -> u64 {
        pane.select(selection, 1, "r", worktree).unwrap().0
    }

    #[test]
    fn a_finder_update_or_close_that_arrives_late_leaves_the_finder_as_it_should_be() {
        let mut pane = Pane::default();
        let model = || serde_json::json!({"opened": 1.0});
        assert_eq!(pane.open_finder(model(), 1.0, 1, true), Some(true));
        // A live update shows without taking focus; an older one is dropped.
        assert_eq!(pane.open_finder(model(), 1.0, 3, true), Some(false));
        assert_eq!(pane.open_finder(model(), 1.0, 2, true), None);
        assert!(pane.close_finder(Some(1.0)));
        // An update for that opening, sent before the close, stays hidden.
        assert_eq!(pane.open_finder(model(), 1.0, 4, true), None);
        assert!(!pane.finder_open);

        // A close that overtakes its opening's first show keeps it hidden too.
        assert!(!pane.close_finder(Some(2.0)));
        assert_eq!(pane.open_finder(model(), 2.0, 5, true), None);

        // A later opening shows; a late close or update for an older one, as
        // after switching finders, leaves it as it is.
        assert_eq!(pane.open_finder(model(), 4.0, 6, false), Some(true));
        assert!(!pane.close_finder(Some(2.0)));
        assert_eq!(pane.open_finder(model(), 3.0, 7, false), None);
        assert!(pane.finder_open);
        // Switching finders starts a new opening, which takes focus; a choice
        // from the one it replaced no longer counts.
        assert_eq!(pane.open_finder(model(), 5.0, 8, false), Some(true));
        assert!(pane.finder_shows(5.0));
        assert!(!pane.finder_shows(4.0));
        // The app's own close, after a choice, closes what is on screen and
        // clears the model it showed.
        assert!(pane.close_finder(None));
        assert_eq!(pane.finder_model, Some(Value::Null));
        assert_eq!(pane.open_finder(model(), 5.0, 9, false), None);
    }

    #[test]
    fn a_recreated_finder_receives_the_latest_model_when_reopened_during_close() {
        fn channel() -> (Channel<Value>, std::sync::mpsc::Receiver<Value>) {
            let (sent, received) = std::sync::mpsc::channel();
            let channel = Channel::new(move |body| {
                if let tauri::ipc::InvokeResponseBody::Json(text) = body {
                    sent.send(serde_json::from_str(&text).unwrap()).unwrap();
                }
                Ok(())
            });
            (channel, received)
        }

        let mut pane = Pane::default();
        let first = json!({"opened": 1.0, "rows": ["first"]});
        pane.open_finder(first.clone(), 1.0, 1, true);
        let (old_channel, old_messages) = channel();
        pane.attach_finder(old_channel);
        assert_eq!(old_messages.try_recv().unwrap(), first);
        assert!(pane.close_finder(Some(1.0)));
        assert_eq!(old_messages.try_recv().unwrap(), Value::Null);

        // A new opening and its update arrive before the old native view closes.
        pane.open_finder(json!({"opened": 2.0, "rows": []}), 2.0, 2, true);
        let latest = json!({"opened": 2.0, "rows": ["newest"]});
        pane.open_finder(latest.clone(), 2.0, 3, true);
        assert!(!pane.close_finder(Some(1.0)));
        pane.detach_finder();

        let (new_channel, new_messages) = channel();
        pane.attach_finder(new_channel);
        assert_eq!(new_messages.try_recv().unwrap(), latest);
        assert!(new_messages.try_recv().is_err());
        assert!(pane.finder_shows(2.0));
        assert!(pane.close_finder(Some(2.0)));
        assert_eq!(new_messages.try_recv().unwrap(), Value::Null);
    }

    #[test]
    fn a_restart_reloads_loading_panes_but_leaves_opens_to_finish() {
        let mut pane = Pane::default();
        let generation = open(&mut pane, 1, "/w");
        assert_eq!(
            pane.showing("/w"),
            None,
            "the open reaches the new runtime itself"
        );
        pane.expect(generation, &url("http://127.0.0.1:1111/"), 1, None, true);
        pane.settle(generation, true);
        assert_eq!(
            pane.showing("/w"),
            Some(generation),
            "still loading the old page"
        );
        assert_eq!(pane.showing("/other"), None);
    }

    #[test]
    fn a_loaded_page_stays_hidden_until_it_reports() {
        let mut pane = Pane::default();
        let origin = url("http://127.0.0.1:1111/");
        let generation = open(&mut pane, 1, "/w");
        pane.expect(generation, &origin, 1, None, true);
        pane.navigation_started(&origin);
        assert_eq!(pane.loaded(&origin), Some(generation));
        assert!(pane.awaiting_report(generation));
        assert!(!pane.visible(), "drawn only once it reports");
        assert_eq!(pane.first_report(), Some(generation));
        assert!(pane.visible());
        assert_eq!(
            pane.first_report(),
            None,
            "a later report reveals nothing new"
        );
    }

    #[test]
    fn a_page_that_never_reports_shows_once_overdue() {
        let mut pane = Pane::default();
        let origin = url("http://127.0.0.1:1111/");
        let generation = open(&mut pane, 1, "/w");
        pane.expect(generation, &origin, 1, None, true);
        pane.navigation_started(&origin);
        pane.loaded(&origin);
        assert!(
            !pane.report_overdue(generation + 1),
            "only its own generation"
        );
        assert!(pane.report_overdue(generation));
        assert!(pane.visible());
        assert!(!pane.report_overdue(generation));
    }

    #[test]
    fn a_late_finish_of_the_old_page_does_not_complete_the_new_load() {
        let mut pane = Pane::default();
        let origin = url("http://127.0.0.1:1111/");
        let first = open(&mut pane, 1, "/w");
        pane.expect(first, &origin, 1, None, true);
        assert_eq!(finish(&mut pane, &origin), Some(first));
        let generation = pane.resume(first, 2, Some("moved")).unwrap();
        pane.expect(generation, &origin, 2, None, true);
        assert_eq!(
            pane.loaded(&origin),
            None,
            "the old page finished before the reload began"
        );
        assert!(!pane.visible());
        assert_eq!(finish(&mut pane, &origin), Some(generation));
    }

    #[test]
    fn a_newer_open_discards_the_slower_earlier_one() {
        let mut pane = Pane::default();
        let first = open(&mut pane, 1, "/w");
        let second = open(&mut pane, 2, "/w");
        assert!(!pane.current(first));
        assert!(matches!(
            pane.expect(first, &url("http://127.0.0.1:1111/"), 1, None, true),
            Load::Stale
        ));
        assert_eq!(*pane.expected.read().unwrap(), None);
        assert!(matches!(
            pane.expect(second, &url("http://127.0.0.1:2222/"), 1, None, true),
            Load::Navigate
        ));
        assert_eq!(finish(&mut pane, &url("http://127.0.0.1:1111/")), None);
        assert!(!pane.visible());
        assert_eq!(
            finish(&mut pane, &url("http://127.0.0.1:2222/notes")),
            Some(second)
        );
        assert!(pane.visible());
    }

    #[test]
    fn a_selection_that_arrives_after_a_newer_one_is_discarded() {
        let mut pane = Pane::default();
        let newer = open(&mut pane, 7, "/b");
        assert_eq!(pane.select(6, 2, "r", "/a"), None);
        assert!(!pane.deselect(5));
        assert!(pane.current(newer));
        assert_eq!(pane.target().1, "/b");
        let (_, cleared) = pane.select(7, 3, "r", "/a").unwrap();
        assert!(!cleared, "nothing was loaded yet");
    }

    #[test]
    fn content_stays_hidden_until_loaded_and_while_covered() {
        let mut pane = Pane::default();
        let generation = open(&mut pane, 1, "/w");
        pane.expect(generation, &url("http://127.0.0.1:1111/"), 1, None, true);
        assert!(!pane.visible());
        assert_eq!(finish(&mut pane, &url("about:blank")), None);
        pane.cover(true);
        finish(&mut pane, &url("http://127.0.0.1:1111/"));
        assert!(!pane.visible());
        pane.cover(false);
        assert!(pane.visible());
        open(&mut pane, 2, "/w");
        assert!(!pane.visible());
    }

    #[test]
    fn same_runtime_is_reused_unless_it_restarted() {
        let mut pane = Pane::default();
        let runtime = url("http://127.0.0.1:1111/");
        let first = open(&mut pane, 1, "/w");
        pane.expect(first, &runtime, 1, None, false);
        finish(&mut pane, &runtime);
        let again = open(&mut pane, 2, "/w");
        assert!(matches!(
            pane.expect(again, &runtime, 1, None, false),
            Load::Ready
        ));
        assert!(pane.visible());
        let restarted = open(&mut pane, 3, "/w");
        assert!(matches!(
            pane.expect(restarted, &runtime, 1, None, true),
            Load::Navigate
        ));
        assert!(pane.timed_out(restarted));
        assert!(!pane.timed_out(restarted));
    }

    #[test]
    fn a_page_that_finishes_after_its_timeout_still_shows() {
        let mut pane = Pane::default();
        let runtime = url("http://127.0.0.1:1111/");
        let first = open(&mut pane, 1, "/w");
        pane.expect(first, &runtime, 1, None, true);
        assert!(pane.timed_out(first));
        assert_eq!(finish(&mut pane, &runtime), Some(first));
        assert!(pane.visible());
        let next = open(&mut pane, 2, "/w");
        pane.expect(next, &runtime, 1, None, true);
        assert!(pane.timed_out(next));
        open(&mut pane, 3, "/other");
        assert_eq!(
            finish(&mut pane, &runtime),
            None,
            "a newer open owns the view"
        );
    }

    #[test]
    fn a_retry_after_an_unfinished_load_navigates_again() {
        let mut pane = Pane::default();
        let runtime = url("http://127.0.0.1:1111/");
        let first = open(&mut pane, 1, "/w");
        assert!(matches!(
            pane.expect(first, &runtime, 1, None, false),
            Load::Navigate
        ));
        assert!(pane.timed_out(first));
        let retry = open(&mut pane, 2, "/w");
        assert!(matches!(
            pane.expect(retry, &runtime, 1, None, false),
            Load::Navigate
        ));
        assert!(!pane.visible());
    }

    fn runtime(state: State, origin: &str, pid: i64) -> Runtime {
        Runtime {
            state,
            mode: Some("headless".into()),
            pid: Some(pid),
            run_id: None,
            url: Some(origin.into()),
            version: None,
            build_id: None,
            build: None,
            provider_access: None,
            executable: None,
        }
    }

    /// A pane showing `origin` from runtime pid 1, as after a completed open.
    fn displayed(origin: &str) -> Pane {
        displayed_build(origin, None)
    }

    fn displayed_build(origin: &str, build_id: Option<&str>) -> Pane {
        let mut pane = Pane::default();
        let generation = open(&mut pane, 1, "/w");
        pane.expect(generation, &url(origin), 1, build_id, true);
        pane.settle(generation, true);
        finish(&mut pane, &url(origin));
        pane
    }

    const A: &str = "http://127.0.0.1:1111/";
    const B: &str = "http://127.0.0.1:2222/";

    /// Relaunches after two stopped polls, then fails without loading a page.
    fn fail_relaunch(pane: &mut Pane, stopped: &Runtime) {
        assert_eq!(pane.observe(Some(stopped), false), None);
        let Some(Supervise::Relaunch(generation)) = pane.observe(Some(stopped), false) else {
            panic!("expected a relaunch");
        };
        let generation = pane.resume(generation, 2, Some("stopped")).unwrap();
        assert_eq!(pane.observe(Some(stopped), false), None, "busy");
        pane.settle(generation, true);
    }

    #[test]
    fn a_pane_settles_once_its_page_loads_and_its_runtime_runs() {
        let mut pane = Pane::default();
        assert!(!pane.settling());
        let generation = open(&mut pane, 1, "/w");
        assert!(pane.settling(), "opening");
        pane.expect(generation, &url(A), 1, None, true);
        pane.settle(generation, true);
        assert!(pane.settling(), "loading");
        finish(&mut pane, &url(A));
        assert!(!pane.settling());

        let stopped = runtime(State::Stopped, A, 0);
        assert_eq!(pane.observe(Some(&stopped), false), None);
        assert!(pane.settling(), "a stopped runtime awaits relaunch");
        assert_eq!(
            pane.observe(Some(&runtime(State::Running, A, 1)), false),
            None
        );
        assert!(!pane.settling(), "the runtime came back");

        pane.sleep("/w");
        assert!(!pane.settling(), "the user stopped it");
    }

    #[test]
    fn three_consecutive_failed_relaunches_give_up() {
        let mut pane = displayed(A);
        let stopped = runtime(State::Stopped, A, 0);
        for _ in 0..3 {
            fail_relaunch(&mut pane, &stopped);
        }
        pane.observe(Some(&stopped), false);
        let gave_up = Some(Supervise::GaveUp(pane.generation));
        assert_eq!(pane.observe(Some(&stopped), false), gave_up);
        assert!(pane.reconnecting.is_none());
        assert!(!pane.visible());
        assert!(pane.abandon(pane.generation));
        assert_eq!(*pane.expected.read().unwrap(), None, "the view is cleared");
        assert_eq!(pane.observe(Some(&stopped), false), None);
        assert_eq!(pane.observe(Some(&stopped), false), None);
    }

    #[test]
    fn a_completed_load_resets_the_relaunch_count() {
        let mut pane = displayed(A);
        let stopped = runtime(State::Stopped, A, 0);
        fail_relaunch(&mut pane, &stopped);
        fail_relaunch(&mut pane, &stopped);
        pane.observe(Some(&stopped), false);
        let Some(Supervise::Relaunch(generation)) = pane.observe(Some(&stopped), false) else {
            panic!("expected a relaunch");
        };
        let generation = pane.resume(generation, 3, Some("stopped")).unwrap();
        pane.expect(generation, &url(B), 2, None, true);
        pane.settle(generation, true);
        finish(&mut pane, &url(B));
        for _ in 0..3 {
            fail_relaunch(&mut pane, &stopped);
        }
    }

    #[test]
    fn a_same_origin_replacement_reloads_when_the_build_changes_or_is_unknown() {
        for (loaded, replacement) in [(Some("old"), Some("new")), (None, None)] {
            let mut pane = displayed_build(A, loaded);
            let mut runtime = runtime(State::Running, A, 2);
            runtime.build_id = replacement.map(str::to_owned);
            runtime.run_id = Some("replacement".into());
            let Some(Supervise::Follow(generation, opened)) = pane.observe(Some(&runtime), false)
            else {
                panic!("expected a follow after the runtime was replaced");
            };
            assert_eq!(opened.build_id.as_deref(), replacement);
            assert_eq!(opened.run_id.as_deref(), Some("replacement"));
            let generation = pane.resume(generation, 2, Some("moved")).unwrap();
            assert!(matches!(
                pane.expect(
                    generation,
                    &opened.url,
                    opened.pid,
                    opened.build_id.as_deref(),
                    false
                ),
                Load::Navigate
            ));
        }
    }

    #[test]
    fn a_ready_pane_reuses_its_page_for_the_same_build_and_origin() {
        let mut pane = displayed_build(A, Some("build"));
        let mut running = runtime(State::Running, A, 1);
        running.build_id = Some("build".into());
        assert_eq!(pane.observe(Some(&running), false), None);
        running.pid = Some(7);
        assert_eq!(pane.observe(Some(&running), false), None);
        assert_eq!(pane.supervised.as_ref().unwrap().pid, 7);
        assert!(pane.visible());
        running.url = Some(B.into());
        assert_eq!(
            pane.observe(Some(&running), false),
            Some(Supervise::Follow(
                pane.generation,
                Opened {
                    url: url(B),
                    pid: 7,
                    build_id: Some("build".into()),
                    run_id: None,
                    spawned: false,
                    mode: "headless".into(),
                },
            ))
        );
        assert_eq!(pane.failures, 0, "following a ready page is not a retry");
    }

    #[test]
    fn reopening_checks_the_loaded_build_even_when_the_bridge_reused_the_runtime() {
        let mut pane = displayed_build(A, Some("old"));
        let generation = open(&mut pane, 2, "/w");
        assert!(matches!(
            pane.expect(generation, &url(A), 1, Some("new"), false),
            Load::Navigate
        ));
    }

    #[test]
    fn a_failed_reconnect_follows_a_runtime_started_elsewhere() {
        let mut pane = displayed(A);
        let generation = pane.resume(pane.generation, 2, Some("stopped")).unwrap();
        pane.settle(generation, true);
        assert_eq!(
            pane.observe(Some(&runtime(State::Running, A, 9)), false),
            Some(Supervise::Follow(
                generation,
                Opened {
                    url: url(A),
                    pid: 9,
                    build_id: None,
                    run_id: None,
                    spawned: false,
                    mode: "headless".into(),
                },
            ))
        );
    }

    #[test]
    fn supervisor_actions_are_dropped_after_a_newer_selection() {
        let mut pane = displayed(A);
        let Some(Supervise::Follow(follow, ..)) =
            pane.observe(Some(&runtime(State::Running, B, 8)), false)
        else {
            panic!("expected a follow");
        };
        let (_, cleared) = pane.select(2, 2, "other", "/other").unwrap();
        assert!(cleared, "the other worktree's page leaves the view");
        assert_eq!(pane.resume(follow, 3, Some("moved")), None);
        assert_eq!(pane.target(), ("other".into(), "/other".into()));

        let mut pane = displayed(A);
        let stopped = runtime(State::Stopped, A, 0);
        pane.observe(Some(&stopped), false);
        let Some(Supervise::Relaunch(relaunch)) = pane.observe(Some(&stopped), false) else {
            panic!("expected a relaunch");
        };
        assert!(pane.deselect(2));
        assert_eq!(pane.resume(relaunch, 3, Some("stopped")), None);
    }

    #[test]
    fn a_stale_give_up_leaves_a_newer_selection_displayed() {
        let mut pane = displayed(A);
        let stopped = runtime(State::Stopped, A, 0);
        for _ in 0..3 {
            fail_relaunch(&mut pane, &stopped);
        }
        pane.observe(Some(&stopped), false);
        let Some(Supervise::GaveUp(gave_up)) = pane.observe(Some(&stopped), false) else {
            panic!("expected to give up");
        };
        let (other, cleared) = pane.select(2, 2, "other", "/other").unwrap();
        assert!(cleared, "the abandoned page leaves the view");
        pane.expect(other, &url(B), 2, None, true);
        finish(&mut pane, &url(B));
        assert!(!pane.abandon(gave_up), "the newer selection owns the view");
        assert_eq!(*pane.expected.read().unwrap(), Some(url(B)));
        assert!(pane.visible());
    }

    #[test]
    fn a_sleeping_worktree_is_not_relaunched_until_opened_again() {
        let panes = Panes::default();
        panes.insert("window-1".into(), displayed(A));
        panes.insert("window-2".into(), displayed(A));
        let mut other = Pane::default();
        open(&mut other, 1, "/other");
        panes.insert("window-3".into(), other);
        let mut cleared: Vec<_> = panes
            .sleep("/w")
            .into_iter()
            .filter_map(|(window, _, cleared)| cleared.then_some(window))
            .collect();
        cleared.sort();
        assert_eq!(cleared, ["window-1", "window-2"]);
        let stopped = BTreeMap::from([("/w".to_string(), runtime(State::Stopped, A, 0))]);
        for _ in 0..3 {
            assert!(panes.supervise(&stopped).is_empty());
        }
        panes.with("window-1", |pane| {
            assert!(!pane.visible());
            assert_eq!(pane.target().1, "/w", "the selection stays");
            let generation = open(pane, 2, "/w");
            pane.expect(generation, &url(A), 2, None, true);
            pane.settle(generation, true);
            finish(pane, &url(A));
            assert!(pane.visible(), "opening again wakes it");
        });
    }

    #[test]
    fn sleep_fences_an_open_in_progress_and_a_failed_stop_wakes_quietly() {
        let mut pane = Pane::default();
        let opening = open(&mut pane, 1, "/w");
        let (sleeping, _) = pane.sleep("/w").unwrap();
        assert!(matches!(
            pane.expect(opening, &url(A), 1, None, false),
            Load::Stale
        ));
        assert!(!pane.busy(), "the supervisor and other windows see no open");

        let woken = pane.resume(sleeping, 2, None).unwrap();
        assert!(pane.reconnecting.is_none(), "shown as an ordinary open");
        pane.expect(woken, &url(A), 1, None, false);
        finish(&mut pane, &url(A));
        assert!(pane.visible());
    }

    #[test]
    fn deselecting_stops_supervision_and_clears_the_view() {
        let panes = Panes::default();
        panes.insert("window-1".into(), displayed(A));
        assert_eq!(panes.with("window-1", |p| p.deselect(2)), Some(true));
        assert!(panes.displayed().is_empty());
        let stopped = BTreeMap::from([("/w".to_string(), runtime(State::Stopped, A, 0))]);
        for _ in 0..3 {
            assert!(panes.supervise(&stopped).is_empty());
        }
        panes.with("window-1", |pane| {
            assert_eq!(*pane.expected.read().unwrap(), None);
            assert!(!pane.visible());
        });
    }

    #[test]
    fn an_open_that_displays_nothing_clears_the_view() {
        let mut pane = displayed(A);
        let generation = open(&mut pane, 2, "/w");
        assert!(pane.settle(generation, false), "trust or setup is required");
        assert_eq!(*pane.expected.read().unwrap(), None);
        let generation = open(&mut pane, 3, "/w");
        assert!(!pane.settle(generation, false), "nothing left to clear");
    }

    #[test]
    fn only_displayed_idle_worktrees_are_relaunched() {
        let stopped = runtime(State::Stopped, A, 0);
        let mut idle = Pane::default();
        let mut errored = Pane::default();
        let generation = open(&mut errored, 1, "/w");
        errored.settle(generation, false);
        let mut starting = displayed(A);
        let mut opened_elsewhere = displayed(A);
        for _ in 0..3 {
            assert_eq!(idle.observe(Some(&stopped), false), None);
            assert_eq!(errored.observe(Some(&stopped), false), None);
            assert_eq!(opened_elsewhere.observe(Some(&stopped), true), None);
            assert_eq!(
                starting.observe(Some(&runtime(State::Starting, A, 0)), false),
                None
            );
            assert_eq!(starting.observe(None, false), None);
        }
    }

    #[test]
    fn panes_report_the_worktrees_they_are_opening() {
        let panes = Panes::default();
        let mut opening = Pane::default();
        open(&mut opening, 1, "/opening");
        panes.insert("window-1".into(), opening);
        let shown = displayed(A);
        let generation = shown.generation;
        panes.insert("window-2".into(), shown);
        assert_eq!(panes.opening(), BTreeSet::from(["/opening".to_string()]));
        assert_eq!(
            panes.displayed(),
            BTreeSet::from(["/opening".to_string(), "/w".to_string()])
        );
        let runtimes = BTreeMap::from([("/w".to_string(), runtime(State::Running, B, 3))]);
        assert_eq!(
            panes.supervise(&runtimes),
            vec![(
                "window-2".to_string(),
                Supervise::Follow(
                    generation,
                    Opened {
                        url: url(B),
                        pid: 3,
                        build_id: None,
                        run_id: None,
                        spawned: false,
                        mode: "headless".into(),
                    },
                )
            )]
        );
    }
}
