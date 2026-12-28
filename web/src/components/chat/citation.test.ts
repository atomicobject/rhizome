// @vitest-environment node

import { describe, expect, it } from "vitest";

import {
  ATTACH_CITATIONS_EVENT,
  CITATION_LIMITS,
  citationRoute,
  citationsFromEvent,
} from "./citation";

/** What chat takes from one `attachCitations` dispatch. */
const received = (init: CustomEventInit) => batch(init).candidates;

const batch = (init: CustomEventInit) =>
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
  it("accepts a file only with an upload path and no quoted text or inspection", () => {
    const file = {
      kind: "file",
      label: "plan.pdf",
      text: "",
      source: { kind: "file", title: "plan.pdf", path: ".rhizome/agent/attachments/a/plan.pdf" },
    };

    expect(
      received({
        detail: [
          file,
          { ...file, text: "quote" },
          { ...file, inspection: row.inspection },
          { ...file, source: { ...file.source, kind: "note" } },
          { ...file, source: { ...file.source, path: "plan.pdf" } },
          { ...file, source: { ...file.source, path: ".rhizome/agent/attachments/../plan.pdf" } },
        ],
      }),
    ).toEqual([file]);
  });

  it("accepts a file name up to the server's 255 bytes, whole", () => {
    const named = (name: string) => ({
      kind: "file",
      label: name,
      text: "",
      source: { kind: "file", title: name, path: `.rhizome/agent/attachments/a/${name}` },
    });

    const longest = `${"n".repeat(251)}.pdf`;

    expect(received({ detail: [named(longest), named("é".repeat(128))] })).toEqual([
      named(longest),
    ]);
  });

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
        { ...row, kind: "quote", text: "  " },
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

  it("keeps a long quote exact and preserves its valid multibyte source identifiers", () => {
    const text = `${"😀".repeat(4_095)}\nend`;

    const source = {
      kind: "note",
      title: "😀".repeat(200),
      route: `/${"x".repeat(2_047)}`,
      path: `${"é".repeat(510)}.md`,
    };

    const [quote] = received({ detail: [{ kind: "quote", text, source }] });

    expect(quote?.text).toBe(text);
    expect(quote?.source).toEqual(source);
  });

  it("gives a quote no data payload, and bounds an element's", () => {
    const [quote] = received({ detail: [{ ...row, kind: "quote" }] });

    expect(quote?.inspection).toBeUndefined();

    const [large] = received({
      detail: [
        {
          ...row,
          inspection: {
            ...row.inspection,
            values: { blob: "y".repeat(CITATION_LIMITS.inspectionBytes) },
          },
        },
      ],
    });

    expect(large?.inspection?.primary).toEqual(row.inspection.primary);
    expect(large?.inspection?.values).toBeUndefined();
    expect(large?.inspection?.omitted).toEqual([
      `values (over ${CITATION_LIMITS.inspectionBytes} bytes)`,
    ]);
  });

  it("keeps valid inspection groups and identifies fields left out", () => {
    const refs = Array.from({ length: 51 }, (_, index) => ({
      role: "contributor",
      ref: { notePath: `notes/${index}.md`, kind: "note" },
    }));

    const values = Object.fromEntries(
      Array.from({ length: 101 }, (_, index) => [`v${index}`, index]),
    );

    const {
      candidates: [captured],
      notice,
    } = batch({
      detail: [
        {
          ...row,
          heading: "😀".repeat(200),
          prefix: "é".repeat(300),
          source: {
            ...row.source,
            route: `/${"é".repeat(1_024)}`,
            path: `notes/${"é".repeat(512)}.md`,
            viewId: "é".repeat(512),
            sessionId: "é".repeat(65),
          },
          inspection: {
            primary: { notePath: "../outside.md", kind: "note" },
            related: [{ ...refs[0], role: "é".repeat(33) }, ...refs],
            lookups: [
              { tool: "é".repeat(65), arguments: {} },
              { tool: "ontology_query", arguments: { query: "{ notes { title } }" } },
            ],
            values: { ["😀".repeat(201)]: "discarded", ...values },
            omitted: Array.from({ length: 50 }, () => "A contributor is unavailable"),
          },
        },
      ],
    });

    expect(captured?.heading).toBe("😀".repeat(200));
    expect(captured?.prefix).toBe("é".repeat(300));
    expect(captured?.source).toEqual({
      kind: "note",
      title: row.source.title,
      viewId: "é".repeat(512),
    });
    expect(captured?.inspection?.primary).toBeUndefined();
    expect(captured?.inspection?.related).toEqual(refs.slice(0, 50));
    expect(captured?.inspection?.lookups).toEqual([
      { tool: "ontology_query", arguments: { query: "{ notes { title } }" } },
    ]);
    expect(Object.keys(captured?.inspection?.values ?? {})).toHaveLength(100);
    expect(captured?.inspection?.omitted).toHaveLength(50);
    expect(captured?.inspection?.omitted).toEqual(
      expect.arrayContaining([
        "Invalid primary record",
        "Invalid or extra related records",
        "Invalid or extra lookups",
      ]),
    );
    expect(notice).toMatch(/source link was omitted/);
    expect(notice).toMatch(/note path was omitted/);
    expect(notice).toMatch(/inspection data was omitted/);
  });
});
