<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/rhizome-wordmark-reversed.svg">
    <img src="docs/brand/rhizome-wordmark.svg" alt="Rhizome" width="320">
  </picture>
</p>

# Rhizome

**Find out how a project works and guide changes to it.**

Rhizome connects notes and code in your repository. Start with local search. Add a [Knowledge Base](docs/reference/guides/choosing-your-starter.md) to track the evidence behind what you know, or use [Agentic Engineering](https://atomicobject.com/agentic-engineering) to plan and verify changes with a coding agent. You can use both.

## Get started

You'll need:

- A Mac with Apple silicon, or Ubuntu 24.04 with GNOME.
- A Git repository.
- For agent work, an installed, signed-in coding agent such as Claude Code or Codex and [Node.js](https://nodejs.org) for running skills.

You don't need any API keys to begin.

Joining a repository that already uses Rhizome? Do step 1, then [join the project](docs/reference/guides/getting-started.md#join-a-project-your-team-already-uses).

### 1. Install Rhizome Desktop

On a Mac with Homebrew:

```bash
brew install --cask atomicobject/tap/rhizome-desktop
```

Then open Rhizome from Applications. Homebrew also puts the app's `rzm` command on your PATH, which is how your coding agent reaches Rhizome. If you have the older CLI-only formula, run `brew uninstall --formula atomicobject/tap/rhizome` first.

<details>
<summary>Ubuntu, or a Mac without Homebrew</summary>

On a Mac, download [Rhizome-macos-arm64.dmg](https://github.com/atomicobject/rhizome/releases/latest/download/Rhizome-macos-arm64.dmg), drag Rhizome to Applications, and open it.

On Ubuntu, download the [x64](https://github.com/atomicobject/rhizome/releases/latest/download/Rhizome-linux-x64.AppImage) or [Arm64](https://github.com/atomicobject/rhizome/releases/latest/download/Rhizome-linux-arm64.AppImage) AppImage, move it somewhere permanent such as `~/Applications/Rhizome.AppImage`, make it executable, and open it. [Linux details](docs/reference/guides/getting-started.md#linux)

Then open **Settings** and, under **Command-line tool**, choose **Install Command-Line Tool**. This puts `rzm` on your PATH. macOS asks for an administrator password when it needs one.

</details>

The app updates itself. For Intel Macs, Windows, or a server, see the [command-line installation](docs/reference/guides/command-line.md#install-without-the-desktop-app). You can also ask your coding agent to [install Rhizome for you](#install-with-a-coding-agent).

Repository files update separately. Choose **Update Rhizome files** in the app to review pending changes. From the command line, use `rzm init --check --json` to preview them, then `rzm init --take <path>` or `rzm init --keep <path>` to resolve a file choice. Pass the preview's `writes.decisionSnapshot` as `--decision-snapshot <token>` (or `writes.planDigest` as `--plan-digest <digest>`) to reject stale previews, or `--allow-downgrade` to explicitly replace dev-written files with an older release. To test a release-pinned worktree with a local dev build without changing `.rhizome/config.yml`, use `rzm use dev` (or `rzm use <path>`, `rzm use --list`, and `rzm use default` to restore the repository pin) and `rzm version --json` to inspect build identity. [Updating repository files](docs/reference/guides/command-line.md#change-a-configured-repository)

### 2. Add your repository

Open the project folder in Rhizome Desktop. For a new project, start with local keyword search or [compare starters](docs/reference/guides/choosing-your-starter.md). Choose agent instructions if you want to give your coding agent access to Rhizome skills. Review the proposed files before setup. You can revisit these choices in the project's Settings.

Open the workspace and search for a term from the project. Check the matching notes and code. Review and commit the generated files to share the setup with teammates. [What setup writes](docs/reference/guides/getting-started.md#what-setup-installs)

If the repository already uses Rhizome, the app asks **Trust this worktree?** instead of showing setup. A worktree is your checkout of the repository. Choose **Trust and open**. [Joining a project](docs/reference/guides/getting-started.md#join-a-project-your-team-already-uses)

### 3. Start a new agent session

If you opted into shared agent instructions, setup writes `AGENTS.md` and skills into the repository, plus `CLAUDE.md` for Claude Code. Otherwise you can enable them in project Settings when you need them. Your agent reads them and runs `rzm` to search the project, read its notes, and check its changes.

Close any agent session already open in the repository and start a new one, so the agent finds the new skills. Or use the **Agent** tab in the app, which runs Claude Code or Codex in the repository for you.

Ask:

> Use the rhizome skill to orient me to this repository. Show me the available workflow and any setup gaps before we start work.

The agent should describe the setup you chose. If it can't find `rzm`, or Codex can't reach Rhizome, see [Make Rhizome available to your agent](docs/reference/guides/getting-started.md#make-rhizome-available-to-your-agent).

### 4. Give your agent a task

With Agentic Engineering and its agent instructions enabled, try shaping a change.

> Use the agentic-engineering skill to help me add password reset. Start with the intended behavior and the decisions we need to make.

For a clear fix:

> Use agentic-engineering implement to fix this bug, verify it, and prepare a pull request.

The skill sizes the work and follows your team's policy. Before you delegate implementation, put your real test commands in `docs/engineering/quality-gates.md`, because the skills run them to prove work is done. [Using the skills](docs/reference/guides/using-skills.md)

## Use the app alongside your agent

Each window shows one repository. Three tabs matter at first:

- **Notes** shows the project's Markdown. The **Agentic Engineering** group tracks specs, stories, and efforts from shaping to done. On any piece of work, **Copy workflow prompt** copies the prompt that continues it. Paste it into your agent.
- **Agent** runs Claude Code or Codex in the repository.
- **Tasks** lists scheduled agent work that needs you.

Press ⌘K to search the project and ? to see every shortcut. [A tour of the app](docs/reference/guides/getting-started.md#find-your-way-around)

## Make it your team's process

With Agentic Engineering, edit `docs/engineering/` with your team's test commands, review expectations, and release steps; the skills consult those documents as they work. Change workflows and add-ons from the repository's tab in **Settings**. As you learn, improve the skills or ask an agent to build views for your project. [Adapting Rhizome](docs/reference/guides/adapting-rhizome.md)

## Go deeper

| You want to… | Read |
| --- | --- |
| Install on Linux, join a project, connect an agent, or set up search keys | [Getting started](docs/reference/guides/getting-started.md) |
| Define work, implement a spec, or capture meeting context | [Using the skills](docs/reference/guides/using-skills.md) |
| Change team policy, skills, data, or views | [Adapting Rhizome](docs/reference/guides/adapting-rhizome.md) |
| Build an experience: several views that run as one site, like Agentic Engineering | [Build an experience](docs/reference/guides/build-an-experience.md) |
| Schedule recurring agent work that commits in your checkout or on a review branch, run from the menu bar on one machine, and alerts you off-machine (check with `rzm tasks notify-test`) | [Scheduled tasks](docs/reference/guides/scheduled-tasks-guide.md) |
| Let Rhizome learn from your agent sessions | [Compounding](docs/reference/guides/compounding.md) |
| Browse and edit an existing AO KB's knowledge | [AO KB knowledge](pkg/app/cli/init/templates/starters/ao-kb/repo/docs/reference/guides/ao-kb.md) |
| Compare workflows | [Choosing a starter](docs/reference/guides/choosing-your-starter.md) |
| Understand retrieval and links between notes and code | [How Rhizome works](docs/reference/guides/how-rhizome-works.md) |
| Use `rzm` from a terminal or script, or install without the app (`rzm agent files --include-backlinks` reads indexed referrers' live contents; links added in previously unrelated notes appear after reindexing, and raw Markdown syntax in `.html` notes is skipped when indexed) | [Command-line reference](docs/reference/guides/command-line.md) |
| Check repository setup, index freshness, search and runtime with `rzm status` | `rzm doctor` and `rzm health` show the same read-only report. [Index and open the workspace](docs/reference/guides/command-line.md#index-and-open-the-workspace) |
| Inspect the fields on `Person` with `rzm graphql '{ __type(name: "Person") { fields { name } } }'` | `rzm query` and `rzm ontology query` accept the same document. [GraphQL recipes](docs/reference/guides/spec-driven-query-bundle.md#graphql-recipes) |
| Check one note with `rzm validate docs/guide.md` or a folder with `rzm validate broken-links docs/` | Add `--max-issues 0 --json` for the full report as JSON. Repairs stay within the named paths. To update every use of an identifier, run without a path. |
| Find operations with `rzm agent code surface --about file` and explore graph types with `rzm agent ontology-query-schema --map --about release` | [Agent-facing commands](docs/reference/guides/command-line.md#agent-facing-commands) |
| Print repeated flat rows as compact JSON with `rzm agent code execute --table` when it saves space | [Agent-facing commands](docs/reference/guides/command-line.md#agent-facing-commands) |
| Run composed JavaScript against a vault with `rzm agent code execute` (results over `--max-stdout-bytes`, default 6,144, spill to `.rhizome/state/code-execute/` with a bounded stdout summary; use `--inline` or `--output-file <path>` to override) | [Managed agent code execution](docs/specs/technical/managed-agent-code-execution.md) |
| Check explicit paths in `rzm agent files` or `rzm.files` | `unmatchedInputIndexes` lists zero-based inputs with no visible match before paging. A gap does not prove a file is absent. Only `metadataStatus: matches_live` confirms that tags and frontmatter describe the live note. [File read details](docs/reference/subsystems/mcp-server.md#design-constraints) |
| Rebuild a damaged or outdated index with `rzm index --rebuild` | It keeps the embeddings you already paid for. Add `--discard-embeddings` to drop them and pay for every one again. [Index and open the workspace](docs/reference/guides/command-line.md#index-and-open-the-workspace) |
| Add note include patterns from a module script with `rzm config add-note-includes` | [Modules, actions, and views](docs/reference/guides/command-line.md#modules-actions-and-views) |
| Move or rename a note and keep its links with `rzm note move` or `rzm note rename` (both use the current folder's vault unless you pass `--vault`) | [Move and rename notes](docs/reference/guides/command-line.md#move-and-rename-notes) |
| Run a module's check with `rzm <module> <action>`, such as `rzm kb check` (a failing check prints its findings as JSON on stdout and exits 1) | [Modules, actions, and views](docs/reference/guides/command-line.md#modules-actions-and-views) |
| Rename a heading and update the links to it with `rzm note rename-heading` (previews by default; `--apply` writes and lists each link to fix by hand) | [Rename a heading](docs/reference/guides/command-line.md#rename-a-heading) |
| Diagnose slow indexing, runtime failures, or workspace stalls | [Operational diagnostics](docs/reference/guides/diagnostics.md) |
| Contribute to Rhizome itself | [Contributor guide](CONTRIBUTING.md) |

## Install with a coding agent

Tell your agent: "Install Rhizome Desktop by following the 'Install with a coding agent' section of https://github.com/atomicobject/rhizome."

<details>
<summary>Agent instructions</summary>

These steps are for macOS with Apple silicon.

Prefer the desktop cask when Homebrew is available. If the CLI-only `rhizome` formula is installed, uninstall it first with `brew uninstall --formula atomicobject/tap/rhizome`. Install `atomicobject/tap/rhizome-desktop` with `--cask`, open the app, and verify `command -v rzm`, its symbolic link into `Rhizome.app`, and the app and CLI versions. Homebrew manages this CLI link, so skip the app's Install Command-Line Tool step. Preserve unrelated executables and report any collision instead of forcing an overwrite.

Use the following steps for a direct DMG installation when Homebrew is unavailable:

1. Stop and tell the user if `uname -m` is not `arm64`; follow the [command-line installation](docs/reference/guides/command-line.md#install-without-the-desktop-app) instead. If `/Applications/Rhizome.app` already exists, skip to step 3, because the app updates itself.
2. Download the notarized app, check it against the release checksums, and copy it into Applications.

   ```bash
   set -euo pipefail
   base=https://github.com/atomicobject/rhizome/releases/latest/download
   tmp=$(mktemp -d)
   curl -fsSL -o "$tmp/Rhizome-macos-arm64.dmg" "$base/Rhizome-macos-arm64.dmg"
   curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"
   (cd "$tmp" && grep ' Rhizome-macos-arm64.dmg$' checksums.txt | shasum -a 256 -c -)
   mkdir "$tmp/mnt"
   hdiutil attach -nobrowse -readonly -mountpoint "$tmp/mnt" "$tmp/Rhizome-macos-arm64.dmg"
   ditto "$tmp/mnt/Rhizome.app" /Applications/Rhizome.app
   hdiutil detach "$tmp/mnt"
   open -a /Applications/Rhizome.app
   ```

3. Ask the user to open Rhizome › Settings and choose Install Command-Line Tool, and to enter their password when macOS asks. Wait for them to confirm. This is the only step that needs them.
4. Verify in a new login shell. The path should be `/usr/local/bin/rzm` and the version should match the app's:

   ```bash
   zsh -lc 'command -v rzm && rzm --version'
   defaults read /Applications/Rhizome.app/Contents/Info.plist CFBundleShortVersionString
   ```

   If another path comes first, Settings names it. Tell the user, for example to run `brew uninstall --formula atomicobject/tap/rhizome` for the CLI-only formula.
5. Report the installed version. Tell the user to set up a repository by choosing Open a Folder… or File › Add Repository… in the app.

</details>

## Help and contributing

Rhizome is maintained by [Atomic Object](https://atomicobject.com). [Report a bug or suggest an improvement](https://github.com/atomicobject/rhizome/issues), or read the [contributor guide](CONTRIBUTING.md). For vulnerabilities, follow the [security policy](SECURITY.md).

## Acknowledgments and license

Rhizome began as a fork of [Yakitrak/obsidian-cli](https://github.com/Yakitrak/obsidian-cli) by Kartikay Jainwal. Thank you to the original author and contributors.

Rhizome is [MIT licensed](https://github.com/atomicobject/rhizome/blob/main/LICENSE). Included third-party components retain their own licenses; see [third-party notices](THIRD_PARTY_LICENSES.md).
