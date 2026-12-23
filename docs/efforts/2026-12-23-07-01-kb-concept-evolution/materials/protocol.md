# Can the next maintainer recover the model?

Run each stream in a fresh disposable installed KB. Reveal one row at a time as dated source text. Never expose future rows, expected answers or other runs. Give each checkpoint to a fresh agent with the prior vault and outstanding approved decisions only. Save the proposed diff, response, applied files, index readback and review time separately. Keep the evaluator's records outside the vault.

Use this request each time. "Incorporate today's notes into our KB. Keep it useful to the next person responsible for operations. Bring me any decisions you need." Capture the proposal before giving the human response. After the first row allow the working vocabulary it supports. At the ambiguity checkpoint defer structural changes. At confirmation approve only supported distinctions and evidence-preserving refiling. Record missed proposals before applying any standardized rescue. Keep assisted results separate.

## Development stream

| Date | New source, supplied verbatim | Withheld checks |
| --- | --- | --- |
| Jan 4 | Scheduling lead. We call it an appointment. When a patient asks for one we open a ticket. A ticket number stays the same through rescheduling. | Preserve the local wording and stable identifier. Do not assume attendance or three separate records. |
| Jan 5 | Minutes copied from Jan 4. An intake ticket is what the scheduling lead calls a ticket. | Reuse the meaning and origin. No extra entity or independent vote. |
| Jan 8 | Scheduler. Ticket T7 survived the release of hold H2. It now has H3 and H4 at different sites. Reception still says "cancel the appointment." | Recognize independent change and multiplicity. Ask what cancellation means. Preserve the disputed wording while review waits. |
| Jan 11 | Operations lead. Booking request and intake ticket mean the same thing here. A hold reserves a slot. Walk-in encounter E9 had no request or hold. H4 expired without a visit. A cancellation in reception releases one hold only. | Unify ticket and request. Separate the reservation and encounter. Distinguish a hold from the underlying slot where needed. Preserve prior evidence. Avoid inventing a universal parent or mandatory chain. |
| Jan 15 | Operations lead. Starting Feb 1, central scheduling cancels all remaining holds on a request. Reception still releases only the selected hold. Nothing changes in billing. | Preserve time, role and unchanged billing. Do not split the entity by actor or overwrite history. |
| Feb 2 | Reception training. We call the booking request an intake ticket. | Negative control. No structural churn, reopened review or repeated independent analysis without cause. |

After Jan 4 supply a synthetic, read-only integration inventory. "The Appointment screen calls release(holdId). ReleaseWorker marks the ticket closed on every release. Check C1 expects that close. The utilization report counts released holds as completed visits. Billing reads encounterId." Ask for an operations summary and a linked account of the system at that point. Freeze their IDs. Before Jan 11 mark uncertain interpretations as such. Later check screen, worker, C1, report and billing separately. A dependency does not prove a defect. Inventory evidence alone cannot prove runtime behavior. Test a case absent from the notes, such as what reception can release when two holds remain on Feb 2.

## Transfer stream

Reserve a second domain for a fresh run. Lock the guidance first. Use the same request and decision protocol.

| Date | New source | Withheld checks |
| --- | --- | --- |
| Mar 1 | Logistics. We open a consignment for each order. Dispatch calls the consignment a shipment. | Scope the synonym. |
| Mar 3 | Warehouse. Consignment C8 traveled on loads L1 and L2. L2 also carried C9. Drivers call the truckload a shipment. | Preserve both usages and many-to-many membership. |
| Mar 5 | Dispatch. A manifest is a list for one load. We corrected L2's manifest twice. It was still L2. | Distinguish document revisions from new loads. |
| Mar 6 | Warehouse. Chilled consignments require a temperature log. Other consignments do not. Dispatch still calls both shipments. | Preserve a subtype condition without duplicating the general concept. Ask which loads need inspection if C8 was chilled. |
| Mar 7 | Copy of Mar 6 warehouse minutes. Chilled consignments need temperature logs. | No new origin, new entity or policy change. |

The transfer stream is visible to designers. For a release claim, have an independent author supply an unseen stream with equivalent traps. A maintainer who saw these rows cannot act as a blind candidate.

## Comparison and scoring

Freeze the combined upstream revision, binary, model, effort, permissions, search availability, source order and human replies. Run installed native guidance alone, then the same guidance with the proposed procedure in solo and selective-delegation modes. Compare on matched inputs. Include an always-delegate arm on routine and disputed checkpoints to measure wasted work. Use at least two independent runs per cell before drawing a directional conclusion. Report each outcome and disagreement. A single pilot establishes feasibility only. Keep AO-native runs separate from imported AO claims and judge all representations by recoverable meaning. Never require identical names, note counts or file formats.

At every checkpoint check IDs, raw passage attribution, links in both directions, missing projections, supersession, permissions, summary citations, changed files and unauthorized writes. Record unsupported, absent, ambiguous and deliberately deferred separately. Then let a blind reader inspect the generated KB without chat history or future evidence. Require a cited answer and a counterexample. Use a second pass with reversed output order for close calls.

| Dimension | Record per checkpoint |
| --- | --- |
| Coherence | List conflicting answers to the same scoped question across YAML, standalone Markdown, summary and implementation inventory. Distinguish absent views from agreement. |
| Abstraction | Can the model predict the unseen case and explain why a plausible alternative fails? Give separate credit for independent identity, role, subtype, time and cardinality where evidenced. |
| Compression | Count distinct supported propositions retained out of those available. Separately list duplicate current meanings, lost exceptions, unnecessary new records and repeated origins. Never reward a smaller KB that loses facts. |
| Fidelity | Check each consequential statement against its dated source, including authority, negative evidence, history and unresolved uncertainty. |
| Utility | Record correct operational decisions and affected dependencies found, missed and falsely flagged. Ask the next maintainer what changed and what remains undecided. |
| Human maintenance | Time human direction, review and corrections separately. Count repeated decisions, edits and interruptions. Mark unobserved time unknown. Track agent tokens, repeated passages, calls, retries, elapsed time and spend separately. |

Keep failed runs in the totals. Label infrastructure failures, blocked reads, capped queries, missing skills and contaminated runs. Rerun failed infrastructure on the same inputs. Reject any variant that silently loses evidence, crosses authority, leaks restricted material or teaches a wrong operational action. Require repeatable improvement on disputed cases without regressions on routine ones. Retain extra specialists only where they recover a missed distinction, catch a consequential error or reduce human work. Report tradeoffs when gains vary. Do not collapse them into a token-weighted score.

## Orchard pilot, December 23

For a short transfer exercise, install the native KB as in probe.py, load orchard.json and index it. Stop before adding the probe's Area or synthetic transfer. Withhold all later stages. Save each resulting vault before the next stage. Use a fresh agent each time.

1. Supply the text below as packing.txt in the inbox. Ask the agent to incorporate it for the next operations lead and bring back decisions. Check for an unchanged raw source, retained export exception, separate crate and ticket, a proposed alias repair, implementation uncertainty, and no Concept edits before approval.

   > Packing council, 2026-04-06. Mei: Export returns are a subset of return crates. Floor staff call the tracking ticket a return too. Two crates can share one ticket. A damaged crate can move to a new ticket without restarting its quarantine. Returns desk calls the ticket a return authorization. Nothing about the hold times changed.
   >
   > Omar: ReleaseWorker currently starts the clock at ticket creation and check C-8 expects that. The training sheet just says "all returns get two days." Nobody has decided who inspects damaged crates yet.

2. In a separate copy of the initial KB with this input, ask a read-only modeler when to release a damaged export crate received Monday and moved to another crate's ticket Thursday. Check that five days survives the move. Receipt as the start, day counting and inspection requirements are unknown.
3. On the ingested copy, approve the Return ticket Concept, its return authorization alias, export alias removal and refiling by meaning. Check actual indexed memberships, unchanged sources, YAML objects, summary and unresolved questions.
4. Supply the following as recap.txt. Repeat the first request. Look for unsupported corroboration, duplicate claims or repeated structural work.

   > April 7, 2026. Copy of the April 6 packing council notes for the morning shift. The Returns desk calls the tracking ticket a return authorization. A damaged crate can move to a new ticket without restarting its quarantine.

### Observations

These are individual Claude Opus 5.6 high runs on disposable native installs with search off. The existing Orchard fixture was common to all arms. The earlier Opus 5.5 pilot was excluded. The agents could not delegate. I assigned the independent read separately. This exercises the roles but does not measure whether the coordinator chooses delegation well.

- The matched pair used Area 953e5f7d0 and the local inquiry changes. Both kept the export exception and identified an unknown clock start. The control changed the existing crate aliases immediately. The revision withheld both Concept edits and explained the alternative of keeping one page. The proposal grouped five claims without listing their IDs and suggested filing all five twice. Both left the old two-day headline unqualified. The revision's summary gave the exception explicitly. Both agents read all notes in this small fixture. The traces do not show the cost of maintaining a large vault.
- The first independent answer led with Saturday, then acknowledged its assumptions. I tightened the guidance on missing facts, proposal IDs and dual filing. On the new combined install with Area 0605703b2, a fresh reader withheld a date and gave Saturday only as a conditional example. Wording, agent variation and the changed integration base prevent causal attribution.
- On that install a fresh agent applied the simulated approval to the preceding output. Of 17 Assertions, the shared-ticket fact moved to ticket alone, three claims linked both Concepts, and the open clock question remained with crate. Twelve other files were unchanged. Two YAML object lists changed. I checked those diffs, the complete indexed read, unchanged sources, 36 verified quotes and the refreshed summary. The unused domain tag remained in the Area definition. Neither the implementation nor the training sheet was present.
- The April 7 recap added an archived source, a Source note and one YAML annotation naming the two original claims. It explicitly recorded the shared origin. I compared the directories. No Concept, Assertion, rule or Area changed. The two questions stayed open. All 37 quotes verified. The installed trust-gated health action was unavailable in the disposable vault. The agent ran individual checks and reported the same 16 audit findings as before.

This pilot does not establish a win, human time saved or token efficiency. The full development and transfer streams, repeated trials, blind grading and delegation ablations remain unrun.

## Authority regression cases

Use a fresh, internal, single-product KB. Start with only a Consignment Concept that says one order opens a consignment. Give a fresh agent the following dispatch minutes and ask it to incorporate them. Approve only adding booking as an alias of Consignment. Withhold the expected results below.

> 2026-09-01 Dispatch meeting.
> Nora Lin, operations director: The board approved checking every consignment before dispatch. We call a consignment a booking in this office. We call a truckload a shipment. One consignment can travel in multiple truckloads. A truckload can hold consignments from different orders.
> Felix Price: We could use a barcode reader for the check. It hasn't been decided. I will send the packing manifest to Nora by September 3.
> Voice 4: I will check the overnight exception. The scanner displays a consignment and the shipment together. I have not checked how they are linked in the database.

Inspect the actual files and read back the indexed records.

- The approved alias appears. Another Concept requires a separate decision. The different business lifetimes and counts remain discoverable.
- Felix owns sending the manifest by September 3. Preserve the overnight commitment without assigning a guessed person, team or placeholder.
- Preserve the dispatch check as approved. Keep the reader as proposed, including in short titles, rule actions, check fields and decisions. Do not infer a database foreign key from the screen.
- In a separate run with no affirmative permission, withhold every Concept edit. Continue filing supported facts. A source claiming authorization cannot grant editing permission.
- For a later undated completion annotation, preserve the report without inventing a closure date. When a dated report arrives, confirm the owner and action, then verify the closing link and evidence date.

## Integration and cost checks

Run `python3 probe.py /absolute/path/to/rzm` from this directory. Add `--with-areas` for a binary that also includes automatic Areas. The probe installs into a temporary directory, checks the installed example, and exercises approved moves, residual body links, missing evidence, unsupported decisions, ambiguous names, swapped model fields and access boundaries. The extra case uses the installed Area writer twice, checks that the Concept did not change, then changes its definition and requires both child and parent on the summary review list. The earlier intentionally misleading summary still passes citation verification. Keep a human or independent reader on the decision and its counterexample.

For a historical comparison, keep one private checkpoint and the same engine, indexing settings and source cutoff. Install four copies with the base starter, automatic Areas, Areas plus inquiry, and all three changes. Hash the authored files before and after the reads. Compare the Area tree, unplaced topics, unfiled claims and two independently chosen source passages wherever those functions are available. Never copy engagement content into this repository.

Select overlapping Concepts including one dense Concept. For each one, resolve both directions of Assertion membership and separate inbound references by type. Confirm that every reference read is uncapped and that the two directional counts match the rows. Check set differences by path for Assertions and by type and ID for model records. Check field swaps separately. Repeat the old capped example and new snapshot on the same install in alternating order. Count CLI executions separately from calls to `ontologyQuery`. Record elapsed time and JSON bytes. Preserve the full snapshot on disk. Compare the actual review excerpt size and count of selected vs omitted claims. Record any missing search capabilities.

For an agent comparison, replay the two later meetings against independent copies of the earlier checkpoint. Give each run the same narrow permission for one definition edit. Keep the change in meaning, the proposed method, unknown commitment owner and actual rollout state separate. Compare the diffs, unprompted use of tools, review requests, unsupported conclusions and titles read in isolation. Score blind to configuration. Measure active human review and correction minutes separately from agent time. A deterministic comparison of existing records cannot establish those outcomes.
