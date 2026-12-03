# Alongside AO writes

Rhizome reads that help before an AO write, and what to check after one. Read before or after process (inbox, writeback, artifact ingest, link audit, migrate, reshape), curate, suggest, suggest-review, generate, or system-model writes. The AO skill owns the write itself.

## Before the write

| AO step | Useful Rhizome read |
| --- | --- |
| Inbox extraction | Concepts by name and alias; paraphrased existing claims for each candidate claim (`semantic:` on `assertion`); open questions the drop may answer. Open both claims before calling one a duplicate; AO's `dup_candidates.py` and `concept_candidates.py` decide folds |
| Writeback and artifact ingest | Paraphrased claims that back or restate each statement; `ao-kb-artifact-evidence` for what the artifact cites now |
| Link audit | Concept membership (`linkedAssertions`, `linkingAssertions`) and backlinks |
| Curate scan | Typed signals beside AO's bounded `verify_kb.py`: claims with no resolved citation, artifact support values that resolve to nothing, concepts no claim links, artifacts whose cited claims changed after `graphSyncedAt`. Label them as Rhizome's; AO's report quotes AO's numbers |
| Suggest and suggest-review | The target record and related claims; `submission` records by `status` as context for AO's queue |
| Generate | An evidence packet from recall and recipes; cite only claims it returned |

## During and after the write

- Rhizome lags inside an AO run. Checks inside the run quote AO's tool output.
- After the write, rerun `check.mjs` (with the same `RZM`). Stale bindings (config, metamodel, registry) go to `ao-kb-setup` for `refresh-bindings`.
- An ordinary write leaves bindings ready and expires the index receipt, which only the index wrapper reissues, so waiting never clears it. Either run `node .rhizome/modules/ao-kb/bindings/cli.mjs index` once, or confirm each written record by exact path or `aoId` and compare the changed field or text with the file; an existing record can still show its old content. Label other Rhizome reads possibly stale. Never loop on the check.
- After writing an artifact, `ao-kb-artifact-evidence` shows whether each `supported_by` value resolves.

## Things that look like Rhizome's job and are not

- Moves and renames inside an `/ao-kb:*` workflow (curate archives and merges, reshape): follow the skill's procedure, but do its move step with `rzm note move <old> <new>` (or `--to-folder <folder> <files…>`) in place of `git mv`. Claims often link concepts by path (`[[concepts/x|label]]`); after a `git mv` those links point at a missing file, and AO's verifier does not notice because it resolves archived files its own way. The move only keeps links pointing at the file. Every other step still applies: archive metadata, retargeting links to a replacement where the skill says so (a merge's `[[old]]` to `[[new]]` is a retarget the move cannot do), the lifecycle log through `curation_log.py`, and link-only changes to `status: permanent` files. If `rzm` is not working, use `git mv` and say the path links need a follow-up. Superseded claims are never archived, so there is nothing to move.
- Files AO regenerates: `_moc.md` and `.kb/index/moc-full.md` (`moc_digest.py`), concept state blocks between `kb:state` markers (`render_concept_state.js`), and the script-owned fields of `_conflicts.md` (`conflicts.py`; people own Escalation count, Last escalated, Resolution, Impact override, and the `resolved-team` and `accepted-trade-off` states).
- `rzm validate` reports AO's frontmatter types (`system`, `registry`, `curation-registry`, `hub`, `reference`) as unknown. Leave them.
- A person's save in Rhizome's editor counts as an artifact edit for AO's unreconciled-artifact hook, and it skips AO's model hook. Mention this when someone edited AO files in the app.
