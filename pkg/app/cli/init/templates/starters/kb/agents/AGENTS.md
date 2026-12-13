## Knowledge Base

- Use the `kb` skill for KB inquiry, YAML modeling, hypotheses, steering, and audits. Ignore `ao-kb` skills and commands.
- Use the `kb-ingest` skill to process sources, curate records, and refresh affected summaries. Use the `kb-curate` skill for existing records and summaries.
- Use the `kb-brief` skill to write a grounded brief or the `kb-next` skill for read-only next steps.
- Instruct subagents doing KB research, fact-checking, or verification to load and follow the `kb` skill (not raw paths/grep alone).
- Unmigrated `ao-kb` (`.rhizome/modules/ao-kb/`, `ao-kb` skills, `_model/*.yaml`)? Load `references/migrate.md` and run `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs`.
- Mutate `model/**/*.yaml` via `kb-graph.mjs`, move notes with `rzm note move`, and respect `.rhizome/source-ownership.yml`.
