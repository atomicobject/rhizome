import { readFileSync } from 'node:fs';

/** Decides whether a verify report fails. With the saved report of an earlier run of the same command,
 * only failures that run did not have count. `failures(report)` gives one line per failure, the same
 * line while nothing changed. `summary` is for a person; the report on stdout has everything. */
export function judge(report, failures, baseline) {
  const all = [...new Set(failures(report))];
  let known = new Set();
  if (baseline) {
    try { known = new Set(failures(JSON.parse(readFileSync(baseline, 'utf8')))); }
    catch (err) { throw new Error(`--baseline ${baseline} is not a saved report of this command (${err.message})`); }
  }
  const fresh = all.filter((line) => !known.has(line));
  const existing = all.filter((line) => known.has(line));
  const shown = [...fresh.slice(0, 20), ...(fresh.length > 20 ? [`${fresh.length - 20} more, in the report`] : [])];
  return {
    report: { ...report, ok: fresh.length === 0, ...(baseline ? { sinceBaseline: { new: fresh, existing } } : {}) },
    summary: `${fresh.length} ${baseline ? 'new ' : ''}${fresh.length === 1 ? 'failure' : 'failures'}${baseline ? `, ${existing.length} already in ${baseline}` : ''}\n${shown.map((line) => `- ${line}\n`).join('')}`,
  };
}

/** One line per failing finding of an areas or neighborhoods verify report. */
export const findingFailures = (notes) => notes.flatMap((note) => note.findings.filter((f) => !f.ok)
  .flatMap((f) => f.problems.map((p) => `${note.path}: "${f.text}" ${p.target || p.reason === 'uncited' ? `cites ${p.target ?? 'nothing'}` : 'has a link its readers must not follow'} (${p.reason})`)));
