## Knowledge Base

- Use the `kb` skill or its shortcuts `kb-ingest`, `kb-curate`, `kb-next`, and `kb-brief`. Ignore `ao-kb` skills and commands.
- Tell KB research, fact-checking and verification subagents to follow the `kb` skill.
- Unmigrated `ao-kb` (`.rhizome/modules/ao-kb/`, `ao-kb` skills, `_model/*.yaml`)? Load `references/migrate.md` and run `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs`.
- Mutate `model/**/*.yaml` via `kb-graph.mjs`, move notes with `rzm note move`, and respect `.rhizome/source-ownership.yml`.
