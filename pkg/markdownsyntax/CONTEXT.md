## pkg/markdownsyntax

Pure Markdown grammar with no Rhizome package dependencies: frontmatter boundaries, code protection, wiki/Markdown/reference links, sealed source spans, identifier review scans, headings/block targets, tags, inline fields, and plain titles.

`ProtectedSpans` and `CodeMask` protect code only, in any part of a note. `NoteProtectedSpans` takes a whole note and keeps code in its frontmatter from continuing into its body; scans that decide headings, sections or block IDs use it. Tags, inline fields, headings, and titles explicitly exclude frontmatter; link scans retain valid frontmatter property links. Structured snapshots seal exact source fingerprints and component spans, including empty results. `StructuredLink.ResolverInput` carries the authored target, without angle brackets or a title, to the separate cached resolver. `SplitMarkdownTarget` also accepts a complete angle destination with an optional title and leaves malformed ones literal.

`EnumerateMarkdownTargets` is the heading/block grammar shared by projection and health. `HeadingSlug` supplies the Unicode letter/digit slug used in section identity and returns empty for headings without letters or digits. Parsers retain authored block IDs before generating a heading identity. `MarkdownHeadingSlug` retains the separate renderer-fragment spelling used by provider-fact validation. Parsing never reads a vault, opens a store, discovers config, or invokes an application service.

`NextLineStart`, `ByteRun`, and `FenceLine` are shared lexical scanning primitives. `FenceLine` recognizes delimiter candidates with up to three leading spaces; slot and template scanners own their opening/closing state. These helpers do not apply document-level code protection on their own.

A list item owns its own block ID, so only a metadata bullet such as `- id:: ^x` names the section around it. `structure` links parents to children by pointer, never by source ID, because authors can repeat a block ID. A list item ends where a section starts, and a `#` line inside its code fence does not end it. `sectionparse` and `structure` must agree on what is code, or an ID can end up with no owner, so both start at the note body and take their fences from `FenceDelimiter`. Any Markdown must project: one note that fails stops the index of its whole vault.

## SPEC-0133 boundary, last verified 2026-11-06

**Structural read envelope (SPEC-0133).** `noteformat.StructureFacts` stores validated source-local owners, ordered value IDs, explicit null/empty kinds, and optional original-byte ranges. `structural_reading` requires an executable projector and grants no mutation operation. HTML remains root-only. The moved Markdown heading/list parser lives under `markdownsyntax/sectionparse` and `markdownsyntax/structure`; the latter adapts syntax to noteformat facts without ontology imports.
