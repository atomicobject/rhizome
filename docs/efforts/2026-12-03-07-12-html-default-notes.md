---
type: EffortNote
id: EFF-2026-12-03-07-12
name: HTML notes by default
created-at: 2026-12-03T12:12:33Z
status: complete
summary: HTML becomes a default note format like Markdown, the legacy `**/*.md` include covers every default format, and `rzm index --explain`, the AGENTS.md notes summary, and AO KB record links report what is actually indexed.
aliases: [EFF-2026-12-03-07-12]
governing-specs:
  - "[[multi-format-html-notes]]"
  - "[[note-format-provider-registry]]"
---

# HTML notes by default

## Scope

In a live AO KB vault on v0.55.0, HTML artifacts under `artifacts/_assets/` were missing from Cmd-P, and links to them showed as `(unresolved)`. HTML was opt-in: a format that only an include naming `.html` turned on (SPEC-0083's trust boundary). The AO KB module had written `**/*.md` plus its model paths into `notes.includes`, and nothing told anyone that HTML was off. `rzm index --explain` reported `indexed` for those files because it checked only ignore rules.

Drew approved this plan in chat on 2026-12-03 ("OK. Approved"). HTML opens as a first-class note without a confirmation prompt. Repositories can exclude application HTML with ignore rules. `rzm agent current-user validate` reported `missing_current_user` in this checkout.

## Spec Set (Frozen)

- [[multi-format-html-notes|SPEC-0083]], revised 2026-12-03: HTML is default-owned; US1, its acceptance criteria, and the HTML ownership requirement change.
- [[note-format-provider-registry|SPEC-0084]], revised 2026-12-03: the registry table, US2, and the ownership requirements change to match.

## Stories In Scope (Frozen)

- [[multi-format-html-notes#^SPEC-0083-US1]]
- [[note-format-provider-registry#^SPEC-0084-US2]]

## Spec Coverage Checklist

- [x] HTML is default-owned in empty, classic, and legacy-default (`**/*.md`) vaults. Narrower includes select it by path ([[multi-format-html-notes#^SPEC-0083-US1-AC1]], [[note-format-provider-registry#^SPEC-0084-US2-AC1]]).
- [x] HTML outside the includes stays code-eligible, and ignored HTML is neither a note nor code ([[multi-format-html-notes#^SPEC-0083-US1-AC3]]).
- [x] No opt-in or flag is needed ([[multi-format-html-notes#^SPEC-0083-US1-AC4]], [[note-format-provider-registry#^SPEC-0084-US2-AC3]]).

## Plan

1. Make the HTML provider default-owned. `notediscovery.Compile` accepts several default providers and derives `**/*<ext>` for each when includes are empty.
2. Treat a literal `**/*.md` (`notediscovery.LegacyDefaultInclude`) as every default format, in the ownership plan and in the filesystem walk (`obsidian.DefaultNoteExtensions`, kept equal to the registry by a test). Classic vaults walk every default extension.
3. Rebuild `rzm index --explain` on `noteownership.Selector`, the check indexing uses: report note (format), code (language and whether code indexing takes it), or why not indexed.
4. Make the managed AGENTS.md notes line name formats ("every Markdown and HTML file") instead of the raw default glob. Init stops adding `docs/efforts/**/*.html` where the default already covers it.
5. Let the kit's `MarkdownDocument` resolver return a vault path (rendered with `NoteLink`), and make the AO KB Knowledge site open a relative link that names no record as the file it points at.
6. Revise SPEC-0083, SPEC-0084, the HTML notes guide, and the vault-core, notediscovery, and noteformat notes. Ignore this repository's own app HTML shells.

## Original Intended Delivery

HTML files in a knowledge base appear in Cmd-P, search, and links without configuration, including in existing vaults whose includes start with `**/*.md`, and the diagnostics say what is actually indexed.

## Actual Delivered

Markdown and HTML are default note formats. A legacy AO KB can keep its existing include list and run an ordinary index. Quick Open finds HTML by title or filename. The Knowledge site opens relative links to indexed HTML. Missing targets and unsupported attachments remain marked unresolved.

The index diagnostic uses the note selector and the configured code roots and language settings. The generated notes summary explains the legacy default and lists additional paths. The v0.55.0 summary printed the includes supplied to the renderer. The inspected tag and synthetic vault did not reproduce the reported extra `**/*.html` line in the client’s managed block.

## Deviations

- A second issue emerged during verification. The frozen-scope validator read an earlier `Deviations and follow-ups` section in the HTML pilot’s work log and missed the acknowledgement under `Deviations`. The fix matches the complete heading and ends the section at the next H2.
- The AO KB view reuses the existing node link component. The file view supplies an indexed note path and a separate anchor. The Markdown renderer also passes the authored URL so a literal `%23` in the filename stays distinct from an anchor.
- Browser testing exposed two more steps in opening HTML. The AO KB Source type now selects Markdown outside its raw evidence folder, so a sibling HTML document opens in the HTML viewer. The viewer receives the root note's fragment from the route and scrolls to the element when it opens.

## Closure Checklist

- [x] Required code and browser gates passed.
- [x] Repository validation and frozen-scope drift passed.
- [x] Independent implementation review approved the delivered behavior.

## Compounding Follow-ups

- The generic Markdown viewer still uses a single string for some navigation targets. An encoded hash in a filename is covered on the AO KB record route. Supporting that spelling in every generic Markdown link remains separate work.

## Status

Delivered in [PR #193](https://github.com/atomicobject/rhizome/pull/193).

## Execution Notes

- PR review exposed two upgrade and navigation cases. On the same unchanged vault, v0.55.0 and the first PR binary both retained the `PublicNote` type on `notes/private/draft.md` despite a negated glob. Materialization version 30 removed that type on ordinary indexing and kept it on `notes/guide.md`. In the browser, a reference-style Source link opened the competing Markdown record. The file view now supplies reference destinations separately, which lets the renderer open the indexed HTML and keeps unused definitions out of the graph.
- 2026-12-03: Startup sync compares discovered files with stored rows, so existing indexes pick up newly owned HTML without a metadata version bump.
- Upgrade proof used a synthetic vault with the tagged v0.55.0 binary. Its index contained a Markdown plan and a YAML model, and the old diagnostic said the absent HTML was indexed. An ordinary index with the updated binary added the linked HTML as a third note. The database and the config file were reused, and the config checksum stayed identical.
- Chromium in a synthetic AO KB found the walkthrough with Cmd-P and opened it from an artifact and a Source record. Relative sibling links opened, PNG, PDF and missing targets stayed unresolved, and a protocol-relative link opened externally. A second fixture verified that ordinary clicks on an encoded hash in a filename and a fragment in another link opened the two different documents.
- The integrated Playwright regression clicked a relative HTML link from an AO KB Artifact and a Source record. The fixture contains both `ferry-handbook.md` and `ferry-handbook#appendix.html`. Before the fix the click opened the Markdown record, and the file API returned an encoded element ID. With the fix, each browser opened the HTML note and scrolled to its `résumé` heading, including after reload. All four combinations passed across Chromium and WebKit.
- Four Sol review rounds closed the eight findings. The last round verified the canonical filename and element ID through the actual tab and URL state.
- The integrated branch passed `make build`, `rzm init` followed by `rzm init --check`, and `GOFLAGS=-count=1 make check-full GO_TEST_PACKAGES=7`. The last gate included Go race and integration suites and 2,500 web unit tests. `make web-e2e` passed 423 cases, with 29 configured skips.
- An earlier full gate timed out during a namespace move. On unmodified main, 178 diagnostic captures showed no process holding the test pipe after its writer closed. Concurrent disk flushes increased the measured completion time from 0.30–0.52 seconds to 5.9–10.3 seconds. Disk contention fits the evidence, although the isolated experiment did not reproduce the full timeout. The namespace test passed in the subsequent full gate without changes to its timeout or retry behavior.
- 2026-12-03: Several tests asserted HTML stayed out of classic vaults and validation projections. That held only because classic vaults walked `.md` alone, so they now assert the new default. Notemeta, ontology, and embeddings already handle HTML notes; the HTML ontology node uses the `node_body_visible` and `node_body_supplemental` chunk families.
- 2026-12-03: The generated `.agents` and `.claude` skill copies had drifted from their templates before this branch. `rzm init` regenerated them, and they ship with this change so `rzm init --check` exits 0.
