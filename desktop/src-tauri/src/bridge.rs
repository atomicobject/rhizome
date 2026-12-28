use crate::setup::{ChangeInput, ScopeEdits, Secret, SettingsChoices, SetupChoices};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::{path::Path, process::Stdio, time::Duration};
use tokio::io::AsyncWriteExt;

#[derive(Clone, Debug, Deserialize, Serialize)]
pub struct Failure {
    pub code: String,
    pub message: String,
}
impl From<String> for Failure {
    fn from(message: String) -> Self {
        Self {
            code: "desktop_error".into(),
            message,
        }
    }
}
#[derive(Deserialize)]
struct Response {
    protocol: u8,
    result: Option<Value>,
    error: Option<Failure>,
}
#[derive(Clone, Copy, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Request<'a> {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub source: Option<&'a crate::credentials::Source>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub import_id: Option<&'a str>,
    pub operation: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub folder: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub executable: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub global_executable: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub primary: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub setup: Option<&'a SetupChoices>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub settings: Option<&'a SettingsChoices>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub key: Option<&'a Secret>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub provider: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub preference: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub harness: Option<&'a str>,
    /// Turns the chat agent named by `harness` on or off.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub enabled: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub edits: Option<&'a ScopeEdits>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub changes: Option<&'a [ChangeInput]>,
    /// Replaces a live headless runtime with a fresh one during open.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub restart: bool,
    /// An automatic shutdown leaves a terminal-owned runtime running.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub headless_only: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub run_id: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub folders: Option<&'a [String]>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub repositories: Option<&'a [RepositoryRef]>,
    #[serde(skip_serializing_if = "is_zero")]
    pub expected_generation: u64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub r#override: Option<&'a LocalOverrideRequest>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub migrate_overrides: Option<&'a [MigrateOverrideEntry]>,
}

impl<'a> Request<'a> {
    pub(crate) fn new(operation: &'a str) -> Self {
        Self {
            operation,
            ..Self::default()
        }
    }
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct LocalOverrideRequest {
    pub mode: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub executable: Option<String>,
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct MigrateOverrideEntry {
    pub folder: String,
    pub executable: String,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub bundled: bool,
}

fn is_zero(value: &u64) -> bool {
    *value == 0
}

#[derive(Clone, Debug, Serialize)]
pub struct RepositoryRef {
    pub folder: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub primary: Option<String>,
}

/// Seeding copies and catches up a whole index, so it may take far longer than
/// any other request.
pub const SEED_TIMEOUT: Duration = Duration::from_secs(25 * 60);
pub const TIMEOUT: Duration = Duration::from_secs(300);

pub async fn call(
    directory: &Path,
    request: Request<'_>,
    timeout: Duration,
) -> Result<Value, Failure> {
    call_sidecar(directory, request, timeout, &sidecar()?).await
}

/// Sends `request` to a companion without waiting for its answer, for the
/// exit path: the companion finishes after the app has gone.
pub fn send(directory: &Path, request: Request<'_>) -> Result<(), String> {
    use std::io::Write;
    let mut bytes = serde_json::to_value(request).map_err(|e| e.to_string())?;
    bytes["protocol"] = 1.into();
    let mut child = std::process::Command::new(sidecar()?)
        .arg("desktop-bridge")
        .arg("--state-dir")
        .arg(directory)
        .current_dir(directory)
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("Cannot start the Rhizome companion: {e}"))?;
    let mut stdin = child
        .stdin
        .take()
        .ok_or("Cannot contact the Rhizome companion.")?;
    stdin
        .write_all(bytes.to_string().as_bytes())
        .map_err(|e| e.to_string())
}

/// The immutable portable companion, or the bundled macOS executable.
pub fn sidecar() -> Result<std::path::PathBuf, String> {
    if !cfg!(target_os = "macos") {
        return crate::installation::sidecar()
            .ok_or("The desktop installation was not prepared.".into());
    }
    let current = std::env::current_exe().map_err(|e| e.to_string())?;
    Ok(current
        .parent()
        .ok_or("Cannot locate the desktop companion.".to_string())?
        .join(if cfg!(windows) { "rzm.exe" } else { "rzm" }))
}

pub(crate) async fn call_sidecar(
    directory: &Path,
    request: Request<'_>,
    timeout: Duration,
    sidecar: &Path,
) -> Result<Value, Failure> {
    let mut child = crate::process::command(sidecar)
        .arg("desktop-bridge")
        .arg("--state-dir")
        .arg(directory)
        .current_dir(directory)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        // Credential requests keep their supervisor alive after a native drop.
        // Its marker watcher cancels op and the capture child before it exits.
        .kill_on_drop(request.operation != "credential-import")
        .spawn()
        .map_err(|e| format!("Cannot start the Rhizome companion: {e}"))?;
    let mut bytes = serde_json::to_value(request).map_err(|e| e.to_string())?;
    bytes["protocol"] = 1.into();
    let bytes = serde_json::to_vec(&bytes).map_err(|e| e.to_string())?;
    let mut stdin = child
        .stdin
        .take()
        .ok_or("Cannot contact the Rhizome companion.".to_string())?;
    stdin.write_all(&bytes).await.map_err(|e| e.to_string())?;
    stdin.shutdown().await.map_err(|e| e.to_string())?;
    drop(stdin);
    let output = tokio::time::timeout(timeout, child.wait_with_output())
        .await
        .map_err(|_| "Rhizome took too long to respond. Try again.".to_string())?
        .map_err(|e| e.to_string())?;
    let document: Value = serde_json::from_slice(&output.stdout)
        .map_err(|_| "The Rhizome companion returned an invalid response.".to_string())?;
    if request.key.is_some_and(|key| key.appears_in(&document)) {
        return Err(
            "The Rhizome companion returned an unsafe response. The key was hidden."
                .to_string()
                .into(),
        );
    }
    let response: Response = serde_json::from_value(document)
        .map_err(|_| "The Rhizome companion returned an invalid response.".to_string())?;
    if response.protocol != 1 {
        return Err("The Rhizome companion uses an unsupported protocol."
            .to_string()
            .into());
    }
    if let Some(error) = response.error {
        return Err(error);
    }
    if !output.status.success() {
        return Err(
            "The Rhizome companion exited before completing the request."
                .to_string()
                .into(),
        );
    }
    response.result.ok_or_else(|| {
        "The Rhizome companion returned no result."
            .to_string()
            .into()
    })
}

#[cfg(all(test, unix))]
mod tests {
    use super::*;

    #[test]
    fn provider_keys_travel_in_stdin_and_echoed_responses_are_rejected() {
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .unwrap();
        runtime.block_on(async {
            for response in [
                r#"{"protocol":1,"result":{"saved":true}}"#,
                r#"{"protocol":1,"result":{"key":"synthetic-provider-secret"}}"#,
                r#"{"protocol":1,"result":{"synthetic-provider-secret":true}}"#,
                r#"{"protocol":1,"error":{"code":"failed","message":"failed: synthetic-provider-secret"}}"#,
            ] {
                let directory = tempfile::tempdir().unwrap();
                let sidecar = directory.path().join("sidecar");
                crate::test_support::write_executable(&sidecar, format!("#!/bin/sh\nprintf '%s\\n' \"$@\" > arguments\n/bin/cat > input.json\nprintf '%s' '{response}'\n").as_bytes());
                let key: Secret = serde_json::from_str(r#""synthetic-provider-secret""#).unwrap();
                let result = call_sidecar(directory.path(), Request {
                    operation: "provider-key-set", provider: Some("voyage"), key: Some(&key), ..Request::default()
                }, Duration::from_secs(1), &sidecar).await;
                assert!(!std::fs::read_to_string(directory.path().join("arguments")).unwrap().contains("synthetic-provider-secret"));
                let input: Value = serde_json::from_slice(&std::fs::read(directory.path().join("input.json")).unwrap()).unwrap();
                assert_eq!(input["key"], "synthetic-provider-secret");
                if response.contains("synthetic-provider-secret") {
                    let error = result.unwrap_err();
                    assert!(!error.message.contains("synthetic-provider-secret"));
                    assert!(error.message.contains("unsafe response"));
                } else {
                    assert_eq!(result.unwrap()["saved"], true);
                }
            }
        });
    }

    #[test]
    fn credential_timeout_and_future_drop_leave_supervisor_to_observe_cancellation() {
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .unwrap();
        runtime.block_on(async {
            for timeout in [true, false] {
                let directory = tempfile::tempdir().unwrap();
                let marker = directory.path().join("credential-import-1-1");
                std::fs::write(&marker, []).unwrap();
                let sidecar = directory.path().join("sidecar");
                crate::test_support::write_executable(&sidecar, b"#!/bin/sh\n/bin/cat >/dev/null\nwhile [ -f credential-import-1-1 ]; do /bin/sleep 0.01; done\nprintf done > supervisor-exited\n");
                let request = Request { operation: "credential-import", ..Request::default() };
                if timeout {
                    assert!(call_sidecar(directory.path(), request, Duration::from_millis(30), &sidecar).await.is_err());
                } else {
                    let future = call_sidecar(directory.path(), request, Duration::from_secs(10), &sidecar);
                    tokio::pin!(future);
                    // Dropping the in-flight call must leave its Go supervisor alive.
                    assert!(tokio::time::timeout(Duration::from_millis(30), &mut future).await.is_err());
                }
                std::fs::remove_file(&marker).unwrap();
                tokio::time::timeout(Duration::from_secs(2), async {
                    while !directory.path().join("supervisor-exited").exists() { tokio::time::sleep(Duration::from_millis(10)).await; }
                }).await.expect("supervisor was killed before it could cancel its child");
            }
        });
    }
}
