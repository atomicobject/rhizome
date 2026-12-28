use super::*;

#[test]
fn upgrade_plan_decodes_only_the_worktree_target() {
    let input = json!({"operation":"upgrade-plan", "id":"repo", "worktree":"/worktree"});
    let Action::UpgradePlan { id, worktree } = serde_json::from_value(input.clone()).unwrap()
    else {
        panic!("unexpected action");
    };
    assert_eq!(id, "repo");
    assert_eq!(worktree, "/worktree");
    let mut extra = input;
    extra["choices"] = json!({});
    assert!(serde_json::from_value::<Action>(extra).is_err());
}

#[test]
fn desktop_integration_removal_is_distinct_from_cli_unlink() {
    assert!(matches!(
        serde_json::from_value::<Action>(json!({"operation":"desktop-integration-remove"}))
            .unwrap(),
        Action::DesktopIntegrationRemove
    ));
    assert!(matches!(
        serde_json::from_value::<Action>(json!({"operation":"cli-link-remove"})).unwrap(),
        Action::CliLinkRemove
    ));
}

#[test]
fn provider_settings_decode_the_shell_contract_and_reject_keys_elsewhere() {
    assert!(matches!(
        serde_json::from_value::<Action>(
            json!({"operation":"provider-preference-set","provider":"voyage","preference":"server"})
        )
        .unwrap(),
        Action::ProviderPreferenceSet { .. }
    ));
    assert!(matches!(serde_json::from_value::<Action>(json!({"operation":"provider-key-set","provider":"typesafe","key":"synthetic-provider-secret"})).unwrap(), Action::ProviderKeySet { .. }));
    assert!(matches!(
        serde_json::from_value::<Action>(
            json!({"operation":"provider-key-clear","provider":"typesafe"})
        )
        .unwrap(),
        Action::ProviderKeyClear { .. }
    ));
    for operation in ["provider-preference-set", "provider-key-clear"] {
        assert!(serde_json::from_value::<Action>(json!({"operation":operation,"provider":"voyage","preference":"server","key":"synthetic-provider-secret"})).is_err());
    }
}

#[test]
fn chat_settings_decode_the_shell_contract() {
    assert!(matches!(
        serde_json::from_value::<Action>(json!({"operation":"chat-settings"})).unwrap(),
        Action::ChatSettings { refresh: false }
    ));
    assert!(matches!(
        serde_json::from_value::<Action>(json!({"operation":"chat-settings","refresh":true}))
            .unwrap(),
        Action::ChatSettings { refresh: true }
    ));
    let Action::ChatSettingsSet { harness, enabled } = serde_json::from_value(
        json!({"operation":"chat-settings-set","harness":"claude","enabled":false}),
    )
    .unwrap() else {
        panic!("unexpected action");
    };
    assert_eq!((harness.as_str(), enabled), ("claude", false));
    assert!(
        serde_json::from_value::<Action>(
            json!({"operation":"chat-settings-set","harness":"codex"})
        )
        .is_err(),
        "a switch names its new state"
    );
    assert!(serde_json::from_value::<Action>(
        json!({"operation":"chat-settings-set","harness":"codex","enabled":true,"key":"synthetic-provider-secret"})
    )
    .is_err());
    assert!(
        serde_json::from_value::<Action>(
            json!({"operation":"open-chat-install","harness":"claude","url":"https://example.com"})
        )
        .is_err(),
        "the shell names an agent, never a URL"
    );
}

#[test]
fn every_library_save_advances_the_revision_shells_receive() {
    let directory = tempfile::tempdir().unwrap();
    let desktop = Desktop::new(directory.path().into());
    let mut library = Library::default();
    assert_eq!(desktop.snapshot(&library)["revision"], 0);
    assert_eq!(desktop.store(&library).unwrap()["revision"], 1);
    library.global_executable = Some("/bin/rzm".into());
    let saved = desktop.store(&library).unwrap();
    assert_eq!(saved["revision"], 2);
    assert_eq!(saved["globalExecutable"], "/bin/rzm");
    assert_eq!(desktop.snapshot(&library), saved);
}
#[test]
fn preview_names_only_a_saved_worktree() {
    let input = json!({"operation":"preview", "id":"repo", "worktree":"/worktree"});
    assert!(matches!(
        serde_json::from_value::<Action>(input.clone()).unwrap(),
        Action::Preview { id, worktree } if id == "repo" && worktree == "/worktree"
    ));
    for (field, value) in [("path", "/etc"), ("folder", "/etc"), ("query", "x")] {
        let mut extra = input.clone();
        extra[field] = value.into();
        assert!(serde_json::from_value::<Action>(extra).is_err());
    }
    assert!(serde_json::from_value::<Action>(json!({"operation":"preview", "id":"repo"})).is_err());
}

#[test]
fn setup_and_scope_actions_decode_the_shell_contract() {
    let choices = json!({"workflow":"agentic-engineering", "addons":["action-items"], "agents":["codex"], "search":"off", "skip":["dist"], "keepIndexed":["testdata"], "includeIgnored":["nested"]});
    for operation in ["setup-report", "initialize", "scope", "scope-edit"] {
        let mut input = json!({"operation":operation, "id":"repo", "worktree":"/worktree"});
        if operation == "setup-report" || operation == "initialize" {
            input["choices"] = choices.clone();
        }
        if operation == "initialize" {
            input["key"] = "synthetic-search-secret".into();
        }
        if operation == "scope-edit" {
            input["edits"] =
                json!({"skip":["dist"], "removeRules":["/data/"], "includeIgnored":["nested"]});
        }
        let action: Action = serde_json::from_value(input.clone()).unwrap();
        let request = match &action {
            Action::SetupReport { choices, .. } => Request {
                operation: "setup-report",
                setup: choices.as_ref(),
                ..Request::default()
            },
            Action::Initialize { choices, key, .. } => Request {
                operation: "initialize",
                setup: Some(choices),
                key: key.as_ref(),
                ..Request::default()
            },
            Action::Scope { .. } => Request {
                operation: "scope",
                ..Request::default()
            },
            Action::ScopeEdit { edits, .. } => Request {
                operation: "scope-edit",
                edits: Some(edits),
                ..Request::default()
            },
            _ => panic!("unexpected action"),
        };
        let payload = serde_json::to_value(request).unwrap();
        assert_eq!(payload["operation"], operation);
        if operation == "setup-report" || operation == "initialize" {
            assert_eq!(payload["setup"], choices);
        }
        if operation == "initialize" {
            assert_eq!(payload["key"], "synthetic-search-secret");
        }
        if operation == "scope-edit" {
            assert_eq!(payload["edits"], input["edits"]);
        }
        input["surprise"] = true.into();
        assert!(serde_json::from_value::<Action>(input).is_err());
    }
    assert!(matches!(
        serde_json::from_value::<Action>(
            json!({"operation":"setup-report", "id":"repo", "worktree":"/worktree"})
        )
        .unwrap(),
        Action::SetupReport { choices: None, .. }
    ));
    for input in [
        json!({"operation":"setup-report", "id":"repo", "worktree":"/worktree", "key":"synthetic-search-secret"}),
        json!({"operation":"initialize", "id":"repo", "worktree":"/worktree"}),
        json!({"operation":"scope-edit", "id":"repo", "worktree":"/worktree", "edits":{"skip":[], "remove_rules":[], "includeIgnored":[]}}),
        json!({"operation":"initialize", "id":"repo", "worktree":"/worktree", "choices":{"workflow":"", "addons":[], "agents":[], "search":"", "skip":[], "keep_indexed":[], "includeIgnored":[]}}),
        json!({"operation":"scope", "id":"repo", "worktree":"/worktree", "key":"synthetic-search-secret"}),
    ] {
        assert!(serde_json::from_value::<Action>(input).is_err());
    }
    let mut unknown_choices = choices;
    unknown_choices["surprise"] = true.into();
    assert!(serde_json::from_value::<Action>(json!({"operation":"setup-report", "id":"repo", "worktree":"/worktree", "choices":unknown_choices})).is_err());
}

#[test]
fn settings_actions_decode_the_shell_contract() {
    let choices = json!({"workflow":"none", "agents":["claude"], "search":"off", "addAddons":["compounding"], "removeAddons":["action-items"], "decisionSnapshot":"reviewed-snapshot", "take":[".rhizome/modules/agentic-engineering/ontology/spec-driven.graphql", "path with spaces.md"], "keep":[".agents/skills/rhizome/SKILL.md"]});
    let action: Action = serde_json::from_value(
        json!({"operation":"settings-apply", "id":"repo", "worktree":"/worktree", "choices":choices}),
    )
    .unwrap();
    let Action::SettingsApply {
        choices: decoded, ..
    } = &action
    else {
        panic!("unexpected action");
    };
    let payload = serde_json::to_value(Request {
        operation: "settings-apply",
        settings: Some(decoded),
        ..Request::default()
    })
    .unwrap();
    assert_eq!(payload["settings"], choices);
    assert!(payload.get("setup").is_none());
    for choices in [json!({}), json!({"decisionSnapshot":"no-decisions"})] {
        let decoded: SettingsChoices = serde_json::from_value(choices.clone()).unwrap();
        let encoded = serde_json::to_value(decoded).unwrap();
        assert_eq!(
            encoded.get("decisionSnapshot"),
            choices.get("decisionSnapshot")
        );
        assert!(encoded.get("take").is_none());
        assert!(encoded.get("keep").is_none());
    }
    assert!(matches!(
        serde_json::from_value::<Action>(
            json!({"operation":"settings-report", "id":"repo", "worktree":"/worktree"})
        )
        .unwrap(),
        Action::SettingsReport { choices: None, .. }
    ));
    let mut unknown = choices.clone();
    unknown["surprise"] = true.into();
    for input in [
        json!({"operation":"settings-apply", "id":"repo", "worktree":"/worktree"}),
        json!({"operation":"settings-apply", "id":"repo", "worktree":"/worktree", "choices":choices, "key":"synthetic-search-secret"}),
        json!({"operation":"settings-report", "id":"repo", "worktree":"/worktree", "choices":unknown}),
    ] {
        assert!(serde_json::from_value::<Action>(input).is_err());
    }
}

#[test]
fn page_requests_carry_the_command_beside_the_operation() {
    let action: Action = serde_json::from_value(
        json!({"operation": "page", "command": "section", "section": "agent"}),
    )
    .unwrap();
    assert!(matches!(
        action,
        Action::Page(crate::page::Command::Section { .. })
    ));
    assert!(serde_json::from_value::<Action>(
        json!({"operation": "page", "command": "section", "section": "x"})
    )
    .is_err());
}

#[test]
fn setup_waits_for_import_to_release_user_configuration() {
    tauri::async_runtime::block_on(async {
        let directory = tempfile::tempdir().unwrap();
        let desktop = Desktop::new(directory.path().into());
        let importing = desktop.global.lock().await;
        let request = Request {
            operation: "initialize",
            ..Request::default()
        };
        let setup = worktree_action(&desktop, "missing-repository", "/worktree", request);
        tokio::pin!(setup);
        assert!(
            tokio::time::timeout(std::time::Duration::from_millis(30), &mut setup)
                .await
                .is_err(),
            "setup must not reach repository execution while an import owns user configuration"
        );
        drop(importing);
        let result = tokio::time::timeout(std::time::Duration::from_secs(1), setup)
            .await
            .expect("setup should resume after import finishes");
        assert!(
            result.is_err(),
            "the nonexistent repository must remain rejected"
        );
    });
}
#[test]
fn finder_requests_decode_the_shell_contract() {
    let choice: Action = serde_json::from_value(json!({
        "operation": "finder-choice",
        "opened": 7.0,
        "choice": {"choice": "open", "repository": "r", "worktree": null, "newWindow": false}
    }))
    .unwrap();
    assert!(matches!(
        choice,
        Action::FinderChoice { opened, choice: finder::Choice::Open { .. } } if opened == 7.0
    ));
    let hide: Action = serde_json::from_value(json!({
        "operation": "finder", "model": null, "opened": 7.0, "toShell": true
    }))
    .unwrap();
    assert!(matches!(
        hide,
        Action::Finder {
            model: None,
            opened: Some(_),
            to_shell: true,
            revision: 0,
            ..
        }
    ));
}

#[test]
fn app_executable_decodes_and_canonicalizes_sidecar_path() {
    assert!(matches!(
        serde_json::from_value::<Action>(json!({"operation": "app-executable"})).unwrap(),
        Action::AppExecutable
    ));

    let directory = tempfile::tempdir().unwrap();
    let binary = directory.path().join("rzm");
    std::fs::write(&binary, b"#!/bin/sh\n").unwrap();
    #[cfg(target_os = "macos")]
    {
        let link = directory.path().join("rzm-link");
        std::os::unix::fs::symlink(&binary, &link).unwrap();
        let resolved = app_executable_path(&link).unwrap();
        assert_eq!(Path::new(&resolved), binary.canonicalize().unwrap());
    }
    #[cfg(not(target_os = "macos"))]
    {
        let resolved = app_executable_path(&binary).unwrap();
        assert_eq!(Path::new(&resolved), binary);
    }
}

#[test]
fn change_summary_forwards_the_reviewed_files_to_the_bridge() {
    let input = json!({"operation":"change-summary", "changes":[
        {"path":"AGENTS.md", "kind":"edited", "diff":"@@ -1 +1 @@\n-old\n+new\n"},
        {"path":"obsolete.md", "kind":"remove"}
    ]});
    let Action::ChangeSummary { changes } = serde_json::from_value(input.clone()).unwrap() else {
        panic!("unexpected action");
    };
    let request = serde_json::to_value(Request {
        operation: "change-summary",
        changes: Some(&changes),
        ..Request::default()
    })
    .unwrap();
    assert_eq!(request["operation"], "change-summary");
    assert_eq!(request["changes"], input["changes"]);
    let mut unknown = input;
    unknown["changes"][0]["surprise"] = true.into();
    assert!(serde_json::from_value::<Action>(unknown).is_err());
}
