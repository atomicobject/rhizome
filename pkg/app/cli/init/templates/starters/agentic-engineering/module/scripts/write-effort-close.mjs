// @ts-check
// effort-close: close a Markdown effort on its branch. Refuses while Actual
// Delivered is empty, while closure items are unchecked with no carry-forward
// note, or while an open action item (an owed check) has no assignee. Otherwise
// sets status complete, closed-at, and pull-requests, and flips the named
// frozen stories to satisfied. Never touches plan-approved-by.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { checklistItems, frozenStoryIds, sectionTexts } from '../views/delivery/lib/model.mjs';
import { Plan, ROOTS, bare, fmValue, list, localDate, resolveNote, run, sectionBody, sectionRange, setStoryStatus, splitLines, storyIndex, storyKey, substantive, utcSeconds, yaml } from './write-lib.mjs';

const TEMPLATE = 'docs/efforts/templates/effort.md.template';

run((input) => {
  const plan = new Plan(process.cwd(), input);
  if (!input.effort) { plan.refused.push('effort is required (an id or a path)'); return plan.finish(input); }
  const effort = resolveNote(plan, input.effort, [ROOTS.efforts]);
  if (!effort) { plan.refused.push(`no effort found for ${input.effort}`); return plan.finish(input); }
  if (effort.type !== 'EffortNote') {
    plan.refused.push(`${effort.path} is ${effort.type ?? 'untyped'}; effort-close closes Markdown EffortNote records`);
    return plan.finish(input);
  }
  const status = fmValue(effort.lines, 'status');
  if (status === 'archived') { plan.refused.push(`${effort.path} is archived; archived efforts are historical record`); return plan.finish(input); }

  const lines = effort.lines;
  const carry = String(input['carry-forward'] ?? '').replace(/\s+/g, ' ').trim();

  // Actual Delivered must say something beyond the template's guidance.
  const delivered = substantive(sectionBody(lines, 'Actual Delivered'));
  if (!delivered || delivered === templateGuidance(plan, 'Actual Delivered')) {
    plan.refused.push('Actual Delivered is empty; record what was verified as delivered first');
  }

  // Unchecked closure items need a carry-forward note: its own line starting "Carried forward" that gives a
  // reason, not wording inside an item ("nothing carried forward" waives nothing) or a bare label.
  const checklist = sectionRange(lines, 'Closure Checklist');
  const body = checklist ? lines.slice(checklist.body, checklist.end).map(bare) : [];
  const unchecked = checklistItems(body.join('\n')).filter((i) => !i.checked).map((i) => i.line);
  const notes = body.filter((l) => /^\s*(?:[-*+]\s+)?Carried forward\b/i.test(l) && !/^\s*[-*+]\s+\[.\]/.test(l))
    .map((l) => l.replace(/^\s*(?:[-*+]\s+)?Carried forward(?: on [^:]*)?:?\s*/i, '').trim()).filter(reasonGiven);
  const carryRecorded = notes.includes(carry);
  if (carry && !reasonGiven(carry)) plan.refused.push(`carry-forward "${carry}" gives no reason; say why the items are carried forward and on whose authority`);
  else if (unchecked.length && !carry && !notes.length) {
    plan.refused.push(`${unchecked.length} closure item(s) unchecked: ${unchecked.map(short).join(' | ')}; check them or pass carry-forward with the reason and authority`);
  }

  // Owed checks are open action items; each needs its own owner, not a nested item's.
  for (const item of openActionItems(lines)) {
    if (!/assignee::[ \t]*\S/.test(item.text)) plan.refused.push(`owed check without assignee:: (line ${item.line + 1}): ${short(item.first)}`);
  }

  // Stories to satisfy must be frozen into this effort.
  const stories = storyIndex(plan);
  // The shared model's reader: link targets and plain-id entries, stopping at an exclusion line. Two
  // frozen story sections are ambiguous, so neither is read.
  const ambiguous = sectionTexts(lines.map(bare).join('\n'), 'Stories In Scope (Frozen)').length > 1;
  const named = ambiguous ? [] : frozenStoryIds(sectionBody(lines, 'Stories In Scope (Frozen)'));
  const frozen = named.filter((id) => stories.has(id));
  const unknown = named.filter((id) => !stories.has(id));
  if (ambiguous && list(input.satisfy).length) plan.refused.push(`${effort.path} has more than one Stories In Scope (Frozen) section; merge them before satisfying stories`);
  const satisfy = [];
  for (const value of list(input.satisfy)) {
    const id = storyKey(value);
    if (!stories.has(id)) plan.refused.push(`no user story found for ${value}`);
    else if (ambiguous) continue;
    else if (!frozen.includes(id)) plan.refused.push(`${id} is not frozen into ${effort.path}; only frozen stories can be satisfied here`);
    else satisfy.push(stories.get(id));
  }
  if (plan.refused.length) return plan.finish(input);

  const at = plan.at;
  for (const story of satisfy) setStoryStatus(plan, story, 'satisfied', `delivered by ${effort.id ?? effort.path}`);
  if (unchecked.length && carry && !carryRecorded) {
    plan.appendToSection(effort.path, 'Closure Checklist', [`Carried forward on ${localDate(at)}: ${carry}`], 'Record why unchecked closure items are carried forward');
  }
  const existingPRs = fmValue(lines, 'pull-requests');
  // `41` and `#41` name one pull request: a new one is stored as `#41`, and a recorded one keeps its form.
  const prKey = (v) => String(v).trim().replace(/^#(?=\d+$)/, '');
  const prs = [];
  for (const v of [...(Array.isArray(existingPRs) ? existingPRs : existingPRs ? [existingPRs] : []), ...list(input['pull-requests']).map((v) => (/^#?\d+$/.test(String(v).trim()) ? `#${prKey(v)}` : String(v).trim()))]) {
    if (!prs.some((p) => prKey(p) === prKey(v))) prs.push(v);
  }
  if (prs.length && JSON.stringify(prs) !== JSON.stringify(existingPRs)) plan.setFrontmatter(effort.path, 'pull-requests', yaml(prs), `pull-requests: ${prs.join(', ')}`);
  // closed-at records this closure; an effort closed earlier keeps its history unstamped.
  if (status !== 'complete') {
    if (!fmValue(lines, 'closed-at')) plan.setFrontmatter(effort.path, 'closed-at', yaml(utcSeconds(at)), `closed-at: ${utcSeconds(at)}`);
    plan.setFrontmatter(effort.path, 'status', 'complete', `status: ${status ?? '(none)'} → complete`);
  }
  if (!plan.edits.length) plan.notes.push(`${effort.path} is already closed with these values`);
  // Stories are never settled unasked, so the ones this closure leaves open are named.
  const open = frozen.filter((id) => stories.get(id)?.status !== 'satisfied');
  if (open.length) {
    plan.notes.push(`${open.length} frozen ${open.length === 1 ? 'story stays' : 'stories stay'} unsettled: ${open.map((id) => `${id} (${stories.get(id)?.status || 'no status'})`).join(', ')}. For each one delivered whole, preview again with --satisfy ${open.join(',')}; say why any other stays open`);
  }
  if (unknown.length) plan.notes.push(`${unknown.length} frozen ${unknown.length === 1 ? 'story is' : 'stories are'} in no spec here: ${unknown.join(', ')}. Correct the link, or say why the story is gone`);
  if (ambiguous) plan.notes.push(`${effort.path} has more than one Stories In Scope (Frozen) section, so its stories were not read`);

  plan.finish(input, {
    effort: { id: effort.id, path: effort.path },
    satisfied: satisfy.map((s) => ({ story: s.id, spec: s.spec })),
    frozenNotSatisfied: [...open, ...unknown],
  });
});

/** A carry-forward reason says something: words, not a bare label or "none". */
function reasonGiven(text) {
  return /[A-Za-z]{3}/.test(text) && !/^(none|n\/a|nothing|tbd|todo|tba|pending)\W*$/i.test(text.trim());
}

function short(line) {
  const text = line.replace(/^\s*(?:[-*+]|\d+[.)])\s+(\[.\]\s+)?/, '').trim();
  return text.length > 90 ? `${text.slice(0, 87)}…` : text;
}

/**
 * Open `- [ ] … #action-item` items with the indented continuation lines that belong to them: their fields,
 * up to the first nested checkbox item, whose fields are its own.
 */
function openActionItems(lines) {
  const items = [];
  let fence = false;
  for (let i = 0; i < lines.length; i++) {
    const line = bare(lines[i]);
    if (/^\s*(`{3,}|~{3,})/.test(line)) fence = !fence;
    if (fence || !/^\s*[-*+]\s+\[ \]\s/.test(line) || !/#action-item\b/.test(line)) continue;
    const indent = line.match(/^\s*/)[0].length;
    const text = [line];
    for (let j = i + 1; j < lines.length; j++) {
      const next = bare(lines[j]);
      if (!next.trim() || next.match(/^\s*/)[0].length <= indent || /^\s*[-*+]\s+\[.\]/.test(next)) break;
      text.push(next);
    }
    items.push({ line: i, first: line, text: text.join('\n') });
  }
  return items;
}

/** The template's own guidance text for a section, so untouched guidance counts as empty. */
function templateGuidance(plan, heading) {
  try {
    return substantive(sectionBody(splitLines(readFileSync(join(plan.root, TEMPLATE), 'utf8')), heading)) || null;
  } catch { return null; }
}
