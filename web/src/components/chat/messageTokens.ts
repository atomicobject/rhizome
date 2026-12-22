// Finds the skills, files, and citations named in a sent message, so its
// bubble shows them as the composer did.
import { type ChatCitation, citationReference } from "./citation";

export type MessageToken =
  | { kind: "text"; text: string }
  | { kind: "skill"; name: string }
  | { kind: "file"; path: string; line?: string }
  | { kind: "citation"; citation: ChatCitation };

// A skill name leads the message or carries a `-` or `:`, so "/tmp" in a
// sentence stays prose.
const SKILL = String.raw`(?<=^|\s)[$/](?<skill>[a-z][a-z0-9_.:-]*[a-z0-9])(?=\s|$)`;

const FILE = String.raw`(?<=^|[\s(])(?<path>(?:[\w@.-]+\/)+[\w@.-]*\w\.[a-z][a-z0-9]{0,5})(?::(?<line>\d+))?(?=[\s),;:.!?]|$)`;

const TOKENS = new RegExp(`${SKILL}|${FILE}`, "g");

/** A repository path standing alone, as in inline code: `web/src/app.ts:12`. */
export function repoPath(text: string): { path: string; line?: string } | null {
  const match = /^(?<path>(?:[\w@.-]+\/)+[\w@.-]*\w\.[a-z][a-z0-9]{0,5})(?::(?<line>\d+))?$/.exec(
    text,
  );

  return match?.groups?.path ? { path: match.groups.path, line: match.groups.line } : null;
}

function wordTokens(text: string, leads: boolean): MessageToken[] {
  const tokens: MessageToken[] = [];
  let from = 0;

  for (const match of text.matchAll(TOKENS)) {
    const { skill, path, line } = match.groups ?? {};

    if (skill && !/[-:]/.test(skill) && !(leads && match.index === 0)) continue;

    if (match.index > from) tokens.push({ kind: "text", text: text.slice(from, match.index) });

    if (skill) tokens.push({ kind: "skill", name: skill });
    else if (path) tokens.push({ kind: "file", path, line });
    from = match.index + match[0].length;
  }

  if (from < text.length) tokens.push({ kind: "text", text: text.slice(from) });

  return tokens;
}

export function messageTokens(text: string, citations: ChatCitation[] = []): MessageToken[] {
  const tokens: MessageToken[] = [];
  let from = 0;

  while (from < text.length) {
    const next = citations
      .flatMap((citation) => {
        const at = text.indexOf(citationReference(citation), from);

        return at < 0 ? [] : [{ citation, at }];
      })
      .sort((left, right) => left.at - right.at)[0];

    tokens.push(...wordTokens(text.slice(from, next?.at), from === 0));

    if (!next) break;
    tokens.push({ kind: "citation", citation: next.citation });
    from = next.at + citationReference(next.citation).length;
  }

  return tokens;
}
