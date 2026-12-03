// Hooks and components name the page they render in (SPEC-0136 R2): a hidden
// page's late navigation, param change, ready mark, edit, or read still
// belongs to it after another page is on screen.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  CHAT_RESULT_MESSAGE,
  EDIT_SESSION_MESSAGE,
  OPEN_NODE_MESSAGE,
  OPEN_NOTE_MESSAGE,
  PANEL_TAB_ID,
  PARAMS_CHANGED_MESSAGE,
  PHASE_MESSAGE,
  SEND_TO_CHAT_MESSAGE,
  STAGE_OPS_MESSAGE,
  type HostMessage,
  type ViewMessage,
} from "../src/lib/customViewMessages";
import { jsonReply, withFakeFetch } from "../src/test/fakeFetch";
import type { ViewContext } from "../src/views/context";
import type { ViewParamDeclaration } from "../src/views/params";
import type { PageBinding } from "./pageBinding";

const http = withFakeFetch();

const parentDescriptor = Object.getOwnPropertyDescriptor(window, "parent")!;

afterEach(() => {
  Object.defineProperty(window, "parent", parentDescriptor);
  vi.restoreAllMocks();
  document.body.replaceChildren();
});

// A kit framed by a same-origin workspace, freshly imported so it sees that parent.
async function framedKit() {
  const host = document.createElement("iframe");
  document.body.append(host);
  const parent = host.contentWindow!;
  const sent = vi.spyOn(parent, "postMessage").mockImplementation(() => undefined);
  Object.defineProperty(window, "parent", { configurable: true, value: parent });
  vi.resetModules();
  const kit = await import("./index");
  const pages = await import("./pageBinding");
  const frame = await import("./experienceFrame");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  const answer = (data: HostMessage) =>
    window.dispatchEvent(
      new MessageEvent("message", { source: parent, origin: window.location.origin, data }),
    );

  const posted = (type: string) =>
    sent.mock.calls.map((call): ViewMessage => call[0]).filter((m) => m.type === type);

  const inPage = (binding: PageBinding, children: ReactNode) => (
    <QueryClientProvider client={client}>
      <pages.PageBindingContext value={binding}>{children}</pages.PageBindingContext>
    </QueryClientProvider>
  );

  return { kit, pages, frame, answer, posted, inPage };
}

const page = (
  tabId: string,
  navigationId: string,
  options: { declarations?: ViewParamDeclaration[]; context?: ViewContext } = {},
): PageBinding => ({
  tabId,
  navigationId,
  invocation: {
    view: { id: tabId, name: tabId },
    context: options.context ?? { kind: "standalone" },
    params: options.declarations ?? [],
  },
  params: {},
});

const ref = { notePath: "a.md", kind: "NOTE" } as const;

describe("a hidden page's navigation", () => {
  it("carries its own stamp and checks params against its own declarations", async () => {
    const { kit, pages, answer, posted, inPage } = await framedKit();
    const a = page("tab-a", "n-a", { declarations: [{ name: "tab", kind: "string" }] });
    let navigation: ReturnType<typeof kit.usePageNavigation> | undefined;

    function Debounced() {
      navigation = kit.usePageNavigation();

      return null;
    }

    render(inPage(a, <Debounced />));
    // The user switched to tab B before A's debounced calls fired.
    pages.setActivePageBinding(page("tab-b", "n-b"));
    navigation!.setViewParams({ tab: "history" });
    navigation!.openNode(ref);
    const chat = navigation!.sendToChat("Summarize this");

    expect(posted(SEND_TO_CHAT_MESSAGE)).toEqual([
      {
        type: SEND_TO_CHAT_MESSAGE,
        requestId: "chat-1",
        text: "Summarize this",
        mode: "send",
        tabId: "tab-a",
        navigationId: "n-a",
      },
    ]);
    answer({ type: CHAT_RESULT_MESSAGE, requestId: "chat-1" });
    await expect(chat).resolves.toBeUndefined();
    expect(posted(PARAMS_CHANGED_MESSAGE)).toEqual([
      {
        type: PARAMS_CHANGED_MESSAGE,
        params: { tab: "history" },
        tabId: "tab-a",
        navigationId: "n-a",
      },
    ]);
    expect(posted(OPEN_NODE_MESSAGE)).toEqual([
      { type: OPEN_NODE_MESSAGE, ref, tabId: "tab-a", navigationId: "n-a" },
    ]);
    // The imperative export checks the page on screen, which declares no tab.
    expect(() => kit.setViewParams({ tab: "history" })).toThrow(/setViewParams/);
  });

  it("names its page from NodeLink and NoteLink while another page is on screen", async () => {
    const { kit, pages, posted, inPage } = await framedKit();

    render(
      inPage(
        page("tab-a", "n-a"),
        <>
          <kit.NodeLink node={ref}>node</kit.NodeLink>
          <kit.NoteLink path="b.md">note</kit.NoteLink>
        </>,
      ),
    );
    pages.setActivePageBinding(page("tab-b", "n-b"));
    fireEvent.click(screen.getByText("node"));
    fireEvent.click(screen.getByText("note"));

    expect(posted(OPEN_NODE_MESSAGE)).toMatchObject([{ tabId: "tab-a", navigationId: "n-a" }]);
    expect(posted(OPEN_NOTE_MESSAGE)).toMatchObject([{ tabId: "tab-a", navigationId: "n-a" }]);
  });

  it("marks its own page ready", async () => {
    const { kit, pages, frame, posted, inPage } = await framedKit();
    frame.reportPhasesToHost();
    let ready = () => {};

    function Loading() {
      ready = kit.useMarkReady();

      return null;
    }

    render(inPage(page("tab-a", "n-a"), <Loading />));
    pages.setActivePageBinding(page("tab-b", "n-b"));
    ready();

    expect(posted(PHASE_MESSAGE)).toMatchObject([
      { phase: "data-ready", tabId: "tab-a", navigationId: "n-a" },
    ]);
  });
});

describe("an edit made on a panel's earlier subject", () => {
  it("is stamped with the navigation it was made in", async () => {
    const { kit, answer, posted, inPage } = await framedKit();
    let setField: ReturnType<typeof kit.useSetField> | undefined;
    let setFields: ReturnType<typeof kit.useSetFields> | undefined;

    function Panel() {
      setField = kit.useSetField();
      setFields = kit.useSetFields();

      return null;
    }

    const view = render(inPage(page(PANEL_TAB_ID, "p-a"), <Panel />));
    answer({ type: EDIT_SESSION_MESSAGE, session: null });
    const retained = setField!;
    const retainedBatch = setFields!;
    // The panel's page updates in place for a new subject.
    view.rerender(inPage(page(PANEL_TAB_ID, "p-b"), <Panel />));

    await act(async () => {
      void retained.mutateAsync({ target: { notePath: "a.md" }, field: "rank", value: "2" });
      retainedBatch.mutate([
        { target: { notePath: "a.md" }, field: "status", value: "done" },
        { target: { notePath: "b.md", fragment: "^check" }, field: "done", value: "true" },
      ]);
    });

    await vi.waitFor(() => expect(posted(STAGE_OPS_MESSAGE)).toHaveLength(2));
    expect(posted(STAGE_OPS_MESSAGE)).toMatchObject([
      { navigationId: "p-a", ops: [{ path: "a.md", field: "rank" }] },
      {
        navigationId: "p-a",
        ops: [
          { path: "a.md", field: "status" },
          { path: "b.md#^check", field: "done" },
        ],
      },
    ]);
  });
});

it.each([
  { status: 200, outcome: "committed", conflicts: [], shown: "success" },
  {
    status: 409,
    outcome: "conflicted",
    conflicts: [{ message: "The checkbox changed on disk" }],
    shown: "The checkbox changed on disk",
  },
])(
  "sends one immediate batch for a click and displays the result ($outcome)",
  async ({ status, outcome, conflicts, shown }) => {
    const { kit, inPage, posted } = await framedKit();
    http.json("POST", "/api/v1/edits", { outcome, conflicts }, status);

    function Panel() {
      const edit = kit.useSetFields();

      return (
        <>
          <button
            onClick={() =>
              edit.mutate([
                { target: { notePath: "a.md" }, field: "status", value: "done" },
                { target: { notePath: "b.md", fragment: "^check" }, field: "done", value: "true" },
              ])
            }
          >
            Complete
          </button>
          <p role="status">{edit.error?.message ?? edit.status}</p>
        </>
      );
    }

    render(
      inPage(
        page(PANEL_TAB_ID, "p-a"),
        <kit.EditSession mode="immediate">
          <Panel />
        </kit.EditSession>,
      ),
    );
    fireEvent.click(screen.getByRole("button", { name: "Complete" }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(shown));
    expect(posted(STAGE_OPS_MESSAGE)).toHaveLength(0);
    const requests = http.requests("POST", "/api/v1/edits");
    expect(requests).toHaveLength(1);
    expect(JSON.parse(requests[0].body ?? "")).toMatchObject({
      ops: [
        { path: "a.md", field: "status", fieldValue: { kind: "scalar", scalar: "done" } },
        { path: "b.md#^check", field: "done", fieldValue: { kind: "scalar", scalar: "true" } },
      ],
    });
  },
);

describe("a retained page's display group", () => {
  it("is the group its own page was opened for", async () => {
    const member = (name: string) => ({
      name,
      kind: "type",
      label: name,
      pluralLabel: `${name}s`,
      count: 1,
      issueCount: 0,
      implementors: [],
      children: [],
    });

    http.on("GET", "/api/v1/display-groups", () =>
      jsonReply({
        groups: [
          { name: "Delivery", members: [member("Spec")] },
          { name: "Knowledge", members: [member("Concept")] },
        ],
      }),
    );
    const { kit, pages, inPage } = await framedKit();

    function Group({ testId }: { testId: string }) {
      const { group } = kit.useDisplayGroup();

      return <p data-testid={testId}>{group?.name ?? "…"}</p>;
    }

    pages.setActivePageBinding(
      page("tab-b", "n-b", { context: { kind: "group", group: "Knowledge" } }),
    );
    render(
      inPage(
        page("tab-a", "n-a", { context: { kind: "group", group: "Delivery" } }),
        <Group testId="hidden" />,
      ),
    );

    await vi.waitFor(() => expect(screen.getByTestId("hidden").textContent).toBe("Delivery"));
  });
});
