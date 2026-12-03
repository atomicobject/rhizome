import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { JsonObject } from "../api/parse";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { CaptureOverlay } from "./citations/CitationCapture";
import { resetCapture, setPicking } from "./citations/citeCapture";
import { ATTACH_CITATIONS_EVENT, type CitationCandidate } from "./citations/citeTargets";
import { HTMLNoteViewer } from "./HTMLNoteViewer";

const http = withFakeFetch();

const session = {
  id: "viewer-1",
  url: "https://viewer-1.content.example.test/reports/prototype.html",
  nonce: "nonce-1",
  expiresAt: "2030-01-01T00:00:00Z",
};

const PATH = "reports/prototype.html";

const HREF = "/notes?note=reports%2Fprototype.html";

const NOTE = { kind: "note", title: "prototype", path: PATH, route: HREF };

let attached: CitationCandidate[][] = [];

let sequence = 0;

const record = (event: Event) => {
  if (event instanceof CustomEvent) attached.push(event.detail);
};

function envelope(type: string, nonce = session.nonce) {
  sequence += 1;

  return {
    version: 1,
    nonce,
    viewerId: session.id,
    notePath: PATH,
    requestId: `${session.id}:${sequence}`,
    type,
  };
}

function fromViewer(frame: HTMLIFrameElement, data: JsonObject) {
  fireEvent(window, new MessageEvent("message", { source: frame.contentWindow, data }));
}

async function openViewer() {
  http.on("POST", "/api/v1/html-viewers", () => jsonReply(session, 201));
  http.on(
    "DELETE",
    `/api/v1/html-viewers/${session.id}`,
    () => new Response(null, { status: 204 }),
  );

  const props = { path: PATH, applicationHref: HREF, onNavigate: vi.fn() };

  const view = render(
    <>
      <CaptureOverlay />
      <HTMLNoteViewer {...props} visible />
    </>,
  );

  await screen.findByTitle(`Interactive HTML note: ${PATH}`);
  const frame = document.querySelector<HTMLIFrameElement>("iframe.html-note-viewer__frame");

  if (!frame) throw new Error("no viewer frame");
  fromViewer(frame, envelope("ready"));

  const hide = () =>
    view.rerender(
      <>
        <CaptureOverlay />
        <HTMLNoteViewer {...props} visible={false} />
      </>,
    );

  return { frame, hide };
}

const QUOTE = {
  text: "revenue grew 12%",
  prefix: "In Q3,",
  suffix: "over plan.",
  heading: "Results",
  rect: [10, 20, 100, 16],
};

const citeButton = () => screen.queryByRole("button", { name: "Cite selection in chat" });

beforeEach(() => {
  attached = [];
  window.addEventListener(ATTACH_CITATIONS_EVENT, record);
});

afterEach(() => {
  cleanup();
  resetCapture();
  window.removeEventListener(ATTACH_CITATIONS_EVENT, record);
});

describe("citing from a sandboxed HTML note", () => {
  it("attaches the note's quote under the note the host opened", async () => {
    const { frame } = await openViewer();

    fromViewer(frame, { ...envelope("cite-selection", "forged"), ...QUOTE });
    fromViewer(frame, { ...envelope("cite-selection"), ...QUOTE, text: "bell \u0007 text" });
    expect(citeButton()).toBeNull();

    fromViewer(frame, { ...envelope("cite-selection"), ...QUOTE });
    fireEvent.click(citeButton()!);

    expect(attached).toEqual([
      [
        {
          kind: "quote",
          label: "revenue grew 12%",
          text: "revenue grew 12%",
          heading: "Results",
          prefix: "In Q3,",
          suffix: "over plan.",
          source: NOTE,
        },
      ],
    ]);
  });

  it("marks what the note declares about an element as page-declared and unverified", async () => {
    const { frame } = await openViewer();
    const commands = vi.spyOn(frame.contentWindow!, "postMessage");

    act(() => setPicking(true));
    expect(commands).toHaveBeenCalledWith(
      expect.objectContaining({ type: "cite-pick", active: true, nonce: session.nonce }),
      "*",
    );

    const descriptor = JSON.stringify({
      v: 1,
      label: "Q3 revenue",
      inspection: {
        primary: { notePath: "finance/q3.md", kind: "note" },
        provenance: "renderer-verified",
      },
    });

    fromViewer(frame, {
      ...envelope("cite-target"),
      phase: "pick",
      key: "4",
      label: "Revenue | 12%",
      text: "Metric: Revenue\nChange: 12%",
      heading: "Results",
      descriptor,
      rect: [0, 40, 300, 24],
    });
    fireEvent.click(screen.getByRole("button", { name: "Attach" }));

    expect(attached).toEqual([
      [
        {
          kind: "element",
          label: "Q3 revenue",
          text: "Metric: Revenue\nChange: 12%",
          heading: "Results",
          inspection: {
            provenance: "page-declared, unverified",
            primary: { notePath: "finance/q3.md", kind: "note" },
          },
          source: NOTE,
        },
      ],
    ]);
  });

  it("withdraws a proposal when the viewer is hidden and ignores one sent while hidden", async () => {
    const { frame, hide } = await openViewer();

    fromViewer(frame, { ...envelope("cite-selection"), ...QUOTE });
    expect(citeButton()).toBeInTheDocument();

    hide();
    expect(citeButton()).toBeNull();
    fromViewer(frame, { ...envelope("cite-selection"), ...QUOTE });
    expect(citeButton()).toBeNull();
  });
});

describe("the injected viewer bootstrap", () => {
  const source = readFileSync(
    resolve(__dirname, "../../../pkg/app/web/html_viewer_bridge.go"),
    "utf8",
  );

  const bridge = source.split("const htmlViewerBridge = `")[1]?.split("`\n")[0] ?? "";
  const config = { viewerId: "v1", nonce: "n1", notePath: "a/report.html" };

  /** Runs the bootstrap Go injects, in a child frame of this window. */
  function boot(html: string) {
    const frame = document.createElement("iframe");
    document.body.append(frame);
    const win = frame.contentWindow;
    const doc = frame.contentDocument;

    if (!win || !doc) throw new Error("no frame");
    doc.body.innerHTML = html;
    const posted: JsonObject[] = [];

    vi.spyOn(window, "postMessage").mockImplementation((message: JsonObject) => {
      posted.push(message);
    });

    // jsdom lays nothing out, so ranges have no boxes to measure.
    const ranges = Object.getPrototypeOf(doc.createRange());
    ranges.getClientRects ??= () => [];
    ranges.getBoundingClientRect ??= () => ({ left: 0, top: 0, width: 0, height: 0 });

    for (const element of doc.body.querySelectorAll("*")) element.checkVisibility = () => true;

    // oxlint-disable-next-line no-new-func -- runs the exact script Go injects, with the frame's globals.
    const start = new Function(
      "window",
      "document",
      "parent",
      "location",
      "history",
      "addEventListener",
      "getComputedStyle",
      `return ${bridge}`,
    );

    start(
      win,
      doc,
      window,
      win.location,
      win.history,
      win.addEventListener.bind(win),
      win.getComputedStyle.bind(win),
    )(config);

    const host = (data: JsonObject) =>
      win.dispatchEvent(
        new MessageEvent("message", { source: window, data: { version: 1, ...config, ...data } }),
      );

    return { doc, posted, host };
  }

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.replaceChildren();
  });

  it("proposes the selected words with their surroundings and heading", async () => {
    const { doc, posted } = boot("<h2>Results</h2><p>In Q3, revenue grew 12% over plan.</p>");
    const text = doc.querySelector("p")?.firstChild;

    if (!text) throw new Error("no text");
    const range = doc.createRange();
    range.setStart(text, "In Q3, ".length);
    range.setEnd(text, "In Q3, revenue grew 12%".length);
    doc.getSelection()?.addRange(range);
    doc.dispatchEvent(new Event("selectionchange"));
    await new Promise((done) => setTimeout(done, 120));

    expect(posted.filter((message) => message.type === "cite-selection")).toEqual([
      expect.objectContaining({ ...config, ...QUOTE, rect: [0, 0, 0, 0] }),
    ]);
  });

  it("picks a declared row over its link in pick mode, and forwards Escape", () => {
    const { doc, posted, host } = boot(`
      <h2>Results</h2>
      <table>
        <thead><tr><th>Metric</th><th>Change</th></tr></thead>
        <tbody><tr data-rhizome-cite='{"v":1,"label":"Q3 revenue"}'><td><a href="other.html">Revenue</a></td><td>12%</td></tr></tbody>
      </table>`);

    const link = doc.querySelector("a");
    const followed = vi.fn();

    if (!link) throw new Error("no link");
    link.addEventListener("click", followed);
    host({ type: "cite-pick", active: true, keys: [] });
    fireEvent.click(link);
    fireEvent.keyDown(doc.body, { key: "Escape" });

    expect(followed).not.toHaveBeenCalled();
    expect(posted.filter((message) => message.type === "navigate")).toEqual([]);
    expect(posted.filter((message) => String(message.type).startsWith("cite-"))).toEqual([
      expect.objectContaining({
        type: "cite-target",
        phase: "pick",
        key: "1",
        label: "Revenue",
        text: "Metric: Revenue\nChange: 12%",
        heading: "Results",
        descriptor: '{"v":1,"label":"Q3 revenue"}',
      }),
      expect.objectContaining({ type: "cite-key", key: "Escape" }),
    ]);
  });
});
