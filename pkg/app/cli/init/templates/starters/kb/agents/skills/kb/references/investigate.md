# Investigate an Open Question

Use this for work with no obvious place to look: synthesis, patterns, what-ifs, plans, critiques, comparisons, estimates, difficult drafts. The recipes and queries elsewhere in this skill are parts to borrow. Never narrow the question to fit one.

This reference assumes an authorized internal reader. For a client use the audience-filtered reads in `references/inquire.md`. When you select one product in a KB with several, follow the product rule at the top of that file.

## 1. Decide what a useful answer needs

Name what the person will do with the answer. List the things that would have to be known, including ones they did not ask about: who would disagree, what the plan depends on, what would make the obvious answer wrong. Write down your first guess so you can test it. Those become your search angles.

## 2. Look wide in one round

Stay in the vault root for the whole task. A `cd` carries into your next calls, and every path in them then fails.

Send independent reads together in one turn. Useful companions to the search below:

- the Area summaries (`references/areas.md`) for orientation, unless one product is selected, since they cover every product
- a text search of `sources/_raw/` for the words people would actually have said, since much of what was said was never extracted (with a product selected, search only the files its Sources list, and leave out any under another product's `products/<slug>/` folder or whose own `products` line names another product)
- `src/`, exports, checks or configuration when the answer depends on what was built or counted

The search runs every angle across YAML claims and Markdown assertions at once. It prints one line per record under its original file, then the sources no hit cites. Write your own angles, with two or three phrasings each in words people would use. Make at least one look for evidence against your first guess.

```bash
rzm agent code execute --inline --input '{"angles":{
  "unnoticed":["failure nobody noticed","it stopped and no alert was sent"],
  "reversed":["changed our mind about the plan","redo work we already finished"],
  "unowned":["nobody has agreed to own this","waiting for someone to decide"]
}}' < .rhizome/modules/kb/scripts/reads/survey.js
```

`"perAngle"` widens the search (default 8). Keep it to what you can read in one result, about six angles. A source no hit cites is a lead, and its headline often suggests the next angle.

## 3. Go deep where it matters

- **Read what people said.** A record is one analyst's reading. Open the passages that carry the answer in one call, by record ID (`passages.js`) or by path and line. For the few conversations that matter most, read the whole transcript once.
- **Read each thing once.** Check sizes first and slice long files by line range across parallel calls, so nothing is cut off and fetched again.
- **Follow consequences.** `trace.js` shows what replaced a decision and which rules, components and checks it touches. When one result decides the next read, chain them in one inline script with the same functions (`references/inquire.md` §1).
- **Compute.** Count, group, join and total in inline code mode. Return the figure, the rows behind it and what was excluded. Compare what the numbers show with what people said.
- **Read long material yourself when it fits.** Hand it to subagents only when it would crowd out your own reasoning. Give each a separate share, the question and your angles. Ask for passages with locations and surprises, and keep the conclusions yourself.

## 4. Try to break the answer

State your best explanation and one real rival. For each, ask what else would be true, then look for it. Run those checks together. Look for:

- later corrections, and older decisions nobody marked as replaced
- people using one word for two things, or two words for one
- several records that repeat one conversation
- a gap in the record being read as a fact about the world. "No owner is recorded" does not mean nobody is doing it. Two teams using a term differently is ambiguity, not a dispute.

## 5. Match depth to the question

Prefer a few rounds of several reads over many rounds of one. Before each round, name what it could change. Keep going while rounds change the answer, and stop when a round aimed at breaking it does not. A hard question deserves more reading. A quick one deserves a quick answer.

## 6. Check the draft against the evidence

Draft the answer, then go back over what you read before you send it. A weak answer usually had the evidence and lost part of it on the way.

**From the evidence to the draft.** Take each decision, number, commitment and step in the draft and look at its passage again. Who owns it? Under what condition, with what exception, by when? Was it floated, proposed, agreed or done? What did a later or opposing account say? Put back whatever would change what the reader does or says. Then reread the request and answer every part of it, including what comes before and after the step they asked about and what to do if it fails.

**From the draft to the evidence.** Find the words behind each factual sentence, and correct the ones that say more than their source:

- "nobody has" or "never", when you only found no record
- planned or assigned work told as under way or finished
- a rule for one case told as a rule for all
- a comparison nobody made, or a figure moved to another unit, group or period
- your own conclusion told as something people said

Make one more round of reads if the check opens a gap.

## 7. Answer the person

Lead with your judgment in the form they asked for. Go past the record where that helps: name the pattern, weigh the options, estimate, recommend. Make clear which parts people said and which you concluded, and what the conclusion rests on. Cite the evidence that decides each point. Mention a limit when it could change what they do.

Let the work set the length. Keep the specifics someone needs to act: names, amounts, dates, conditions, exceptions. Save words on background, repetition and how you searched.
