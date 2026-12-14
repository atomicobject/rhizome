// Reads the file-backed sections of Markdown assertions only where an audit's grounding answer needs them.
// `## Sources` and `## Connections` are parsed from each note file, so a full scan of them costs one file
// read per assertion. The rest of an assertion row comes from the index.

import { buildWorkflowSwimlanes } from '../../lib/modeling-core.mjs';
import { paginateRoot } from './kb-read.mjs';

const SOURCES = 'sourcesSection { citations { recordedLink sources { kbId path } } }';
const CONNECTIONS =
  'connectionsSection { supports { kbId path } refines { kbId path } grounds { kbId path } exemplifies { kbId path } implements { kbId path } contradicts { kbId path } }';
// A citation the client filter keeps, so a stubbed assertion reads as cited.
const CITED = { citations: [{ recordedLink: '' }] };
const CHUNK = 150;
const NARROW_ROUNDS = 3;
const PER_TARGET = 2;

// Mirrors extractLegacyTargetStem in modeling-core.mjs. It may match more than that function, never less.
function stem(raw) {
  const cleaned = raw.replace(/^\[\[|\]\]$/g, '').split('|')[0].split('#')[0].trim().replace(/\.md$/i, '');
  return cleaned.split('/').pop().trim();
}

function strings(value, out = []) {
  if (typeof value === 'string') out.push(value);
  else if (value && typeof value === 'object') for (const child of Object.values(value)) strings(child, out);
  return out;
}

/** Every spelling under which modeling-core.mjs can record the strings in `value` as one grounding target. */
function forms(value) {
  const out = [];
  for (const raw of strings(value)) {
    for (const text of [raw, raw.replace(/\\/g, '/').replace(/^\.\//, '').replace(/^\/+/, '')]) {
      const trimmed = text.trim();
      if (trimmed) out.push(trimmed, stem(trimmed));
    }
  }
  return out.filter(Boolean);
}

/** The ids modeling-core.mjs looks up to decide whether a legacy assertion grounds `item`. */
function groundingTargets(item) {
  const id = [item.kbId, item.aoId, item.id, item.ref?.ref, item.notePath, item.ref?.notePath, item.path].find((v) => v != null);
  return strings([id, item.conceptIds, item.concept]).map((text) => text.trim()).filter(Boolean);
}

/**
 * Adds `sourcesSection` and `connectionsSection` to the rows of `res` (a `paginateRoot` result for the
 * assertion root read without them) wherever they can change whether a legacy assertion grounds one of
 * `items`. `items` and `claims` are the records the audit's builders will see, and `view(rows)` returns
 * the assertions they will see: product-scoped and client-filtered. A failed or short section read marks
 * `res` truncated.
 */
export async function readGroundingSections(rzm, { res, items, claims, view }) {
  const rows = res.rows;
  // The audit's own step analysis decides which items a set of assertions leaves ungrounded.
  const probes = items.map((item) => ({ ...item, kind: 'step' }));
  const ungrounded = (assertions) =>
    buildWorkflowSwimlanes({ items: probes, claims, assertions })
      .unassignedSteps.filter((step) => !step.grounded)
      .map((step) => step.item);
  // An item a claim grounds needs no assertion.
  const targets = new Set(ungrounded([]).flatMap(groundingTargets));
  if (rows.length === 0 || targets.size === 0) return;

  const byPath = new Map(rows.map((row) => [row.path, row]));
  const fetched = new Set();
  const unread = (records) => records.map((record) => record.path).filter((path) => !fetched.has(path));
  const readSections = async (paths, selection) => {
    for (let i = 0; i < paths.length; i += CHUNK) {
      const chunk = paths.slice(i, i + CHUNK);
      const page = await paginateRoot(rzm, 'assertion', `path ${selection}`, {
        pageSize: chunk.length,
        maxPages: 1,
        filterArg: `filters: [{ field: "path", op: in, values: ${JSON.stringify(chunk)} }]`,
      });
      for (const detail of page.rows) Object.assign(byPath.get(detail.path) ?? {}, detail);
      for (const path of chunk) fetched.add(path);
      if (page.truncated || page.rows.length < chunk.length) {
        res.truncated = true;
        res.status = page.error ? 'error' : 'truncated';
        res.error ??= page.error ?? 'assertion section read was incomplete';
      }
    }
  };

  // A Connections bullet names another assertion. It can add or cancel a grounding target only when an
  // assertion's id or file name is also a target, or also spells a value that names a target.
  const reached = new Set(targets);
  for (const assertion of view(rows)) {
    for (const value of Object.values(assertion).flat()) {
      const spelled = forms(value);
      if (spelled.some((form) => targets.has(form))) for (const form of spelled) reached.add(form);
    }
  }
  const collides = rows.some((row) => forms([row.kbId, row.path]).some((form) => reached.has(form)));
  // An incomplete scan cannot rule a collision out.
  if (res.truncated || collides) {
    await readSections(unread(view(rows)), `${SOURCES} ${CONNECTIONS}`);
    return;
  }

  for (let round = 0; ; round++) {
    // Citations cannot ground the items that stay ungrounded when every unread assertion counts as cited.
    const cited = view(rows.map((row) => (fetched.has(row.path) ? row : { ...row, sourcesSection: CITED })));
    const settled = new Set(ungrounded(cited));
    const open = new Set(
      ungrounded(view(rows))
        .filter((item) => !settled.has(item))
        .flatMap(groundingTargets),
    );
    if (open.size === 0) return;

    // Citations decide grounding only for an assertion with no recorded provenance source. Early rounds
    // read a few assertions per open target, because one cited assertion settles a target.
    const quota = round < NARROW_ROUNDS ? PER_TARGET : Infinity;
    const taken = new Map();
    const explains = cited.filter((assertion) => {
      if (typeof assertion.provenanceSource === 'string' && assertion.provenanceSource.trim()) return false;
      if (fetched.has(assertion.path)) return false;
      const wanted = new Set(forms(assertion).filter((form) => open.has(form) && (taken.get(form) ?? 0) < quota));
      for (const target of wanted) taken.set(target, (taken.get(target) ?? 0) + 1);
      return wanted.size > 0;
    });
    // Open targets that no unread assertion explains mean the narrowing missed something: read the rest.
    await readSections(unread(explains.length > 0 ? explains : cited), SOURCES);
  }
}
