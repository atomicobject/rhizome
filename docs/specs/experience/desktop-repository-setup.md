---
type: ExperienceSpec
id: SPEC-0118
summary: "Preview a folder in Rhizome Desktop, compare starter choices, review setup files and change repository settings and indexing rules later."
spec-status: active
last-updated: 2026-12-11
aliases:
  - SPEC-0118
---

# Desktop repository setup

## Summary

In [[rhizome-desktop|Rhizome Desktop]], someone opening a new folder can preview a sample of their work after trust, start with local search, or compare workflows before setup. One example shows how to find a decision, maintain a sourced answer in a Knowledge Base, or plan and verify a change with Agentic Engineering. A person can combine both starters. Connecting an agent is a separate choice. The sheet reviews the changes [[init-starter-workflow|rzm init]] will make before applying them.

The same app also gets a "What gets indexed" page. It shows every rule that decides which paths Rhizome indexes: the rules in `.rhizome/ignore`, the rules inherited from `.gitignore` files, the built-in list, and configuration excludes. It lets the user add and remove Rhizome's own rules. The setup sheet opens the page before anything is written, and a repository's options open it at any time afterward.

After setup, Settings has a tab for the repository the window shows, next to the app's own settings. It shows the same choices the setup sheet offers, as the repository has them now, and applies changes the way a rerun of `rzm init` in a terminal does: it lists the files the change writes, applies them together, and shows what was written.

The app does not reimplement setup. Each step runs the Rhizome executable that owns the folder: the executable that would set up the folder before setup, and the worktree's selected executable afterward. That executable reports its findings and choices as JSON and applies the choices passed as options in one run. Init wording, starter metadata, and the ignore-file format therefore stay in one place, and the app shows exactly what that version would do.

## Goals

- Set up a repository from the app with one reviewed confirmation, making the same choices the terminal first run offers, plus turning off a workflow's default add-on.
- Show the findings, recommendations, and planned writes before anything is written.
- Accept a semantic search key in the app without exposing it in process arguments, logs, or the repository.
- Explain what Rhizome indexes, including what it inherits from `.gitignore`, and let the user change Rhizome's own rules before and after setup.
- Change a set-up repository's workflow, add-ons, agents, and search provider from the app, with the files each change writes listed before anything is written.
- Give scripts and agents the same machine-readable setup, settings, and index-scope contracts the app uses.

## Non-Goals

- Rerun maintenance as its own task in the app: deciding about files someone edited, ejecting or restoring workflows, and accepting rerun suggestions stay in `rzm init` in a terminal. Applying a settings change also brings Rhizome's unedited generated files up to date, as any non-interactive rerun does, and the file list says so; files someone edited are kept and listed.
- Choosing, when a workflow change drops starters, whether to eject their files for the team instead of removing Rhizome's copies. The app follows `rzm init --workflow`, which removes them; the terminal settings menu still offers ejection.
- Entering a search key while changing a set-up repository's provider. Keys are saved in the app's own provider access settings.
- Editing `.gitignore` files, `notes.includes`, `notes.excludes`, `code.disabledLanguages`, or code folder limits. The page shows configuration excludes but does not edit them.
- Removing built-in rules before setup. They become ordinary `.rhizome/ignore` lines at setup and can be removed afterward.
- A path tester that explains why one path is indexed or skipped. `rzm index --explain` remains the tool for that.
- Choosing an external binary manager in the app. `rzm init --binary-manager external` remains a terminal option.
- Streaming progress from inside `rzm init`. Setup shows one progress state with elapsed time.
- Setup for an executable older than the release that ships these contracts. Like [[rhizome-desktop|SPEC-0113]], the app carries no compatibility behavior for older Rhizome versions. Setup names the missing capability and offers Manage installation. Repository Settings offers the local remedies in US3.
- Windows and Linux desktop builds.

## User Stories

### US1 - Set up an unconfigured worktree from one review sheet

- id:: ^SPEC-0118-US1
- summary:: A person who opens an unconfigured folder in Rhizome Desktop reviews what Rhizome found, adjusts the preselected choices, and sets up the worktree with one button, then sees what was written.
- status:: satisfied

#### Acceptance Criteria

- An empty library offers a folder picker. For an unconfigured worktree, the person can preview real project content after trust. The preview reads a bounded sample in memory, respects exclusions and creates no project files or persistent index. An empty or unavailable sample leaves setup accessible. Running a repository-selected executable still requires trust.
- Quick setup starts with local search, without a workflow, add-ons, agent files, provider key or sign-in. The person can inspect the files and adjust the draft before applying it.
- The guide compares search alone, Knowledge Base, Agentic Engineering and both together on one example. Each explains when it fits, what the person maintains and what they get back. Choosing a combination stages the corresponding available workflow and add-ons for review.
- The sheet names the folder and path and reports the docs, code, and suggested skips in the plain words `rzm init` prints, without config keys or glob syntax.
- Workflow choices, their descriptions, and the recommended choice come from the executable's report. The default add-on for each workflow (today, Action items) appears as a checkbox. It is checked when the chosen workflow activates it by default, and it can be turned on when the workflow does not include it.
- Agent guidance is optional. The person can distinguish shared instructions and skills from support for named agents and from skipping agent files entirely.
- Search offers Voyage AI, OpenAI, Ollama, and Off. It starts off for local search and shows each provider's readiness as the app's environment and the global Rhizome configuration see it. That is what the runtime the app starts will see. When the chosen provider needs a key, a password field accepts it. When the executable bundles Atomic Object team keys, the field also accepts the Atomic Object Rhizome key, as the terminal prompt does. Leaving the field empty sets up without semantic search and says how to add a key later.
- Each ignored nested Git repository that init would ask about appears as an unchecked option to include it.
- A Writes row summarizes the files setup will create for the current choices and can expand to list all of them. It refreshes when a choice changes and shows that it is refreshing.
- The Skip row opens the What gets indexed page (US2) for this worktree. Edits made there before setup are part of the same Set up.
- Set up states that it pins the version of the executable that runs it and trusts this worktree. A typed key is sent only when Set up runs, never while the sheet refreshes its report. While setup runs, the content area shows progress with elapsed time, and other actions for this worktree are disabled.
- On success, the sheet is replaced by the summary `rzm init` prints: grouped writes, a saved key, a search hint when one applies, and the paths to commit. Open workspace continues through the normal open steps without a trust prompt, and the runtime builds the index. Reveal in Finder is also offered.
- When the files were written but the pinned executable could not be installed, the summary shows the written files and the installation error. The worktree is still trusted, and opening follows the existing install-error path.
- When setup fails before writing configuration, the sheet stays filled in and shows the executable's error message, not only an exit status, with Try again. A key saved before the failure stays saved, and the sheet says so.
- When the executable lacks these contracts, the sheet says Rhizome needs an update to set up from the app, offers Manage installation, and mentions `rzm init` in a terminal.
- A newer selection in the window discards the sheet. Switching back reloads the report, and edits that were never applied are discarded.

### US2 - See and change what gets indexed

- id:: ^SPEC-0118-US2
- summary:: A person sees every rule that decides which paths Rhizome indexes in a worktree, including the rules inherited from .gitignore, and adds or removes Rhizome's own rules before or after setup.
- status:: draft

#### Acceptance Criteria

- The page is opened from the setup sheet's Skip row and from the repository settings tab's Edit rules action (US3), which the repository's options menu opens. From the menu, it acts on the worktree the window shows, or on the primary worktree when the window shows none. Closing a page opened from the settings tab returns to that tab.
- The page lists rules in evaluation order, grouped by layer. Each rule shows its source file and line where it has one:
  - **Rhizome rules** from `.rhizome/ignore`. Suggested skips show their reason; included folders are labeled as included.
  - **Inherited from .gitignore**: rules from the root and nested `.gitignore` files that Rhizome reads. A nested file's rules are labeled with the folder they apply to. These rules are read-only.
  - **Built-in list**: shown only while it applies, which is when a configured worktree's `.rhizome/ignore` has no rules.
  - **Configuration excludes** from `notes.excludes`, read-only, naming `.rhizome/config.yml`.
- The page states that hidden files and folders are never indexed and that the last matching rule wins.
- Before setup, the page shows the Rhizome rules setup will write as planned: the built-in list and the suggested skips for the sheet's current choices. The user can skip a folder or file by path, decline a suggested skip, and include a folder that `.gitignore` excludes. Planned built-in rules are read-only. Edits are held and become part of Set up. Leaving setup without applying discards them.
- After setup, the user can skip a folder or file by path, remove any rule from `.rhizome/ignore`, and include a folder that `.gitignore` excludes. Removing a suggested skip records that the path stays indexed, so init does not propose it again. Each edit is applied immediately by the worktree's selected executable, and the page reloads its rules from that executable. The running runtime picks up `.rhizome/ignore` changes as it already does. Opening the page for a configured worktree requires trust, like opening the worktree.
- Edit errors, such as a path that does not exist or a rule that is no longer present, are shown on the page and leave the file unchanged.

### US3 - Change a set-up repository's settings

- id:: ^SPEC-0118-US3
- summary:: A person changes a set-up repository's workflow, add-ons, agents, or search provider from a Settings tab for that repository, reviews the files the change writes, and applies it in one step.
- status:: satisfied

#### Acceptance Criteria

- When the window shows a repository, Settings has an App tab for this computer and a This project tab with the repository and worktree name. The repository's options menu has "Repository Settings…" in place of "What Gets Indexed…", and it opens Settings on the repository tab. Settings opened another way shows the tab last chosen.
- Settings groups common choices ahead of advanced controls. The same guide can revise the project's starter choices. Opening or dismissing it preserves the current settings. Selecting a recommendation updates the draft, keeping unrelated choices until the person reviews and applies the changes.
- The repository tab reads the current choices from the worktree's selected executable and shows them in the setup sheet's rows: workflow, add-ons (optional add-ons included, so an installed one is never hidden), agents, and semantic search with each provider's readiness. It also shows a What gets indexed row whose Edit rules action opens the page from US2.
- The Rhizome version row starts collapsed at the top. It opens for trust, updates, version problems and recovery, including when the selected executable lacks settings support. Managed worktrees offer Pinned version with the version from `.rhizome/config.yml`, The app's Rhizome, and Another executable through the existing file picker. The active choice shows a capability warning when it cannot report settings. Trusted worktrees say "Trusted on this Mac". Source checkouts show their development build without ineffective choices; external and global authority name their default execution instead of offering a pin. The app choice uses the bundled executable even when a global override exists, falls back to the app's global executable for portable installs, and is hidden when neither exists. An advance offer also appears inline when settings are readable.
- Changing a choice marks its row as changed and offers Undo for that row. A bar at the bottom names the number of changed rows, lists the changes and every file they write, and offers Discard and Apply changes. The list refreshes when a choice changes and shows that it is refreshing. Generated files that are out of date are listed too, so the bar also appears when there is nothing to change but Rhizome has updates for this repository.
- Choosing a provider that is not ready says why and links to the app's provider settings, where its key is saved.
- Apply changes runs the worktree's selected executable once with the chosen options. While it runs, other changes are disabled. On success, the tab reloads the choices, shows what was written in the summary lines the terminal prints, names files someone edited that were kept, and asks the person to commit the changed paths.
- Errors from the executable are shown on the tab with its message, and the choices stay as the person left them. When the executable lacks these contracts, the tab says "This repository's Rhizome is too old to change settings here" and names the version or executable. If the settings report cannot be read, the tab shows no settings data. It offers "Update <repository> to <available>" when the worktree has an advance offer, with "Use the app's Rhizome instead" as a secondary action. Otherwise, "Use the app's Rhizome for this repository" is primary when that executable is available. Updating changes `.rhizome/config.yml`, switches an explicit local override back to the pin, and asks the person to commit it. The local executable choice changes only this Mac and keeps the shared pin. Both actions reload the tab after success. The terminal fallback is `rzm init` in this folder. Try again remains for other report failures. Trust is required as for opening the worktree.

## Requirements

### Executable contracts

- Every `--json` document MUST carry a schema version and use one consistent key style. Display text, such as findings and summary lines, MUST come from the same code that produces the terminal's text.
- `rzm init --check --json` MUST write one JSON document to standard output and nothing else, and exit 0 when it produced a report. It MUST NOT prompt or write files. For an unconfigured folder, the document MUST include:
  - the project root, its name, and `configured: false`
  - the docs, code, and skip findings as display text
  - the workflow choices with labels, descriptions, and the recommended choice
  - the add-on starters, optional add-ons included and marked optional but not enabled unless chosen, with labels, descriptions, and which workflows activate each by default
  - for each workflow choice and add-on, the repository signals that suggest it (`fit`) and its cautions (`cautions`) when its starter declares them, and the sorted type names its starters' module ontologies declare (`types`), including the starters they require
  - whether shared agent guidance is enabled (`agentFiles`), even when no named agent is selected
  - for each of Claude Code, Codex, and Cursor: whether it would be enabled and why (repository marker or installed command)
  - each search provider's label and readiness, the name of the key it needs, whether team keys are offered, and the recommended provider
  - ignored nested repository candidates
  - the version setup would pin
  - the scope report described below, with the Rhizome rules setup would write marked as planned
  - the files and settings that would be written for the choices passed as options
- The check report MUST reflect every choice option it is given, including skip edits and included folders, so the planned rules and file list match what the same options would apply.
- `rzm init --json` without `--check` MUST apply the choices passed as options without prompting. It MUST report as JSON what was created, updated, and kept, plus the summary lines the terminal prints, the paths to commit, any saved key's label (never its value), the search hint, warnings, and the pinned-executable result. When files were written but installing the pinned executable failed, the report MUST include both, and the command MUST exit non-zero.
- On a configured folder, `rzm init --check --json` MUST report the repository's settings with `configured: true`. It MUST include the workflow, every add-on including optional ones, the agents, and the search provider as the given options would leave them, with the same option lists and readiness as a first-run report. It MUST also include the pinned version and the docs and code findings. Its writes MUST list the change lines a terminal rerun prints for the same options and every file those changes create, update, or remove, plus edited files it would keep as decisions. It MUST NOT apply opt-in suggestions.
- On a configured folder, `rzm init --json` without `--check` MUST apply the given options as a non-interactive rerun does: it keeps edited files and does not apply opt-in suggestions. It MUST report the past-tense lines the terminal prints, what it created, updated, and kept, the paths to commit, warnings, and the pinned-executable result in the first-run result's shape. When nothing would change, it MUST succeed and say that everything is up to date.
- On a configured folder, `--workflow`, `--agents`, `--search`, `--add-addon`, and `--remove-addon` are the options both commands accept. First-run options (`--addons`, `--skip`, `--keep-indexed`, `--search-key-stdin`) MUST still fail with the `not_first_run` code.
- Every `--json` failure MUST be a JSON object with a stable `code`, a human-readable `message`, and any saved key's label, written to standard output, with a non-zero exit.
- `rzm init --addons <ids|none>` MUST choose add-on starters explicitly. Listed add-ons install. Default add-ons of the chosen workflow that are not listed are recorded as disabled in `.rhizome/workflows.yml`. Unknown ids and required dependencies MUST be rejected before any write.
- `rzm init --skip <path>` and `rzm init --keep-indexed <path>`, both repeatable, MUST add a path to the suggested skips and decline a suggested skip, in the same write as the rest of setup, with the reasons and markers the settings menu writes.
- `rzm init --search-key-stdin` MUST read one key from standard input for the chosen provider and save it exactly as the terminal prompt does, including recognizing the Atomic Object Rhizome key. It MUST be rejected with `--check`, because saving a key is a write. The key MUST NOT appear in output, logs, diagnostics, or repository files.
- `rzm index scope --json` MUST report, for a configured folder, the rules in the four layers above, in evaluation order. Each rule includes its source, line, and pattern, and each `.rhizome/ignore` rule includes its suggested-skip reason or included-folder marker. The report MUST also say whether the built-in list applies and list the paths marked to stay indexed. It MUST use the same scope shape that the init check report embeds. On an unconfigured folder, it MUST fail with a `not_configured` error.
- `rzm index scope` MUST accept repeatable `--skip <path>`, `--remove-rule <rule>`, and `--include-ignored <path>` edits. `--remove-rule` names a rule by its exact pattern text as listed and removes every line with that text. A removed suggested skip also loses its reason line and gains a keep-indexed marker. A rule that is not present is an error. Edits MUST use init's existing file sections and markers, preserve unrelated lines and comments, and apply all together or not at all. Without `--json`, the command MUST print a readable listing.

### Desktop

- The desktop app MUST obtain setup reports and apply setup through the executable selection `Initialize` uses today for an unconfigured folder. It MUST obtain and edit index scope through the worktree's selected executable once the worktree is configured. Whenever that selection is repository-selected, trust MUST precede the first report.
- Before using these contracts, the app MUST confirm that the selected executable supports them, such as by probing `--help`. When it does not, the app MUST report a distinct `setup_unsupported` problem rather than a generic failure.
- A key MUST travel from the shell to the executable only through command payloads and standard input. It MUST NOT be stored by the app, placed in process arguments or environment variables, or logged by the shell, native layer, or bridge.
- Setup MUST record trust for the worktree's canonical checkout, through the same trust store as the Trust action, whenever the folder's configuration exists after the setup run, even if a later step failed. It MUST NOT record trust when no configuration was written.
- Repository settings MUST be reported and applied through the worktree's selected executable, after trust, with the same `setup_unsupported` probe pattern. A settings apply MUST NOT accept a key.
- An explicit desktop worktree executable MUST take precedence over a managed pin for opening, settings, and index scope, without installing or changing the pin. Clearing the choice MUST restore the repository selection. Managed overrides MUST retain canonical-checkout trust through the shared repoexec execution decision. The CLI's delegation MUST stay unchanged. Running worktrees MUST restart after the choice changes, while the repository Settings tab stays open.
- Setup, settings, and index-scope edits for one worktree MUST be serialized with that worktree's other open, trust, and setup work, as `Initialize` is today.
- Only shell webviews MAY invoke these operations. Repository content webviews remain without native command permissions.

### Verification

- Go tests MUST cover the JSON check report and apply result for a first run, including planned rules that follow `--include-ignored`, `--skip`, and `--keep-indexed`. They MUST also cover `--addons` (including turning off a default add-on and rejecting a required dependency), key input from standard input (saved, never echoed, rejected with `--check`, and team-key recognition), the configured-folder JSON errors, `index scope` reporting across all four layers, and `index scope` edits, including removing a suggested skip and all-or-nothing failure.
- Desktop tests MUST cover the bridge setup and scope operations against fixture executables, the `setup_unsupported` problem, trust recorded exactly when configuration was written, and shell behavior for choices, held edits passed to Set up, the summary, and errors.
- Go tests MUST cover the configured-folder settings report and apply, including a workflow change, adding and removing an add-on, an agent change, a provider change, an up-to-date apply, and the `not_first_run` failure for first-run options. Desktop tests MUST cover the bridge settings operations, the Settings tabs, staged changes with Undo and Discard, the apply summary, and errors.
- Native verification MUST exercise the packaged app on an unconfigured fixture repository with an ignored nested repository: set it up with non-default choices and held edits, then add and remove rules after setup. It MUST confirm that the written files and `.rhizome/ignore` match a terminal run of `rzm init` with the same options, and that the workspace opens and indexes without a trust prompt.

## Open questions

None. The shape, starter choice, in-app key, trust on setup, and the page's availability before and after setup were settled with Drew on 2026-10-06. The Settings tabs, the repository tab's rows, and staging with one Apply were settled with Drew on 2026-11-09 from a mockup.

## Documentation plan

- Add a requirement to [[rhizome-desktop|SPEC-0113]] that points unconfigured-worktree setup to this spec. List `--json`, `--addons`, `--skip`, `--keep-indexed`, and `--search-key-stdin` under [[init-starter-workflow|SPEC-0038]]'s non-interactive options. Both specs are frozen by active efforts, so each edit records a deviation on the effort that froze it.
- Update `desktop/README.md` and `pkg/app/desktop/CONTEXT.md` for the setup sheet, the What gets indexed page, trust on setup, and the new bridge operations.
- Update `pkg/app/cli/init/CONTEXT.md` for the JSON contract, add-on choice, skip options, and key input, and update the rhizome skill's `index-scope.md` template for `rzm index scope`.
