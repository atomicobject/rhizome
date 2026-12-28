// @ts-check
// effort-new: write docs/efforts/<local-stamp>-<slug>.md from the team's effort
// template with status planned and the frozen spec and story links filled in.
// It never writes plan-approved-by: approval is a human act recorded later.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { Plan, ROOTS, SPEC_TYPES, fmValue, list, localStamp, resolveNote, run, sectionRange, splitLines, storyIndex, storyKey, utcSeconds, yaml } from './write-lib.mjs';

const TEMPLATE = 'docs/efforts/templates/effort.md.template';

run((input) => {
  const plan = new Plan(process.cwd(), input);
  const title = String(input.title ?? '').replace(/\s+/g, ' ').trim();
  const summary = String(input.summary ?? '').replace(/\s+/g, ' ').trim();
  if (!title) plan.refused.push('title is required');
  if (!summary) plan.refused.push('summary is required');
  const slug = slugify(input.slug || title);
  if (title && !slug) plan.refused.push('slug is empty; pass a slug made of letters or digits');

  const stories = storyIndex(plan);
  const specs = [];
  const addSpec = (record) => { if (!specs.some((s) => s.path === record.path)) specs.push(record); };
  const specPath = (value) => /[\\/]/.test(value) && !value.includes('[[') && resolveNote(plan, value, [ROOTS.specs]) !== null;
  for (const value of list(input.specs, specPath)) {
    const record = resolveNote(plan, value, [ROOTS.specs]);
    if (!record || !SPEC_TYPES.has(String(record.type))) plan.refused.push(`no spec found for ${value}`);
    else addSpec(record);
  }
  const selected = [];
  for (const value of list(input.stories)) {
    const story = stories.get(storyKey(value));
    if (!story) { plan.refused.push(`no user story found for ${value}`); continue; }
    if (!selected.includes(story)) selected.push(story);
    if (!specs.some((s) => s.path === story.spec)) {
      addSpec(resolveNote(plan, story.spec, [ROOTS.specs]));
      plan.notes.push(`${story.spec} added to the spec set because ${story.id} belongs to it`);
    }
  }

  let template;
  try { template = readFileSync(join(plan.root, TEMPLATE), 'utf8'); } catch {
    plan.refused.push(`${TEMPLATE} is missing; restore it with rzm init`);
  }
  if (plan.refused.length || template === undefined) return plan.finish(input);

  const at = plan.at;
  const path = `${ROOTS.efforts}/${localStamp(at)}-${slug}.md`;
  const id = allocate(plan, path);
  if (!id) return plan.finish(input);

  const link = (s) => `[[${s.path.replace(/\.md$/, '')}${s.id ? `|${s.id}` : ''}]]`;
  const values = {
    effort_id_yaml: yaml(id), effort_title_yaml: yaml(title), created_at_iso_yaml: yaml(utcSeconds(at)),
    summary_yaml: yaml(summary), governing_specs_yaml: yaml(specs.map(link)), effort_title: title,
  };
  const unknown = new Set();
  const rendered = template.replace(/\{\{\s*([\w.-]+)\s*\}\}/g, (whole, name) => {
    if (name in values) return values[name];
    unknown.add(name);
    return whole;
  });
  if (unknown.size) {
    plan.refused.push(`${TEMPLATE} has placeholders this action does not fill: ${[...unknown].join(', ')}`);
    return plan.finish(input);
  }

  const lines = splitLines(rendered);
  const specLines = specs.map((s) => {
    const updated = fmValue(s.lines, 'last-updated');
    return `- ${link(s)}${updated ? ` (last updated ${updated})` : ''}`;
  });
  const storyLines = selected.map((s) => `- [[${s.spec.replace(/\.md$/, '')}#^${s.id}|${s.id}]]${s.summary ? `: ${s.summary}` : ''}`);
  for (const [heading, chosen] of [['Spec Set (Frozen)', specLines], ['Stories In Scope (Frozen)', storyLines]]) {
    const range = sectionRange(lines, heading);
    if (range) lines.splice(range.body, range.end - range.body, '', ...(chosen.length ? chosen : [`No ${heading.startsWith('Spec') ? 'specs' : 'stories'} selected.`]), '');
    // Selected records the note cannot hold would be dropped from the frozen scope, so that refuses.
    else if (chosen.length) plan.refused.push(`${TEMPLATE} has no "## ${heading}" section, so the ${chosen.length} selected link(s) cannot be frozen; add the section to the template`);
    else plan.notes.push(`${TEMPLATE} has no "## ${heading}" section; nothing was selected for it`);
  }
  if (plan.refused.length) return plan.finish(input);
  plan.create(path, lines.join('\n'), `Create ${id} "${title}" (planned) freezing ${specs.length} spec(s) and ${selected.length} story(ies)`);
  plan.finish(input, { id, path });
});

function slugify(value) {
  const words = String(value ?? '').toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, ' ').trim().split(' ').filter(Boolean);
  let slug = '';
  for (const word of words) {
    const next = slug ? `${slug}-${word}` : word;
    if (next.length > 48 && slug) break;
    slug = next;
  }
  return slug;
}

/** The same allocation agents use: rzm agent next-id with the prospective path. */
function allocate(plan, path) {
  const rzm = process.env.RZM || 'rzm';
  try {
    const out = execFileSync(rzm, ['agent', 'next-id', '--type', 'EffortNote', '--path', path], {
      cwd: plan.root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
    const next = JSON.parse(out).next;
    if (typeof next === 'string' && next) return next;
    plan.refused.push(`rzm agent next-id returned no id for ${path}`);
  } catch (error) {
    const detail = String(error?.stderr || error?.message || error).trim().split('\n').pop();
    plan.refused.push(`could not allocate an EffortNote id with ${rzm} agent next-id: ${detail}`);
  }
  return null;
}
