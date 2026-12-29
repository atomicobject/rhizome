# Skill scripts

Saved code-mode scripts (`scripts/*.js`) earn their keep for **deterministic, repeatable operations**: fixed audit rules, validated mutations, bounded orientation packets, strict sensitivity or audience filtering, or repeated multi-page joins that agents would otherwise rebuild identically. Each runs as `rzm agent code execute --input '<json>' < scripts/<name>.js` (add `--session-id <id>` only when continuing a multi-turn session) and reads its arguments from `input` (see `references/code-mode.md`).

Do **not** ship a rigid catch-all inquiry script for bespoke, open-ended, or nuanced questions. Catch-all scripts either default too narrow (silently returning 0–1 lexical hits) or dump hundreds of KB of duplicated metadata without Markdown note bodies, forcing scratch files and N follow-up `read_file` calls. Teach agents to compose **dynamic inline `rzm agent code execute <<'JS'`** programs (`references/code-mode.md`) over live schema, recipes, semantic/filtered `ontologyQuery`, and batched `rzm.files({ inputs, includeContent: true })` instead.

## Budget the work before the output

1. Decide whether the user needs a count, examples or an exhaustive result. Use indexed `groupCounts` for supported aggregates. Check grouping, distinctness and truncation. For a list, push filters, order and limits into GraphQL.
2. Survey indexed fields first. Select IDs, canonical refs and just enough facts to choose the next read. For optional sections, check presence with a cheap field such as `notePath` where supported. Requesting `content`, `workspace` or `locator` for every row can open every source before JavaScript gets to filter or slice. A tiny return value can hide an expensive query.
3. Prefer nested selections for cheap linked fields. For expensive details, deduplicate eligible refs, skip empty batches and fetch just the required records with `nodes` or `rzm.files`. Bound independent calls and await dependencies. Preserve per-item errors and missing refs. Apply audience and scope rules before returning anything.
4. A typed link can omit an authored ID, unresolved target or undeclared relation. When these affect the answer, read the original values for the selected records. Check other representations such as frontmatter separately. A missing section alone proves little.
5. Keep page counts separate from totals. Follow `extensions.typedRoots` per alias for exhaustive work. On unknown candidate bounds, retry after indexing if `source_unavailable` warned; otherwise narrow. For a preview, report what you skipped and the next offset. Aim below 6 KiB with one copy of each fact. On spill read `.result` from `outputFile`. Preserve warnings and coverage.

Discover stable fields while authoring. For a script that must adapt to different schemas, inspect `ontologyReference` for `profile.lifecycleField`, `summaryField`, `gapFields` and enum stages. Missing optional data does not establish an obligation. Keep judgments in the skill. Document inputs, scope, result meaning and when to continue.

## Example: preview a sparse section

This example assumes the KB starter's `Assertion` type in an authorized internal vault. Substitute your own note type, root and optional section. This answers “Show examples of authored Connections on this page.” It cannot classify settled questions or count all links. Preserve the serialized ref even for filenames containing `#`.

```bash
rzm agent code execute --input '{"offset":0}' <<'JS'
const offset = input?.offset ?? 0;
const page = await rzm.ontologyQuery({
  query: `query Page($offset: Int!) {
    rows: assertion(first: 100, offset: $offset) {
      ref { ref }
      connectionsSection { notePath }
    }
  }`, variables: { offset }
});
if (!page.ok || page.payload.errors?.length) return page;
const { data, extensions } = page.payload;
const refs = [...new Set(data.rows.filter(r => r.connectionsSection).map(r => r.ref.ref))];
const sample = refs.slice(0, 4);
const summary = {
  rowsRead: data.rows.length, sectionsOnPage: refs.length,
  omitted: refs.length - sample.length, coverage: extensions, warnings: page.payload.warnings
};
if (!sample.length) return { ...summary, previews: [] };
const detail = await rzm.ontologyQuery({
  query: `query Preview($refs: [String!]!) {
    nodes(refs: $refs, first: 4) {
      pageInfo { truncated }
      items { requestedRef error { code } node {
        ... on Assertion { path connectionsSection { content } }
      } }
    }
  }`, variables: { refs: sample }
});
if (!detail.ok || detail.payload.errors?.length) return { ...summary, detail };
const { items, pageInfo } = detail.payload.data.nodes;
return {
  ...summary, pageInfo, detailCoverage: detail.payload.extensions, detailWarnings: detail.payload.warnings,
  previews: sample.map(ref => {
    const item = items.find(x => x.requestedRef === ref);
    const text = item?.node?.connectionsSection?.content;
    return text == null ? { ref, gap: item?.error?.code ?? "missing section" }
      : { path: item.node.path, excerpt: text.slice(0, 240), clipped: text.length > 240 };
  })
};
JS
```

For an audit, inspect all qualifying refs in bounded batches and preserve the original values. For a brief, choose the most informative evidence and explain what it means. Use `references/code-mode.md` for batching, partial outcomes and file omissions.

## Verify the default path

Run the installed example with no qualifying sections, a sparse match and enough matches to exceed a batch. Check how many candidates, detail records and bytes cross each boundary, including calls inside the script. Compare wall time and answer fidelity. Include an authored ID that a resolved link might drop. An empty candidate set should cause zero detail calls.
