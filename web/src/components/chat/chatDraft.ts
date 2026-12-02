// One chat destination's unsent message: its text, the citations attached to
// it, and the references the person inserted to them. Pure; the pane's store
// (chatSession.ts) holds one per destination.
import {
  byteLength,
  type ChatCitation,
  CITATION_LIMITS,
  type CitationCandidate,
  citationTag,
  runeLength,
  utf8Bytes,
} from "./citation";

/** A `[n]` the person inserted for a citation; typed text that looks the same is prose. */
export type ChatMention = { citationId: string; start: number; end: number };

/** What a send took from the draft, held until the server acknowledges it. */
export type ChatSubmission = {
  text: string;
  citations: ChatCitation[];
  mentions: ChatMention[];
  /** Stays the same when the same content is sent again after a failure. */
  clientSubmissionId: string;
};

export type ChatDraft = {
  text: string;
  citations: ChatCitation[];
  mentions: ChatMention[];
  /** The next citation's number. Removing one never renumbers the others. */
  next: number;
  /** A send waiting for its reply; it returns to the draft if the send fails. */
  inflight?: ChatSubmission;
  /** A submission's reserved id, reused for the same snapshot. */
  retry?: { id: string; fingerprint: string };
  /** Why the last attachment did not all fit. */
  notice: string;
  /** Why the last send failed, shared by the two chat composers. */
  sendError?: string;
};

export const EMPTY_DRAFT: ChatDraft = {
  text: "",
  citations: [],
  mentions: [],
  next: 1,
  notice: "",
};

/** Nothing to send: no words and no attachments. */
export const isDraftEmpty = (draft: ChatDraft) =>
  !draft.text.trim() && draft.citations.length === 0;

/** Holds nothing worth keeping, so the store can forget it. */
export const isDraftBlank = (draft: ChatDraft) =>
  !draft.text && !draft.citations.length && !draft.inflight && !draft.notice && !draft.sendError;

const fingerprint = (text: string, citations: ChatCitation[]) => JSON.stringify([text, citations]);

/**
 * The draft after its text changed. Each mention moves with the text around
 * it, and one the edit touched becomes ordinary prose. `caret` is where the
 * edit left the caret, which places an edit beside repeated characters.
 */
export function withText(draft: ChatDraft, text: string, caret?: number): ChatDraft {
  const old = draft.text;
  const shorter = Math.min(old.length, text.length);
  const suffixRoom = caret === undefined ? shorter : Math.min(shorter, text.length - caret);
  let suffix = 0;

  while (suffix < suffixRoom && old[old.length - 1 - suffix] === text[text.length - 1 - suffix])
    suffix++;

  let prefix = 0;

  while (prefix < shorter - suffix && old[prefix] === text[prefix]) prefix++;

  const changedEnd = old.length - suffix;
  const delta = text.length - old.length;
  const numbers = new Map(draft.citations.map((citation) => [citation.id, citation.number]));

  const mentions = draft.mentions
    .flatMap((mention) =>
      mention.end <= prefix
        ? [mention]
        : mention.start >= changedEnd
          ? [{ ...mention, start: mention.start + delta, end: mention.end + delta }]
          : [],
    )
    .filter(
      (mention) =>
        text.slice(mention.start, mention.end) ===
        citationTag({ number: numbers.get(mention.citationId) ?? 0 }),
    );

  return { ...draft, text, mentions, notice: "" };
}

/**
 * Numbers and keeps the items that fit. Repeats are kept: picking A, B, then
 * A again makes three citations.
 */
export function withCitations(
  draft: ChatDraft,
  candidates: CitationCandidate[],
  mintID: () => string,
  capturedAt: string,
  captureNotice = "",
): ChatDraft {
  const citations = [...draft.citations];
  const pending = draft.inflight?.citations ?? [];
  let next = draft.next;
  let refused = 0;
  const reasons = new Set<string>();

  for (const candidate of candidates) {
    const citation: ChatCitation = { ...candidate, id: mintID(), number: next, capturedAt };

    const reason =
      utf8Bytes(citation.text) > CITATION_LIMITS.text
        ? "Select a shorter passage. A citation can hold up to 16 KiB of text."
        : next > CITATION_LIMITS.number
          ? "Send this draft before adding more citations."
          : citationBudget([...pending, ...citations, citation]);

    if (reason) {
      refused++;
      reasons.add(reason);
      continue;
    }

    citations.push(citation);
    next++;
  }

  const notice = [
    captureNotice,
    refused ? `${refused === 1 ? "One item didn't" : `${refused} items didn't`} fit.` : "",
    ...reasons,
  ]
    .filter(Boolean)
    .join(" ");

  return { ...draft, citations, next, notice };
}

function citationBudget(citations: ChatCitation[]): string | undefined {
  if (citations.length > CITATION_LIMITS.perMessage)
    return `A message holds up to ${CITATION_LIMITS.perMessage} citations.`;

  if (
    citations.reduce((total, citation) => total + utf8Bytes(citation.text), 0) >
    CITATION_LIMITS.messageText
  )
    return "A message holds up to 64 KiB of cited text. Select less text or send it in another message.";

  if (byteLength(citations) > CITATION_LIMITS.messageBytes)
    return "These citations exceed the message size limit. Remove a citation or shorten its note.";

  return undefined;
}

/** Removes a citation and every reference the person inserted to it. */
export function withoutCitation(draft: ChatDraft, id: string): ChatDraft {
  let { text } = draft;
  let mentions = draft.mentions.filter((mention) => mention.citationId !== id);

  const cuts = draft.mentions
    .filter((mention) => mention.citationId === id)
    .sort((left, right) => right.start - left.start);

  for (const cut of cuts) {
    const length = cut.end - cut.start;

    text = text.slice(0, cut.start) + text.slice(cut.end);
    mentions = mentions.map((mention) =>
      mention.start >= cut.end
        ? { ...mention, start: mention.start - length, end: mention.end - length }
        : mention,
    );
  }

  return {
    ...draft,
    text,
    mentions,
    citations: draft.citations.filter((citation) => citation.id !== id),
    notice: "",
  };
}

export function withNote(draft: ChatDraft, id: string, note: string): ChatDraft {
  if (runeLength(note) > CITATION_LIMITS.note)
    return {
      ...draft,
      notice: `A citation note can hold up to ${CITATION_LIMITS.note} characters.`,
    };

  const citations = draft.citations.map((citation) => {
    if (citation.id !== id) return citation;
    const { note: _previous, ...rest } = citation;

    return note.trim() ? { ...rest, note } : rest;
  });

  const reason = citationBudget([...(draft.inflight?.citations ?? []), ...citations]);

  return reason ? { ...draft, notice: reason } : { ...draft, citations, notice: "" };
}

/** Links the `[n]` at `start` to its citation; unchanged unless that text is there. */
export function withMention(draft: ChatDraft, id: string, start: number): ChatDraft {
  const citation = draft.citations.find((item) => item.id === id);

  if (!citation) return draft;
  const end = start + citationTag(citation).length;

  if (draft.text.slice(start, end) !== citationTag(citation)) return draft;

  return {
    ...draft,
    mentions: [
      ...draft.mentions.filter((mention) => mention.end <= start || mention.start >= end),
      { citationId: id, start, end },
    ].sort((left, right) => left.start - right.start),
  };
}

/**
 * The draft as one send, named so a retry of the same content is recognized.
 * Null when there is nothing to send or a send of it is waiting.
 */
export function prepareSubmission(draft: ChatDraft, mintID: () => string): ChatSubmission | null {
  if (draft.inflight || isDraftEmpty(draft)) return null;

  const print = fingerprint(draft.text, draft.citations);

  return {
    text: draft.text,
    citations: draft.citations,
    mentions: draft.mentions,
    clientSubmissionId: draft.retry?.fingerprint === print ? draft.retry.id : mintID(),
  };
}

export function reserveSubmission(draft: ChatDraft, submission: ChatSubmission): ChatDraft {
  const print = fingerprint(submission.text, submission.citations);

  return fingerprint(draft.text, draft.citations) === print
    ? { ...draft, retry: { id: submission.clientSubmissionId, fingerprint: print } }
    : draft;
}

/**
 * Empties the draft as its message goes, holding the message until the send
 * settles. A draft the person changed since sending stays as they left it.
 */
export function takeSubmission(draft: ChatDraft, submission: ChatSubmission): ChatDraft {
  if (
    draft.inflight ||
    fingerprint(draft.text, draft.citations) !== fingerprint(submission.text, submission.citations)
  )
    return draft;

  return { ...EMPTY_DRAFT, next: draft.next, inflight: submission };
}

/**
 * Ends a send. A delivered one is forgotten; numbering restarts once the
 * draft holds no citations. A failed one returns ahead of anything typed
 * since, and keeps its id for a retry when nothing was.
 */
export function settleDraft(draft: ChatDraft, submissionID: string, delivered: boolean): ChatDraft {
  const sent = draft.inflight;

  if (sent?.clientSubmissionId !== submissionID) return draft;

  if (delivered)
    return { ...draft, inflight: undefined, next: draft.citations.length ? draft.next : 1 };

  if (!draft.text && !draft.citations.length)
    return {
      ...draft,
      text: sent.text,
      citations: sent.citations,
      mentions: sent.mentions,
      inflight: undefined,
      retry: { id: sent.clientSubmissionId, fingerprint: fingerprint(sent.text, sent.citations) },
    };

  const shift = sent.text.length + 2;

  return {
    ...draft,
    text: `${sent.text}\n\n${draft.text}`,
    citations: [...sent.citations, ...draft.citations],
    mentions: [
      ...sent.mentions,
      ...draft.mentions.map((mention) => ({
        ...mention,
        start: mention.start + shift,
        end: mention.end + shift,
      })),
    ],
    inflight: undefined,
  };
}
