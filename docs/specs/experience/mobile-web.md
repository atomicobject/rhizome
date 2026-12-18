---
type: ExperienceSpec
summary: "Let phone users navigate and work in the served workspace and read authorized Cloud vaults by touch."
id: SPEC-0152
spec-status: active
last-updated: 2026-12-18
aliases: [SPEC-0152]
---

# Rhizome on a phone

## Summary

A reader can find a note, follow a link and return without losing their place. The browser adapts the [[notes-workspace-shell|Notes workspace]] to the available width. The [[rhizome-cloud-ao-reader|Cloud reader]] retains its existing access and consent rules.

## Goals

Make every existing browser destination reachable by touch, including in landscape. Give the active task the available screen and keep secondary information close at hand.

## Non-Goals

Native app changes, offline access, server capabilities beyond authorized browsing and redesigns of third-party content are outside this scope.

## User Stories

### US1 - Find a note and return

- id:: ^SPEC-0152-US1
- summary:: A phone user can navigate the workspace without a hardware keyboard or mouse.
- status:: satisfied

#### Acceptance Criteria

- Open navigation, search, select a result, switch notes, inspect context and return with the reading position intact.
- A panel opens over the active surface. Dismissing it restores focus without activating content underneath. Rotation preserves the current selection and desktop sidebar preferences.

### US2 - Read, edit and chat

- id:: ^SPEC-0152-US2
- summary:: A user can read rich content and finish permitted edits or chat turns with the on-screen keyboard.
- status:: satisfied

#### Acceptance Criteria

- Long paths wrap. Wide tables, code, diagrams and embedded views scroll inside their bounds.
- Reach edit, save, cancel and send by touch. Resizing keeps drafts intact and focused fields and actions reachable. Follow a citation and return.

### US3 - Work with views and tools

- id:: ^SPEC-0152-US3
- summary:: A user can operate the served workspace's data views and tools by touch.
- status:: satisfied

#### Acceptance Criteria

- Filter and select rows, edit permitted fields and move board cards without a drag gesture.
- Inspect a task and its logs, explore a graph and open a node without accidental navigation during pan or pinch. Reach diagnostic and query controls on a narrow screen.

### US4 - Read a Cloud vault

- id:: ^SPEC-0152-US4
- summary:: A Cloud reader can choose a repository, read a note and use authorized chat on a phone.
- status:: satisfied

#### Acceptance Criteria

- Reach sign-in, linking, branch selection, switching, removal confirmation and sign-out. Long identifiers and error messages remain legible.
- Tap Search, open a result and opt into chat when available. Read-only status, consent, stale content handling and revocation remain effective.

- Browse the same authorized notes through collections, folders, graph, search and retained tabs on desktop and phone. Use the shared left sidebar on wide windows and a dismissible navigation drawer on phones.
- Read formatted Markdown, follow resolved internal links and inspect backlinks. Repository content cannot run code, initiate external requests or enable editing. Chat answers remain inert. Revocation and vault changes clear browsing data.

## Requirements

- Support 320 CSS pixels through desktop widths without page-level horizontal scrolling. Preserve browser zoom and respect safe areas.
- Target 44 by 44 CSS pixels for primary touch actions. Provide visible alternatives to hover, drag and keyboard-only operations.
- Preserve the wide local workspace, shortcuts and permissions.
