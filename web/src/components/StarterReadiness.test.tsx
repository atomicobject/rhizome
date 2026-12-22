import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { publishVaultEvent } from "../query/vaultEvents";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { readyStatus, settingsWith } from "./AgentWorkspace.test-support";
import { ChatDrawer } from "./ChatDrawer";
import { setChatDraft } from "./chat/chatSession";
import { StarterReadiness, type StarterState } from "./StarterReadiness";
import { clearAllBackgroundActivities, getBackgroundActivities } from "./backgroundActivity";
import { draftText, typeDraft } from "../test/draftField";

afterEach(() => {
  vi.unstubAllGlobals();
  delete window.__RHIZOME_DESKTOP__;
});

function renderWith(state: StarterState[]) {
  const fetch = vi.fn(
    async () =>
      new Response(JSON.stringify(state), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
  );

  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  const view = render(
    <QueryClientProvider client={client}>
      <StarterReadiness />
    </QueryClientProvider>,
  );

  return { fetch, view, client };
}

const untrusted =
  "this repository is not trusted; run `rzm trust` in /tmp/kb to let its actions run";

it("offers one trust action, since trusting resumes setup, and keeps the raw reason in Details", async () => {
  window.__RHIZOME_DESKTOP__ = true;

  const { view, client } = renderWith([
    {
      module: "ao-kb",
      title: "AO Knowledge Base",
      state: "blocked",
      reason: untrusted,
      recovery: [
        { kind: "trust", label: "Trust this repository in Settings" },
        { kind: "retry", label: "Retry" },
      ],
    },
  ]);

  expect(
    await screen.findByRole("button", { name: "Trust this repository in Settings" }),
  ).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  expect(screen.getByRole("status")).not.toHaveTextContent("/tmp/kb");
  expect(screen.getByText(untrusted)).toBeInTheDocument();

  window.__RHIZOME_DESKTOP__ = false;
  view.rerender(
    <QueryClientProvider client={client}>
      <StarterReadiness />
    </QueryClientProvider>,
  );
  expect(screen.getByRole("status")).toHaveTextContent("run rzm trust in this repository");
  expect(screen.queryByRole("button")).not.toBeInTheDocument();
  view.unmount();
  client.clear();
});

it("keeps a failed run's raw error in Details and retries it", async () => {
  const error =
    "ao-kb/observe: exit status 1\nError [ERR_MODULE_NOT_FOUND]: Cannot find package 'yaml'";

  const { fetch, view, client } = renderWith([
    {
      module: "ao-kb",
      title: "AO Knowledge Base",
      state: "failed",
      reason: error,
      recovery: [{ kind: "retry", label: "Retry" }],
    },
  ]);

  expect(await screen.findByRole("status")).toHaveTextContent("AO Knowledge Base · Setup failed");
  expect(screen.getByRole("status")).not.toHaveTextContent("exit status 1");
  const details = screen.getByText("Details").closest("details")!;
  expect(within(details).getByText(/Cannot find package 'yaml'/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  await waitFor(() =>
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/starter-readiness/ao-kb",
      expect.objectContaining({ method: "POST", body: '{"kind":"retry"}' }),
    ),
  );
  view.unmount();
  client.clear();
});

it("keeps the actual blocker visible and posts the selected product through recovery", async () => {
  let state: StarterState[] = [
    {
      module: "ao-kb",
      title: "AO Knowledge Base",
      state: "required_input",
      reason: "Choose a product",
      recovery: [
        { kind: "choice", label: "Select product", input: "product", choices: ["alpha", "beta"] },
      ],
    },
  ];

  const fetch = vi.fn(async (_url: string, init?: RequestInit) => {
    if (init?.method === "POST")
      state = [{ module: "ao-kb", title: "AO Knowledge Base", state: "ready" }];

    return new Response(JSON.stringify(state), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  });

  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  const view = render(
    <QueryClientProvider client={client}>
      <StarterReadiness />
    </QueryClientProvider>,
  );

  expect(await screen.findByRole("status")).toBeInTheDocument();
  fireEvent.change(screen.getByRole("combobox"), { target: { value: "beta" } });
  fireEvent.click(screen.getByRole("button", { name: "Use this product" }));
  await waitFor(() =>
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/starter-readiness/ao-kb",
      expect.objectContaining({ method: "POST", body: '{"kind":"choice","value":"beta"}' }),
    ),
  );
  publishVaultEvent({ event: "starter-readiness.changed" });
  await waitFor(() => expect(screen.queryByRole("combobox")).not.toBeInTheDocument());
  state = [
    {
      module: "ao-kb",
      title: "AO Knowledge Base",
      state: "blocked",
      reason: "artifact and Artifact collide in existing.graphql",
    },
  ];
  publishVaultEvent({ event: "stream.reconnected" });
  expect(await screen.findByRole("status")).toHaveTextContent(
    "artifact and Artifact collide in existing.graphql",
  );
  view.unmount();
  client.clear();
});

describe("help with a setup blocker", () => {
  const http = withFakeFetch();

  const failed = (recovery: StarterState["recovery"]): StarterState[] => [
    {
      module: "ao-kb",
      title: "AO Knowledge Base",
      state: "failed",
      reason: "ao-kb/observe: exit status 1\nCannot find package 'yaml'",
      recovery,
    },
  ];

  const prompt =
    "Repair AO Knowledge Base setup. Keep authored notes and the version pin.\n\nRhizome reports AO Knowledge Base setup (module ao-kb) as failed.";

  beforeEach(() => {
    window.history.replaceState({}, "", "/ontology");
    http.json("GET", "/api/agent/settings", settingsWith(readyStatus));
  });

  it("drafts the repair in Chat for the person to edit, keeping their draft and sending nothing", async () => {
    http.json(
      "GET",
      "/api/v1/starter-readiness",
      failed([
        { kind: "retry", label: "Retry" },
        { kind: "repair", label: "Repair with chat", prompt },
      ]),
    );
    setChatDraft("half a thought  ");
    renderWithQueryClient(
      <>
        <StarterReadiness />
        <ChatDrawer />
      </>,
    );
    expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();

    fireEvent.click(await screen.findByRole("button", { name: "Repair with chat" }));
    const pane = await screen.findByRole("complementary", { name: "Chat" });
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    expect(draftText(composer)).toBe(`half a thought  \n\n${prompt}`);
    await waitFor(() => expect(composer).toHaveFocus());

    // Asking again does not stack a second copy.
    fireEvent.click(screen.getByRole("button", { name: "Repair with chat" }));
    expect(draftText(composer)).toBe(`half a thought  \n\n${prompt}`);

    typeDraft(composer, "Only fix the missing yaml package.");
    expect(draftText(composer)).toBe("Only fix the missing yaml package.");
    expect(http.requests("POST").map((request) => request.path)).toEqual([]);
  });

  it("offers no chat repair on the Agent page, which has no right pane", async () => {
    window.history.replaceState({}, "", "/agent");
    http.json(
      "GET",
      "/api/v1/starter-readiness",
      failed([
        { kind: "retry", label: "Retry" },
        { kind: "repair", label: "Repair with chat", prompt },
      ]),
    );
    renderWithQueryClient(<StarterReadiness />);
    expect(await screen.findByRole("button", { name: "Retry" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Repair with chat" })).toBeNull();
  });

  it("checks the engine, offers Prepare for a missing dependency, and never retries setup", async () => {
    http.json(
      "GET",
      "/api/v1/starter-readiness",
      failed([
        { kind: "retry", label: "Retry" },
        { kind: "engine", label: "Check engine", action: "engine-compatibility" },
      ]),
    );
    http.on("POST", "/api/v1/actions/ao-kb/engine-compatibility", (request) =>
      jsonReply(
        JSON.parse(request.body ?? "{}").prepare
          ? { status: "ok", result: { status: "compatible", message: "Prepared the AO compiler." } }
          : {
              status: "ok",
              result: {
                status: "dependency-missing",
                canPrepare: true,
                message: "The pinned AO compiler package is missing.",
              },
            },
      ),
    );
    renderWithQueryClient(<StarterReadiness />);

    fireEvent.click(await screen.findByRole("button", { name: "Check engine" }));
    expect(await screen.findByText("The pinned AO compiler package is missing.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Prepare pinned engine" }));
    expect(await screen.findByText("Prepared the AO compiler.")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Prepare pinned engine" })).toBeNull();

    expect(
      http.requests("POST").map((request) => [request.path, JSON.parse(request.body ?? "{}")]),
    ).toEqual([
      ["/api/v1/actions/ao-kb/engine-compatibility", { prepare: false }],
      ["/api/v1/actions/ao-kb/engine-compatibility", { prepare: true }],
    ]);
  });

  it("shows why an engine check was refused and offers no Prepare", async () => {
    http.json(
      "GET",
      "/api/v1/starter-readiness",
      failed([{ kind: "engine", label: "Check engine", action: "engine-compatibility" }]),
    );
    http.json("POST", "/api/v1/actions/ao-kb/engine-compatibility", {
      status: "refused",
      reason: "this repository is not trusted",
    });
    renderWithQueryClient(<StarterReadiness />);

    fireEvent.click(await screen.findByRole("button", { name: "Check engine" }));
    expect(await screen.findByText("this repository is not trusted")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Prepare pinned engine" })).toBeNull();
  });

  it("shows an incompatible engine diagnosis without offering preparation", async () => {
    http.json(
      "GET",
      "/api/v1/starter-readiness",
      failed([{ kind: "engine", label: "Check engine", action: "engine-compatibility" }]),
    );
    http.json("POST", "/api/v1/actions/ao-kb/engine-compatibility", {
      status: "ok",
      result: {
        status: "incompatible",
        message: "This starter does not support the recorded pin.",
      },
    });
    renderWithQueryClient(<StarterReadiness />);

    fireEvent.click(await screen.findByRole("button", { name: "Check engine" }));
    expect(
      await screen.findByText("This starter does not support the recorded pin."),
    ).toBeVisible();
    expect(screen.queryByRole("button", { name: "Prepare pinned engine" })).toBeNull();
  });

  it("routes routine working states to the background activity store instead of a banner", async () => {
    clearAllBackgroundActivities();
    http.json("GET", "/api/v1/starter-readiness", [
      {
        module: "ao-kb",
        title: "AO Knowledge Base",
        state: "working",
        reason: "Publishing the Knowledge Base index",
      },
    ] satisfies StarterState[]);

    const { unmount } = renderWithQueryClient(<StarterReadiness />);

    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(1));
    expect(getBackgroundActivities()[0]).toEqual({
      id: "starter:ao-kb",
      title: "AO Knowledge Base",
      detail: "Publishing the Knowledge Base index",
      source: "starter",
    });
    expect(screen.queryByLabelText("Starter setup")).toBeNull();

    unmount();
    expect(getBackgroundActivities()).toHaveLength(0);
  });
});
