# Note discovery

`notediscovery` is the format-neutral ownership boundary for a configured vault
path. It compiles note includes, a caller-provided ignore decision, and the
closed note-format registry into exactly one decision: ignored, note, code, or
unowned.

It does not walk the filesystem, load ignore files, read source bytes, parse
note syntax, select a code language, mutate caches, or persist rows. Application
composition owns `ignore.LoadUnifiedMatcher` and supplies an `IgnoreFunc`.
Filesystem adapters also retain legacy dotfile and hidden-directory traversal
exclusion before calling the plan; that filter is separate from unified ignore.
Callers provide a clean vault-relative `paths.RelPath` and whether their code
lane could own it. A configured accepted note wins over that code candidate.

Provider descriptors declare whether they own by default or only after an
explicit include. The built-in Markdown and HTML providers are default-owned
(HTML since 2026-12-03, by Drew's decision; it was explicit-include-owned
before). An explicit provider enables only through a terminal literal
extension pattern whose entire extension set belongs to that provider; broad
globs, character classes, suffix wildcards, and mixed-provider brace
alternatives fail closed. Extension comparison is case-insensitive for every
provider, while all other include path matching retains existing doublestar
semantics.

Exact-case `CONTEXT.md` notes are system context: the plan owns them outside the
configured includes, and its caller's ignore decision omits user excludes for
them. `obsidian.DiscoverFiles` applies the same rule. When the two disagree,
validation adds a note that the next start retires, so every start republishes.

For a collection with no configured includes, the plan derives deterministic
`**/*<extension>` patterns from every default provider's claimed extensions
(`**/*.htm`, `**/*.html`, `**/*.md`). `LegacyDefaultInclude` (`**/*.md`) is the
pattern Rhizome wrote into configurations to mean every note, so the plan
replaces a literal occurrence with the same default patterns: existing
configurations and any later default format need no migration. Narrower
Markdown patterns such as `docs/**/*.md` stay Markdown-only.

YAML/JSON use the explicit extension include grammar. `*.{yaml,yml}` authorizes both YAML suffixes; `**/*` and directory globs grant neither structured provider note ownership. Includes preserve authored path casing apart from terminal extension folding, and ignore decisions still take precedence.

`Plan.NoteFormat` answers a narrower question for link targets, which may be
missing or ignored: does this vault read the path as a note? It skips ignore
rules and answers as the note reader does: an explicit `.md` path is a note
everywhere, for compatibility, and every other format, HTML included, only
where the includes select it. An HTML, YAML, or JSON file outside those
includes therefore stays an attachment.
