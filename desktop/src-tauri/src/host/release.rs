//! Letting go of held runtimes: Quit Rhizome Completely drains, stops or
//! waits for the run, then stops the runtimes; the native terminate path does
//! the same within a short budget without waiting on anything.
use super::{
    api::{label, Running},
    Api, Host, Release,
};
use crate::{
    bridge::{self, Failure, Request},
    commands::Desktop,
    pipeline::HeadlessWorktrees,
};
use std::{
    collections::{BTreeMap, BTreeSet},
    future::Future,
    path::Path,
    sync::atomic::Ordering,
    time::Duration,
};
use tauri::{AppHandle, Manager};

const REQUEST: Duration = Duration::from_secs(10);
/// How often Quit Completely asks whether the run it waits for has ended.
const POLL: Duration = Duration::from_secs(1);
/// Failed drain answers in a row after which waiting gives up on a runtime,
/// asks it once more to stop its run, and moves on.
const WAIT_FAILURES: u32 = 30;
/// The exit path drains and stops runs within this, all hosts together.
const EXIT_BUDGET: Duration = Duration::from_secs(3);

/// A held runtime whose drain reported work, or did not answer.
pub struct Busy {
    pub api: Api,
    pub repository: String,
    /// The run the drain reported; `None` when the drain failed.
    pub running: Option<Running>,
}

impl Busy {
    /// Repository and task name, for the quit question.
    pub fn describe(busy: &[Busy]) -> Vec<(String, String)> {
        busy.iter()
            .filter_map(|b| {
                let running = b.running.as_ref()?;
                Some((
                    b.repository.clone(),
                    label(&running.name, &running.task).to_string(),
                ))
            })
            .collect()
    }
}

/// Stops the host loop from opening or reconnecting runtimes, and waits for
/// an open already in flight, so the drain that follows covers every runtime
/// the app will hold. Quit Completely calls it once it is committed to quit.
pub async fn freeze(app: &AppHandle) {
    let host = app.state::<Host>();
    host.closing.store(true, Ordering::SeqCst);
    drop(host.syncing.lock().await);
}

/// Drains every held runtime, so no new run starts, and returns those whose
/// drain answer reports a run or a started pass, or that did not answer.
pub async fn drain_all(app: &AppHandle) -> Vec<Busy> {
    drain(app.state::<Host>().named_apis()).await
}

async fn drain(apis: Vec<(String, Api)>) -> Vec<Busy> {
    let mut busy = vec![];
    for (repository, api) in apis {
        let running = match api.drain(REQUEST).await {
            Ok(None) => continue,
            Ok(Some(running)) => Some(running),
            Err(_) => None,
        };
        busy.push(Busy {
            api,
            repository,
            running,
        });
    }
    busy
}

/// Stops each busy runtime's run, recorded as stopped, and returns once
/// every stop has answered or timed out.
pub async fn stop_runs(busy: &[Busy]) {
    let stops = busy.iter().map(|b| {
        let api = b.api.clone();
        tauri::async_runtime::spawn(async move { api.stop_run(REQUEST).await })
    });
    for stop in stops.collect::<Vec<_>>() {
        let _ = stop.await;
    }
}

/// Waits until no busy runtime's drain reports work. A failed answer is not
/// an idle one: the runtime may be briefly unresponsive while its task runs.
/// After [`WAIT_FAILURES`] failures in a row, it asks the runtime once more
/// to stop the run and moves on.
pub async fn wait_idle(busy: &[Busy]) {
    wait_idle_up_to(busy, WAIT_FAILURES).await
}

async fn wait_idle_up_to(busy: &[Busy], failures: u32) {
    for b in busy {
        let mut failed = 0;
        loop {
            match b.api.drain(REQUEST).await {
                Ok(None) => break,
                Ok(Some(_)) => failed = 0,
                Err(_) => {
                    failed += 1;
                    if failed >= failures {
                        let _ = b.api.stop_run(REQUEST).await;
                        break;
                    }
                }
            }
            tokio::time::sleep(POLL).await;
        }
    }
}

/// Releases the host streams, then shuts down the headless runtimes the
/// app opened for the host or for windows.
pub async fn release_all(
    app: &AppHandle,
    window_worktrees: HeadlessWorktrees,
) -> Vec<(String, String)> {
    let host = app.state::<Host>();
    host.closing.store(true, Ordering::SeqCst);
    let _syncing = host.syncing.lock().await;
    release_headless(host.release(), window_worktrees, |worktree, run_ids| {
        let app = app.clone();
        async move {
            let desktop = app.state::<Desktop>();
            stop_headless(&desktop.directory, &bridge::sidecar()?, &worktree, &run_ids).await
        }
    })
    .await
}

async fn release_headless<F>(
    held: Vec<Release>,
    window_worktrees: HeadlessWorktrees,
    stop: impl Fn(String, BTreeSet<Option<String>>) -> F,
) -> Vec<(String, String)>
where
    F: Future<Output = Result<(), Failure>> + Send + 'static,
{
    let mut worktrees: BTreeMap<_, _> = window_worktrees
        .into_iter()
        .map(|(worktree, run_id)| (worktree, BTreeSet::from([run_id])))
        .collect();
    for held in held.into_iter().filter(|held| held.headless) {
        worktrees
            .entry(held.checkout)
            .or_default()
            .insert(held.run_id);
    }
    let stops: Vec<_> = worktrees
        .into_iter()
        .map(|(worktree, run_ids)| {
            let task = tauri::async_runtime::spawn(stop(worktree.clone(), run_ids));
            (worktree, task)
        })
        .collect();
    let mut failures = vec![];
    for (worktree, stop) in stops {
        match stop.await {
            Ok(Ok(())) => {}
            Ok(Err(failure)) => failures.push((worktree, failure.message)),
            Err(error) => failures.push((worktree, error.to_string())),
        }
    }
    failures
}

async fn stop_headless(
    directory: &Path,
    sidecar: &Path,
    worktree: &str,
    run_ids: &BTreeSet<Option<String>>,
) -> Result<(), Failure> {
    let folders = [worktree.to_string()];
    let status = bridge::call_sidecar(
        directory,
        Request {
            operation: "status",
            folders: Some(&folders),
            ..Request::default()
        },
        REQUEST,
        sidecar,
    )
    .await?;
    let runtime = status["runtimes"]
        .get(worktree)
        .ok_or_else(|| "The Rhizome companion did not report the runtime.".to_string())?;
    if let Some(error) = runtime["error"].as_str() {
        return Err(error.to_string().into());
    }
    let running = runtime["state"] == "running";
    if runtime["state"] == "stopped" || (running && runtime["mode"] == "attached") {
        return Ok(());
    }
    let reported_run_id = if running {
        runtime["runId"].as_str().filter(|id| !id.is_empty())
    } else {
        None
    };
    // Try identified runs before a legacy open that returned no ID. A
    // starting runtime may have no status ID to distinguish host and window runs.
    for expected_run_id in run_ids.iter().rev().map(Option::as_deref) {
        if let (Some(expected), Some(reported)) = (expected_run_id, reported_run_id) {
            if expected != reported {
                continue;
            }
        }
        let stopped = bridge::call_sidecar(
            directory,
            Request {
                operation: "stop",
                folder: Some(worktree),
                headless_only: true,
                run_id: expected_run_id.or(reported_run_id),
                ..Request::default()
            },
            Duration::from_secs(30),
            sidecar,
        )
        .await?;
        if reported_run_id.is_some() || stopped["stopped"] == true {
            break;
        }
    }
    Ok(())
}

/// The native terminate path (`RunEvent::Exit`: logout, restart, shutdown,
/// Dock Quit, updater restart, or the end of Quit Completely). It is never
/// prevented and never asks. Within [`EXIT_BUDGET`] it drains each runtime
/// still held and stops its active run, so the run is recorded as
/// interrupted, then hands the runtime stops to companions that finish after
/// the app has gone. It does not wait for an open the loop has in flight; a
/// runtime that open starts idle-exits, since no stream holds it.
pub fn terminate(app: &AppHandle) {
    let Some(host) = app.try_state::<Host>() else {
        return;
    };
    let released = host.release();
    if released.is_empty() {
        return;
    }
    let directory = app.state::<Desktop>().directory.clone();
    let stopping: Vec<_> = released
        .iter()
        .filter_map(|held| held.api.clone().map(|api| (api, held.running)))
        .map(|(api, running)| {
            tauri::async_runtime::spawn(async move {
                let drained = api.drain(EXIT_BUDGET).await;
                if running || matches!(drained, Ok(Some(_))) {
                    let _ = api.stop_run(EXIT_BUDGET).await;
                }
            })
        })
        .collect();
    tauri::async_runtime::block_on(async {
        let _ = tokio::time::timeout(EXIT_BUDGET, async {
            for stop in stopping {
                let _ = stop.await;
            }
        })
        .await;
    });
    for held in released.iter().filter(|held| held.headless) {
        let request = Request {
            operation: "stop",
            folder: Some(&held.checkout),
            headless_only: true,
            run_id: held.run_id.as_deref(),
            ..Request::default()
        };
        if let Err(error) = bridge::send(&directory, request) {
            eprintln!("Rhizome Desktop could not stop {}: {error}", held.checkout);
        }
    }
}

#[cfg(test)]
#[path = "release_tests.rs"]
mod tests;
