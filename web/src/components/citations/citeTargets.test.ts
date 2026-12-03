import { afterEach, describe, expect, it } from "vitest";

import { citeTarget } from "./citeDescriptor";
import { elementContent, quoteContent, targetFor } from "./citeTargets";

function page(html: string): HTMLElement {
  const root = document.createElement("main");
  root.innerHTML = html;
  document.body.append(root);

  return root;
}

function select(start: Node, startOffset: number, end: Node, endOffset: number): Selection {
  const range = document.createRange();
  range.setStart(start, startOffset);
  range.setEnd(end, endOffset);
  const selection = document.getSelection();

  if (!selection) throw new Error("no selection");
  selection.removeAllRanges();
  selection.addRange(range);

  return selection;
}

const textOf = (root: HTMLElement, selector: string) => {
  const node = root.querySelector(selector)?.firstChild;

  if (!node) throw new Error(`no text in ${selector}`);

  return node;
};

const TENSIONS = `
  <h2>Open Tensions</h2>
  <table>
    <thead><tr><th>Assertion</th><th>Resolution</th></tr></thead>
    <tbody>
      <tr><td><a href="/notes/review">Pilot review date</a></td><td>Unconfirmed <button>Edit</button></td></tr>
    </tbody>
  </table>`;

afterEach(() => {
  document.body.replaceChildren();
  document.getSelection()?.removeAllRanges();
});

describe("picking an element", () => {
  it("picks a whole unmarked table row, named by its columns and heading", () => {
    const root = page(TENSIONS);
    const link = root.querySelector("a");

    if (!link) throw new Error("no link");
    const target = targetFor(link, root);

    expect(target?.element.tagName).toBe("TR");
    expect(target && elementContent(target, root, "renderer-declared")).toEqual({
      kind: "element",
      label: "Pilot review date",
      text: "Assertion: Pilot review date\nResolution: Unconfirmed",
      heading: "Open Tensions",
    });
  });

  it("keeps button-valued cells and sortable labels beside an unnamed checkbox column", () => {
    const root = page(
      '<table><thead><tr><th></th><th><button>Project</button></th><th>Count</th></tr></thead><tbody><tr><td><input type="checkbox"/></td><td><button>Harbor</button></td><td><button>6</button></td></tr></tbody></table>',
    );

    const button = root.querySelector("tbody button");
    const target = button && targetFor(button, root);
    expect(target && elementContent(target, root, "view-declared").text).toBe(
      "Project: Harbor\nCount: 6",
    );
  });

  it("treats a control inside a row as the row, and a bare control as nothing", () => {
    const root = page(`${TENSIONS}<div><button id="alone">Refresh</button></div>`);
    const inRow = root.querySelector("td button");
    const alone = root.querySelector("#alone");

    if (!inRow || !alone) throw new Error("no buttons");
    expect(targetFor(inRow, root)?.element.tagName).toBe("TR");
    expect(targetFor(alone, root)).toBeNull();
  });

  it("falls back to the nearest readable box on HTML with no semantic blocks", () => {
    const root = page(`<div class="card"><div><span id="count">7</span> open issues</div></div>`);
    const count = root.querySelector("#count");

    if (!count) throw new Error("no count");
    const target = targetFor(count, root);

    expect(target?.element.textContent).toBe("7 open issues");
    expect(target && elementContent(target, root, "view-declared").inspection).toBeUndefined();
  });

  it("never offers fields, editors, app chrome, hidden panes, or chat messages", () => {
    const root = page(`
      <p contenteditable="true" id="editing">Draft text</p>
      <nav><ul><li id="nav">Home</li></ul></nav>
      <div role="toolbar"><p id="tool">Tools</p></div>
      <section hidden><p id="hidden">Hidden</p></section>
      <aside data-right-pane><p id="pane">Chat pane</p></aside>
      <div data-cite-message-id="m1"><p id="message">An answer</p></div>
      <textarea id="field">typed</textarea>`);

    for (const id of ["editing", "nav", "tool", "hidden", "pane", "message", "field"]) {
      const element = root.querySelector(`#${id}`);

      if (!element) throw new Error(id);
      expect(targetFor(element, root), id).toBeNull();
    }
  });

  it("reads a declared target's label and data, with the host's provenance only", () => {
    const declared = citeTarget({
      label: "Pilot review date",
      inspection: {
        primary: { notePath: "products/pilot/phase-detail.md", kind: "section", fragment: "t1" },
        related: [{ role: "source", ref: { notePath: "meetings/pilot-review.md", kind: "note" } }],
        values: { assertion: "Pilot review date", resolution: "Unconfirmed" },
        lookups: [{ tool: "ontology_query", arguments: { query: "{ notes { title } }" } }],
        coverage: "complete",
      },
    });

    const forged = JSON.parse(declared["data-rhizome-cite"]);
    // A page can claim any provenance and any reference; neither survives the host.
    forged.inspection.provenance = "renderer-verified";
    forged.inspection.related.push({ role: "broken", ref: { kind: "note" } });

    const root = page(
      `<h2>Open Tensions</h2><div id="card" data-rhizome-cite='${JSON.stringify(forged)}'><span id="inner">Pilot · Unconfirmed</span></div>`,
    );

    const inner = root.querySelector("#inner");

    if (!inner) throw new Error("no card");
    const target = targetFor(inner, root);

    expect(target?.element.id).toBe("card");
    expect(target && elementContent(target, root, "view-declared")).toEqual({
      kind: "element",
      label: "Pilot review date",
      text: "Pilot · Unconfirmed",
      heading: "Open Tensions",
      inspection: {
        provenance: "view-declared",
        primary: { notePath: "products/pilot/phase-detail.md", kind: "section", fragment: "t1" },
        related: [{ role: "source", ref: { notePath: "meetings/pilot-review.md", kind: "note" } }],
        values: { assertion: "Pilot review date", resolution: "Unconfirmed" },
        lookups: [{ tool: "ontology_query", arguments: { query: "{ notes { title } }" } }],
        coverage: "partial",
        omitted: ["related"],
      },
    });
  });

  it("keeps a target whose descriptor does not parse, as plain visible content", () => {
    const root = page(`<p id="p" data-rhizome-cite='{"v":2,"label":"Future"}'>Plain words</p>`);
    const paragraph = root.querySelector("#p");

    if (!paragraph) throw new Error("no paragraph");
    const target = targetFor(paragraph, root);

    expect(target && elementContent(target, root, "view-declared")).toEqual({
      kind: "element",
      label: "Plain words",
      text: "Plain words",
    });
  });
});

describe("quoting a selection", () => {
  it("captures the exact words, a few around them, and the nearest heading", () => {
    const root = page(
      `<h2>Decisions <button>Open</button></h2><p>Notes. We confirmed Friday for the pilot review. Next steps follow.</p>`,
    );

    const text = textOf(root, "p");
    const start = "Notes. ".length;
    const end = start + "We confirmed Friday for the pilot review.".length;

    expect(quoteContent(select(text, start, text, end), root)).toEqual({
      kind: "quote",
      label: "We confirmed Friday for the pilot review.",
      text: "We confirmed Friday for the pilot review.",
      heading: "Decisions",
      prefix: "Notes.",
      suffix: "Next steps follow.",
    });
  });

  it("keeps the visible context of a quoted table cell", () => {
    const root = page(TENSIONS);
    const title = textOf(root, "td a");
    const quote = quoteContent(select(title, 0, title, 17), root);
    expect(quote?.text).toBe("Pilot review date");
    expect(quote?.suffix).toContain("Unconfirmed");
    expect(quote?.inspection).toBeUndefined();
  });

  it("offers a Markdown line only while reading the note", () => {
    const root = page(
      '<div class="markdown-editor--readonly"><div class="cm-editor"><div class="cm-line">A saved decision.</div></div></div>',
    );

    const text = textOf(root, ".cm-line");
    expect(targetFor(text, root)?.element.className).toBe("cm-line");
    expect(quoteContent(select(text, 2, text, 7), root)?.text).toBe("saved");
    root.dataset.citeEditor = "true";
    expect(targetFor(text, root)).toBeNull();
    expect(quoteContent(select(text, 2, text, 7), root)).toBeNull();
  });

  it("refuses a selection that leaves its root or touches an editable field", () => {
    const root = page(`<div data-cite-message-id="a"><p>First answer</p></div>`);
    const other = page(`<div data-cite-message-id="b"><p>Second answer</p></div>`);
    const first = root.querySelector("[data-cite-message-id]");
    const editable = page(`<p contenteditable="true">Draft words here</p>`);

    if (!first) throw new Error("no message");
    expect(quoteContent(select(textOf(root, "p"), 0, textOf(other, "p"), 6), first)).toBeNull();
    expect(
      quoteContent(select(textOf(editable, "p"), 0, textOf(editable, "p"), 5), editable),
    ).toBeNull();
  });

  it("quotes inside a chat message root even though the pane around it is excluded", () => {
    const pane = page(
      `<aside data-right-pane><div data-cite-message-id="m1"><p>Use the call notes.</p></div></aside>`,
    );

    const message = pane.querySelector("[data-cite-message-id]");

    if (!message) throw new Error("no message");
    expect(quoteContent(select(textOf(pane, "p"), 0, textOf(pane, "p"), 7), message)?.text).toBe(
      "Use the",
    );
  });
});
