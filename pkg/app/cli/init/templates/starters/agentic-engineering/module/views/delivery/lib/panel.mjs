// What the sidebar panel lists, derived from the shared model: decisions left for a person, open
// pull requests, and what the open spec or effort connects to.
import { ledgerRows, owedChecks } from './model.mjs';

/** @typedef {import('./model.mjs').Context} Context */

/**
 * Decisions waiting on someone, oldest first: proposed decisions in specs and efforts, and the
 * decision checks landed efforts left open. `since` is when a check fell due or its effort landed.
 * @param {Context} ctx
 */
export function toDecide(ctx) {
  const checks = owedChecks(ctx).filter(r => r.kind.toLowerCase() === 'decision');
  return [
    ...checks.map(r => ({
      key: r.item.ref,
      path: r.effort.path,
      text: r.text,
      from: r.effort.name,
      since: r.since,
      passed: Boolean(r.item.due) && r.overdue,
    })),
    ...ctx.portfolio.decisions
      .filter(d => d.status === 'proposed')
      .map(d => ({
        key: d.ref,
        path: d.path,
        text: d.heading,
        from: d.title,
        since: null,
        passed: false,
      })),
  ];
}

/** Open pull requests the live read found, newest first. @param {Context} ctx */
export function openPullRequests(ctx) {
  const open = new Map();
  for (const ref of ctx.live?.refs ?? [])
    if (ref.pr && (ref.pr.state ?? 'OPEN') === 'OPEN')
      open.set(ref.pr.number, { ...ref.pr, title: ref.pr.title || ref.name });
  return [...open.values()].sort((a, b) => b.number - a.number);
}

/** Specs that share an effort with this one, most shared first. @param {Context} ctx @param {string} specId */
export function sharedSpecs(ctx, specId) {
  const rows = ledgerRows(ctx);
  const own = new Set(rows.find(r => r.id === specId)?.efforts.map(e => e.path));
  return rows
    .filter(r => r.id !== specId)
    .map(r => ({ id: r.id, path: r.path, title: r.title, shared: r.efforts.filter(e => own.has(e.path)).length }))
    .filter(r => r.shared)
    .sort((a, b) => b.shared - a.shared || a.title.localeCompare(b.title));
}

/** "today", "4d", "7w", "5mo": an age short enough for the end of a narrow row. @param {string | null | undefined} iso @param {Date} now */
export function age(iso, now) {
  const at = Date.parse(iso ?? '');
  if (Number.isNaN(at)) return '';
  const days = Math.floor((now.getTime() - at) / 86_400_000);
  if (days < 1) return 'today';
  if (days < 60) return `${days}d`;
  return days < 730 ? `${Math.round(days / 30.4)}mo` : `${Math.round(days / 365)}y`;
}
