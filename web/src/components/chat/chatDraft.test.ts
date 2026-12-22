// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { CitationCandidate } from "./citation";
import {
  type ChatDraft,
  EMPTY_DRAFT,
  beginUpload,
  finishUpload,
  isDraftBlank,
  isDraftEmpty,
  prepareSubmission,
  settleDraft,
  takeSubmission,
  withCitations,
  withMention,
  withNote,
  withoutCitation,
  withText,
} from "./chatDraft";

const quote = (label: string): CitationCandidate => ({
  kind: "quote",
  label,
  text: `${label} text`,
  source: { kind: "note", title: "Pilot phase summary", route: "/notes/pilot" },
});

let ids = 0;

const mint = () => `c${++ids}`;

const attach = (draft: ChatDraft, ...labels: string[]) =>
  withCitations(draft, labels.map(quote), mint, "2026-12-02T12:00:00Z");

/** Inserts `[n]` for the citation labelled `label` at `at`, as Insert reference does. */
function insert(draft: ChatDraft, label: string, at: number) {
  const citation = draft.citations.find((item) => item.label === label)!;
  const tag = `[${citation.number}]`;

  const typed = withText(
    draft,
    draft.text.slice(0, at) + tag + draft.text.slice(at),
    at + tag.length,
  );

  return withMention(typed, citation.id, at);
}

const linked = (draft: ChatDraft) => draft.mentions.map((m) => draft.text.slice(m.start, m.end));

describe("file uploads", () => {
  const file = { name: "plan.pdf", path: ".rhizome/agent/attachments/id/plan.pdf" };
  const now = "2026-12-13T22:29:15Z";

  it("keeps the caret, numbering and links through edits, a failed send and removal", () => {
    const draft = insert(withText(attach(EMPTY_DRAFT, "A"), "See  and "), "A", 9);
    const pending = beginUpload(draft, "file1", 4);
    expect(prepareSubmission(pending, mint)).toBeNull();
    const edited = withText(pending, "Now " + pending.text, 4);
    const ready = finishUpload(edited, "file1", file, now);
    expect(ready.citations[1]).toEqual({
      id: "file1",
      number: 2,
      capturedAt: now,
      kind: "file",
      label: "plan.pdf",
      text: "",
      source: { kind: "file", title: "plan.pdf", path: file.path },
    });
    expect(ready.text).toBe("Now See 📎 plan.pdf [2] and [1]");
    expect(linked(ready)).toEqual(["📎 plan.pdf [2]", "[1]"]);
    const sent = prepareSubmission(ready, mint)!;
    const restored = settleDraft(takeSubmission(ready, sent), sent, "failed");
    expect(restored.citations).toEqual(ready.citations);
    expect(linked(restored)).toEqual(linked(ready));
    expect(withoutCitation(restored, "file1").text).toBe(edited.text);
  });

  it("keeps a failure visible when another upload succeeds and blocks Send until both finish", () => {
    const draft = withText(EMPTY_DRAFT, "Ingest these");
    const pending = beginUpload(beginUpload(draft, "a", 0), "b", 0);
    const failed = finishUpload(pending, "a", { error: "File too large" }, now);
    expect(failed.notice).toBe("File too large");
    expect(failed.citations).toHaveLength(0);
    expect(failed.text).toBe(draft.text);
    expect(prepareSubmission(failed, mint)).toBeNull();
    const ready = finishUpload(failed, "b", file, now);
    expect(ready.notice).toBe("File too large");
    expect(prepareSubmission(ready, mint)?.citations).toHaveLength(1);
  });
});

describe("deleting a reference's chip", () => {
  const file = { name: "plan.pdf", path: ".rhizome/agent/attachments/id/plan.pdf" };
  const now = "2026-12-13T22:29:15Z";

  const attached = () =>
    finishUpload(beginUpload(withText(EMPTY_DRAFT, "Read  now"), "f", 5), "f", file, now);

  it("removes a file with its last chip, and undo brings both back", () => {
    const draft = attached();
    expect(draft.text).toBe("Read 📎 plan.pdf [1] now");

    const deleted = withText(draft, "Read  now", 5);
    expect(deleted.citations).toEqual([]);
    expect(deleted.mentions).toEqual([]);
    expect(prepareSubmission(deleted, mint)?.citations).toEqual([]);

    const undone = withText(deleted, draft.text, 5 + "📎 plan.pdf [1]".length);
    expect(undone.citations).toEqual(draft.citations);
    expect(linked(undone)).toEqual(["📎 plan.pdf [1]"]);
    expect(undone.removedMentions).toEqual([]);
  });

  it("keeps a deleted file's number when a send settles, so undo cannot make a duplicate", () => {
    const first = withText(EMPTY_DRAFT, "Hello");
    const sent = prepareSubmission(first, mint)!;
    const going = takeSubmission(first, sent);
    const uploaded = finishUpload(beginUpload(going, "f", 0), "f", file, now);
    const settled = settleDraft(withText(uploaded, "", 0), sent, "delivered");
    const second = finishUpload(beginUpload(settled, "g", 0), "g", file, now);
    const undone = withText(second, `${uploaded.text} ${second.text}`, uploaded.text.length);
    const numbers = undone.citations.map((citation) => citation.number);

    expect(numbers).toHaveLength(2);
    expect(new Set(numbers).size).toBe(2);
  });

  it("finds the deleted chip's place after later edits, and an edit elsewhere keeps it out", () => {
    const deleted = withText(attached(), "Read  now", 5);
    const typedBefore = withText(deleted, "So: Read  now", 4);
    const typedThere = withText(typedBefore, "So: Read x now", 10);

    expect(typedThere.citations).toEqual([]);
    const undoneTyping = withText(typedThere, "So: Read  now", 9);
    const undone = withText(undoneTyping, "So: Read 📎 plan.pdf [1] now", 24);

    expect(linked(undone)).toEqual(["📎 plan.pdf [1]"]);
    expect(undone.citations.map((citation) => citation.id)).toEqual(["f"]);
  });

  it("moves a file with its chip through a cut and a paste, and through one drag", () => {
    const cut = withText(attached(), "Read  now", 5);
    const pasted = withText(cut, "Read  now📎 plan.pdf [1]", 24);

    expect(linked(pasted)).toEqual(["📎 plan.pdf [1]"]);
    expect(pasted.citations.map(({ id }) => id)).toEqual(["f"]);

    const dragged = withText(attached(), "Read  now📎 plan.pdf [1]", 24);

    expect(linked(dragged)).toEqual(["📎 plan.pdf [1]"]);
    expect(dragged.citations.map(({ id }) => id)).toEqual(["f"]);
  });

  it("moves a file's chip onto or before another that starts and ends the same", () => {
    const upload = (name: string) => ({ name, path: `.rhizome/agent/attachments/id/${name}` });
    const a = finishUpload(beginUpload(EMPTY_DRAFT, "a", 0), "a", upload("a.txt"), now);
    const [tagA, tagB] = ["📎 a.txt [1]", "📎 b.txt [2]"];

    const both = finishUpload(
      beginUpload(withText(a, `${tagA} `), "b", 13),
      "b",
      upload("b.txt"),
      now,
    );

    expect(linked(both)).toEqual([tagA, tagB]);
    const pasted = withText(withText(both, `${tagA} `, 13), `${tagB} `, tagB.length);

    expect(linked(pasted)).toEqual([tagB]);
    expect(pasted.citations.map(({ id }) => id)).toEqual(["b"]);
    const dragged = withText(both, `${tagB}${tagA} `, tagB.length);

    expect(linked(dragged)).toEqual([tagB, tagA]);
    expect(dragged.citations.map(({ id }) => id)).toEqual(["a", "b"]);
  });

  it("keeps a file while a copy of its chip remains", () => {
    const copied = withText(attached(), "Read 📎 plan.pdf [1] now📎 plan.pdf [1]", 39);
    expect(copied.mentions).toHaveLength(2);
    const first = withText(copied, "Read  now📎 plan.pdf [1]", 5);

    expect(linked(first)).toEqual(["📎 plan.pdf [1]"]);
    expect(first.citations).toHaveLength(1);
  });

  it("keeps a quote whose chip was deleted, attached above the text, and relinks it on undo", () => {
    const draft = insert(withText(attach(EMPTY_DRAFT, "A"), "See  please"), "A", 4);
    const deleted = withText(draft, "See  please", 4);

    expect(deleted.citations).toHaveLength(1);
    expect(deleted.mentions).toEqual([]);
    expect(linked(withText(deleted, draft.text, 7))).toEqual(["[1]"]);
  });

  it("keeps the draft while only an undo could bring a file back, and a send forgets it", () => {
    const deleted = withText(finishUpload(beginUpload(EMPTY_DRAFT, "f", 0), "f", file, now), "");

    expect(isDraftBlank(deleted)).toBe(false);
    expect(isDraftEmpty(deleted)).toBe(true);
    const typed = withText(attached(), "Read  now", 5);
    const sent = takeSubmission(typed, prepareSubmission(typed, mint)!);

    expect(typed.removedMentions).toHaveLength(1);
    expect(sent.removedMentions).toEqual([]);
  });
});

describe("a chat draft's citations", () => {
  it("numbers picks in order, keeps repeats, and never renumbers on removal", () => {
    let draft = attach(EMPTY_DRAFT, "A", "B", "A");

    expect(draft.citations.map((c) => [c.number, c.label])).toEqual([
      [1, "A"],
      [2, "B"],
      [3, "A"],
    ]);

    draft = withoutCitation(draft, draft.citations[1]!.id);
    draft = attach(draft, "C");
    expect(draft.citations.map((c) => c.number)).toEqual([1, 3, 4]);
  });

  it("keeps an inserted reference linked as the text around it changes", () => {
    let draft = insert(
      withText(attach(EMPTY_DRAFT, "Review date"), "See  please"),
      "Review date",
      4,
    );

    expect(draft.text).toBe("See [1] please");
    expect(linked(draft)).toEqual(["[1]"]);

    // Typing before it, right after it, and an extra bracket beside it.
    draft = withText(draft, "So, see [1] please", 4);
    draft = withText(draft, "So, see [1]] please", 12);
    draft = withText(draft, "So, see [[1]] please", 9);
    expect(linked(draft)).toEqual(["[1]"]);
    expect(draft.mentions[0]).toMatchObject({ start: 9, end: 12 });
  });

  it("makes an edited reference and a typed number ordinary prose", () => {
    let draft = insert(withText(attach(EMPTY_DRAFT, "Review date"), "See "), "Review date", 4);

    draft = withText(draft, "See [1 and [1]", 14);
    // Deleting the closing bracket unlinked the inserted one; the typed one never was.
    expect(draft.mentions).toEqual([]);
    expect(draft.citations).toHaveLength(1);
  });

  it("removes an attachment's inserted references but leaves typed text", () => {
    let draft = withText(attach(EMPTY_DRAFT, "A", "B"), "[1] then  and [1] typed");

    draft = insert(draft, "A", 9);
    draft = insert(draft, "B", 0);
    expect(draft.text).toBe("[2][1] then [1] and [1] typed");

    draft = withoutCitation(draft, draft.citations[0]!.id);
    expect(draft.text).toBe("[2][1] then  and [1] typed");
    expect(linked(draft)).toEqual(["[2]"]);
  });

  it("refuses what does not fit and says so", () => {
    const draft = attach(EMPTY_DRAFT, ...Array.from({ length: 21 }, (_, index) => `Row ${index}`));

    expect(draft.citations).toHaveLength(20);
    expect(draft.notice).toBe("One item didn't fit. A message holds up to 20 citations.");
    expect(withText(draft, "x").notice).toBe("");
  });

  it("accepts exact multibyte text through the byte limit and explains oversized selections", () => {
    const text = "😀".repeat(4_096);
    const choice = { ...quote("Selection"), text };

    const selected = withCitations(
      EMPTY_DRAFT,
      [{ ...choice, text: `${text}x` }, choice, choice, choice, choice, quote("Doesn't fit")],
      mint,
      "2026-12-02T12:00:00Z",
    );

    expect(selected.citations).toHaveLength(4);
    expect(selected.citations.every((item) => item.text === text)).toBe(true);
    expect(selected.notice).toContain("Select a shorter passage");
    expect(selected.notice).toContain("64 KiB");
  });

  it("admits larger groups and keeps edited notes within the encoded message limit", () => {
    const choices = Array.from({ length: 4 }, (_, index) => ({
      ...quote(`Text ${index + 1}`),
      text: "<".repeat(10_250),
    }));

    const draft = withCitations(EMPTY_DRAFT, choices, mint, "2026-12-02T12:00:00Z");
    const [first, second] = draft.citations;
    const fullNote = "😀".repeat(2_000);
    const edited = withNote(draft, first!.id, fullNote);
    const rejected = withNote(edited, second!.id, "<".repeat(2_000));
    const rejectedRunes = withNote(edited, first!.id, `${fullNote}x`);

    expect(draft.citations).toHaveLength(4);
    expect(edited.citations[0]?.note === fullNote).toBe(true);
    expect(rejected.citations[1]?.note).toBeUndefined();
    expect(rejected.notice).toContain("message size limit");
    expect(rejectedRunes.citations[0]?.note === fullNote).toBe(true);
    expect(rejectedRunes.notice).toContain("2000 characters");
  });
});

describe("sending a chat draft", () => {
  const ready = () => insert(withText(attach(EMPTY_DRAFT, "A"), "Is  right?"), "A", 3);

  it("empties the composer at Send and forgets the submitted draft once delivered", () => {
    const draft = ready();
    const sent = prepareSubmission(draft, mint)!;

    expect(sent.text).toBe("Is [1] right?");
    const going = takeSubmission(draft, sent);

    expect(going.text).toBe("");
    expect(going.citations).toEqual([]);
    expect(prepareSubmission(going, mint)).toBeNull();

    const done = settleDraft(going, sent, "delivered");

    expect(done.delivery).toBeUndefined();
    expect(attach(done, "B").citations[0]?.number).toBe(1);
  });

  it("does not restore a cancelled attempt twice if its retry reused the same id", () => {
    const draft = ready();
    const sent = prepareSubmission(draft, mint)!;
    const cancelled = settleDraft(takeSubmission(draft, sent), sent, "failed");
    const retry = prepareSubmission(cancelled, mint)!;
    const going = takeSubmission(cancelled, retry);

    expect(retry.clientSubmissionId).toBe(sent.clientSubmissionId);
    expect(settleDraft(going, sent, "failed")).toBe(going);
  });

  it("returns a failed send to the composer, and a retry reuses its id", () => {
    const draft = ready();
    const sent = prepareSubmission(draft, mint)!;
    const failed = settleDraft(takeSubmission(draft, sent), sent, "failed");

    expect(failed.text).toBe("Is [1] right?");
    expect(linked(failed)).toEqual(["[1]"]);
    expect(prepareSubmission(failed, mint)?.clientSubmissionId).toBe(sent.clientSubmissionId);
    // Changing it makes it a different message.
    expect(
      prepareSubmission(withText(failed, "Is [1] right?!"), mint)?.clientSubmissionId,
    ).not.toBe(sent.clientSubmissionId);
  });

  it("puts a failed send ahead of what was typed since, numbering kept apart", () => {
    const draft = ready();
    const sent = prepareSubmission(draft, mint)!;
    let next = takeSubmission(draft, sent);

    next = insert(withText(attach(next, "B"), "And "), "B", 4);
    expect(next.citations[0]?.number).toBe(2);

    const failed = settleDraft(next, sent, "failed");

    expect(failed.text).toBe("Is [1] right?\n\nAnd [2]");
    expect(failed.citations.map((c) => c.number)).toEqual([1, 2]);
    expect(linked(failed)).toEqual(["[1]", "[2]"]);
  });
});
