## AO KB knowledge

- Load `ao-kb` for KB inquiry, transcript ingest, YAML modeling (`model/**/*.yaml`), hypotheses, Tier 1/2 extension, challenge audits, curation, and grounded briefs (Rhizome-first or standalone `kb-graph.mjs`).
- Load `ao-kb-setup` to set up (`--native true`, `--single true`, or `--product <slug>`), check, refresh, or recover (actions need `rzm trust`).
- Load `ao-kb-rhizome` beside `/ao-kb:*` writers or legacy `_model/*.yaml` (`AOKBModel_*`) bindings.
- Use `kb-graph.mjs` for `model/**/*.yaml`, `rzm note move` for Markdown moves, and respect `.rhizome/source-ownership.yml`.
