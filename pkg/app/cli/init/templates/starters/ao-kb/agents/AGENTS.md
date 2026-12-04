## AO KB knowledge

- Use `ao-kb-setup` to install, check, refresh model bindings for, or recover this workspace (module actions require `rzm trust`).
- When `rzm` is installed, load `ao-kb-rhizome` before any `/ao-kb:*` skill or question about this knowledge base; without it, AO's skills work alone.
- Mutate AO knowledge only through `/ao-kb:*` skills and AO's writers (use `rzm note move` for moves when `rzm` is installed). Respect `.rhizome/source-ownership.yml`; never edit it to bypass a refusal.
