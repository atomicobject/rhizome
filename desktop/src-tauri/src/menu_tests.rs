use super::*;

#[test]
fn shell_menu_entries_deserialize() {
    let entries: Vec<MenuEntry> = serde_json::from_str(
        r#"[{"label":"Primary worktree","disabled":false,"id":"m0","items":[
            {"label":"Automatic (main)","checked":true,"accelerator":"Alt+Cmd+1","id":"m1"},
            {"separator":true,"id":"m2"}]},
           {"label":"Remove from Library","id":"m3"}]"#,
    )
    .unwrap();
    assert_eq!(entries[0].items.len(), 2);
    assert_eq!(entries[0].items[0].checked, Some(true));
    assert_eq!(
        entries[0].items[0].accelerator.as_deref(),
        Some("Alt+Cmd+1")
    );
    assert!(entries[0].items[1].separator);
    assert_eq!(entries[1].id, "m3");
    assert_eq!(entries[1].accelerator, None);
    assert!(serde_json::from_str::<Vec<MenuEntry>>(r#"[{"label":"x","run":1}]"#).is_err());
}

#[test]
fn the_sidebar_item_names_what_it_will_do() {
    assert_eq!(sidebar_label(false), "Hide Sidebar");
    assert_eq!(sidebar_label(true), "Show Sidebar");
    assert_eq!(SIDEBAR_SHORTCUT, "CmdOrCtrl+B");
}

#[test]
fn panel_shortcuts_are_distinct_from_other_menu_accelerators() {
    assert!(SHORTCUTS.contains(&("chat", "Alt+CmdOrCtrl+B")));
    for (i, (id, shortcut)) in SHORTCUTS.iter().enumerate() {
        assert!(
            !SHORTCUTS[..i].iter().any(|(_, other)| shortcut == other),
            "duplicate shortcut {shortcut} for {id}"
        );
        assert!(
            !SHORTCUTS[..i].iter().any(|(other, _)| id == other),
            "duplicate shortcut id {id}"
        );
    }
}

#[test]
fn quit_completely_has_its_own_shortcut() {
    assert_eq!(QUIT_COMPLETELY, "Alt+CmdOrCtrl+Q");
    assert!(!SHORTCUTS
        .iter()
        .any(|(_, key)| *key == QUIT_COMPLETELY || *key == "CmdOrCtrl+Q"));
}

#[test]
fn go_menu_shortcuts_map_sections_and_tabs_and_avoid_macos_screenshot_keys() {
    let expected_sections = [
        ("section-notes", page::Section::Notes),
        ("section-ontology", page::Section::Ontology),
        ("section-explorer", page::Section::Explorer),
        ("section-agent", page::Section::Agent),
        ("section-tasks", page::Section::Tasks),
        ("section-graphql", page::Section::Graphql),
    ];
    for (i, (id, expected)) in expected_sections.iter().enumerate() {
        assert_eq!(section_for_id(id), Some(*expected));
        assert!(SHORTCUTS.iter().any(|(name, _)| name == id));
        assert_eq!(SECTION_SHORTCUTS[i].0, *id);
    }
    assert_eq!(section_for_id("section-unknown"), None);

    let expected_tabs = [
        ("tab-1", TabTarget::Index(0), "CmdOrCtrl+1"),
        ("tab-2", TabTarget::Index(1), "CmdOrCtrl+2"),
        ("tab-3", TabTarget::Index(2), "CmdOrCtrl+3"),
        ("tab-4", TabTarget::Index(3), "CmdOrCtrl+4"),
        ("tab-5", TabTarget::Index(4), "CmdOrCtrl+5"),
        ("tab-6", TabTarget::Index(5), "CmdOrCtrl+6"),
        ("tab-7", TabTarget::Index(6), "CmdOrCtrl+7"),
        ("tab-8", TabTarget::Index(7), "CmdOrCtrl+8"),
        ("tab-last", TabTarget::Last, "CmdOrCtrl+9"),
    ];
    for (id, expected, accel) in expected_tabs {
        assert_eq!(tab_for_id(id), Some(expected));
        assert!(SHORTCUTS.contains(&(id, accel)));
    }
    assert_eq!(tab_for_id("tab-9"), None);

    assert_eq!(
        select_tab_script(TabTarget::Index(0)),
        "window.dispatchEvent(new CustomEvent('rhizome:select-tab', { detail: { index: 0 } }))"
    );
    assert_eq!(
        select_tab_script(TabTarget::Last),
        "window.dispatchEvent(new CustomEvent('rhizome:select-tab', { detail: { index: \"last\" } }))"
    );

    #[cfg(target_os = "macos")]
    {
        for (_, accel) in SHORTCUTS {
            for reserved in [
                "Cmd+Shift+3",
                "Cmd+Shift+4",
                "Cmd+Shift+5",
                "Shift+Cmd+3",
                "Shift+Cmd+4",
                "Shift+Cmd+5",
                "CmdOrCtrl+Shift+3",
                "CmdOrCtrl+Shift+4",
                "CmdOrCtrl+Shift+5",
            ] {
                assert_ne!(
                    *accel, reserved,
                    "macOS screenshot shortcut {reserved} must not be bound"
                );
            }
        }
        assert!(SHORTCUTS.contains(&("section-notes", "Alt+Cmd+1")));
        assert!(SHORTCUTS.contains(&("section-graphql", "Alt+Cmd+6")));
    }

    #[cfg(target_os = "linux")]
    {
        assert!(SHORTCUTS.contains(&("section-notes", "Ctrl+Alt+1")));
        assert!(SHORTCUTS.contains(&("section-graphql", "Ctrl+Alt+6")));
    }

    #[cfg(not(any(target_os = "macos", target_os = "linux")))]
    {
        assert!(SHORTCUTS.contains(&("section-notes", "Ctrl+Shift+1")));
        assert!(SHORTCUTS.contains(&("section-graphql", "Ctrl+Shift+6")));
    }
}

fn menus(platform: Platform) -> Vec<(&'static str, Vec<Entry>)> {
    layout(platform)
        .into_iter()
        .map(|menu| (menu.title.unwrap_or("<app>"), menu.entries))
        .collect()
}

#[test]
fn linux_has_a_file_edit_view_go_window_help_menu_and_none_named_after_the_app() {
    use Entry::*;
    assert_eq!(
        menus(Platform::Linux),
        [
            (
                "File",
                vec![
                    NewWindow,
                    Repositories,
                    Worktrees,
                    AddRepository,
                    Separator,
                    Settings,
                    Separator,
                    CloseTab,
                    CloseWindow,
                    Separator,
                    Quit,
                    QuitCompletely,
                ]
            ),
            (
                "Edit",
                vec![Cut, Copy, Paste, SelectAll, Separator, Find, Search, CopyUrl]
            ),
            (
                "View",
                vec![
                    Reload, Back, Forward, Separator, Appearance, Theme, Separator, ZoomIn,
                    ZoomOut, ZoomReset, Separator, Sidebar, Chat, Fullscreen,
                ]
            ),
            ("Go", vec![Sections, Separator, Tabs]),
            ("Window", vec![Minimize, Maximize]),
            (
                "Help",
                vec![
                    KeyboardShortcuts,
                    ReleaseNotes,
                    Separator,
                    CheckForUpdates,
                    About,
                ]
            ),
        ]
    );
}

#[test]
fn macos_and_windows_keep_their_app_menu_and_undo() {
    use Entry::*;
    let file = vec![
        NewWindow,
        Repositories,
        Worktrees,
        AddRepository,
        Separator,
        CloseTab,
        CloseWindow,
    ];
    let edit = vec![
        Undo, Redo, Separator, Cut, Copy, Paste, SelectAll, Separator, Find, Search, CopyUrl,
    ];
    let mac = menus(Platform::MacOs);
    let windows = menus(Platform::Windows);
    assert_eq!(
        mac[0],
        (
            "<app>",
            vec![
                About,
                CheckForUpdates,
                Separator,
                Settings,
                Separator,
                Hide,
                HideOthers,
                ShowAll,
                Separator,
                Quit,
                QuitCompletely,
            ]
        )
    );
    assert_eq!(
        windows[0],
        (
            "<app>",
            vec![About, CheckForUpdates, Separator, Settings, Separator, Quit]
        )
    );
    for menus in [&mac, &windows] {
        let titles: Vec<_> = menus.iter().map(|(title, _)| *title).collect();
        assert_eq!(
            titles,
            ["<app>", "File", "Edit", "View", "Go", "Window", "Help"]
        );
        assert_eq!(menus[1].1, file);
        assert_eq!(menus[2].1, edit);
        assert_eq!(menus[6].1, [KeyboardShortcuts, ReleaseNotes]);
    }
    assert!(mac[3].1.contains(&ZoomInPlus));
    assert!(!windows[3].1.contains(&ZoomInPlus));
}
