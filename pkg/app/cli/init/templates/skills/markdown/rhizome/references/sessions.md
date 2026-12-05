# Agent sessions

An agent session carries vault context and cross-invocation content deduplication. Skip starting a session for 1–2 stateless read-only `rzm agent code execute <<'JS'` calls—they need no `--session-id`. Reserve `rzm agent start --intent "<task>"` for multi-turn workflows or when reusing session context and cross-call dedupe. Dedupe also counts content a code-mode script received but did not return; `code-mode.md` covers `dedupe: false` rereads.

## Start or reuse

If a `sessionId` is already available, reuse it. Otherwise:

```bash
rzm agent start --intent "<specific task>"
```

Known files or directories can seed startup:

```bash
rzm agent start \
  --intent "understand and change the authentication boundary" \
  --file src/auth \
  --file docs/authentication.md
```

Choose seeds and flags using [Sessions for agent routes](../SKILL.md#sessions-for-agent-routes), and prefer a directory over a blanket list of its trivial files.

Keep ordinary code start minimal. Explicit rich selectors such as `--ontology`, `--profile vault`, context-note selectors, note targets, and graph options add only bounded enrichment read from the existing unified index. Start never crawls, repairs, refreshes, or writes that index. When required enrichment is missing, stale, or incompatible, the response retains the minimal root, ancestor, and target guidance and adds a structured warning whose remediation names the appropriate `rzm index` command.

Pass the result to later commands:

```bash
rzm agent file-context --session-id <id> --file <path> --intent "<task>"
rzm agent semantic-query --session-id <id> --query "<question>"
```

Do not restart merely to change the query. A new session is appropriate when the old id is invalid, the project/vault changed, or the work is intentionally independent. Start one after a compaction or clear as well: the old session still counts the files and notes it delivered, so it would hold back content the reset removed from your context.

## Discover current commands

`rzm agent start` returns the code-operation catalog used by `code-mode.md` and a pointer to the detailed CLI surface. Use [Sessions for agent routes](../SKILL.md#sessions-for-agent-routes) to decide when to call `rzm agent surface` and which commands it is authoritative for.
