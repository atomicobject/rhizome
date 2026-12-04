// @ts-check
// decision-record: append a Decision item to the `## Decisions` section of a
// spec, an effort note, or a decision log (a note under docs/decisions/ other
// than its README hub, typed by its path), creating the section at the end of
// the note when it is absent. An accepted decision needs `by` and gets today's
// `decided`. Recording `accepted` for an existing proposed decision with the
// same title accepts that item in place: the supplied by, question, why, and
// supersedes replace the proposal's (each replacement is an edit with its
// before text), unspecified fields stay, and decided becomes today. Any other
// repeat is a no-op. A
// `supersedes` title that names an accepted decision (one without a status
// reads as accepted) in the same section flips that item to superseded.
// Fields may be written `  key:: value` or `  - key:: value`.
import { LIST_LINE, Plan, ROOTS, SPEC_TYPES, bare, localDate, resolveNote, run, sectionRange } from './write-lib.mjs';
import { proseLines } from '../views/delivery/lib/model.mjs';

const TARGET_TYPES = new Set([...SPEC_TYPES, 'EffortNote', 'DecisionLog']);
const one = (value) => String(value ?? '').replace(/\s+/g, ' ').trim();
const plain = (title) => one(title).replace(/\*\*/g, '');
const bold = (title) => one(title).match(/^\*\*(.+?)\*\*/)?.[1].replace(/[.:,;]$/, '').trim() ?? null;
/** Titles match with bold markup removed, or by their bold short titles. */
const sameTitle = (a, b) => plain(a) === plain(b) || (bold(a) ?? plain(a)) === (bold(b) ?? plain(b));
const typeOf = (note) => note.type ?? (note.path.startsWith(`${ROOTS.decisions}/`) && !/(^|\/)README\.md$/i.test(note.path) ? 'DecisionLog' : undefined);
const statusOf = (item) => item.fields.status?.value || 'accepted';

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
  else if (target && !TARGET_TYPES.has(String(typeOf(target)))) plan.refused.push(`${target.path} is ${target.type ?? 'untyped'}; decisions go in a spec, an EffortNote, or a DecisionLog`);
  if (plan.refused.length || !target) return plan.finish(input);
  const path = target.path;
  if (status === 'proposed' && fields.by && !/^\[\[[^\]]+\]\]$/.test(fields.by)) plan.notes.push(`by "${fields.by}" is plain text, not a [[Person]] link, so Needs you cannot match it to a person`);

  const existing = decisionItems(plan.lines(path)).find((item) => sameTitle(item.title, title));
  const accepting = existing && statusOf(existing) === 'proposed' && status === 'accepted';
  if (existing && !accepting) {
    plan.notes.push(`"${title}" is already recorded in ${path} as ${statusOf(existing)}`);
    return plan.finish(input, { target: path });
  }

  if (fields.supersedes && status === 'accepted') {
    const old = decisionItems(plan.lines(path)).find((item) => sameTitle(item.title, fields.supersedes) && !sameTitle(item.title, title));
    if (old && statusOf(old) === 'accepted') {
      const summary = `"${plain(old.title)}": accepted → superseded`;
      if (old.fields.status) plan.replaceLine(path, old.fields.status.line, bare(plan.lines(path)[old.fields.status.line]).replace(/(status::).*$/, '$1 superseded'), summary);
      else plan.insert(path, old.line + 1, [`${old.prefix}status:: superseded`], summary);
    } else plan.notes.push(`no accepted decision titled "${fields.supersedes}" in ${path}; recorded supersedes:: only`);
  }

  if (accepting) {
    // Accept the proposed item in place: its status, when and by whom, and the decider's own context.
    const item = /** @type {DecisionItem} */ (decisionItems(plan.lines(path)).find((i) => sameTitle(i.title, title)));
    const statusField = /** @type {Field} */ (item.fields.status);
    plan.replaceLine(path, statusField.line, bare(plan.lines(path)[statusField.line]).replace(/(status::).*$/, '$1 accepted'), `"${plain(item.title)}": proposed → accepted`);
    const supplied = [['decided', localDate(plan.at)], ['by', fields.by], ['question', fields.question], ['why', fields.why], ['supersedes', fields.supersedes]].filter(([, value]) => value);
    for (const [key, value] of supplied) {
      const field = item.fields[key];
      if (field && field.value !== value) plan.replaceLine(path, field.line, bare(plan.lines(path)[field.line]).replace(new RegExp(`(${key}::).*$`), `$1 ${value}`), `${key}: ${field.value || '(blank)'} → ${value}`);
    }
    const added = supplied.filter(([key]) => !item.fields[key]).map(([key, value]) => `${item.prefix}${key}:: ${value}`);
    if (added.length) plan.insert(path, item.last + 1, added, `Record when and by whom "${plain(item.title)}" was accepted`);
    return plan.finish(input, { target: path });
  }

  const item = [`- ${title}`, `  status:: ${status}`];
  if (status === 'accepted') item.push(`  decided:: ${localDate(plan.at)}`);
  for (const key of ['by', 'question', 'why', 'supersedes']) if (fields[key]) item.push(`  ${key}:: ${fields[key]}`);
  plan.appendToSection(path, 'Decisions', item, `Record ${status} decision "${title}"`);
  plan.finish(input, { target: path });
});

/**
 * @typedef {{ line: number, value: string }} Field
 * @typedef {{ title: string, line: number, last: number, prefix: string, fields: Record<string, Field> }} DecisionItem
 */

/**
 * Direct list items in the Decisions section: the title line, the last continuation line, the prefix its
 * fields use, and each `key::` field (first occurrence). Examples in fenced code or HTML comments are not items.
 * @returns {DecisionItem[]}
 */
function decisionItems(lines) {
  const range = sectionRange(lines, 'Decisions');
  if (!range) return [];
  const prose = proseLines(lines.map(bare));
  /** @type {DecisionItem[]} */
  const items = [];
  /** @type {DecisionItem | null} */
  let current = null;
  for (let i = range.body; i < range.end; i++) {
    const line = prose[i];
    if (LIST_LINE.test(line) && !/^\s/.test(line)) {
      current = { title: line.replace(LIST_LINE, '').trim(), line: i, last: i, prefix: '  ', fields: {} };
      items.push(current);
      continue;
    }
    if (!line.trim()) continue;
    if (!/^\s/.test(line)) { current = null; continue; }
    if (!current) continue;
    current.last = i;
    const field = line.match(/^(\s+(?:[-*+]\s+)?)([\w-]+)::\s*(.*)$/);
    if (!field) continue;
    if (!Object.keys(current.fields).length) current.prefix = field[1];
    current.fields[field[2]] ??= { line: i, value: field[3].trim() };
  }
  return items;
}
