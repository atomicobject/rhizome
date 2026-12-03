use super::*;
use std::{
    io::{BufRead, BufReader, Read, Write},
    net::TcpListener,
    sync::mpsc,
};
use url::Url;

/// A fake runtime answering one JSON body per connection, in order, and
/// recording each request line.
fn runtime(bodies: &[&str]) -> (Api, mpsc::Receiver<String>) {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let origin = Url::parse(&format!("http://{}/", listener.local_addr().unwrap())).unwrap();
    let (sent, received) = mpsc::channel();
    let bodies: Vec<String> = bodies.iter().map(|b| b.to_string()).collect();
    std::thread::spawn(move || {
        for body in bodies {
            let (mut stream, _) = listener.accept().unwrap();
            let mut reader = BufReader::new(stream.try_clone().unwrap());
            let mut line = String::new();
            reader.read_line(&mut line).unwrap();
            let mut length = 0;
            loop {
                let mut header = String::new();
                reader.read_line(&mut header).unwrap();
                if header.trim().is_empty() {
                    break;
                }
                if let Some(v) = header.to_ascii_lowercase().strip_prefix("content-length:") {
                    length = v.trim().parse().unwrap();
                }
            }
            reader.read_exact(&mut vec![0; length]).unwrap();
            let _ = sent.send(line.trim().to_string());
            let reply = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            stream.write_all(reply.as_bytes()).unwrap();
        }
    });
    (Api::new(origin).unwrap(), received)
}

fn block_on<F: std::future::Future>(future: F) -> F::Output {
    tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .unwrap()
        .block_on(future)
}

const IDLE: &str = r#"{"running":null,"dispatching":null}"#;
const RUNNING: &str = r#"{"running":{"task":"digest","name":"Daily digest","runId":"r1"}}"#;
const DISPATCHING: &str =
    r#"{"running":null,"dispatching":{"pid":42,"startedAt":"2026-11-22T12:00:00Z"}}"#;

#[test]
fn the_drain_answer_decides_which_runtimes_are_busy_and_stop_reaches_each() {
    // Status streamed nothing running; the drain answers are what count.
    let (notes, notes_seen) = runtime(&[RUNNING, r#"{"stopped":true}"#]);
    let (site, site_seen) = runtime(&[DISPATCHING, r#"{"stopped":true}"#]);
    let (idle, idle_seen) = runtime(&[IDLE]);
    let busy = block_on(drain(vec![
        ("notes".into(), notes),
        ("site".into(), site),
        ("idle".into(), idle),
    ]));
    assert_eq!(
        Busy::describe(&busy),
        [
            ("notes".to_string(), "Daily digest".to_string()),
            ("site".to_string(), "Scheduled tasks".to_string())
        ]
    );
    block_on(stop_runs(&busy));
    for seen in [&notes_seen, &site_seen] {
        assert_eq!(seen.recv().unwrap(), "POST /api/tasks/host/drain HTTP/1.1");
        assert_eq!(seen.recv().unwrap(), "POST /api/tasks/stop HTTP/1.1");
    }
    assert_eq!(
        idle_seen.recv().unwrap(),
        "POST /api/tasks/host/drain HTTP/1.1"
    );
    assert!(
        idle_seen.try_recv().is_err(),
        "an idle runtime is not stopped"
    );
}

#[test]
fn a_runtime_that_does_not_answer_the_drain_is_still_stopped() {
    // Nothing listens on the origin, so the drain fails.
    let gone = Api::new(Url::parse("http://127.0.0.1:9/").unwrap()).unwrap();
    let busy = block_on(drain(vec![("gone".into(), gone)]));
    assert_eq!(busy.len(), 1);
    assert!(
        Busy::describe(&busy).is_empty(),
        "no run to name in the question"
    );
}

#[test]
fn waiting_lasts_until_the_drain_reports_no_work() {
    let (api, seen) = runtime(&[RUNNING, RUNNING, IDLE]);
    let busy = block_on(drain(vec![("notes".into(), api)]));
    block_on(wait_idle(&busy));
    assert_eq!(seen.iter().take(3).count(), 3, "drained until idle");
}

#[test]
fn waiting_does_not_treat_a_failed_answer_as_idle() {
    // The runtime answers once that a run is going, then stops answering.
    let (api, seen) = runtime(&[RUNNING]);
    let busy = block_on(drain(vec![("notes".into(), api)]));
    let started = std::time::Instant::now();
    block_on(wait_idle_up_to(&busy, 3));
    assert!(
        started.elapsed() >= POLL * 2,
        "kept asking after failed answers instead of quitting at once"
    );
    assert_eq!(seen.iter().count(), 1, "only the first drain was answered");
}

#[test]
fn quit_stops_window_and_host_headless_worktrees_once_and_collects_failures() {
    let released = |path: &str, headless| Release {
        checkout: path.into(),
        headless,
        run_id: Some("host-run".into()),
        api: None,
        running: false,
    };
    let held = vec![
        released("/host", true),
        released("/shared", true),
        released("/terminal", false),
    ];
    let window_worktrees = ["/window", "/shared", "/failed"]
        .into_iter()
        .map(|path| (path.into(), Some("window-run".into())))
        .collect();
    let (send, seen) = mpsc::channel();
    let failures = block_on(release_headless(
        held,
        window_worktrees,
        move |worktree, run_ids| {
            let send = send.clone();
            async move {
                send.send((worktree.clone(), run_ids)).unwrap();
                if worktree == "/failed" {
                    Err("Runtime did not shut down.".to_string().into())
                } else {
                    Ok(())
                }
            }
        },
    ));
    let mut stopped: Vec<_> = seen.into_iter().collect();
    stopped.sort();
    assert_eq!(stopped.len(), 4);
    assert_eq!(
        stopped
            .iter()
            .map(|(path, _)| path.as_str())
            .collect::<Vec<_>>(),
        ["/failed", "/host", "/shared", "/window"]
    );
    assert_eq!(
        stopped[2].1,
        BTreeSet::from([Some("host-run".into()), Some("window-run".into())])
    );
    assert_eq!(
        failures,
        [("/failed".into(), "Runtime did not shut down.".into())]
    );
}

#[cfg(unix)]
fn stop_fixture(
    runtime: serde_json::Value,
    response: serde_json::Value,
) -> (tempfile::TempDir, std::path::PathBuf) {
    let directory = tempfile::tempdir().unwrap();
    let sidecar = directory.path().join("companion");
    let status = serde_json::json!({"protocol": 1, "result": {"runtimes": {"/work": runtime}}});
    crate::test_support::write_executable(
        &sidecar,
        format!(
            r#"#!/bin/sh
request=$(/bin/cat)
case "$request" in
    *'"operation":"status"'*) printf '%s' '{status}' ;;
    *'"operation":"stop"'*)
        printf '%s' "$request" > stop.json
        printf '%s' '{response}'
        ;;
esac
"#
        )
        .as_bytes(),
    );
    (directory, sidecar)
}

#[cfg(unix)]
#[test]
fn automatic_stop_reports_failure_to_stop_a_starting_runtime() {
    let (directory, sidecar) = stop_fixture(
        serde_json::json!({"state": "starting"}),
        serde_json::json!({"protocol": 1, "error": {
            "code": "stop_failed", "message": "Runtime did not shut down."
        }}),
    );
    let failure = block_on(stop_headless(
        directory.path(),
        &sidecar,
        "/work",
        &BTreeSet::from([Some("window-run".into())]),
    ))
    .unwrap_err();
    assert_eq!(failure.message, "Runtime did not shut down.");
    let stop = stop_request(directory.path());
    assert_eq!(stop["headlessOnly"], true);
    assert_eq!(stop["runId"], "window-run");
}

#[cfg(unix)]
fn stop_request(directory: &Path) -> serde_json::Value {
    serde_json::from_slice(&std::fs::read(directory.join("stop.json")).unwrap()).unwrap()
}

#[cfg(unix)]
#[test]
fn automatic_stop_skips_stopped_attached_and_unowned_runtimes() {
    for runtime in [
        serde_json::json!({"state": "stopped"}),
        serde_json::json!({"state": "running", "mode": "attached", "runId": "window-run"}),
        serde_json::json!({"state": "running", "mode": "headless", "runId": "successor"}),
    ] {
        let (directory, sidecar) = stop_fixture(
            runtime,
            serde_json::json!({"protocol": 1, "result": {"stopped": false}}),
        );
        block_on(stop_headless(
            directory.path(),
            &sidecar,
            "/work",
            &BTreeSet::from([Some("window-run".into())]),
        ))
        .unwrap();
        assert!(!directory.path().join("stop.json").exists());
    }
}

#[cfg(unix)]
#[test]
fn automatic_stop_is_guarded_by_the_matching_window_or_host_run() {
    for run_id in ["window-run", "host-run"] {
        let (directory, sidecar) = stop_fixture(
            serde_json::json!({"state": "running", "mode": "headless", "runId": run_id}),
            serde_json::json!({"protocol": 1, "result": {"stopped": false}}),
        );
        block_on(stop_headless(
            directory.path(),
            &sidecar,
            "/work",
            &BTreeSet::from([Some("window-run".into()), Some("host-run".into())]),
        ))
        .unwrap();
        let stop = stop_request(directory.path());
        assert_eq!(stop["folder"], "/work");
        assert_eq!(stop["headlessOnly"], true);
        assert_eq!(stop["runId"], run_id);
    }
}
