// Pure trigger detection, ranked matching, and text insertion for chat skill
// autocomplete (`$` and `/` triggers, scoped to the active provider's skills).
import type { AgentHarnessKind, AgentSkill } from "../../api/types";

export type SkillTriggerChar = "$" | "/";

/** Native skill-invocation prefix for each provider: Codex uses `$`, Claude and Antigravity use `/`. */
export function nativeSkillSigil(harness?: AgentHarnessKind): SkillTriggerChar {
  return harness === "codex" ? "$" : "/";
}

export type SkillTrigger = {
  char: SkillTriggerChar;
  start: number;
  end: number;
  query: string;
};

const QUERY_PATTERN = /^[A-Za-z0-9_.:-]*$/;

const SEGMENT_SPLIT = /[-_:.]+/;

/**
 * Finds an active `$skill` or `/skill` token around a collapsed caret.
 * Uses text before the caret as the filter query and extends `end` to the end
 * of the token so mid-word completion replaces the whole token.
 */
export function findSkillTrigger(
  text: string,
  selectionStart: number | null | undefined,
  selectionEnd: number | null | undefined = selectionStart,
): SkillTrigger | null {
  if (selectionStart == null || selectionEnd == null) return null;

  if (selectionStart !== selectionEnd || selectionStart <= 0 || selectionStart > text.length) {
    return null;
  }

  let start = selectionStart - 1;

  while (start >= 0 && !/\s/.test(text[start] ?? "")) {
    start -= 1;
  }

  start += 1;

  if (selectionStart <= start) return null;

  let end = selectionStart;

  while (end < text.length && !/\s/.test(text[end] ?? "")) {
    end += 1;
  }

  const token = text.slice(start, end);

  if (token.length === 0) return null;

  const char = token[0];

  if (char !== "$" && char !== "/") return null;

  if (!QUERY_PATTERN.test(token.slice(1))) return null;

  const query = text.slice(start + 1, selectionStart);

  return { char, start, end, query };
}

function matchesSegmentInitials(needle: string, segments: string[]): boolean {
  if (needle.length < 2 || segments.length < 2) return false;

  const initials = segments.map((segment) => segment[0] ?? "").join("");

  return initials.startsWith(needle);
}

function matchRank(skill: AgentSkill, needle: string): number {
  const name = skill.name.toLowerCase();

  if (name === needle) return 0;

  if (name.startsWith(needle)) return 1;

  const segments = name.split(SEGMENT_SPLIT).filter(Boolean);

  if (segments.some((segment) => segment.startsWith(needle))) return 2;

  if (name.includes(needle)) return 3;

  if (matchesSegmentInitials(needle, segments)) return 4;

  if ((skill.description ?? "").toLowerCase().includes(needle)) return 5;

  return -1;
}

function scopeOrder(scope: string | undefined): number {
  return scope === "project" ? 0 : 1;
}

/** Matches and ranks skills for `query`, keeping project skills first on ties. */
export function matchSkills(
  skills: readonly AgentSkill[],
  query: string,
  limit = 50,
): AgentSkill[] {
  const needle = query.trim().toLowerCase();

  if (!needle) {
    return [...skills]
      .sort((a, b) => {
        const scopeDiff = scopeOrder(a.scope) - scopeOrder(b.scope);

        if (scopeDiff !== 0) return scopeDiff;

        return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
      })
      .slice(0, limit);
  }

  const ranked: { skill: AgentSkill; rank: number }[] = [];

  for (const skill of skills) {
    const rank = matchRank(skill, needle);

    if (rank >= 0) ranked.push({ skill, rank });
  }

  ranked.sort((a, b) => {
    if (a.rank !== b.rank) return a.rank - b.rank;
    const scopeDiff = scopeOrder(a.skill.scope) - scopeOrder(b.skill.scope);

    if (scopeDiff !== 0) return scopeDiff;

    if (a.skill.name.length !== b.skill.name.length) {
      return a.skill.name.length - b.skill.name.length;
    }

    return a.skill.name.toLowerCase().localeCompare(b.skill.name.toLowerCase());
  });

  return ranked.slice(0, limit).map((entry) => entry.skill);
}

/** Replaces the active trigger token with `${insertChar}${skillName} ` and returns the next caret offset. */
export function applySkillSelection(
  text: string,
  trigger: SkillTrigger,
  skillName: string,
  insertChar: SkillTriggerChar = trigger.char,
) {
  const before = text.slice(0, trigger.start);
  const after = text.slice(trigger.end);
  const token = `${insertChar}${skillName}`;

  if (after.startsWith(" ")) {
    return {
      value: `${before}${token}${after}`,
      caret: before.length + token.length + 1,
    };
  }

  return {
    value: `${before}${token} ${after}`,
    caret: before.length + token.length + 1,
  };
}

export type SkillInvocation = { start: number; end: number; skill: AgentSkill };

/**
 * The complete skill invocations in `text`: whitespace-bounded tokens, as the
 * picker reads them, that are the active provider's sigil and the exact name
 * of a skill in its catalog. Partial or unknown names and paths stay prose.
 */
export function findSkillInvocations(
  text: string,
  sigil: SkillTriggerChar,
  skills: readonly AgentSkill[],
): SkillInvocation[] {
  if (!skills.length) return [];
  const byName = new Map(skills.map((skill) => [skill.name, skill]));
  const found: SkillInvocation[] = [];

  for (const match of text.matchAll(/\S+/g)) {
    const token = match[0];
    const skill = token[0] === sigil ? byName.get(token.slice(1)) : undefined;

    if (skill && QUERY_PATTERN.test(token.slice(1)))
      found.push({ start: match.index, end: match.index + token.length, skill });
  }

  return found;
}

/** Whether `text` has a token that could name a skill, so the catalog is worth loading. */
export const mayInvokeSkill = (text: string, sigil: SkillTriggerChar) =>
  new RegExp(`(^|\\s)\\${sigil}[A-Za-z0-9_.:-]+`).test(text);
