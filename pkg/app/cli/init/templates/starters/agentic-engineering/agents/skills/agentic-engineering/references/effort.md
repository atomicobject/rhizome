# Effort

Deliverable: one effort note that freezes the exact specs and stories a slice delivers, with status `planned`. A scope argument is a candidate slice, not approved frozen scope.

## Select scope

Load `query-recipe run --id story-acceptance-pack` for each candidate spec (batching multiple specs in one inline `rzm agent code execute <<'JS'` call through the `rhizome` skill's code-mode reference). Freeze stories whose locators report `requiresFix: false`; a planned block id is a proposed source edit, not a durable link, so freeze the nearest durable parent and record the precise target as a follow-up when repair is not authorized. Inbound `efforts` relations on a story show mentions only, never frozen selection. Requirements-only specs need no invented stories. Record exclusions and uncertainty in Scope.

<!-- rzm:skill-slot id="scope.additional-context" mode="extension" -->
<!-- /rzm:skill-slot -->

## Create

Preview, show the user the edit, then apply:

```bash
rzm agentic-engineering effort-new --title "<title>" --summary "<one sentence>" --specs <SPEC-id> --stories <story-id>,<story-id> [--slug <slug>]
rzm agentic-engineering effort-new ... --dry-run false --plan <plan from the preview>
```

It allocates the id the way `rzm agent next-id --type EffortNote --path <path>` does, writes `docs/efforts/<local-stamp>-<slug>.md` from `docs/efforts/templates/effort.md.template`, fills `governing-specs` and both frozen sections, records `created-at` in UTC, and leaves `plan-approved-by` absent. Stories pull their spec into the spec set. Keep the id and aliases stable after creation. New efforts are Markdown `EffortNote` records; existing HTML `EffortWorkspace` efforts stay valid and are read through their linked work log.

## Retroactive effort

When work that started as a loop or a local fix crosses the effort boundary, open the effort at closure and say so: Scope and Execution Notes state that the work began without an effort and when, `created-at` is the real creation time, and Stories In Scope (Frozen) lists only what was actually delivered. Then take `close`.

## Approval

The human approves frozen scope and the plan. Leave `plan-approved-by` absent until a real person grants approval for an exact plan; then record their name in the field, and under Plan Approval start with `Approved by <name> on <date>`, followed by their words and the plan revision. `status` looks for that statement; quoted words alone do not read as approval. Existing approval continues across routes and sessions while scope and authority agree; a material change needs a recorded deviation and any new approval before the changed work runs.
