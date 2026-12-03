import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { CaptureOverlay, CitePickToggle } from "./CitationCapture";
import { watchWindow } from "./captureDocuments";
import { resetCapture, setPicking } from "./citeCapture";
import { citeTarget } from "./citeDescriptor";
import { ATTACH_CITATIONS_EVENT, type CitationCandidate } from "./citeTargets";
import { receiveViewerCitation, type CitingViewer, type ViewerCitation } from "./viewerCitations";

const PAGE = {
  kind: "note",
  title: "Pilot phase summary",
  route: "/notes?note=products%2Fpilot%2Fphase-state.md",
  path: "products/pilot/phase-state.md",
};

const TENSIONS = `
  <h2>Open Tensions</h2>
  <table>
    <thead><tr><th>Assertion</th><th>Resolution</th></tr></thead>
    <tbody><tr><td><a href="#review">Pilot review date</a></td><td>Unconfirmed</td></tr></tbody>
  </table>`;

let attached: CitationCandidate[][] = [];

let stop: () => void = () => {};

const record = (event: Event) => {
  if (event instanceof CustomEvent) attached.push(event.detail);
};

function shell(main: string, chrome = "") {
  const root = document.createElement("div");
  root.className = "app-shell";
  root.innerHTML = `<header class="app-shell__nav"><p id="brand">Rhizome workspace</p></header><div class="app-shell__main">${main}</div>${chrome}`;
  document.body.append(root);

  return root;
}

function start() {
  stop = watchWindow(() => PAGE);
  render(
    <>
      <CaptureOverlay />
      <CitePickToggle />
    </>,
  );
}

const textIn = (element: Element | null | undefined) => {
  const node = element?.firstChild;

  if (!node) throw new Error("no text");

  return node;
};

/** Selects text as a person would, then lets the selection settle. */
async function select(start: Node, startOffset: number, end: Node, endOffset: number) {
  const doc = start.ownerDocument ?? document;
  const range = doc.createRange();
  range.setStart(start, startOffset);
  range.setEnd(end, endOffset);
  const selection = doc.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
  doc.dispatchEvent(new Event("selectionchange"));
  await act(() => new Promise((resolve) => setTimeout(resolve, 120)));
}

const citeButton = () => screen.queryByRole("button", { name: "Cite selection in chat" });

beforeEach(() => {
  attached = [];
  window.addEventListener(ATTACH_CITATIONS_EVENT, record);
});

afterEach(() => {
  cleanup();
  stop();
  resetCapture();
  window.removeEventListener(ATTACH_CITATIONS_EVENT, record);
  document.getSelection()?.removeAllRanges();
  document.body.replaceChildren();
});

describe("quoting from the page", () => {
  it("attaches the selected words with the page as their source and no inspection", async () => {
    const root = shell(`<h2>Decisions</h2><p>We confirmed Friday for the pilot review.</p>`);
    start();
    const text = textIn(root.querySelector(".app-shell__main p"));

    await select(text, 0, text, "We confirmed Friday".length);
    const cite = citeButton();

    expect(cite).toBeInTheDocument();
    fireEvent.click(cite!);

    expect(attached).toEqual([
      [
        {
          kind: "quote",
          label: "We confirmed Friday",
          text: "We confirmed Friday",
          heading: "Decisions",
          suffix: "for the pilot review.",
          source: PAGE,
        },
      ],
    ]);
    expect(citeButton()).toBeNull();
  });

  it("asks the reader to shorten a quote that would be clipped", async () => {
    const root = shell(`<p>${"a".repeat(8001)}</p>`);
    start();
    const text = textIn(root.querySelector(".app-shell__main p"));
    await select(text, 0, text, 8001);
    expect(screen.getByRole("button", { name: "Shorten selection" })).toBeDisabled();
    expect(attached).toHaveLength(0);
  });

  it("quotes a chat message with its session and speaker, one message at a time", async () => {
    const root = shell(
      "",
      `<aside data-right-pane>
        <div data-cite-message-id="m1" data-cite-session-id="s1" data-cite-role="assistant"><p>Use the call notes.</p></div>
        <div data-cite-message-id="m2" data-cite-session-id="s1" data-cite-role="user"><p>Which notes?</p></div>
      </aside>`,
    );

    start();
    const [first, second] = root.querySelectorAll("[data-cite-message-id] p");

    await select(textIn(first), 0, textIn(first), 7);
    fireEvent.click(citeButton()!);
    expect(attached[0]).toEqual([
      {
        kind: "quote",
        label: "Use the",
        text: "Use the",
        suffix: "call notes.",
        source: {
          kind: "chat",
          title: "Chat message",
          sessionId: "s1",
          messageId: "m1",
          role: "assistant",
        },
      },
    ]);

    await select(textIn(first), 4, textIn(second), 5);
    expect(citeButton()).toBeNull();
  });

  it("offers nothing for app chrome or text being edited", async () => {
    const root = shell(`<p contenteditable="true">Draft words</p>`);
    start();

    await select(textIn(root.querySelector("#brand")), 0, textIn(root.querySelector("#brand")), 7);
    expect(citeButton()).toBeNull();

    const draft = textIn(root.querySelector("[contenteditable]"));

    await select(draft, 0, draft, 5);
    expect(citeButton()).toBeNull();
  });
});

describe("selecting items for chat", () => {
  it("picks a whole row over its link, takes a note, and gives navigation back after", () => {
    const root = shell(TENSIONS);
    const followed = vi.fn();
    root.querySelector("a")?.addEventListener("click", followed);
    start();

    fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
    const link = root.querySelector("a")!;
    fireEvent.mouseOver(link);
    expect(
      screen.getByText("Open Tensions · Pilot review date", { selector: "[aria-live]" }),
    ).toBeInTheDocument();

    fireEvent.click(link);
    expect(followed).not.toHaveBeenCalled();
    fireEvent.change(screen.getByRole("textbox", { name: "Note for Pilot review date" }), {
      target: { value: "Still waiting on ops" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Attach" }));

    expect(attached).toEqual([
      [
        {
          kind: "element",
          label: "Pilot review date",
          text: "Assertion: Pilot review date\nResolution: Unconfirmed",
          heading: "Open Tensions",
          note: "Still waiting on ops",
          source: PAGE,
        },
      ],
    ]);
    expect(screen.queryByRole("region", { name: "Select for chat" })).toBeNull();

    fireEvent.click(link);
    expect(followed).toHaveBeenCalledTimes(1);
  });

  it("attaches picks from both pages if the first row has left the DOM", () => {
    const root = shell(TENSIONS);
    start();
    fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
    const first = root.querySelector("tr:last-child td");

    if (!first) throw new Error("missing row");
    fireEvent.click(first);
    first.closest("table")?.remove();
    const next = document.createElement("p");
    next.textContent = "New page content";
    root.querySelector(".app-shell__main")?.append(next);
    fireEvent.click(next);
    fireEvent.click(screen.getByRole("button", { name: "Attach 2" }));
    expect(attached[0].map((item) => item.label)).toEqual([
      "Pilot review date",
      "New page content",
    ]);
  });

  it("drops uncommitted picks on Escape", () => {
    const root = shell(TENSIONS);
    start();

    fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
    fireEvent.click(root.querySelector("td:last-child")!);
    expect(screen.getByText("1 selected")).toBeInTheDocument();

    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByRole("region", { name: "Select for chat" })).toBeNull();
    expect(attached).toEqual([]);
  });

  it("attaches the keyboard-focused item on Enter", () => {
    const root = shell(TENSIONS);
    start();

    fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
    const link = root.querySelector("a")!;
    fireEvent.keyDown(document.body, { key: "Tab" });
    act(() => link.focus());
    fireEvent.keyDown(link, { key: "Enter" });

    expect(attached.map((batch) => batch.map((each) => each.label))).toEqual([
      ["Pilot review date"],
    ]);
  });

  it("keeps pointing at the row when a click focuses the workspace around it", () => {
    const root = shell(`<main tabindex="-1">${TENSIONS}</main>`);
    start();

    fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
    const link = root.querySelector("a")!;
    fireEvent.mouseOver(link);
    fireEvent.mouseDown(link);
    act(() => root.querySelector<HTMLElement>("main")?.focus());

    expect(screen.getByText(/Open Tensions/, { selector: "[aria-live]" })).toHaveTextContent(
      "Open Tensions · Pilot review date",
    );
  });

  it("carries a declared target's data, marked as declared by the renderer", () => {
    const declared = citeTarget({
      label: "Support owner",
      inspection: { primary: { notePath: "products/pilot/tensions.md", kind: "section" } },
    });

    const card = document.createElement("article");
    card.setAttribute("data-rhizome-cite", declared["data-rhizome-cite"]);
    card.textContent = "Support owner · Unassigned";
    shell("").querySelector(".app-shell__main")?.append(card);
    start();

    fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
    fireEvent.click(card);
    fireEvent.click(screen.getByRole("button", { name: "Attach" }));

    expect(attached[0]?.[0]?.inspection).toEqual({
      provenance: "native",
      primary: { notePath: "products/pilot/tensions.md", kind: "section" },
    });
  });
});

describe("same-origin frames", () => {
  function framed(source: CitationCandidate["source"], container: Element) {
    const frame = document.createElement("iframe");
    frame.title = source.title;
    frame.dataset.citeFrame = JSON.stringify({ stamp: "A", source });
    container.append(frame);
    const doc = frame.contentDocument!;
    doc.body.innerHTML = "<h1>Concepts</h1><p>Seven open issues need a decision.</p>";

    return { frame, doc };
  }

  it("binds a quote to the frame shown and drops it once another frame replaces it", async () => {
    const main = shell("").querySelector(".app-shell__main")!;
    const { frame, doc } = framed(PAGE, main);
    start();
    const text = textIn(doc.querySelector("p"));

    await select(text, 0, text, "Seven open issues".length);
    // The view that was on screen becomes the outgoing one while a new frame loads.
    await act(() => frame.setAttribute("aria-hidden", "true"));
    expect(citeButton()).toBeNull();
    expect(attached).toEqual([]);

    frame.removeAttribute("aria-hidden");
    await select(text, 0, text, "Seven open issues".length);
    fireEvent.click(citeButton()!);
    expect(attached[0]?.[0]).toMatchObject({
      kind: "quote",
      text: "Seven open issues",
      heading: "Concepts",
      source: { kind: "note", title: "Pilot phase summary", route: PAGE.route },
    });
  });

  it("gives a sidebar panel its own source beside the page", async () => {
    const root = shell("");
    const layer = document.createElement("div");
    layer.className = "panel-frame-layer";
    root.querySelector(".app-shell__main")?.append(layer);

    const source = {
      kind: "view",
      title: "Delivery",
      route: "/views/delivery?status=open",
      viewId: "delivery",
    };

    const { doc } = framed(source, layer);
    start();
    const text = textIn(doc.querySelector("p"));

    await select(text, 0, text, 5);
    fireEvent.click(citeButton()!);

    expect(attached[0]?.[0]?.source).toEqual(source);
  });

  it("drops a debounced selection if the frame's invocation changes before it can offer it", async () => {
    const main = shell("").querySelector(".app-shell__main")!;
    const { frame, doc } = framed(PAGE, main);
    start();
    const text = textIn(doc.querySelector("p"));
    const selection = select(text, 0, text, 5);

    frame.dataset.citeFrame = JSON.stringify({ stamp: "B", source: PAGE });
    await selection;

    expect(citeButton()).toBeNull();
  });
});

it("outlines a hovered sandbox target when another viewer picked the same local key", () => {
  start();

  const viewer = (name: string): CitingViewer => ({
    owner: { name },
    frame: null,
    source: PAGE,
    valid: () => true,
    targetRects: new Map(),
  });

  const chart = (phase: "pick" | "hover", label: string): ViewerCitation => ({
    type: "cite-target",
    phase,
    key: "1",
    content: { kind: "element", label, text: label },
    rect: [0, 0, 10, 10],
  });

  act(() => {
    setPicking(true);
    receiveViewerCitation(chart("pick", "Sales chart"), viewer("Sales viewer"));
    receiveViewerCitation(chart("hover", "Expenses chart"), viewer("Expenses viewer"));
  });

  expect(document.querySelector(".cite-outline.is-picked")).toHaveTextContent("Sales chart");
  expect(document.querySelector(".cite-outline:not(.is-picked)")).toHaveTextContent(
    "Expenses chart",
  );
});
