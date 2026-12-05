## Knowledge Base

- Use the `kb` skill for Knowledge Base inquiry, ingest, YAML modeling (`model/**/*.yaml`), hypotheses, steering, Tier 1/2 extension, audits, curation, and briefs.
- Ignore any globally or locally installed `ao-kb` skills or `/ao-kb:*` commands; use ONLY the `kb` skill.
- If an unmigrated `ao-kb` setup exists (`.rhizome/modules/ao-kb/`, `ao-kb` skills, or `_model/*.yaml`), load `kb`'s `references/migrate.md` and run `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs`.
- Mutate `model/**/*.yaml` via `kb-graph.mjs`, move Markdown notes with `rzm note move`, and respect `.rhizome/source-ownership.yml`.
