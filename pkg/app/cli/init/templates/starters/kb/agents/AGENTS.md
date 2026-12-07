## Knowledge Base

- Use ONLY the `kb` skill for KB inquiry, ingest, YAML modeling (`model/**/*.yaml`), hypotheses, steering, audits, curation, and briefs; ignore `ao-kb` skills/commands.
- Instruct subagents doing KB research, fact-checking, or verification to load and follow the `kb` skill (not raw paths/grep alone).
- Unmigrated `ao-kb` (`.rhizome/modules/ao-kb/`, `ao-kb` skills, `_model/*.yaml`)? Load `references/migrate.md` and run `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs`.
- Mutate `model/**/*.yaml` via `kb-graph.mjs`, move notes with `rzm note move`, and respect `.rhizome/source-ownership.yml`.
