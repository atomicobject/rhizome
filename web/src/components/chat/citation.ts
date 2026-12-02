// Citations: quotes and picked elements a person attaches to a chat draft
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
  isStringArray,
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

/** What one message may carry. The server enforces its own limits as well. */
export const CITATION_LIMITS = {
  perMessage: 20,
  text: 8_000,
  label: 160,
  note: 2_000,
  /** Any other string, such as a route or a heading. */
  field: 1_000,
  inspectionBytes: 16_384,
  messageBytes: 131_072,
} as const;

/**
 * Adds captured items to the chat draft the person is working in, opening
 * Chat when needed. Dispatch from the app's own window; a frame forwards its
 * capture to the host, which calls this.
 */
export function attachToChat(candidates: CitationCandidate[]) {
  window.dispatchEvent(new CustomEvent(ATTACH_CITATIONS_EVENT, { detail: candidates }));
}

export const byteLength = (value: ChatCitation | ElementInspection) =>
  new TextEncoder().encode(JSON.stringify(value)).length;

/** An app path a citation may reopen: same origin, never a scheme or another host. */
export const isAppRoute = (route: string) => /^\/(?![/\\])/.test(route);

const clip = (value: string, limit: number) =>
  value.length > limit ? `${value.slice(0, limit - 1)}…` : value;

function optionalText(value: JsonValue | undefined, limit: number = CITATION_LIMITS.field) {
  return isString(value) && value.trim() ? clip(value, limit) : undefined;
}

const SOURCE_FIELDS = ["path", "viewId", "sessionId", "messageId", "role", "state"] as const;

function parseSource(value: JsonValue | undefined): CitationSource | null {
  if (!isJsonObject(value) || !isString(value.kind) || !value.kind.trim() || !isString(value.title))
    return null;

  const source: CitationSource = {
    kind: clip(value.kind, CITATION_LIMITS.label),
    title: clip(value.title, CITATION_LIMITS.field),
  };

  const route = optionalText(value.route);

  if (route && isAppRoute(route)) source.route = route;

  for (const key of SOURCE_FIELDS) {
    const text = optionalText(value[key]);

    if (text) source[key] = text;
  }

  return source;
}

const isCoverage = (
  value: JsonValue | undefined,
): value is NonNullable<ElementInspection["coverage"]> =>
  value === "complete" || value === "partial" || value === "unknown";

function parseRelated(value: JsonValue | undefined): ElementInspection["related"] {
  if (!Array.isArray(value)) return undefined;

  const related = value.flatMap((item): Array<{ role: string; ref: NodeRef }> =>
    isJsonObject(item) && isString(item.role) && isNodeRef(item.ref)
      ? [{ role: item.role, ref: item.ref }]
      : [],
  );

  return related.length ? related : undefined;
}

function parseLookups(value: JsonValue | undefined): ElementInspection["lookups"] {
  if (!Array.isArray(value)) return undefined;

  const lookups = value.flatMap((item) =>
    isJsonObject(item) && isString(item.tool) && isJsonObject(item.arguments)
      ? [{ tool: item.tool, arguments: item.arguments }]
      : [],
  );

  return lookups.length ? lookups : undefined;
}

/**
 * The renderer's data, checked and bounded. Too large a payload keeps its
 * record references and names what it left out.
 */
function parseInspection(value: JsonValue | undefined): ElementInspection | undefined {
  if (!isJsonObject(value)) return undefined;

  const inspection: ElementInspection = {};
  const field = optionalText(value.field);
  const related = parseRelated(value.related);
  const lookups = parseLookups(value.lookups);
  const provenance = optionalText(value.provenance);

  if (value.subject === "record" || value.subject === "field" || value.subject === "diagnostic")
    inspection.subject = value.subject;

  if (isNodeRef(value.primary)) inspection.primary = value.primary;

  if (field) inspection.field = field;

  if (related) inspection.related = related;

  if (isJsonObject(value.values)) inspection.values = value.values;

  if (lookups) inspection.lookups = lookups;

  if (isCoverage(value.coverage)) inspection.coverage = value.coverage;

  if (provenance) inspection.provenance = provenance;

  if (isStringArray(value.omitted)) inspection.omitted = value.omitted.slice(0, 20);

  if (byteLength(inspection) > CITATION_LIMITS.inspectionBytes) {
    const dropped = (["values", "related", "lookups"] as const).filter((key) => inspection[key]);

    for (const key of dropped) delete inspection[key];
    inspection.omitted = [
      ...(inspection.omitted ?? []),
      ...dropped.map((key) => `${key} (over ${CITATION_LIMITS.inspectionBytes} bytes)`),
    ];
  }

  return Object.keys(inspection).length ? inspection : undefined;
}

/** One capture from outside chat, checked and bounded; null when it is not one. */
function parseCitationCandidate(value: JsonValue): CitationCandidate | null {
  if (!isJsonObject(value) || (value.kind !== "quote" && value.kind !== "element")) return null;

  if (!isString(value.text) || !value.text.trim() || !isOptionalString(value.label)) return null;

  const source = parseSource(value.source);

  if (!source) return null;

  const text = clip(value.text, CITATION_LIMITS.text);

  const label = clip(
    (value.label ?? "").trim() || text.trim().split("\n")[0] || "",
    CITATION_LIMITS.label,
  );

  const candidate: CitationCandidate = { kind: value.kind, label, text, source };
  const heading = optionalText(value.heading);
  const prefix = optionalText(value.prefix);
  const suffix = optionalText(value.suffix);
  const note = optionalText(value.note, CITATION_LIMITS.note);
  // A quote is only what the person read; data behind it comes with a picked element.
  const inspection = value.kind === "element" ? parseInspection(value.inspection) : undefined;

  if (heading) candidate.heading = heading;

  if (prefix) candidate.prefix = prefix;

  if (suffix) candidate.suffix = suffix;

  if (note) candidate.note = note;

  if (inspection) candidate.inspection = inspection;

  return candidate;
}

/**
 * The captures an `attachToChat` event carries, read as the JSON they would be
 * sent as: unset fields drop out, and an item that is not a capture is skipped.
 */
export function citationsFromEvent(event: Event): CitationCandidate[] {
  if (!(event instanceof CustomEvent)) return [];
  let wire: string | undefined;

  try {
    wire = JSON.stringify(event.detail);
  } catch {
    return [];
  }

  const detail = decodeJson(wire, isJsonValue);

  return Array.isArray(detail) ? detail.flatMap((item) => parseCitationCandidate(item) ?? []) : [];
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
