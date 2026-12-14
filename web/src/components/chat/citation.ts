// Citations: quotes, picked elements and files a person attaches to a chat draft
// (docs/design/chat-citations.md). Capture code calls `attachToChat`; the chat
// receiver checks each item, numbers it, and shows it in the composer. Nothing
// is sent until the person sends the message.
import {
  decodeJson,
  isJsonObject,
  isJsonValue,
  isNodeRef,
  isOptionalString,
  isString,
  type JsonValue,
} from "../../api/parse";
import type {
  AgentMessage,
  ChatCitation,
  CitationSource,
  ElementInspection,
  NodeRef,
} from "../../api/types";

export type { ChatCitation, CitationSource, ElementInspection } from "../../api/types";

/** A capture before the draft gives it an id, a number, and a time. */
export type CitationCandidate = Omit<ChatCitation, "id" | "number" | "capturedAt">;

/** The window event that carries `CitationCandidate[]` in its `detail`. */
export const ATTACH_CITATIONS_EVENT = "rhizome:attach-citations";

/** Wire limits from pkg/app/agentchat/citations.go. */
export const CITATION_LIMITS = {
  perMessage: 20,
  number: 999,
  text: 16 * 1024,
  messageText: 64 * 1024,
  messageBytes: 256 * 1024,
  label: 200,
  context: 300,
  note: 2_000,
  route: 2_048,
  path: 1_024,
  listEntries: 50,
  lookups: 10,
  valueKeys: 100,
  /** Browser budget for data behind an inspected element. */
  inspectionBytes: 16 * 1024,
} as const;

/** Adds captures to the draft on screen, opening Chat when needed. */
export function attachToChat(candidates: CitationCandidate[]) {
  window.dispatchEvent(new CustomEvent(ATTACH_CITATIONS_EVENT, { detail: candidates }));
}

const encoder = new TextEncoder();

export const utf8Bytes = (value: string) => encoder.encode(value).length;

export const runeLength = (value: string) => Array.from(value).length;

// Go's json.Marshal also escapes HTML and the two Unicode line separators.
export const byteLength = (value: ChatCitation[] | ElementInspection) =>
  utf8Bytes(JSON.stringify(value).replace(/[<>&\u2028\u2029]/g, "\\u0000"));

/** An app path a citation may reopen. */
export const isAppRoute = (route: string) => /^\/(?![/\\])/.test(route) && !/[\t\r\n]/.test(route);

const hasText = (value: string) => /[^\p{White_Space}]/u.test(value);

type Notices = Set<string>;

function displayText(value: JsonValue | undefined, limit: number, field: string, notices: Notices) {
  if (!isString(value) || !hasText(value)) return undefined;
  const runes = Array.from(value);

  if (runes.length <= limit) return value;
  notices.add(`A citation's ${field} was shortened to ${limit} characters.`);

  return `${runes.slice(0, limit - 1).join("")}…`;
}

export function isNotePath(value: string) {
  const path = value.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "").replaceAll("\\", "/");

  if (path.startsWith("/") || utf8Bytes(value) > CITATION_LIMITS.path) return false;
  const parts: string[] = [];

  for (const part of path.split("/")) {
    if (!part || part === ".") continue;

    if (part === "..") {
      if (!parts.length) return false;
      parts.pop();
    } else {
      parts.push(part);
    }
  }

  return parts.length > 0 && encoder.encode(parts[0]!)[1] !== 58;
}

const SOURCE_IDENTIFIERS = [
  ["viewId", 1024],
  ["sessionId", 128],
  ["messageId", 128],
  ["role", 32],
] as const;

function parseSource(value: JsonValue | undefined, notices: Notices): CitationSource | undefined {
  if (
    !isJsonObject(value) ||
    !isString(value.kind) ||
    !/^[A-Za-z][A-Za-z0-9_-]{0,63}$/.test(value.kind)
  )
    return undefined;
  const title = displayText(value.title, CITATION_LIMITS.label, "source title", notices);

  if (!title) return undefined;
  const source: CitationSource = { kind: value.kind, title };

  if (isString(value.route) && value.route) {
    if (isAppRoute(value.route) && utf8Bytes(value.route) <= CITATION_LIMITS.route)
      source.route = value.route;
    else notices.add("A citation's source link was omitted because it was invalid or too long.");
  }

  if (isString(value.path) && value.path) {
    if (isNotePath(value.path)) source.path = value.path;
    else notices.add("A citation's note path was omitted because it was invalid or too long.");
  }

  for (const [field, limit] of SOURCE_IDENTIFIERS) {
    const text = value[field];

    if (!isString(text) || text === "") continue;

    if (utf8Bytes(text) <= limit) source[field] = text;
    else notices.add(`A citation's source ${field} was omitted because it was too long.`);
  }

  const state = displayText(value.state, CITATION_LIMITS.note, "source state", notices);

  if (state) source.state = state;

  return source;
}

const isCoverage = (
  value: JsonValue | undefined,
): value is NonNullable<ElementInspection["coverage"]> =>
  value === "complete" || value === "partial" || value === "unknown";

function parseNodeRef(value: JsonValue | undefined): NodeRef | undefined {
  if (!isNodeRef(value) || !isNotePath(value.notePath)) return undefined;

  const {
    notePath,
    kind,
    fragment,
    nodeId,
    typeName,
    startByte,
    endByte,
    parentId,
    structuralFingerprint,
  } = value;

  if (
    utf8Bytes(kind) > 64 ||
    utf8Bytes(fragment ?? "") > 1024 ||
    utf8Bytes(nodeId ?? "") > 1024 ||
    utf8Bytes(typeName ?? "") > 256 ||
    (startByte !== undefined && !Number.isSafeInteger(startByte)) ||
    (endByte !== undefined && !Number.isSafeInteger(endByte))
  )
    return undefined;

  return {
    notePath,
    kind,
    fragment,
    nodeId,
    typeName,
    startByte,
    endByte,
    parentId,
    structuralFingerprint,
  };
}

function parseRelated(
  value: JsonValue | undefined,
  dropped: Notices,
): ElementInspection["related"] {
  if (value === undefined) return undefined;

  const related = (Array.isArray(value) ? value : [])
    .flatMap((item) => {
      if (
        !isJsonObject(item) ||
        !isString(item.role) ||
        !hasText(item.role) ||
        utf8Bytes(item.role) > 64
      )
        return [];
      const ref = parseNodeRef(item.ref);

      return ref ? [{ role: item.role, ref }] : [];
    })
    .slice(0, CITATION_LIMITS.listEntries);

  if (!Array.isArray(value) || related.length !== value.length)
    dropped.add("Invalid or extra related records");

  return related.length ? related : undefined;
}

function parseLookups(
  value: JsonValue | undefined,
  dropped: Notices,
): ElementInspection["lookups"] {
  if (value === undefined) return undefined;

  const lookups = (Array.isArray(value) ? value : [])
    .flatMap((item) =>
      isJsonObject(item) && item.tool === "ontology_query" && isJsonObject(item.arguments)
        ? [{ tool: item.tool, arguments: item.arguments }]
        : [],
    )
    .slice(0, CITATION_LIMITS.lookups);

  if (!Array.isArray(value) || lookups.length !== value.length)
    dropped.add("Invalid or extra lookups");

  return lookups.length ? lookups : undefined;
}

/** Keep valid record data within the inspection budget and explain any omissions. */
function parseInspection(
  value: JsonValue | undefined,
  notices: Notices,
): ElementInspection | undefined {
  if (value === undefined) return undefined;

  if (!isJsonObject(value)) {
    notices.add("A citation's inspection data was invalid.");

    return undefined;
  }

  const dropped: Notices = new Set();
  const primary = parseNodeRef(value.primary);

  if (value.primary !== undefined && !primary) dropped.add("Invalid primary record");

  const values = isJsonObject(value.values)
    ? Object.entries(value.values)
        .filter(([key]) => runeLength(key) <= CITATION_LIMITS.label)
        .slice(0, CITATION_LIMITS.valueKeys)
    : [];

  if (
    value.values !== undefined &&
    (!isJsonObject(value.values) || values.length !== Object.keys(value.values).length)
  )
    dropped.add("Invalid or extra captured values");

  const inspection: ElementInspection = {
    primary,
    field: displayText(value.field, CITATION_LIMITS.label, "inspection field", notices),
    provenance: displayText(
      value.provenance,
      CITATION_LIMITS.label,
      "inspection provenance",
      notices,
    ),
    related: parseRelated(value.related, dropped),
    lookups: parseLookups(value.lookups, dropped),
    values: values.length ? Object.fromEntries(values) : undefined,
    coverage: isCoverage(value.coverage) ? value.coverage : undefined,
  };

  if (value.subject === "record" || value.subject === "field" || value.subject === "diagnostic")
    inspection.subject = value.subject;

  if (value.coverage !== undefined && !inspection.coverage) dropped.add("Invalid coverage");

  const disclosed = (Array.isArray(value.omitted) ? value.omitted : [])
    .filter(
      (entry): entry is string => isString(entry) && runeLength(entry) <= CITATION_LIMITS.label,
    )
    .slice(0, CITATION_LIMITS.listEntries);

  if (
    value.omitted !== undefined &&
    (!Array.isArray(value.omitted) || disclosed.length !== value.omitted.length)
  )
    dropped.add("Invalid or extra omission details");

  for (const key of ["values", "lookups", "related", "primary"] as const) {
    if (
      byteLength({ ...inspection, omitted: Array.from(dropped) }) <= CITATION_LIMITS.inspectionBytes
    )
      break;

    if (inspection[key] === undefined) continue;
    delete inspection[key];
    dropped.add(`${key} (over ${CITATION_LIMITS.inspectionBytes} bytes)`);
  }

  const omitted = [...dropped];

  const tooMany = () =>
    omitted.length > CITATION_LIMITS.listEntries ||
    byteLength({ ...inspection, omitted }) > CITATION_LIMITS.inspectionBytes;

  for (const entry of disclosed) {
    omitted.push(entry);

    if (!tooMany()) continue;
    omitted.pop();
    notices.add("Some inspection omissions could not be listed within the citation size limits.");
    break;
  }

  if (omitted.length) {
    inspection.omitted = omitted;

    if (inspection.coverage === "complete") inspection.coverage = "partial";
  }

  if (dropped.size) notices.add("Some inspection data was omitted. See the citation for details.");

  return Object.values(inspection).some((field) => field !== undefined) ? inspection : undefined;
}

/** A file the server stored; its name is the path's last segment, at most 255 bytes like the server's. */
export function fileCitation(name: string, path: string): CitationCandidate | undefined {
  const prefix = ".rhizome/agent/attachments/";
  const [id, file, ...rest] = path.startsWith(prefix) ? path.slice(prefix.length).split("/") : [];

  if (
    rest.length ||
    !id ||
    id === "." ||
    id === ".." ||
    file !== name ||
    !hasText(name) ||
    name.trim() !== name ||
    name === "." ||
    name === ".." ||
    utf8Bytes(name) > 255 ||
    /[\\\0]/.test(path) ||
    path.trim() !== path
  )
    return undefined;

  return { kind: "file", label: name, text: "", source: { kind: "file", title: name, path } };
}

function parseCitationCandidate(value: JsonValue, notices: Notices): CitationCandidate | undefined {
  if (
    !isJsonObject(value) ||
    (value.kind !== "quote" && value.kind !== "element" && value.kind !== "file") ||
    !isString(value.text) ||
    (value.kind === "quote" && !hasText(value.text)) ||
    !isOptionalString(value.label)
  )
    return undefined;

  // A file's name is checked whole, not shortened like a page title.
  if (value.kind === "file") {
    const raw = value.source;

    if (
      value.text ||
      value.inspection !== undefined ||
      !isJsonObject(raw) ||
      raw.kind !== "file" ||
      !isString(raw.title) ||
      !isString(raw.path) ||
      value.label !== raw.title
    )
      return undefined;

    return fileCitation(raw.title, raw.path);
  }

  const source = parseSource(value.source, notices);

  if (!source) return undefined;

  const label =
    displayText(
      value.label || value.text.trim().split("\n")[0] || source.title,
      CITATION_LIMITS.label,
      "label",
      notices,
    ) ?? source.title;

  return {
    kind: value.kind,
    label,
    text: value.text,
    source,
    heading: displayText(value.heading, CITATION_LIMITS.label, "heading", notices),
    prefix: displayText(value.prefix, CITATION_LIMITS.context, "text before the quote", notices),
    suffix: displayText(value.suffix, CITATION_LIMITS.context, "text after the quote", notices),
    note: displayText(value.note, CITATION_LIMITS.note, "note", notices),
    inspection: value.kind === "element" ? parseInspection(value.inspection, notices) : undefined,
  };
}

export function citationsFromEvent(event: Event) {
  const notices: Notices = new Set();
  let detail: JsonValue | null = null;

  try {
    if (event instanceof CustomEvent)
      detail = decodeJson(JSON.stringify(event.detail), isJsonValue);
  } catch {
    // An invalid capture should be visible beside the composer.
  }

  if (!Array.isArray(detail))
    return { candidates: [], notice: "The citation capture had an invalid format." };

  const candidates = detail.flatMap((item) => {
    const candidate = parseCitationCandidate(item, notices);

    if (candidate) return [candidate];
    notices.add("A citation couldn't be attached because it has invalid text or source details.");

    return [];
  });

  return { candidates, notice: Array.from(notices).join(" ") };
}

/** The short form a person sees on a chip: its label and, when different, where it came from. */
export function citationSummary(citation: ChatCitation): string {
  const title = citation.source.title.trim();

  return title && title !== citation.label ? `${citation.label} · ${title}` : citation.label;
}

/** The accessible name, so a citation is recognizable without its color or icon. */
export const citationName = (citation: ChatCitation) =>
  `Citation ${citation.number}: ${citation.label}`;

/** How a citation is referred to in the message text. */
export const citationTag = (citation: Pick<ChatCitation, "number">) => `[${citation.number}]`;

/** Match the native textarea and its highlight layer character for character. */
export const citationReference = (citation: ChatCitation) =>
  citation.kind === "file"
    ? `📎 ${citation.label} ${citationTag(citation)}`
    : citationTag(citation);

/** The app address that reopens a citation's source, if it has one. */
export function citationRoute(citation: ChatCitation): string | undefined {
  const { route, sessionId } = citation.source;

  if (route && isAppRoute(route)) return route;

  return sessionId ? `/agent?${new URLSearchParams({ session: sessionId })}` : undefined;
}

/**
 * Marks a stored message's text root for quoting: capture reads the chat
 * source from these attributes. A message still streaming or not yet stored
 * has no identity to cite, so it gets none.
 */
export function citeTarget(message: AgentMessage) {
  return message.id > 0
    ? {
        "data-cite-message-id": String(message.id),
        "data-cite-session-id": message.sessionId,
        "data-cite-role": message.role,
      }
    : {};
}
