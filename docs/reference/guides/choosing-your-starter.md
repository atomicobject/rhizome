---
type: ReferenceDoc
summary: "Decision guide for selecting and combining Rhizome starters."
reference-kind: guide
status: active
last-verified: 2026-12-11
---

# Choosing Your Starter

Imagine a phone and a tablet edit the same record offline. Both edits have the same timestamp. Which question do you need to answer?

| Question | Start with | What you do next |
| --- | --- | --- |
| Which edit wins today? | **Search** | Look up the sync note and follow its reference to the test. Keep writing ordinary notes. |
| Do the design, the test and the support team agree? | **Knowledge Base** | Link each claim about the tie rule to its sources. Have your agent update the model as new evidence arrives and review the discrepancies. |
| How do we let the user choose which edit to keep? | **Agentic Engineering** | Write the intended behavior, agree on a plan with the agent, then check the implementation and record the test results. |

Start with Search if you want to understand your application and keep your own development process. Choose Knowledge Base when maintaining an account of the product across sources is part of your work. Choose Agentic Engineering when you want to change how you deliver software. Use both to carry evidence about the existing rule into work on the next version.

Desktop starts a new project with local keyword search. Compare the choices during setup or in project Settings. Agent instructions are a separate choice. Select your agent if you want its project skills installed. Review the proposed files before applying.

In a terminal, `rzm init` still defaults to Agentic Engineering. The workflow flag controls delivery practices. Knowledge Base is an add-on, so you can combine it with any workflow. For example, `rzm init --workflow none --addons kb` starts a new knowledge base without planning documents. For an existing AO KB, use its own integration until you migrate. The two knowledge base starters define overlapping types.

| Workflow choice | Flag | Installs |
| --- | --- | --- |
| Agentic Engineering (default) | `--workflow agentic-engineering` | `agentic-engineering`, with `core` and `action-items` |
| Agentic Engineering with domain modeling | `--workflow domain` | `complex-domain`, with everything above |
| Search and agent guidance only | `--workflow none` | Rhizome guidance and skills without a workflow starter |

`core` and `action-items` on their own are available through the flag only. To change the workflow later, open the repository's tab in Rhizome Desktop's Settings, choose another Workflow, and apply it. In a terminal, rerun `rzm init`, press `s` for settings, and choose Workflow.

## Quick decision table

| If you need | Use | Requires |
| --- | --- | --- |
| A model of a product, its behavior, claims and sources | `kb` | `core` |
| A base identity layer and shared Rhizome guidance | `core` | None |
| Action-item tracking | `action-items` | `core` |
| Agentic software delivery with specs, efforts, and phase routing | `agentic-engineering` | `core` |
| Source-backed requirements and domain traceability | `complex-domain` | `agentic-engineering` |
| Learning from past agent sessions: context shards, document edits, and findings (optional add-on) | `compounding` | `core` |
| Browsing and editing an existing AO KB's knowledge in Rhizome (optional add-on) | `ao-kb` | `core` |

## `core`

```bash
rzm init --workflow core
```

Choose `core` for the shared identity ontology and managed Rhizome guidance without a higher-level workflow. It is the base for every other starter.

## `action-items`

```bash
rzm init --workflow action-items
```

Choose `action-items` for lightweight commitment tracking, ownership, and due-date queries. It can stand alone or be activated by another starter.

## `agentic-engineering`

```bash
rzm init --workflow agentic-engineering
```

Choose Agentic Engineering when the repository needs intended behavior, bounded efforts, implementation planning, verification evidence, and a shared route for coding agents. It installs:

- the specification-delivery ontology and query recipes, retaining domain-accurate names such as `spec-driven.graphql`
- create-only team extension docs under `docs/engineering/`
- the `agentic-engineering` router plus manual adapters for specification, effort setup, planning, implementation, foundation review, transcript ingestion, and closure
- the **Agentic Engineering** group in the Notes sidebar, which maps specs, stories, and efforts from shaping to settled work and copies the prompt that continues each one
- managed guidance in `AGENTS.md` and enabled harness mirrors

Use it for a repository harness, not as an instruction to force every activity through a specification. Team policy belongs in the generated `docs/engineering/` documents.

## `complex-domain`

```bash
rzm init --workflow domain
```

Choose `complex-domain` when product behavior depends on regulations, contracts, research, operational rules, or another source-backed domain. It implies `agentic-engineering`, then adds requirement, source, process, workflow, and traceability assets.

Use Agentic Engineering alone when the work does not need a durable source-to-requirement layer.

## `compounding`

```bash
rzm init --add-addon compounding
```

An optional add-on that no workflow turns on. Rhizome Desktop's setup sheet lists it unchecked below the workflow choices; check it to install it at setup. After setup, turn it on under **Add-ons** in the repository's tab in Rhizome Desktop's **Settings** and choose **Apply changes**. You can also run the command above, ask your agent to, or use the Add-ons section of the `rzm init` settings menu. It mines this repository's Claude Code and Codex sessions into reviewed proposals: context shards for agents, edits to documents, and findings for friction worth fixing. Installing it adds a guide at `docs/reference/guides/compounding.md`.

## `ao-kb`

```bash
rzm init --add-addon ao-kb
```

An optional add-on for a repository whose root is an AO KB's root, with `.kb/config/vault.md`. It shows the KB's assertions, sources, concepts, and artifacts in a Knowledge site, lets you edit them in place beside AO's own skills, and indexes the selected product's model read-only. Rhizome Desktop's setup sheet lists it unchecked below the workflow choices. After setup, turn it on under **Add-ons** in the repository's tab in Rhizome Desktop's **Settings**, run the command above, or pass `--addons ao-kb` on first setup. While the repository is open in the app, a notice then walks through the rest of its setup. Without the app, follow the [AO KB guide](<../../../pkg/app/cli/init/templates/starters/ao-kb/repo/docs/reference/guides/ao-kb.md>), which covers trust, Node and uv, and binding refresh. Installing it adds that guide at `docs/reference/guides/ao-kb.md`.

## Valid combinations

- `agentic-engineering` activates `action-items` by default.
- `complex-domain` implies `agentic-engineering`, `core`, and the default action-items layer.
- Use `core` alone for a custom workflow starter or basic Rhizome integration.
- On first setup, `--addons` names the exact add-ons and replaces the workflow's defaults. `rzm init --workflow agentic-engineering --addons compounding` leaves out `action-items`, so list it too: `--addons action-items,compounding`. On a repository that is already set up, use `--add-addon` and `--remove-addon` instead.

## Existing `spec-driven` repositories

`spec-driven` is a legacy migration input, not a second canonical starter. Rerun `rzm init` to normalize the starter state to `agentic-engineering`. The migration removes only catalog-proven unchanged process docs; modified or unproven docs remain for explicit reconciliation in `.rhizome/migrations/agentic-engineering/README.md`.

For adoption detail, see [Agentic Engineering starter adoption guide](<Agentic Engineering starter - adoption guide.md>).
