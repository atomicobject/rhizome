// @ts-check
// decision-record: append a Decision item to the `## Decisions` section of a
// spec, an effort note, or a decision log, creating the section at the end of
// the note when it is absent. An accepted decision needs `by` and gets today's
// `decided`; a `supersedes` title that names an accepted decision in the same
// section flips that item to superseded.
import { LIST_LINE, Plan, ROOTS, SPEC_TYPES, bare, localDate, resolveNote, run, sectionRange } from './write-lib.mjs';

const TARGET_TYPES = new Set([...SPEC_TYPES, 'EffortNote', 'DecisionLog']);
const one = (value) => String(value ?? '').replace(/\s+/g, ' ').trim();

run((input) => {
  const plan = new Plan(process.cwd(), input);
  const title = one(input.title);
  const status = one(input.status);
  const fields = { by: one(input.by), question: one(input.question), why: one(input.why), supersedes: one(input.supersedes) };
  if (!input.target) plan.refused.push('target is required (a spec, effort, or decision log path or id)');
  if (!title) plan.refused.push('title is required');
  if (!['proposed', 'accepted'].includes(status)) plan.refused.push('status must be proposed or accepted');
  if (status === 'accepted' && !fields.by) plan.refused.push('an accepted decision needs by: the person who decided');
  const target = input.target ? resolveNote(plan, input.target, [ROOTS.specs, ROOTS.efforts, ROOTS.decisions]) : null;
  if (input.target && !target) plan.refused.push(`no spec, effort, or decision log found for ${input.target}`);
  else if (target && !TARGET_TYPES.has(String(target.type))) plan.refused.push(`${target.path} is ${target.type ?? 'untyped'}; decisions go in a spec, an EffortNote, or a DecisionLog`);
  if (plan.refused.length || !target) return plan.finish(input);

  const items = decisionItems(target.lines);
  if (items.some((item) => item.title === title)) {
    plan.notes.push(`"${title}" is already recorded in ${target.path}`);
    return plan.finish(input, { target: target.path });
  }

  const item = [`- ${title}`, `  status:: ${status}`];
  if (status === 'accepted') item.push(`  decided:: ${localDate(plan.at)}`);
  for (const key of ['by', 'question', 'why', 'supersedes']) if (fields[key]) item.push(`  ${key}:: ${fields[key]}`);

  if (fields.supersedes && status === 'accepted') {
    const old = items.find((i) => i.title === fields.supersedes);
    if (old?.statusLine !== undefined && old.status === 'accepted') {
      const line = bare(target.lines[old.statusLine]).replace(/(status::\s*)\S+/, '$1superseded');
      plan.replaceLine(target.path, old.statusLine, line, `"${old.title}": accepted → superseded`);
    } else plan.notes.push(`no accepted decision titled "${fields.supersedes}" in ${target.path}; recorded supersedes:: only`);
  }
  plan.appendToSection(target.path, 'Decisions', item, `Record ${status} decision "${title}"`);
  plan.finish(input, { target: target.path });
});

/** Direct list items in the Decisions section: title line and status field. */
function decisionItems(lines) {
  const range = sectionRange(lines, 'Decisions');
  if (!range) return [];
  const items = [];
  for (let i = range.body; i < range.end; i++) {
    const line = bare(lines[i]);
    if (LIST_LINE.test(line) && !/^\s/.test(line)) {
      items.push({ title: line.replace(LIST_LINE, '').trim(), line: i });
      continue;
    }
    const field = line.match(/^\s+status::\s*(\S+)/);
    const current = items[items.length - 1];
    if (field && current && current.statusLine === undefined) Object.assign(current, { statusLine: i, status: field[1] });
  }
  return items;
}
