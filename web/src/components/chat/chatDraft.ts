// One chat destination's unsent message: its text, the citations attached to
// it, and the references the person inserted to them. Pure; the pane's store
// (chatSession.ts) holds one per destination.
import type { AgentViewContext } from "../../api/types";
import {
  byteLength,
  type ChatCitation,
  CITATION_LIMITS,
  type CitationCandidate,
  citationReference,
  fileCitation,
  runeLength,
  utf8Bytes,
} from "./citation";

/** A reference the person inserted for a citation; typed text that looks the same is prose. */
export type ChatMention = { citationId: string; start: number; end: number };

/**
 * A reference an edit deleted. `at` is where the edit left the text and
 * follows later edits; the reference began `offset` from it. An edit that
 * puts the reference back there, such as undo, links it again.
 */
type RemovedMention = { citation: ChatCitation; at: number; offset: number };

/** What a send took from the draft, held until the server acknowledges it. */
export type ChatSubmission = {
  text: string;
  citations: ChatCitation[];
  mentions: ChatMention[];
  /** Stays the same when the same content is sent again after a failure. */
  clientSubmissionId: string;
  context?: AgentViewContext;
  /** A previous attempt lost its reply. An empty ID means chat creation. */
  unconfirmedSessionID?: string;
};

type DraftDelivery = { status: "sending" | "unconfirmed"; submission: ChatSubmission };

export type SendOutcome = "delivered" | "retired" | "failed" | { unconfirmedSessionID: string };

export type ChatDraft = {
  text: string;
  citations: ChatCitation[];
  mentions: ChatMention[];
  /** File insertion points follow edits until their uploads finish. */
  uploads: { id: string; at: number }[];
  removedMentions: RemovedMention[];
  /** The next citation's number. Removing one never renumbers the others. */
  next: number;
  /** The submitted message stays separate from the next draft until settled. */
  delivery?: DraftDelivery;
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
  uploads: [],
  removedMentions: [],
  next: 1,
  notice: "",
};

/** Nothing to send: no words and no attachments. */
export const isDraftEmpty = (draft: ChatDraft) =>
  !draft.text.trim() && !draft.citations.length && !draft.uploads.length;

export const hasUnconfirmedSend = (draft: ChatDraft) => draft.delivery?.status === "unconfirmed";

/** Holds nothing worth keeping, so the store can forget it. */
export const isDraftBlank = (draft: ChatDraft) =>
  !draft.text &&
  !draft.citations.length &&
  !draft.uploads.length &&
  !draft.removedMentions.length &&
  !draft.delivery &&
  !draft.notice &&
  !draft.sendError;

const fingerprint = (text: string, citations: ChatCitation[]) => JSON.stringify([text, citations]);

/**
 * The draft after its text changed. Each mention moves with the text around
 * it, and one the edit touched becomes ordinary prose; a file goes with its
 * last mention, since its chip is all that shows it. An edit that restores a
 * deleted mention where it was, as undo does, brings it and its file back,
 * and so does one that pastes or drops a file's reference elsewhere.
 * `caret` is where the edit left the caret, which places an edit beside
 * repeated characters.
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
  const insertedEnd = text.length - suffix;
  const delta = text.length - old.length;
  const moved = (at: number) => (at >= changedEnd ? at + delta : Math.min(at, prefix));
  const citationByID = new Map(draft.citations.map((citation) => [citation.id, citation]));
  const uploads = draft.uploads.map(({ id, at }) => ({ id, at: moved(at) }));
  const mentions: ChatMention[] = [];
  const removed: RemovedMention[] = [];

  for (const mention of draft.mentions) {
    const citation = citationByID.get(mention.citationId);

    if (mention.end <= prefix) mentions.push(mention);
    else if (mention.start >= changedEnd)
      mentions.push({ ...mention, start: mention.start + delta, end: mention.end + delta });
    else if (citation) removed.push({ citation, at: prefix, offset: mention.start - prefix });
  }

  const citations = [...draft.citations];

  for (const entry of draft.removedMentions) {
    const tag = citationReference(entry.citation);
    const start = entry.at + entry.offset;
    const end = start + tag.length;

    const restores =
      prefix <= entry.at &&
      start >= 0 &&
      end <= insertedEnd &&
      text.slice(start, end) === tag &&
      mentions.every((mention) => mention.end <= start || mention.start >= end);

    if (!restores) {
      removed.push({ ...entry, at: moved(entry.at) });
      continue;
    }

    mentions.push({ citationId: entry.citation.id, start, end });

    if (!citations.some((citation) => citation.id === entry.citation.id))
      citations.push(entry.citation);
  }

  const files = new Map(
    [...removed.map(({ citation }) => citation), ...citations].flatMap((citation) =>
      citation.kind === "file" ? [[citation.id, citation]] : [],
    ),
  );

  for (const file of files.values()) {
    const tag = citationReference(file);
    // The edit can share the tag's ends with the text it replaced.
    let start = text.indexOf(tag, Math.max(0, prefix - tag.length + 1));

    for (; start >= 0 && start < insertedEnd; start = text.indexOf(tag, start + 1)) {
      const end = start + tag.length;

      if (mentions.some((mention) => mention.start < end && mention.end > start)) continue;
      mentions.push({ citationId: file.id, start, end });

      if (!citations.some(({ id }) => id === file.id)) citations.push(file);
    }
  }

  const mentioned = new Set(mentions.map((mention) => mention.citationId));

  const orphans = new Set(
    removed.flatMap(({ citation }) =>
      citation.kind === "file" && !mentioned.has(citation.id) ? [citation.id] : [],
    ),
  );

  return {
    ...draft,
    text,
    citations: citations
      .filter((citation) => !orphans.has(citation.id))
      .sort((left, right) => left.number - right.number),
    mentions: mentions.sort((left, right) => left.start - right.start),
    uploads,
    removedMentions: removed,
    notice: "",
  };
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
  const pending = draft.delivery?.submission.citations ?? [];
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
  let { text, uploads } = draft;
  let mentions = draft.mentions.filter((mention) => mention.citationId !== id);

  const cuts = draft.mentions
    .filter((mention) => mention.citationId === id)
    .sort((left, right) => right.start - left.start);

  for (const cut of cuts) {
    const length = cut.end - cut.start;

    text = text.slice(0, cut.start) + text.slice(cut.end);
    uploads = uploads.map(({ id, at }) => ({
      id,
      at: at >= cut.end ? at - length : Math.min(at, cut.start),
    }));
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
    uploads,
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

  const reason = citationBudget([...(draft.delivery?.submission.citations ?? []), ...citations]);

  return reason ? { ...draft, notice: reason } : { ...draft, citations, notice: "" };
}

/** Links the reference at `start` to its citation; unchanged unless that text is there. */
export function withMention(draft: ChatDraft, id: string, start: number): ChatDraft {
  const citation = draft.citations.find((item) => item.id === id);

  if (!citation) return draft;
  const tag = citationReference(citation);
  const end = start + tag.length;

  if (draft.text.slice(start, end) !== tag) return draft;

  return {
    ...draft,
    mentions: [
      ...draft.mentions.filter((mention) => mention.end <= start || mention.start >= end),
      { citationId: id, start, end },
    ].sort((left, right) => left.start - right.start),
  };
}

export function beginUpload(draft: ChatDraft, id: string, at: number): ChatDraft {
  return {
    ...draft,
    uploads: [...draft.uploads, { id, at }],
    notice: draft.uploads.length ? draft.notice : "",
  };
}

export function finishUpload(
  draft: ChatDraft,
  id: string,
  result: { name: string; path: string } | { error: string },
  capturedAt: string,
): ChatDraft {
  const upload = draft.uploads.find((item) => item.id === id);

  if (!upload) return draft;
  const remaining = { ...draft, uploads: draft.uploads.filter((item) => item !== upload) };
  const candidate = "error" in result ? undefined : fileCitation(result.name, result.path);

  if (!candidate) {
    const error =
      "error" in result ? result.error : "The upload returned an invalid file name or path.";

    return { ...remaining, notice: [draft.notice, error].filter(Boolean).join(" ") };
  }

  const attached = withCitations(remaining, [candidate], () => id, capturedAt, draft.notice);
  const citation = attached.citations[draft.citations.length];

  if (!citation) return attached;
  const tag = citationReference(citation);
  const { at } = upload;
  const text = draft.text.slice(0, at) + tag + draft.text.slice(at);
  const linked = withMention(withText(attached, text, at + tag.length), id, at);

  return { ...linked, notice: attached.notice };
}

export const canSubmitDraft = (draft: ChatDraft) =>
  !draft.uploads.length &&
  draft.delivery?.status !== "sending" &&
  (hasUnconfirmedSend(draft) || !isDraftEmpty(draft));

export function prepareSubmission(
  draft: ChatDraft,
  mintID: () => string,
  context?: AgentViewContext,
): ChatSubmission | null {
  if (!canSubmitDraft(draft)) return null;

  // A new attempt object keeps an earlier completion from settling this retry.
  if (draft.delivery) return { ...draft.delivery.submission };

  const print = fingerprint(draft.text, draft.citations);

  return {
    text: draft.text,
    citations: draft.citations,
    mentions: draft.mentions,
    clientSubmissionId: draft.retry?.fingerprint === print ? draft.retry.id : mintID(),
    context,
  };
}

export function takeSubmission(draft: ChatDraft, submission: ChatSubmission): ChatDraft {
  const delivery: DraftDelivery = { status: "sending", submission };

  return hasUnconfirmedSend(draft)
    ? { ...draft, delivery, sendError: undefined }
    : { ...EMPTY_DRAFT, next: draft.next, delivery };
}

export function settleDraft(
  draft: ChatDraft,
  sent: ChatSubmission,
  outcome: SendOutcome,
): ChatDraft {
  if (draft.delivery?.status !== "sending" || draft.delivery.submission !== sent) return draft;

  if (outcome === "delivered" || outcome === "retired")
    // Undo can still bring back a deleted citation under its own number.
    return {
      ...draft,
      delivery: undefined,
      next: draft.citations.length || draft.removedMentions.length ? draft.next : 1,
    };

  if (outcome !== "failed")
    return {
      ...draft,
      delivery: { status: "unconfirmed", submission: { ...sent, ...outcome } },
    };

  if (!draft.text && !draft.citations.length && !draft.uploads.length)
    return {
      ...draft,
      text: sent.text,
      citations: sent.citations,
      mentions: sent.mentions,
      delivery: undefined,
      retry: { id: sent.clientSubmissionId, fingerprint: fingerprint(sent.text, sent.citations) },
    };

  const shift = sent.text.length + (sent.text && draft.text ? 2 : 0);

  return {
    ...draft,
    text: sent.text && draft.text ? `${sent.text}\n\n${draft.text}` : sent.text || draft.text,
    citations: [...sent.citations, ...draft.citations],
    uploads: draft.uploads.map(({ id, at }) => ({ id, at: at + shift })),
    removedMentions: draft.removedMentions.map((entry) => ({ ...entry, at: entry.at + shift })),
    mentions: [
      ...sent.mentions,
      ...draft.mentions.map((mention) => ({
        ...mention,
        start: mention.start + shift,
        end: mention.end + shift,
      })),
    ],
    delivery: undefined,
  };
}
