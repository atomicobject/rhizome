// @ts-check
// Shared mechanics for the agentic-engineering write actions.
//
// Every write action reads its input JSON on stdin and plans minimal text
// edits: one changed frontmatter line, one changed list-metadata line, or
// appended lines. Nothing else in a file moves. `dry-run` defaults to true and
// returns the plan; `dry-run: false` recomputes the plan from the files on disk
// and writes exactly those edits. An apply needs the preview's `plan`: it carries
// the preview's clock, so timestamps match, and refuses when a file changed.
//
// Rhizome's CLI has no writer for embedded `- key:: value` list metadata, and a
// frontmatter-only writer would split one closure into two writers, so these
// scripts edit text directly and re-check each file's bytes before writing.

import { createHash } from 'node:crypto';
import { existsSync, lstatSync, mkdirSync, readFileSync, readdirSync, realpathSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, posix, relative, sep } from 'node:path';
import { proseLines } from '../views/delivery/lib/model.mjs';
import { readInput } from './lib/git.mjs';

export const SPEC_TYPES = new Set(['ProductSpec', 'TechnicalSpec', 'ExperienceSpec', 'ProcessSpec', 'OperationsSpec']);
export const ROOTS = { specs: 'docs/specs', efforts: 'docs/efforts', decisions: 'docs/decisions' };

/** dry-run defaults to true; only an explicit false applies. */
export function isDryRun(input) {
  const value = input['dry-run'];
  return !(value === false || value === 'false');
}

/** Split comma-separated IDs, keeping whole paths and commas inside a `[[link|label]]`. */
export function list(value, keepWhole = (entry) => false) {
  if (value == null) return [];
  return [value].flat().map(String).flatMap((v) => v.includes(',') && keepWhole(v) ? [v] : v.split(/,(?![^[\]]*\]\])/))
    .map((s) => s.trim()).filter(Boolean);
}

/** The action clock: the preview's, from a `<hash>.<seconds>` plan token; else AE_WRITE_NOW (ISO, for tests); else now. */
export function now(input = {}) {
  const seconds = String(input.plan ?? '').match(/\.(\d+)$/)?.[1];
  // An out-of-range token is ignored, so the apply refuses as a changed plan instead of throwing.
  const fromPlan = seconds ? new Date(Number(seconds) * 1000) : null;
  if (fromPlan && !Number.isNaN(fromPlan.getTime())) return fromPlan;
  return process.env.AE_WRITE_NOW ? new Date(process.env.AE_WRITE_NOW) : new Date();
}
export const utcSeconds = (date) => date.toISOString().replace(/\.\d{3}Z$/, 'Z');
const pad = (n) => String(n).padStart(2, '0');
export const localDate = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
export const localStamp = (d) => `${localDate(d)}-${pad(d.getHours())}-${pad(d.getMinutes())}`;

// ---------------------------------------------------------------------------
// Lines, frontmatter, sections

export const splitLines = (text) => text.split('\n');
const eolOf = (lines) => (lines.some((l) => l.endsWith('\r')) ? '\r' : '');
export const bare = (line) => line.replace(/\r$/, '');
export const LIST_LINE = /^\s*([-*+]|\d+[.)])\s/;

/** @returns {{ close: number } | null} index of the closing `---`. */
export function frontmatterRange(lines) {
  if (bare(lines[0] ?? '').trim() !== '---') return null;
  for (let i = 1; i < lines.length; i++) if (bare(lines[i]).trim() === '---') return { close: i };
  return null;
}

/** A top-level frontmatter key: its line, last continuation line, and raw value. */
export function fmField(lines, key) {
  const range = frontmatterRange(lines);
  if (!range) return null;
  for (let i = 1; i < range.close; i++) {
    const match = bare(lines[i]).match(/^([A-Za-z0-9_-]+):(.*)$/);
    if (!match || match[1] !== key) continue;
    let end = i;
    while (end + 1 < range.close && /^(\s+\S|\s*-\s)/.test(bare(lines[end + 1]))) end++;
    return { index: i, end, raw: match[2].trim(), block: lines.slice(i + 1, end + 1).map(bare) };
  }
  return null;
}

/** Scalar or list value of a frontmatter key, unquoted. */
export function fmValue(lines, key) {
  const field = fmField(lines, key);
  if (!field) return undefined;
  if (!field.raw && field.block.length) return field.block.map((l) => unquote(l.replace(/^\s*-\s*/, '')));
  if (field.raw.startsWith('[')) {
    try { return JSON.parse(field.raw).map(String); } catch {
      return field.raw.slice(1, -1).split(',').map((s) => unquote(s.trim())).filter(Boolean);
    }
  }
  return unquote(field.raw);
}

function unquote(value) {
  const v = value.trim();
  if (v.startsWith('"')) { try { return JSON.parse(v); } catch { return v.slice(1, -1); } }
  if (v.startsWith("'") && v.endsWith("'")) return v.slice(1, -1).replace(/''/g, "'");
  return v;
}

/** YAML scalar or flow sequence; JSON strings are valid YAML. */
export const yaml = (value) => JSON.stringify(value);

/** `## Heading` range: heading line, body start, end (exclusive). Skips fenced code and HTML comments. */
export function sectionRange(lines, heading) {
  const want = heading.trim().toLowerCase();
  const headings = [];
  const prose = proseLines(lines.map(bare));
  for (let i = 0; i < prose.length; i++) {
    const line = prose[i];
    const h = line.match(/^(#{1,6})\s+(.*?)\s*#*\s*$/);
    if (h) headings.push({ index: i, level: h[1].length, text: h[2] });
  }
  const start = headings.find((h) => h.level === 2 && h.text.toLowerCase() === want);
  if (!start) return null;
  const next = headings.find((h) => h.index > start.index && h.level <= 2);
  return { start: start.index, body: start.index + 1, end: next ? next.index : lines.length };
}

export function sectionBody(lines, heading) {
  const range = sectionRange(lines, heading);
  return range ? lines.slice(range.body, range.end).map(bare).join('\n') : null;
}

/** Section text with HTML comments and whitespace removed; '' means empty. */
export const substantive = (text) => (text ?? '').replace(/<!--[\s\S]*?-->/g, '').replace(/\s+/g, ' ').trim();

// ---------------------------------------------------------------------------
// The plan

export class Plan {
  /** @param {string} root @param {Record<string, any>} [input] */
  constructor(root, input = {}) {
    this.root = root;
    /** The clock every planned timestamp uses; the plan token carries it to the apply. */
    this.at = now(input);
    /** @type {Map<string, { original: string | null, lines: string[] }>} */
    this.files = new Map();
    /** @type {{ path: string, summary: string, before?: string, after?: string }[]} */
    this.edits = [];
    /** @type {string[]} */
    this.refused = [];
    /** @type {string[]} */
    this.notes = [];
  }

  exists(path) { return this.files.has(path) || existsSync(join(this.root, path)); }

  /** @returns {string[]} the file's lines as planned so far. */
  lines(path) {
    if (!this.files.has(path)) {
      const original = readFileSync(join(this.root, path), 'utf8');
      this.files.set(path, { original, lines: splitLines(original) });
    }
    return this.files.get(path).lines;
  }

  text(path) { return this.lines(path).join('\n'); }

  create(path, content, summary) {
    if (!containedPath(this.root, path, Object.values(ROOTS))) { this.refused.push(`${path} is outside the record folders`); return; }
    if (this.exists(path)) { this.refused.push(`${path} already exists`); return; }
    this.files.set(path, { original: null, lines: splitLines(content) });
    this.edits.push({ path, summary, after: content });
  }

  replaceLine(path, index, line, summary) {
    const lines = this.lines(path);
    const before = bare(lines[index]);
    if (before === line) return;
    lines[index] = line + eolOf(lines);
    this.edits.push({ path, summary, before, after: line });
  }

  /** Replace lines [start, end] inclusive with one line. */
  replaceRange(path, start, end, line, summary) {
    const lines = this.lines(path);
    const before = lines.slice(start, end + 1).map(bare).join('\n');
    if (before === line) return;
    lines.splice(start, end - start + 1, line + eolOf(lines));
    this.edits.push({ path, summary, before, after: line });
  }

  insert(path, index, newLines, summary) {
    const lines = this.lines(path);
    const eol = eolOf(lines);
    lines.splice(index, 0, ...newLines.map((l) => l + eol));
    this.edits.push({ path, summary, after: newLines.join('\n') });
  }

  /** Set a top-level frontmatter key, keeping every other line in place. */
  setFrontmatter(path, key, value, summary) {
    const lines = this.lines(path);
    const range = frontmatterRange(lines);
    if (!range) { this.refused.push(`${path} has no frontmatter`); return; }
    const line = `${key}: ${value}`;
    const field = fmField(lines, key);
    if (field) this.replaceRange(path, field.index, field.end, line, summary);
    else this.insert(path, range.close, [line], summary);
  }

  /**
   * Append lines after the last non-blank line of a `## Heading` section, or
   * add the section at the end of the file. A list item continues a list that
   * ends the section; anything else gets a blank line before it.
   */
  appendToSection(path, heading, newLines, summary) {
    const lines = this.lines(path);
    const range = sectionRange(lines, heading);
    const start = range ? range.body : 0;
    let at = range ? range.end : lines.length;
    while (at > start && bare(lines[at - 1]).trim() === '') at--;
    if (!range) { this.insert(path, at, ['', `## ${heading}`, '', ...newLines], summary); return; }
    const last = bare(lines[at - 1]);
    const joinsList = at > range.body && LIST_LINE.test(newLines[0]) && (LIST_LINE.test(last) || /^\s+\S/.test(last));
    const lead = joinsList ? [] : [''];
    const trail = at < lines.length && bare(lines[at]).trim() !== '' ? [''] : [];
    this.insert(path, at, [...lead, ...newLines, ...trail], summary);
  }

  fingerprint() {
    const hash = createHash('sha256');
    for (const [path, file] of [...this.files].sort(([a], [b]) => a.localeCompare(b))) {
      hash.update(`${path}\0${file.original === null ? '<new>' : createHash('sha256').update(file.original).digest('hex')}\0`);
    }
    hash.update(JSON.stringify(this.edits));
    return `${hash.digest('hex').slice(0, 16)}.${Math.floor(this.at.getTime() / 1000)}`;
  }

  /**
   * Print the result, listing at most `limit` edits; on apply, write every planned file or refuse.
   * A plan token applies every edit, so a preview that lists only some of them carries none.
   */
  finish(input, extra = {}, limit = Infinity) {
    const dryRun = isDryRun(input);
    const plan = this.fingerprint();
    const result = { dryRun, plan: this.edits.length > limit ? null : plan, edits: this.edits.slice(0, limit), ...extra };
    if (this.notes.length) result.notes = this.notes;
    this.refused.push(...ownershipRefusals(this.root, [...new Set(this.edits.map((e) => e.path))]));
    if (this.refused.length) {
      result.refused = this.refused;
      if (!dryRun) refuse(this.refused.join('; '));
    } else if (!dryRun && this.edits.length) {
      if (!input.plan) refuse('an apply needs the plan from a preview; run with dry-run first and pass its plan');
      if (String(input.plan) !== plan) refuse(`files changed since the preview (plan ${input.plan}, now ${plan}); preview again`);
      this.write();
    }
    process.stdout.write(JSON.stringify(result) + '\n');
  }

  /**
   * Stage every changed file beside its destination, re-check that no destination changed since
   * planning, then move them into place, so a failure before the moves writes nothing. A failure
   * during the moves (rare: a rename in the same folder) names what was written.
   */
  write() {
    const pending = [...this.files].filter(([path]) => this.edits.some((e) => e.path === path))
      .map(([path, file]) => ({ path, file, target: join(this.root, path), temp: `${join(this.root, path)}.ae-${process.pid}` }));
    const outside = pending.filter((p) => !containedPath(this.root, p.path, Object.values(ROOTS)));
    if (outside.length) refuse(`${outside.map((p) => p.path).join(', ')} resolves outside the record folders; nothing was written`);
    const staged = [];
    const unstage = () => { for (const p of staged) rmSync(p.temp, { force: true }); };
    for (const p of pending) {
      try {
        mkdirSync(dirname(p.target), { recursive: true });
        writeFileSync(p.temp, p.file.lines.join('\n'), { flag: 'wx', mode: p.file.original === null ? 0o644 : statSync(p.target).mode });
        staged.push(p);
      } catch (error) {
        unstage();
        refuse(`could not write ${p.path} (${error instanceof Error ? error.message : error}); nothing was written`);
      }
    }
    for (const p of staged) {
      const changed = p.file.original === null ? existsSync(p.target)
        : lstatSync(p.target).isSymbolicLink() || readFileSync(p.target, 'utf8') !== p.file.original;
      if (changed) {
        unstage();
        refuse(`${p.path} changed while planning; nothing was written; preview again`);
      }
    }
    const done = [];
    for (const p of staged) {
      try {
        renameSync(p.temp, p.target);
        done.push(p.path);
      } catch (error) {
        unstage();
        refuse(`wrote ${done.join(', ') || 'nothing'} before ${p.path} failed (${error instanceof Error ? error.message : error}); restore with git and preview again`);
      }
    }
  }
}

// ---------------------------------------------------------------------------
// Source ownership

const OWNERSHIP = '.rhizome/source-ownership.yml';

/**
 * Read `.rhizome/source-ownership.yml` the way Rhizome's own writers do (pkg/sourceownership): every source
 * needs an owner, a reason, and path globs, and a declaration this reader cannot follow refuses every write.
 * @returns {{ owner: string, reason: string, paths: string[] }[]}
 */
export function sourceOwnership(root) {
  let text;
  try { text = readFileSync(join(root, OWNERSHIP), 'utf8'); } catch (error) {
    if (/** @type {any} */ (error).code === 'ENOENT') return [];
    throw error;
  }
  const sources = [];
  /** @type {any} */ let source = null;
  let inPaths = false;
  const scalar = (v) => v.replace(/\s+#.*$/, '').trim().replace(/^(["'])(.*)\1$/, '$2');
  for (const [i, line] of text.split(/\r?\n/).entries()) {
    if (/^\s*(#.*)?$/.test(line) || /^sources:\s*(\[\s*\])?\s*(#.*)?$/.test(line)) continue;
    const entry = line.match(/^(\s*)(- +)?(owner|reason|paths):\s*(.*)$/);
    const item = line.match(/^\s+- +(.*)$/);
    if (entry && (entry[2] || source)) {
      if (entry[2]) sources.push(source = { owner: '', reason: '', paths: [] });
      const value = scalar(entry[4]);
      inPaths = entry[3] === 'paths' && value === '';
      if (entry[3] !== 'paths') source[entry[3]] = value;
      else if (value.startsWith('[') && value.endsWith(']')) source.paths.push(...value.slice(1, -1).split(',').map(scalar).filter(Boolean));
      else if (value) throw new Error(`${OWNERSHIP} line ${i + 1}: paths must be a list`);
    } else if (item && inPaths) source.paths.push(scalar(item[1]));
    else throw new Error(`${OWNERSHIP} line ${i + 1} is not a source owner, reason, or path`);
  }
  for (const [i, s] of sources.entries()) {
    if (!s.owner || !s.reason || !s.paths.length) throw new Error(`${OWNERSHIP} entry ${i + 1} needs owner, reason, and paths`);
  }
  return sources;
}

/** One refusal per path a configured owner keeps read-only, matched as written and as it resolves on disk. */
export function ownershipRefusals(root, paths) {
  if (!paths.length) return [];
  let sources;
  try { sources = sourceOwnership(root); } catch (error) {
    return [`cannot read source ownership (${error instanceof Error ? error.message : error}); nothing was written`];
  }
  if (!sources.length) return [];
  // ponytail: path.matchesGlob arrived in Node 20.17 and 22.5; older Node refuses instead of guessing doublestar rules.
  const matchesGlob = /** @type {any} */ (posix).matchesGlob;
  if (typeof matchesGlob !== 'function') return [`checking ${OWNERSHIP} needs Node 20.17 or later; nothing was written`];
  const realRoot = realpathSync(root);
  const out = [];
  for (const path of paths) {
    let parent = dirname(join(root, path));
    while (!existsSync(parent)) parent = dirname(parent);
    const physical = relative(realRoot, join(realpathSync(parent), relative(parent, join(root, path)))).split(sep).join('/');
    const owner = sources.find((s) => s.paths.some((p) => matchesGlob(path, p) || matchesGlob(physical, p)));
    if (owner) out.push(`${path} is read-only (${owner.owner}): ${owner.reason}`);
  }
  return out;
}

/** Refuse: the last stderr line becomes the envelope's reason (SPEC-0131). */
export function refuse(reason) {
  process.stderr.write(`${reason}\n`);
  process.exit(2);
}

/** Run an action body; unexpected errors exit 1 with the message. */
export function run(body) {
  try { body(readInput()); } catch (error) {
    process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`);
    process.exit(1);
  }
}

// ---------------------------------------------------------------------------
// Records

/**
 * Markdown files under a repo-relative record folder, as repo-relative paths; none when the folder itself
 * resolves outside the repository.
 */
export function markdownFiles(root, dir) {
  const out = [];
  if (!recordDir(root, dir)) return out;
  const walk = (rel) => {
    let entries;
    try { entries = readdirSync(join(root, rel), { withFileTypes: true }); } catch { return; }
    for (const entry of entries) {
      const child = `${rel}/${entry.name}`;
      // Symbolic links are skipped: a record must live in the folder, not point elsewhere.
      if (entry.isDirectory()) walk(child);
      else if (entry.isFile() && entry.name.endsWith('.md')) out.push(child);
    }
  };
  walk(dir);
  return out.sort();
}

/** @returns {{ path: string, lines: string[], type?: string, id?: string, aliases: string[] }} */
export function note(plan, path) {
  const lines = plan.lines(path);
  const aliases = fmValue(lines, 'aliases');
  return { path, lines, type: fmValue(lines, 'type'), id: fmValue(lines, 'id'),
    aliases: Array.isArray(aliases) ? aliases : aliases ? [aliases] : [] };
}

const normalizePath = (value) => value.replace(/\\/g, '/').replace(/^\.\//, '').replace(/^\[\[|\]\]$/g, '').split('|')[0].split('#')[0];

/** A record folder's real path when it resolves inside the repository, else null. */
function recordDir(root, dir) {
  try {
    const realRoot = realpathSync(root);
    const realDir = realpathSync(join(root, dir));
    return realDir.startsWith(realRoot + sep) ? realDir : null;
  } catch { return null; }
}

/**
 * The one containment check for every record a write action reads or creates: a repo-relative path inside
 * one of `dirs` whose record folder and nearest existing parent folder resolve (real paths) inside the
 * repository and that folder, and which is not itself a symbolic link. Null for `..`, absolute paths,
 * control characters, other folders, and anything that resolves elsewhere.
 */
export function containedPath(root, value, dirs) {
  if (!value || value.startsWith('/') || /^[A-Za-z]:/.test(value) || /[\0-\x1f]/.test(value)) return null;
  const path = posix.normalize(value);
  if (path.split('/').includes('..')) return null;
  const dir = dirs.find((d) => path.startsWith(`${d}/`));
  const realDir = dir ? recordDir(root, dir) : null;
  if (!realDir) return null;
  try {
    // A new file's parent folders may not exist yet; the nearest one that does decides.
    let parent = dirname(join(root, path));
    while (!existsSync(parent)) parent = dirname(parent);
    const realParent = realpathSync(parent);
    if (realParent !== realDir && !realParent.startsWith(realDir + sep)) return null;
    if (lstatSync(join(root, path), { throwIfNoEntry: false })?.isSymbolicLink()) return null;
  } catch { return null; }
  return path;
}

/** Resolve a path or an id/alias to a note under the given folders. */
export function resolveNote(plan, value, dirs) {
  const raw = normalizePath(String(value).trim());
  for (const candidate of [raw, `${raw}.md`]) {
    const path = candidate.endsWith('.md') ? containedPath(plan.root, candidate, dirs) : null;
    if (path && plan.exists(path)) return note(plan, path);
  }
  const want = raw.toLowerCase();
  for (const dir of dirs) {
    for (const path of markdownFiles(plan.root, dir)) {
      if (!containedPath(plan.root, path, dirs)) continue;
      const record = note(plan, path);
      if ([record.id, ...record.aliases].some((v) => v && String(v).toLowerCase() === want)) return record;
    }
  }
  return null;
}

/** Every embedded user story in the spec folder, by block id; fenced code is skipped. */
export function storyIndex(plan) {
  /** @type {Map<string, { id: string, spec: string, specId?: string, line: number, statusLine?: number, status?: string, summary?: string }>} */
  const stories = new Map();
  for (const path of markdownFiles(plan.root, ROOTS.specs)) {
    if (!containedPath(plan.root, path, [ROOTS.specs])) continue;
    const lines = plan.lines(path);
    const specId = fmValue(lines, 'id');
    let fence = null;
    for (let i = 0; i < lines.length; i++) {
      const f = bare(lines[i]).match(/^\s*(`{3,}|~{3,})/);
      if (f) { if (!fence) fence = f[1][0]; else if (f[1][0] === fence) fence = null; continue; }
      const id = fence ? null : bare(lines[i]).match(/^\s*-\s+id::\s*\^(\S+)\s*$/);
      if (!id) continue;
      const story = { id: id[1], spec: path, specId: typeof specId === 'string' ? specId : undefined, line: i };
      for (let j = i + 1; j < lines.length; j++) {
        const line = bare(lines[j]);
        if (/^#{1,6}\s/.test(line) || /^\s*-\s+id::/.test(line)) break;
        const field = line.match(/^\s*-\s+(status|summary)::\s*(.*)$/);
        if (field?.[1] === 'status' && story.statusLine === undefined) { story.statusLine = j; story.status = field[2].trim(); }
        if (field?.[1] === 'summary' && story.summary === undefined) story.summary = field[2].trim();
      }
      stories.set(story.id, story);
    }
  }
  return stories;
}

/** A story id from a link, a `^block` id, or the plain `SPEC-1.US2` form the model also reads. */
export const storyKey = (value) => String(value).trim().replace(/^.*#/, '').replace(/^\^/, '').replace(/\|.*$/, '').replace(/\]\]$/, '')
  .replace(/^([A-Z][A-Z0-9]*-\d+)\.US(\d+)$/, '$1-US$2');

/** Flip a story's `- status::` line. */
export function setStoryStatus(plan, story, status, why) {
  if (story.statusLine === undefined) { plan.refused.push(`${story.id} in ${story.spec} has no status line`); return; }
  if (story.status === status) return;
  const lines = plan.lines(story.spec);
  const line = bare(lines[story.statusLine]).replace(/(status::).*$/, `$1 ${status}`);
  plan.replaceLine(story.spec, story.statusLine, line, `${story.id}: ${story.status} → ${status} (${why})`);
  story.status = status;
}
