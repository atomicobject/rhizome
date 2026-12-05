use serde::{Deserialize, Serialize};
use std::fmt;

/// Serialized only into the bridge's stdin payload. Diagnostics never reveal it.
#[derive(Deserialize, Serialize)]
#[serde(transparent)]
pub struct Secret(String);

impl Secret {
    /// Treat echoed keys anywhere in a companion response as unsafe, including
    /// object names and failure messages. Never include the value in diagnostics.
    pub(crate) fn appears_in(&self, value: &serde_json::Value) -> bool {
        if self.0.is_empty() {
            return false;
        }
        match value {
            serde_json::Value::String(text) => text.contains(&self.0),
            serde_json::Value::Array(values) => values.iter().any(|value| self.appears_in(value)),
            serde_json::Value::Object(values) => values
                .iter()
                .any(|(name, value)| name.contains(&self.0) || self.appears_in(value)),
            _ => false,
        }
    }
}

impl fmt::Debug for Secret {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("[redacted]")
    }
}

impl fmt::Display for Secret {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("[redacted]")
    }
}

#[derive(Deserialize, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct SetupChoices {
    pub workflow: String,
    pub addons: Vec<String>,
    pub agents: Vec<String>,
    pub search: String,
    pub skip: Vec<String>,
    pub keep_indexed: Vec<String>,
    pub include_ignored: Vec<String>,
}

/// A file decision for the bridge's change-summary operation to describe.
#[derive(Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct ChangeInput {
    pub path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub diff: String,
}

/// Changes to a set-up repository: the workflow, agents, and search provider
/// it should have, and the add-ons to turn on or off. Omitted fields leave
/// that setting as it is.
#[derive(Deserialize, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct SettingsChoices {
    #[serde(default)]
    pub workflow: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub agents: Option<Vec<String>>,
    #[serde(default)]
    pub search: String,
    #[serde(default)]
    pub add_addons: Vec<String>,
    #[serde(default)]
    pub remove_addons: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub take: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub decision_snapshot: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub plan_digest: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub expected_build_id: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub keep: Vec<String>,
}

#[derive(Deserialize, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct ScopeEdits {
    pub skip: Vec<String>,
    pub remove_rules: Vec<String>,
    pub include_ignored: Vec<String>,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn secret_diagnostics_are_redacted_but_stdin_payload_keeps_the_value() {
        let secret: Secret = serde_json::from_str("\"synthetic-search-secret\"").unwrap();
        assert_eq!(format!("{secret:?}"), "[redacted]");
        assert_eq!(format!("{secret}"), "[redacted]");
        assert_eq!(
            serde_json::to_string(&secret).unwrap(),
            "\"synthetic-search-secret\""
        );
    }
}
