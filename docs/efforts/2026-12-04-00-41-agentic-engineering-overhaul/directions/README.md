# Directions explored

This folder is a static mini-site for the [Agentic Engineering overhaul](../../2026-12-04-00-41-agentic-engineering-overhaul.md) (`EFF-2026-12-04-00-41`). It records the directions the effort explored before converging on the design in SPEC-0143, and it lets a reader mark each one "More like this", "This too", or "Instead" and copy the result back as a message.

Open [index.html](index.html) in a desktop browser from disk, or in Rhizome's HTML note viewer. Both work.

## Contents

- `index.html`: the site. Four sections: what shipped, the 19 explored directions (nine UI prototypes and ten paradigms that were written up and set aside), seven ranked follow-ups, and the reply form.
- `concepts/<designer>-<concept>/`: the nine static prototypes by Opus, Fable, and Neon (Desk, Atlas, and River or Dispatch each), with the designers' screenshots. Open any `index.html` directly.
- `data/ae-data.js`: the snapshot every prototype renders. It holds this repository's own records as of 4 Dec 2026: 134 specs, 87 efforts, 460 user stories, and 80 action items.
- `shipped/`: captures of the shipped Delivery pages on this repository at 1280 × 800, light and dark.
- `shots/`: captures of `index.html` at 1280 × 800 in light and dark, and at 390 px wide.

## What is real

The prototypes render only the snapshot, except for blocks that each prototype fences and labels: open pull requests captured with `gh pr list`, worktree branches from `git worktree list`, release dates from Git tags or `CHANGELOG.md`, and a few illustrative rows that show a layout (Neon's merge gate, upstream lanes, decisions, and trace code column). Owed-check kinds are inferred from wording. The prototypes are static: requests are shown, never sent, and their marks write nothing.

The site's claims come from the designers' notes and the council's round 1 proposals. "Where to go with it" and the ranked follow-ups are recommendations, not commitments.

## Behaviour

Picks and notes are stored in the browser's `localStorage` when it is available. Rhizome's viewer runs pages in an opaque-origin sandbox, where storage and the clipboard are blocked; the page still works there, and Copy falls back to a selected message to copy by hand. With scripts off, every entry still reads in full and the pick controls do not appear.

These files are a snapshot copied from the effort's working folder and are not maintained. The prototypes' script paths were the only change.
