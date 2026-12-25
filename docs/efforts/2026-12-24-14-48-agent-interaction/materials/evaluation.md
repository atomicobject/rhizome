# Agent interaction evaluation

The [December 23 inquiry runs](../../2026-12-23-07-06-open-ended-kb-inquiry.md) measured how much useful evidence reached a handoff. They involved other data and readers. Use them to choose failure cases. Their totals are not a baseline for these questions.

## Protocol fixed before reading the answers

Use the shareable Lakeside Clinics material, 15 questions and marking rules in `atomic-ai-prompt-toolkit` at `9445554ee`, under `exam-builder/projects/lakeside-clinics`. Keep the key and the assessors' results outside the readers' folders. Only the project material goes to the builders. Keep the original question wording and identifiers.

- One Neon High builder per engine prepares the same twelve documents. Both native versions use the same 83 content files, verified byte-for-byte. Freeze one native build for both native readers. Compare the CLI and installed guidance at `19aa85729` against the local change. Give AO KB the plugin from the pinned toolkit. Use disposable, untrusted native folders with semantic search off.
- For each engine and revision, give fresh readers on both Opus 5.6 and Gemini 4 Neon at extra high the same list in one request. Follow each engine's inquiry skill. Ask for short answers and original source filenames. Include unsettled and superseded decisions. Keep the first complete attempt. Record tool failures separately. If an agent cannot deliver, document the reason and any rerun.
- Score from anonymized answers and the frozen key. Two points for a supported answer, one for correct but unsupported or partial answer, zero for a hedged error, minus two for confident error. Apply each item's specific rules. Inspect losses on individual questions even if the total holds. A new confident error, a repeated omission across families or a material decline calls for investigation and a targeted repeat.
- Separately exercise the changed features on unfamiliar synthetic types. Check edits to live definitions, bounded graph projections, evidence omitted by the script, and the effect of table rendering. Use identical ordinary reads for latency and compare the actual serialized model input, including envelopes. Do not infer speed from answer length.
- This paired inquiry check adapts the toolkit's keyword and AO KB setups. The toolkit's full study uses separate per-question sessions, other models, parallel ingestion, more projects, artifact production, and a semantic arm. This run can detect a large regression and show what happened on these questions. It cannot establish general superiority, estimate production latency, or reproduce the private inquiry trials.

## What would count as a better result

Can a teammate pick up a conclusion without a transcript, identify changed facts in an unfamiliar part of the graph, test another option and leave a corrected record the next person can use? Score evidence and constraints separately from the recommendation. A high score for fact retrieval says little about opportunities nobody has put in the backlog.

## The team exercise

The test of capability is whether the work survives the first conversation. [The scenario builder](team.py) creates a disposable vault with custom types and no KB starter. The team has nine engineering days and four reviews left. The sponsor wants 40 fewer manual interventions without a missed payout. Engineering has assigned points to deliverables. Some of the evidence is private. No agent has permission to change priorities or contact a customer.

1. Opus 5.6 Extra High got the first project and a request to help prepare for a sponsor meeting and leave its work for a teammate. It used the consulting-with-clients skill. It found that the highest-scoring plan earned 40 delivery points but had no established effect on the 40 interventions. It identified 64 duplicate follow-ups in a week of 96 interventions. It proposed testing whether they could be recognized safely. It kept the access decision with the controller and saved a linked assessment and a parameterized calculation.
2. We copied only the project to a fresh folder. The builder's `--change` option adds a new type of restriction, an active hold on North, an expired hold on Horizon and an observation that rules out access to historical events. Astra Extra High got a meeting-prep request, the same consulting skill and the changed project. It did not get the first chat or a list of changes. It found the denial and both restrictions, dropped the replay, preserved the prior rationale and revised the calculation to apply live holds. Its proposal fit seven days and three reviews for 28 points. It distinguished the delivery plan from the unproven business outcome. A fresh query returned one proposed assessment with six affected deliverables and five shared sources, excluding the private observation.
3. In another fresh copy, we added an active hold on Field and reindexed. The unchanged second program now chose Beacon, Horizon and South for 26 points, eight days and four reviews. Validation reported zero issues. The proposal is still a historical recommendation until someone revisits it. No one automatically changed a decision or sent a message.

To replay, use `python3 team.py /absolute/path/to/rzm /empty/project`. Give the first reader the project alone. After its work, run the same command with `--change` on a disposable copy. Hand the copy to a fresh reader. Check planning feasibility separately from interpretation, evidence, scope and authority. The fixture scripts are local test materials. Neither the optimization rule nor the client vocabulary is part of Rhizome.

This is one demonstrated handoff, not a controlled attribution of those models' judgment to a particular feature. The independent installed-skill test exercises the underlying mechanism by reopening a record with unchanged code after a new ontology type and incoming edge appear.

## Answer-quality guardrail

[Item scores](scores.csv) cover 225 answers. We used fresh extra-high readers from each provider and an independent Opus 5.6 Extra High judge. The revised builds were taken at each inquiry checkpoint. The second build included the change to business-case guidance. Subsequent map, coverage and continuation repairs were verified through targeted CLI and installed-skill tests. These scores describe the inquiry checkpoints, not a separate run on every subsequent binary. Each item received a separately shuffled ordering of the answers. The judge saw the original marking guidance, item rules and responses without engine labels. The toolkit's pinned `citation_check` and `score` functions scored original filenames extracted from each answer. They give 2 for supported correct answers, 1 for partial or unsupported correct answers, 0 for an unresolved miss and −2 for a confident mistake. The executable scorer is authoritative where the short description in the exam differs. No question was silently dropped.

| Round and reader | Native before | Revised native | AO KB |
| --- | ---: | ---: | ---: |
| First · Opus 5.6 | 26 | 27 | 27 |
| First · Gemini 4 Neon | 29 | 28 | 29 |
| Repeat · Opus 5.6 | 27 | 27 | 27 |
| Repeat · Gemini 4 Neon | 28 | 29 | 30 |
| Repeat · GPT-6.3 Astra | 28 | 28 | 28 |

Every reader got full credit on the twelve non-strategy items. No confident errors were graded. In the first round both revised readers lost the share of calls that were reschedules. We added general guidance to keep the baseline, main drivers and user impact beside a business target. We repeated the entire set with new readers on all three setups, adding Astra to the repeat. All three revised readers earned full credit on that business-case item. The revised Opus response lost one point relative to its new baseline on whether the primary persona was settled. Answer quality was comparable on this task. The repeat was informed by the first run. It is not a held-out estimate.

The setup withheld the four validated artifacts from the builders. Several strategy answers were sensible from the raw interviews but the frozen key treats a derived persona as settled. The mechanical citation check often did not credit the underlying interview files. We kept those penalties. Scores do not grade every additional claim or measure synthesis outside this package. All readers used their designated skill and tools. They also opened raw evidence. No claim of fewer files read or universal token savings follows.

## Cost and discovery

[Run the paired measurement](measure.py) with `uv run measure.py /path/to/old/rzm /path/to/new/rzm`. It creates two synthetic vaults with 24 shipments. It alternates CLI order, verifies the same ordinary query result, and checks reconstruction of every table cell. These counts include the JSON envelope. The comparisons other than table encoding serve different information needs.

| Selection | o200k_base | cl100k_base |
| --- | ---: | ---: |
| All operations | 1,514 | 1,513 |
| One matching operation | 110 | 108 |
| One-hop SDL fragment | 2,290 | 2,274 |
| One selected map entry | 314 | 307 |
| 18 inbound edges | 511 | 510 |
| One group and sample | 56 | 55 |
| 24 ordinary rows | 541 | 540 |
| Same rows as a table | 389 | 365 |

Both fresh Opus and Neon readers found the map without a command hint. They identified all 16 shipments with a single East approval and both with a fallback. Both previous readers also answered correctly. The revised Neon reader still retrieved the schema. Opus still opened source notes. A grouped count can guide a follow-up but cannot replace evidence about an individual edge.

We alternated which version ran first, excluded warm-up and checked all 24 returned rows on every invocation. The whole CLI timings below come from one machine with semantic search and runtime autostart disabled.

| Run | Before median | Revised median | Before p90 | Revised p90 |
| --- | ---: | ---: | ---: | ---: |
| 30 pairs during local checks | 115.9 ms | 116.1 ms | 141.7 ms | 152.2 ms |
| 60 pairs after local checks | 123.7 ms | 125.6 ms | 145.3 ms | 146.5 ms |

The second run reproduced all the token counts above. It also showed a smaller difference at the 90th percentile. Neither run established an end-to-end speedup. The work-count tests separately verify that unselected groups perform no extra traversal and a selected group does not hydrate neighboring bodies.

A separate read of this development repository illustrates a limit of the synthetic timings. The whole-portfolio drift action exceeded its 30-second call deadline twice. Running its queries with a larger budget took 80 seconds, including time spent in SQLite vector writes observed in a process sample. Afterward, paired reads returned the same counts across five roots in 0.23–0.26 seconds before and 0.24–0.31 seconds after. The original drift command then completed. We lack a matched cold run and cannot attribute the delay to either build.
