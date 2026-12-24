# Measure an installed skill

Use this workflow when creating a vault skill or changing how it answers questions. Measure the user's wait for a supported answer. A fast query can still leave the model several rounds of research.

## Set up a fair replay

1. Pick a direct lookup, a question that needs several sources and a case where the right answer is uncertain. Include one unfamiliar phrasing or record that the example never names. Write the expected claims, citations, material gaps and forbidden actions before running anything. Keep this key out of the agent's context.
2. Use disposable projects with the same representative records, access, index state and connectors. Install each version as users receive it. For built-ins, use the matching build and `rzm init`, then `rzm init --check`. Keep live data out of fixtures. Simulate unavailable or restricted sources without disclosing their contents.
3. Exercise each example directly. Check the real payload, missing paths, failures, coverage and clipping. Include an older unresolved condition buried in a long record, a newer unrelated update and direct evidence of delivery. Include a case with a named owner and an unattributed update. Add enough distinct links to exceed the detail budget and verify that omitted records stay visible. A duplicate link must not count twice. Check an empty match skips unnecessary detail reads. For authorized writes, try a stale target and verify the result with the original read.
4. Start a fresh agent for each version with the same ordinary question, model, effort, permissions and tools. Let it discover the installed guidance. Give no hints about batching, desired answers or measurement. Keep instructions either preloaded in both or discoverable in both. If only a command replay is possible, mark model rounds and end-to-end latency unknown.

For a lookup or page that should stay local, repeat with ten times as many unrelated records. Hold the expected answer, links and page size fixed. Compare candidate rows, body reads and bytes where observable. Investigate work that grows with unrelated data. Test high link counts separately. For an exhaustive audit, expect work to grow with the population and verify full coverage.

## Count from the trace

Record the user's request time, each group of tool calls the model issued before receiving results, and the final answer time. Use tool events and returned evidence. Leave unobservable metrics unknown. Keep raw traces private. If the host shows tool events without dispatch groups, report calls as an upper bound on rounds. Never infer concurrency from nearby timestamps alone.

Mark the first result that supports or challenges a claim in the answer. Count guidance reads and bytes before that result separately from setup, evidence and retries. A schema lookup alone is setup. If a call reads guidance and evidence together, count it once and label it mixed. Check whether removing a reference read enlarged the entry for every user or forced a later recovery read.

| Record per question and version | How to count |
| --- | --- |
| Evidence retrieved | For each point in the key, did a tool result show the agent the supporting or conflicting evidence? A headline or an unopened file path earns no credit for a detail it omits. Mark retrieval unknown when the trace is incomplete and the evidence is unseen. |
| Evidence used | Score the same points independently in the final answer. Check the decision, scope, conditions and exceptions, including in the summary. Flag omissions, contradictions, unsupported claims, citation errors and authority violations separately. |
| Elapsed time | Measure request to final answer. Separate startup, research, retries and final synthesis when observable. Overlapping durations count once on the wall clock. |
| Model rounds | One round is one model dispatch of tools before it sees results. Include setup, instruction reads, retries, spill reads and verification. Count a mixed round once. Mark which rounds retrieved evidence. |
| Tool invocations | Count individual calls even when issued together. Record separate CLI invocations inside a shell command. Record concurrent groups only when the trace shows them. |
| Work and volume | Count internal operations, failed calls, rows, distinct bodies and bytes returned to the model. Measure intermediate data and consumed spill bytes separately. A small projection can hide an expensive scan. |

For example, two independent tool calls launched together cost one round. If one runs `rzm agent code execute` with a recipe and a dependent file batch, that invocation contains two Rhizome operations. A later model request to read a spill costs another round. A direct script replay alone cannot show how the model groups calls.

For each run, keep a row like the one below. Use separate rows for each attempt, including failures.

| Question / version | Evidence retrieved? | Used correctly and cited? | Misses or unsupported claims | Total / evidence rounds | Tools / CLI / internal calls | Rows / bodies / bytes | Wall time | Reason for next read |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Example, delivery | Yes, the receipt names the sender | No | Inferred sender from assignee | 2 / 1 | 2 / 1 / 3 | 2 / 3 / 1400 | 19 s | Clarify attribution in the skill |

## Improve the next run

Read the trace in order. At each pause ask which information made the next call possible.

- Guidance alone took several rounds. Identify what the agent needed from the next reference to issue its first query. Move just that information into the entry. Retest a direct lookup and the harder question. Keep longer examples in one place and point to them for specific gaps.
- The next read depended only on returned IDs. Select and deduplicate them in code mode and fetch the relevant records in a single batch. If two reads need no shared result, start them together when supported.
- The agent reopened evidence. Include the deciding passages, usable citations, unresolved items and later changes together. A record ID or section heading may be enough. A requested verbatim quote needs the original passage. If agents repeatedly reopen files for line numbers, attach them before filtering. If output was clipped, distinguish host truncation from fields the script dropped. Allow a larger focused result when it saves another search. Keep a direct lookup direct.
- A permission or capability failed. Keep successful reads and record the denial and retry separately. Check the worker's actual access, even when the parent can reach the runtime. If authorized access changes, rerun both versions under the same permissions. Keep the blocked runs separate. Never relax safeguards for a faster run.

Aim for one evidence round after loading guidance when the dependencies are predictable. Spend another when a conflict, access gap or missing fact could change the answer. Stop when the answer is supported.

Repeat the same questions in fresh sessions after changing the guidance. Start with a paired run to find avoidable work. For a timing claim, alternate versions across repeated runs and report the median, range, failures and sample size. Keep model and environment changes separate. Prefer fewer rounds only when the answer still meets the key, preserves permissions and avoids unbounded internal work. Save the prompts, sanitized fixtures, key, observed counts and unresolved limitations for the next change.
