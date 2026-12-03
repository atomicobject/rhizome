## AO KB knowledge

- Use `ao-kb-setup` to install, check, refresh model bindings for, or recover the AO KB knowledge workspace. Module actions need a repository the user has trusted with `rzm trust`.
- When Rhizome is installed on this machine (`rzm` on PATH or a Rhizome app), load `ao-kb-rhizome` before any `/ao-kb:*` skill or a question about this knowledge base. Without Rhizome, AO's skills work alone. It says which reads Rhizome adds and which stay with AO's scripts.
- Agents change AO knowledge only through `/ao-kb:*` skills and AO's writers. When one of those procedures moves or renames a note, do the move with `rzm note move` when Rhizome is installed, so links follow the file, then finish the procedure's other steps. People can edit AO notes in Rhizome's editors. Paths listed in `.rhizome/source-ownership.yml` belong to the tool that declared them; Rhizome refuses native edits to those, and that file is changed only on purpose, never to get around a refusal.
