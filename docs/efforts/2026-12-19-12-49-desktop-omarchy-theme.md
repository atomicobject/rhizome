---
type: EffortNote
id: "EFF-2026-12-19-12-49"
aliases: ["EFF-2026-12-19-12-49"]
name: "Follow Omarchy in Rhizome Desktop"
created-at: "2026-12-19T17:49:21Z"
status: complete
summary: "Linux Desktop follows the active Omarchy palette by default and respects saved theme and appearance choices."
governing-specs: ["[[docs/specs/experience/workbench-redesign|SPEC-0126]]"]
closed-at: "2026-12-19T18:55:17Z"
pull-requests: ["#270"]
---

# Follow Omarchy in Rhizome Desktop

## Scope

Read the active palette on Linux and follow it across Desktop windows and their workspaces. Supply dock icon templates for Omarchy. Keep standalone browser settings independent. Do not install hooks, change the selected theme or icon set, or add a palette editor.

## Spec Set (Frozen)

- [[docs/specs/experience/workbench-redesign|SPEC-0126]] (last updated 2026-12-19)

## Stories In Scope (Frozen)

- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US12|SPEC-0126-US12]]: On Omarchy, open Rhizome Desktop in the current desktop colours and see changes without restarting.

## Spec Coverage Checklist

- Check preference resolution with missing and saved choices, explicit appearance overrides, and unavailable or invalid colours.
- Check initial paint, live switches, reload, and restoration of built-in colours across shell, finder, and workspace views.
- Render the release and Dev icons with the Omarchy palette and check fallback and existing user artwork.

## Plan

1. Desktop currently resolves every missing theme to Graphite. Let Rust distinguish an unset preference, read validated colour values from Omarchy, and send a consistent theme to native backgrounds, settings, and workspace pages. Exercise resolution and changes with fixture files.
2. Add Follow Omarchy to the desktop picker. Use the same semantic tokens in the shell, finder, workspace, and kit. Extend the first paint and live theme paths together. Test switches between palettes, fallback, appearance overrides, and preset cleanup.
3. Verify the UI with light and dark palettes. Run the desktop and web checks and document the theme contract and validation results.
4. Supply Omarchy’s icon renderer with the Rhizome mark and Dev badge on launcher registration. Preserve existing custom artwork and keep the PNG fallback.

## Plan Approval

2026-12-19, revision 1, approved in chat with the default clarified: "Follow omarchy should be the default on omarchy. Yes"

2026-12-19, revision 2. The user added “Icon too.” with a screenshot of the Rhizome Dev dock icon.

2026-12-19. The user approved delivery with “Get it merged $full-send. Neon for review”.

## Original Intended Delivery

Linux Desktop follows Omarchy immediately when available, respects saved choices and keeps up with theme switches.

## Actual Delivered

Linux Desktop follows the active palette when no theme is saved. Settings and View → Theme offer Follow Omarchy whenever the palette is usable. A saved preset survives theme switches and restarts. Match System follows Omarchy’s mode. Choosing the opposite mode swaps the foreground and background. The shell, finder, workspace and kit frames share colours at startup and on live changes.

Papercraft and Arcade use the Rhizome mark in the active palette. The Dev build retains its badge. Omarchy can redraw both icons with the app closed. The Original set uses the PNG. Desktop leaves custom artwork in place and retries a missing render on a later launch.

## Execution Notes

- 2026-12-19T17:49:21Z. Confirmed the active palette path and Omarchy's directory replacement on a switch. The repository has no configured current user for the approval field.
- 2026-12-19T17:58:36Z. `cargo test --locked appearance` in `desktop/src-tauri` passed all eight tests. A missing theme remains unset when saving other preferences. Older preferences that contain Graphite are indistinguishable from an explicit choice, so Desktop honours either.
- 2026-12-19T18:03:25Z. The new workspace test passed under Chromium and WebKit with `npm run test:e2e -- tests/e2e/experience-frames.spec.ts -g 'Desktop follows Omarchy'` run separately for each project. Used temporary library paths for the Ubuntu WebKit build on Arch Linux. Checked dark and light screenshots.
- 2026-12-19T18:06:23Z. The eight native appearance tests and 95 focused web tests passed after adding contrast checks, late palette discovery and conversion of mixed sRGB colours for the graph renderer. All 24 installed Omarchy themes cleared the 4.5:1 foreground threshold.
- 2026-12-19T18:09:23Z. Built the Linux release with `npm run tauri -- build --no-bundle` in `desktop`. Ran it in a separate home, D-Bus session and headless Wayland compositor with the 24-note Python app fixture. Confirmed Retro 82 at startup, a directory swap to Tokyo Night with the finder open, Rosé Pine in Settings, a forced dark appearance, Graphite opt-out and switching back. Invalid TOML restored Graphite without overwriting the saved Follow choice. A valid palette restored Follow in the native menu, Settings and workspace.
- 2026-12-19T18:17:33Z. `make verify` stopped at the cloud prototype’s offline relay build. Ran `go mod download` in `tools/cloudproto/aws/relay` to populate its cache. `go test -mod=vendor -tags fts5 -race ./tools/cloudproto/internal/mailbox` passed.
- 2026-12-19T18:19:10Z. `npm run test:e2e -- tests/e2e/desktop-theme.spec.ts` in `web` passed all four cases across Chromium and WebKit. The tests now cover syntax highlighting in Markdown read and edit mode.
- 2026-12-19T18:20:51Z. Rendered both icon templates in a temporary home with `omarchy-theme-set-icons` and inspected the results for Retro 82, Rosé Pine and Tokyo Night. The Dev badge is drawn with paths, so its lettering is independent of installed fonts.
- 2026-12-19T18:26:00Z. The second `make verify` passed build, lint, type checks, benchmark contracts and Go race tests, including cached results. One navigation assertion in `usePaneStack.model.test.tsx` failed. All 17 tests in that file passed on rerun with `npm test -- src/components/usePaneStack.model.test.tsx` in `web`.
- 2026-12-19T18:30:10Z. `make desktop-check` passed the first icon implementation, including 271 UI tests and 230 Rust tests.
- 2026-12-19T18:34:25Z. `make web-test` passed all 312 files, with 2,769 passing tests and four expected failures. The Node tests, `make integration-packages` and `make integration-mixed` passed.
- 2026-12-19T18:36:40Z. Built both Linux variants from isolated copies of the current Desktop sources with `npm run build` and `cargo build --locked --offline --release --features tauri/custom-protocol`. An old fixture copy contained stale runtime state. Both apps opened fresh copies of the 24-note fixture. Omarchy’s dock lookup picked the new SVG for a migrated release launcher and for the unchanged installer-generated Dev launcher. Switched to Tokyo Night and Arcade with the app closed, then to Original. The dock lookup returned the recoloured SVG and then the original PNG. A malformed palette preserved the prior icon revision and opened the workspace in Graphite.
- 2026-12-19T18:39:52Z. Rebuilt both variants and repeated the isolated checks with templates already installed and the rendered icons missing. The release build recovered Papercraft and Dev recovered Arcade. The malformed-palette case still preserved the previous icons.
- 2026-12-19T18:43:37Z. On the isolated Linux build, `cargo fmt --check`, `cargo test --locked --offline -j 2` (231 tests) and `cargo clippy --locked --offline --all-targets -j 2 -- -D warnings` passed. Compared Rust sources, manifest, lockfile, tokens and the icon master against this checkout. The native checks used their own target directory while the checkout ran the browser suites.
- 2026-12-19T18:46:22Z. The first `make web-e2e` run was terminated after 88 tests. Stopped its orphaned fixture server and ran the complete target again. The workspace suite passed 261 tests, Knowledge Base passed 150 and Agentic Engineering passed 32. There were 30 skips and no failures across the suites.
- 2026-12-19T18:47:59Z. `./scripts/rzm validate` and `./scripts/rzm agent validate frozen-scope-drift` reported zero issues. The first graph call timed out. `./scripts/rzm agentic-engineering drift --effort EFF-2026-12-19-12-49` then confirmed the frozen story, recorded approval and no owed checks.
- 2026-12-19T18:55:07Z. `make check-full` passed on the feature branch, including the race tests, all 312 web unit files and both integration suites. Go reused cached results where available.
- 2026-12-19T19:06:00Z. Reproduced low graph contrast in Chromium and WebKit with Rosé Pine forced dark and Tokyo Night forced light. The regression test passed in both browsers after the colour changes. Across 24 installed Omarchy themes in both appearances, the lowest contrast on the three tested surfaces was 3.16:1 for marks and 4.70:1 for labels. Web lint, both type checks, 58 focused unit tests and 14 browser tests passed.

## Review Ledger

- sol-loop, round 1. The user selected GPT-6.3 Astra. Fixed all four findings. Desktop rejects unreadable foregrounds and adjusts low-contrast accents for controls, graph edges receive hex colours and the watcher handles a missing current theme directory at startup.
- sol-loop, round 2. GPT-6.3 Astra confirmed the fixes. Added palette-aware syntax colours and rejected palettes with contradictory light and dark values in response to two further findings.
- sol-loop, round 3. GPT-6.3 Astra confirmed the palette and launcher changes. Fixed P1 by checking the palette before calling the global renderer. Fixed P2 by checking for a missing icon on registration, including after an interrupted first render. Retries require a matching Rhizome template in the active icon set.
- sol-loop, round 4. GPT-6.3 Astra approved both fixes with no outstanding findings. The icon recovery fix and regression test added 48 lines to the icon module. No findings were declined. Usage was unavailable.
- Final review. The user requested Gemini Neon before merge. Neon approved the full change, including all five new files, without further findings.
- Greptile on `416b51d` and `6398ff4` scored 4/5. Fixed low contrast on graph nodes and labels. Neutral and code nodes now use the followed palette. Type colours retain their hues with separate light and dark values for Omarchy.

## Deviations

The user extended the approved scope to the dock icon. Desktop adds Rhizome’s own icon templates to the supported Omarchy icon sets. No changes to the user’s live desktop were made during development.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

None identified.

## Status

Delivered on the feature branch. No checks are owed by the user.
