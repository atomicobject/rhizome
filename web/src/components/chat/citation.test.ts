import { describe, expect, it } from "vitest";

import {
  ATTACH_CITATIONS_EVENT,
  CITATION_LIMITS,
  citationRoute,
  citationsFromEvent,
} from "./citation";

/** What chat takes from one `attachToChat` dispatch. */
const received = (init: CustomEventInit) =>
  citationsFromEvent(new CustomEvent(ATTACH_CITATIONS_EVENT, init));

const row = {
  kind: "element",
  label: "Review date",
  text: "Pilot review date | Unconfirmed",
  source: { kind: "note", title: "Pilot phase summary", route: "/notes/pilot#open-tensions" },
  heading: "Open Tensions",
  inspection: {
    primary: { notePath: "products/pilot/phase-state.md", kind: "section" },
    values: { Assertion: "Pilot review date", Resolution: "Unconfirmed" },
    coverage: "partial",
  },
};

describe("captured citations from outside chat", () => {
  it("keeps a well-formed element with what its renderer knew", () => {
    expect(received({ detail: [row] })).toEqual([row]);
    // Fields a capture left unset are simply absent.
    expect(received({ detail: [{ ...row, prefix: undefined, note: undefined }] })).toEqual([row]);
  });

  it("drops anything that is not a capture, keeping the rest", () => {
    const parsed = received({
      detail: [
        { ...row, kind: "screenshot" },
        { ...row, source: { title: "No kind" } },
        { ...row, text: "  " },
        "text",
        { ...row, inspection: { values: { at: new Date(0), skip: () => 1 } } },
        row,
      ],
    });

    expect(parsed).toHaveLength(2);
    // Values go as JSON: a function is dropped and a date becomes its text.
    expect(parsed[0]?.inspection?.values).toEqual({ at: "1970-01-01T00:00:00.000Z" });
    expect(received({ detail: { detail: row } })).toEqual([]);
  });

  it("reopens only app addresses", () => {
    for (const route of ["javascript:alert(1)", "//evil.example/x", "/\\evil", "https://x.test"]) {
      const [parsed] = received({ detail: [{ ...row, source: { ...row.source, route } }] });

      expect(parsed?.source.route).toBeUndefined();
    }

    const [chat] = received({
      detail: [
        {
          kind: "quote",
          text: "We confirmed Friday.",
          source: {
            kind: "chat",
            title: "Pilot chat",
            sessionId: "agt-1",
            messageId: "12",
            role: "assistant",
          },
        },
      ],
    });

    expect(chat?.label).toBe("We confirmed Friday.");
    expect(citationRoute({ ...chat!, id: "c1", number: 1, capturedAt: "" })).toBe(
      "/agent?session=agt-1",
    );
  });

  it("gives a quote no data payload, and bounds an element's", () => {
    const [quote] = received({ detail: [{ ...row, kind: "quote" }] });

    expect(quote?.inspection).toBeUndefined();

    const [large] = received({
      detail: [
        {
          ...row,
          text: "x".repeat(CITATION_LIMITS.text + 50),
          inspection: {
            ...row.inspection,
            values: { blob: "y".repeat(CITATION_LIMITS.inspectionBytes) },
          },
        },
      ],
    });

    expect(large?.text).toHaveLength(CITATION_LIMITS.text);
    expect(large?.text.endsWith("…")).toBe(true);
    expect(large?.inspection?.primary).toEqual(row.inspection.primary);
    expect(large?.inspection?.values).toBeUndefined();
    expect(large?.inspection?.omitted).toEqual([
      `values (over ${CITATION_LIMITS.inspectionBytes} bytes)`,
    ]);
  });
});
