import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { queryKeys } from "../../api/queryKeys";
import type { TaskRunDetail, TasksLiveState } from "../../api/tasks";
import { deferredReply, jsonReply, withFakeFetch } from "../../test/fakeFetch";
import { renderWithQueryClient as render } from "../../test/renderWithQueryClient";
import { withFakeEventSource } from "../../test/fakeEventSource";
import { readChatDraft, setChatDraftText } from "../chat/chatSession";
import { useDesktopRequest } from "../desktopHost";
import {
  CODEX_RUN_ID,
  codexTranscript,
  reportFixture,
  RUN_ID,
  runDetailFixture,
  runsFixture,
  stateFixture,
} from "./taskFixtures";
import { TasksWorkspace } from "./TasksWorkspace";

const NOW = Date.parse("2026-10-31T17:00:00Z");

function open(path: string) {
  window.history.replaceState({}, "", path);
}

/** Shows the request the page's next title report hands Rhizome Desktop. */
function RequestProbe() {
  const request = useDesktopRequest();

  return <output aria-label="Desktop request">{JSON.stringify(request ?? null)}</output>;
}

function summaryRow(name: RegExp | string) {
  const label = within(screen.getByRole("region", { name: "Timeline" })).getByText(name);

  return label.closest("summary")!;
}

describe("TasksWorkspace", () => {
  const http = withFakeFetch();
  withFakeEventSource();

  beforeEach(() => {
    const report = reportFixture(NOW);

    for (const task of report.tasks) {
      http.json(
        "GET",
        `/api/tasks/chat/${encodeURIComponent(task.id)}`,
        { error: "not found" },
        404,
      );
    }

    http
      .json("GET", "/api/tasks", report)
      .json("GET", "/api/tasks/state", stateFixture(NOW))
      .json("GET", "/api/tasks/runs", { runs: runsFixture(NOW) })
      .json("GET", `/api/tasks/runs/${RUN_ID}`, runDetailFixture(NOW));
  });

  afterEach(() => {
    vi.useRealTimers();
    open("/");
  });

  it("lists every registered task with its mode, cadence, last outcome, due time, and inbox state", async () => {
    open("/tasks");
    render(<TasksWorkspace />);

    const table = await screen.findByRole("table");
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows.map((row) => within(row).getByRole("rowheader").textContent)).toEqual([
      "Docs drift check",
      "Dependency updates",
      "Flaky test triage",
      "Changelog draft",
    ]);

    expect(screen.getByText(/1 failed run/)).toBeVisible();
    const docs = within(rows[0]!);
    expect(docs.getByText("Auto")).toBeInTheDocument();
    expect(docs.getByText("1 day")).toBeInTheDocument();
    expect(docs.getByText("Branch ready")).toBeInTheDocument();
    expect(docs.getByText("Ready for review")).toBeInTheDocument();
    expect(within(rows[1]!).getByText("Due now")).toBeInTheDocument();
    // An item that needs a person is one action, not a second red state.
    expect(within(rows[2]!).getByRole("link", { name: "Review failed run" })).toHaveAttribute(
      "href",
      "/tasks/flaky-tests",
    );
    expect(within(rows[3]!).getByText("Checked, no work needed")).toBeInTheDocument();

    const rail = screen.getByRole("navigation", { name: "Tasks" });
    expect(within(rail).getByRole("button", { name: /All tasks/ })).toHaveAttribute(
      "aria-current",
      "page",
    );
    fireEvent.click(within(rail).getByRole("button", { name: /Flaky test triage/ }));
    expect(window.location.pathname).toBe("/tasks/flaky-tests");
  });

  it("shows the desktop blocker in place of countdowns and checks the connection", async () => {
    const report = reportFixture(NOW);
    http.json("GET", "/api/tasks", {
      ...report,
      runHere: true,
      tasks: [
        {
          ...report.tasks[0],
          blockedBy: "no-host",
          nextDue: new Date(Date.now() + 1800000).toISOString(),
        },
      ],
    });
    open("/tasks");
    render(<TasksWorkspace />);
    expect(await screen.findByText("Desktop isn't running tasks here")).toBeVisible();
    expect(within(screen.getByRole("table")).getByText("Desktop disconnected")).toBeVisible();
    expect(screen.queryByText(/Next run|in 30 minutes/i)).toBeNull();
    http.json("GET", "/api/tasks", report);
    fireEvent.click(screen.getByText("Check connection"));
    await waitFor(() => expect(screen.queryByText("Check connection")).toBeNull());
  });

  it("updates the vault delivery default independently of task mode", async () => {
    http.json("POST", "/api/tasks/default-land", {});
    open("/tasks");
    render(<TasksWorkspace />);
    fireEvent.change(await screen.findByRole("combobox", { name: /Delivery default/ }), {
      target: { value: "in-place" },
    });
    await waitFor(() =>
      expect(http.requests("POST", "/api/tasks/default-land")[0]?.body).toBe(
        '{"defaultLand":"in-place"}',
      ),
    );
  });

  it("reads across tasks and returns from the selected run", async () => {
    open("/tasks/runs");
    render(<TasksWorkspace />);
    const row = await screen.findByRole("button", { name: /Docs drift check.*Branch ready/ });
    expect(http.requests("GET", "/api/tasks/runs")[0]?.query.has("task")).toBe(false);
    fireEvent.click(row);
    expect(window.location.pathname).toBe(`/tasks/docs-drift/runs/${RUN_ID}`);
    fireEvent.click(await screen.findByRole("button", { name: "Hide details" }));
    expect(screen.queryByRole("region", { name: "Result" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(await screen.findByRole("region", { name: "Result" })).toBeVisible();
    fireEvent.click(screen.getAllByRole("button", { name: "All runs" }).at(-1)!);
    expect(window.location.pathname).toBe("/tasks/runs");
  });

  it("keeps the selected run and its draft when new history arrives", async () => {
    open("/tasks/docs-drift");
    const { queryClient } = render(<TasksWorkspace />);
    await screen.findByText(/This run ·/);
    const input = screen.getByRole("textbox", { name: "Message task" });
    fireEvent.change(input, { target: { value: "Question about the original run" } });
    const runs = runsFixture(NOW);
    const newer = { ...runs[0]!, id: "newer" };
    http.json("GET", "/api/tasks/runs/newer", { ...runDetailFixture(NOW), run: newer });
    act(() =>
      queryClient.setQueryData(queryKeys.tasks.runs("docs-drift"), { runs: [newer, ...runs] }),
    );
    await waitFor(() =>
      expect(screen.getAllByRole("button", { name: /Ready.*Branch ready/ })).toHaveLength(2),
    );
    expect(input).toHaveValue("Question about the original run");
    fireEvent.click(screen.getAllByRole("button", { name: /Ready.*Branch ready/ })[0]!);
    expect(input).toHaveValue("");
    fireEvent.change(input, { target: { value: "Different question" } });
    fireEvent.click(screen.getAllByRole("button", { name: /Ready.*Branch ready/ })[1]!);
    expect(input).toHaveValue("Question about the original run");
  });

  it("shows the stored task conversation without creating a new session", async () => {
    const session = {
      id: "existing",
      title: "Docs",
      scheduledTaskId: "docs-drift",
      turnRunning: false,
    };

    const snapshot = {
      session,
      messages: [
        {
          id: 1,
          sessionId: "existing",
          role: "user",
          content: "Check those links.",
          createdAt: new Date(NOW).toISOString(),
          taskRunRef: { scope: "future", taskId: "docs-drift" },
        },
      ],
      events: [],
    };

    http
      .json("GET", "/api/tasks/chat/docs-drift", snapshot)
      .json("GET", "/api/agent/sessions/existing", snapshot);
    open("/tasks/docs-drift");
    render(<TasksWorkspace />);
    expect(await screen.findByText("Check those links.")).toBeVisible();
    expect(screen.getByText("Future runs")).toBeVisible();
    fireEvent.click(screen.getByText("Open in sidebar"));
    expect(await screen.findByText("In sidebar")).toBeVisible();
    expect(http.count("POST", "/api/tasks/chat/docs-drift")).toBe(0);
  });

  it("answers pending approval requests and interrupts a running turn in task chat", async () => {
    const session = {
      id: "task-chat-1",
      title: "Docs drift check",
      scheduledTaskId: "docs-drift",
      turnRunning: true,
    };

    const snapshot = {
      session,
      messages: [],
      events: [
        {
          id: 7,
          sessionId: "task-chat-1",
          type: "approval-requested",
          createdAt: new Date(NOW).toISOString(),
          result: {
            requestId: "req-1",
            name: "Run command",
            command: "git diff",
            reason: "Inspect changes",
          },
        },
      ],
    };

    http
      .json("GET", "/api/tasks/chat/docs-drift", snapshot)
      .json("GET", "/api/agent/sessions/task-chat-1", snapshot)
      .json("GET", "/api/agent/sessions/task-chat-1/tree", { nodes: [], pending: [], cursor: 7 })
      .json("POST", "/api/agent/sessions/task-chat-1/requests/req-1", { responded: true })
      .json("POST", "/api/agent/sessions/task-chat-1/interrupt", { interrupted: true });
    open("/tasks/docs-drift");
    render(<TasksWorkspace />);

    const dock = await screen.findByRole("region", { name: "Needs your attention" });
    fireEvent.click(within(dock).getByRole("button", { name: "Allow" }));
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/task-chat-1/requests/req-1")).toBe(1),
    );

    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/task-chat-1/interrupt")).toBe(1),
    );
  });

  it("drafts a new task with the vault default delivery mode without overwriting existing chat drafts", async () => {
    setChatDraftText("new", "Existing blank draft");
    http.json("GET", "/api/tasks", {
      ...reportFixture(NOW),
      ref: "origin/main",
      defaultLand: "in-place",
    });
    open("/tasks");
    render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Draft new task" }));
    expect(window.location.pathname).toBe("/agent");
    expect(window.location.search).toBe("?session=");
    const draftKey = String(window.history.state?.draftKey ?? "");
    expect(draftKey).toMatch(/^new:task-draft-/);
    expect(readChatDraft(draftKey).text).toContain("land: in-place");
    expect(readChatDraft(draftKey).text).toContain("origin/main");
    expect(readChatDraft("new").text).toBe("Existing blank draft");
  });

  it("counts failed last runs with a plural label in the header", async () => {
    const report = reportFixture(NOW);

    http.json("GET", "/api/tasks", {
      ...report,
      tasks: report.tasks.map((task) =>
        task.lastRun ? { ...task, lastRun: { ...task.lastRun, outcome: "failed" } } : task,
      ),
    });
    open("/tasks");
    render(<TasksWorkspace />);
    expect(await screen.findByText(/4 failed runs/)).toBeVisible();
  });

  it("shows a new-task announcement and dismisses it", async () => {
    const state = stateFixture(NOW);

    const announcement = {
      ...state.items[0]!,
      id: "12",
      task: "changelog",
      kind: "announcement",
      state: "due",
      summary: 'New task "Changelog draft" runs every 1d in auto mode. Drafts release notes.',
    };

    http.json("GET", "/api/tasks/state", { ...state, items: [...state.items, announcement] });
    http.json("POST", "/api/tasks/items/12/done", {});
    open("/tasks");
    render(<TasksWorkspace />);

    // The notice folds into the task's row: a New tag, with schedule and purpose behind a toggle.
    const row = (await screen.findByRole("rowheader", { name: /Changelog draft/ })).closest("tr")!;
    expect(within(row).getByText("New definition")).toBeVisible();
    expect(screen.queryByText(/Drafts release notes/)).toBeNull();
    fireEvent.click(within(row).getByRole("button", { name: "What it does" }));
    expect(screen.getByText("Runs every 1 day in Off mode. Drafts release notes.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

    await waitFor(() => expect(http.count("POST", "/api/tasks/items/12/done")).toBe(1));
  });

  it("shows a scheduled task's schedule in its row and announcement", async () => {
    const report = reportFixture(NOW);
    const state = stateFixture(NOW);
    http.json("GET", "/api/tasks", {
      ...report,
      tasks: report.tasks.map((task) =>
        task.id === "changelog" ? { ...task, every: "", schedule: "weekdays at 05:00" } : task,
      ),
    });
    http.json("GET", "/api/tasks/state", {
      ...state,
      items: [
        ...state.items,
        {
          ...state.items[0]!,
          id: "12",
          task: "changelog",
          kind: "announcement",
          state: "due",
          summary:
            'New task "Changelog draft" runs weekdays at 05:00 in auto mode. Drafts release notes.',
        },
      ],
    });
    open("/tasks");
    render(<TasksWorkspace />);

    const row = (await screen.findByRole("rowheader", { name: /Changelog draft/ })).closest("tr")!;
    expect(within(row).getByText("weekdays at 05:00")).toBeVisible();
    fireEvent.click(within(row).getByRole("button", { name: "What it does" }));
    expect(
      screen.getByText("Runs weekdays at 05:00 in Off mode. Drafts release notes."),
    ).toBeVisible();
  });

  it("reloads the task's history after an item action", async () => {
    http.json("POST", "/api/tasks/items/9/skip", {});
    open("/tasks/dependency-updates");
    render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Skip" }));
    const before = http.count("GET", "/api/tasks/runs");

    await waitFor(() => expect(http.count("POST", "/api/tasks/items/9/skip")).toBe(1));
    await waitFor(() => expect(http.count("GET", "/api/tasks/runs")).toBeGreaterThan(before));
  });

  it("keeps open work of a removed task reachable", async () => {
    const state = stateFixture(NOW);

    const orphan = {
      ...state.items[0]!,
      id: "13",
      task: "retired-task",
      kind: "task",
      state: "ready",
      summary: "Retired task left a branch",
      worktree: "/repo/.rhizome/task-state/worktrees/retired-task-2026-10-30",
    };

    http.json("GET", "/api/tasks/state", { ...state, items: [...state.items, orphan] });
    http.json("POST", "/api/tasks/items/13/discard", {});
    open("/tasks");
    render(<TasksWorkspace />);

    expect(await screen.findByText("Retired task left a branch")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));

    await waitFor(() => expect(http.count("POST", "/api/tasks/items/13/discard")).toBe(1));

    http.json("POST", "/api/tasks/items/13/done", { error: "a task run is in progress" }, 409);
    fireEvent.click(screen.getByRole("button", { name: "Dismiss notice" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("a task run is in progress");
  });

  it("pauses and resumes all background work", async () => {
    http.json("GET", "/api/tasks", { ...reportFixture(NOW), paused: true });
    http.json("GET", "/api/tasks/state", { ...stateFixture(NOW), paused: true });
    http.json("POST", "/api/tasks/resume", {});
    open("/tasks");
    render(<TasksWorkspace />);

    expect(await screen.findByText(/Background work is paused/)).toBeVisible();
    fireEvent.click(screen.getAllByRole("button", { name: "Resume all" })[0]!);
    await waitFor(() => expect(http.count("POST", "/api/tasks/resume")).toBe(1));
  });

  it("says when a timed pause lifts", async () => {
    http.json("GET", "/api/tasks", {
      ...reportFixture(NOW),
      paused: true,
      pausedUntil: "2026-11-01T09:00:00Z",
    });
    http.json("GET", "/api/tasks/state", { ...stateFixture(NOW), paused: true });
    open("/tasks");
    render(<TasksWorkspace />);

    expect(await screen.findByText(/Background work is paused until Nov 1/)).toBeVisible();
  });

  it("turns running tasks on this machine on and off", async () => {
    http.json("GET", "/api/tasks", { ...reportFixture(NOW), runHere: false });
    http.json("POST", "/api/tasks/machine", {});
    open("/tasks");
    render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("checkbox", { name: "Run tasks on this machine" }));
    await waitFor(() => expect(http.count("POST", "/api/tasks/machine")).toBe(1));
    expect(http.requests("POST", "/api/tasks/machine")[0]?.body).toBe('{"runHere":true}');
  });

  it("hides the machine setting when this Rhizome cannot tell", async () => {
    open("/tasks");
    render(<TasksWorkspace />);

    await screen.findByRole("table");
    expect(screen.queryByRole("checkbox", { name: "Run tasks on this machine" })).toBeNull();
  });

  it("shows run history newest first, with not-needed checks as quiet single lines", async () => {
    open("/tasks/docs-drift");
    render(<TasksWorkspace />);

    const history = await screen.findByRole("region", { name: "Run history" });
    const rows = await within(history).findAllByRole("button");
    expect(
      rows.map(
        (row) =>
          within(row).getByText(/Ready|Not needed|No changes|Failed|Interrupted/).textContent,
      ),
    ).toEqual(["Ready", "Not needed", "Not needed", "No changes", "Failed", "Interrupted"]);
    expect(rows[1]).toHaveClass("is-quiet");
    expect(within(rows[1]!).queryByText(/tok/)).not.toBeInTheDocument();
    expect(within(rows[0]!).getByText("48,210 tok")).toBeInTheDocument();
    expect(http.requests("GET", "/api/tasks/runs")[0]?.query.get("task")).toBe("docs-drift");

    // The newest run with work opens beside the history.
    expect(rows[0]).toHaveAttribute("aria-current", "true");
    http.json("GET", "/api/tasks/runs/20261028T140004Z-9b2d7e10", {
      run: runsFixture(NOW)[3]!,
      events: [],
      next: 0,
    } satisfies TaskRunDetail);
    fireEvent.click(rows[3]!);
    expect(window.location.pathname).toBe("/tasks/docs-drift/runs/20261028T140004Z-9b2d7e10");
    expect(await screen.findByText("This run recorded nothing.")).toBeVisible();
  });

  it("pins a Claude run's result and keeps every block collapsed until opened", async () => {
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    const result = await screen.findByRole("region", { name: "Result" });
    expect(within(result).getAllByText("docs/reference/indexing.md").length).toBeGreaterThan(0);
    expect(within(result).getByText(/Replaced the removed/)).toBeInTheDocument();
    expect(within(result).getByText("rzm/docs-drift/2026-10-31")).toBeInTheDocument();
    expect(within(result).getByText("48,210")).toBeInTheDocument();
    expect(within(result).getByRole("button", { name: "Copy worktree path" })).toBeInTheDocument();
    expect(
      screen.getByText("Ready", { selector: ".task-run__head .status-mark__label" }),
    ).toBeVisible();
    expect(screen.getByText(/· 4m 28s/)).toBeInTheDocument();

    const timeline = screen.getByRole("region", { name: "Timeline" });
    // The final message is pinned, not repeated in the timeline.
    expect(within(timeline).queryByText(/Replaced the removed/)).not.toBeInTheDocument();
    expect(within(timeline).getAllByRole("article", { name: "Agent message" })).toHaveLength(2);
    expect(within(timeline).getByText("Retrying: Overloaded (529); retrying in 4s")).toBeVisible();

    // Collapsed: summaries only.
    for (const details of timeline.querySelectorAll("details"))
      expect(details).not.toHaveAttribute("open");
    expect(
      within(timeline).queryByText(/hub_test|docs\/reference\/indexing.md:44/),
    ).not.toBeInTheDocument();
    expect(within(timeline).queryByText(/I should confirm the flag/)).not.toBeInTheDocument();

    const rg = summaryRow("rg -n -- '--legacy-index' cmd pkg docs README.md");
    expect(within(rg).getByText("exit 0")).toBeInTheDocument();
    expect(within(rg).getByText("1.4s")).toBeInTheDocument();
    fireEvent.click(rg);
    expect(await within(timeline).findByText(/docs\/reference\/indexing.md:44/)).toBeVisible();

    const validate = summaryRow("rzm validate docs/reference");
    expect(within(validate).getByText("exit 1")).toBeInTheDocument();

    fireEvent.click(summaryRow("Thinking"));
    expect(
      await within(timeline).findByText(/I should confirm the flag is really gone/),
    ).toBeVisible();

    fireEvent.click(summaryRow("Read"));
    expect(
      await within(timeline).findByText(/"file_path": "docs\/reference\/indexing.md"/),
    ).toBeVisible();

    fireEvent.click(summaryRow("Changed"));
    expect((await within(timeline).findAllByText(/rzm index --rebuild/))[0]).toBeVisible();

    fireEvent.click(summaryRow("Check stderr"));
    expect(await within(timeline).findByText(/found --legacy-index in 3 notes/)).toBeVisible();
  });

  it("renders a Codex transcript: output in result.output, string tool input, failed turn, truncation", async () => {
    const start = NOW - 60_000;
    const run = { ...runsFixture(NOW)[4]!, id: CODEX_RUN_ID, task: "flaky-tests" };
    http.json("GET", "/api/tasks/runs", { runs: [run] });
    http.json("GET", `/api/tasks/runs/${CODEX_RUN_ID}`, {
      run,
      events: codexTranscript(start),
      next: 4096,
    } satisfies TaskRunDetail);
    open(`/tasks/flaky-tests/runs/${CODEX_RUN_ID}`);
    render(<TasksWorkspace />);

    const timeline = await screen.findByRole("region", { name: "Timeline" });
    const command = await within(timeline).findByText(/go test \.\/pkg\/vault\/watchhub/);
    const summary = command.closest("summary")!;
    expect(within(summary).getByText("exit 1")).toBeInTheDocument();
    expect(within(summary).getByText("38s")).toBeInTheDocument();
    fireEvent.click(summary);
    expect(await within(timeline).findByText(/got 2 events, want 1/)).toBeVisible();
    expect(within(timeline).getByText(/Output truncated at 16 KB/)).toBeVisible();
    expect(within(timeline).getByText("in /tmp/wt/flaky-tests")).toBeVisible();

    const tool = summaryRow("rhizome/search");
    expect(within(tool).getByText("watch hub debounce")).toBeInTheDocument();
    fireEvent.click(tool);
    expect(await within(timeline).findByText(/"limit": 5/)).toBeVisible();

    fireEvent.click(summaryRow("Changed"));
    expect(await within(timeline).findByText(/hub\.Debounce\(\)/)).toBeVisible();

    expect(within(timeline).getByText("Turn failed")).toBeVisible();
    expect(within(timeline).getByText(/reached its 10 MB limit/)).toBeVisible();
    expect(screen.getByText("Could not stabilise the test; see the failure above.")).toBeVisible();
  });

  it("follows a live run from `next`, keeps opened blocks open, and stops when it finishes", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const events = runDetailFixture(NOW).events;
    const running = { ...runsFixture(NOW)[0]!, outcome: "", at: "", stage: "agent" as const };
    let live: TasksLiveState = { ...stateFixture(NOW), running };
    http.on("GET", "/api/tasks/state", () => jsonReply(live));

    const finished = { run: runsFixture(NOW)[0]!, events: events.slice(8), next: 1200 };
    const firstPage = { run: running, events: events.slice(0, 4), next: 400, checkLog: "check ok" };
    const transcript = deferredReply<TaskRunDetail>();

    const pages = new Map<string, TaskRunDetail>([
      ["400", { run: running, events: events.slice(4, 8), next: 800 }],
      ["800", finished],
    ]);

    http.on("GET", `/api/tasks/runs/${RUN_ID}`, (request) =>
      request.query.get("after") === "0"
        ? transcript.promise
        : jsonReply(pages.get(request.query.get("after") ?? "") ?? { ...finished, events: [] }),
    );
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    const timeline = await screen.findByRole("region", { name: "Timeline" });
    expect(
      screen.getByText("Running", { selector: ".task-run__head .status-mark__label" }),
    ).toBeVisible();
    expect(within(timeline).getByRole("status", { name: "Loading the transcript" })).toBeVisible();
    transcript.resolve(firstPage);
    await within(timeline).findByText("Thinking");
    fireEvent.click(summaryRow("Thinking"));
    expect(await within(timeline).findByText(/I should confirm/)).toBeVisible();

    await act(() => vi.advanceTimersByTimeAsync(2_000));
    expect(await within(timeline).findByText("Read")).toBeInTheDocument();
    // The block opened before the poll is still open.
    expect(within(timeline).getByText(/I should confirm/)).toBeVisible();

    live = stateFixture(NOW);
    await act(() => vi.advanceTimersByTimeAsync(2_000));
    await waitFor(() =>
      expect(
        screen.getByText("Ready", { selector: ".task-run__head .status-mark__label" }),
      ).toBeVisible(),
    );
    expect(within(timeline).getByText(/rzm validate docs\/reference/)).toBeInTheDocument();
    expect(
      http.requests("GET", `/api/tasks/runs/${RUN_ID}`).map((r) => r.query.get("after")),
    ).toEqual(["0", "400", "800"]);

    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(http.count("GET", `/api/tasks/runs/${RUN_ID}`)).toBe(3);
  });

  it("finishes a run that started and ended between live-state polls", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const finished = runsFixture(NOW)[0]!;
    const unfinished = { ...finished, outcome: "", at: "" };
    let detail: TaskRunDetail = { run: unfinished, events: [], next: 0 };
    http.on("GET", `/api/tasks/runs/${RUN_ID}`, () => jsonReply(detail));
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    expect(
      await screen.findByText("Running", { selector: ".task-run__head .status-mark__label" }),
    ).toBeVisible();
    detail = runDetailFixture(NOW);
    await act(() => vi.advanceTimersByTimeAsync(2_100));

    expect(
      await screen.findByText("Ready", { selector: ".task-run__head .status-mark__label" }),
    ).toBeVisible();
  });

  it("keeps the transcript and offers Retry when a later read fails", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const running = { ...runsFixture(NOW)[0]!, outcome: "", at: "" };
    let fail = false;
    http.on("GET", `/api/tasks/runs/${RUN_ID}`, () =>
      fail
        ? jsonReply({ error: "runtime restarting" }, 503)
        : jsonReply({ run: running, events: runDetailFixture(NOW).events.slice(0, 4), next: 400 }),
    );
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    const timeline = await screen.findByRole("region", { name: "Timeline" });
    await waitFor(() => expect(summaryRow("Thinking")).toBeInTheDocument());
    fail = true;
    await act(() => vi.advanceTimersByTimeAsync(2_100));

    expect(await within(timeline).findByText(/Could not refresh this run/)).toBeVisible();
    expect(summaryRow("Thinking")).toBeInTheDocument();
  });

  it("offers an earlier attempt's own item actions when its run is selected", async () => {
    const failedID = "20261027T140003Z-5e5e1f00";
    const state = stateFixture(NOW);

    const earlier = {
      ...state.items.find((item) => item.id === "7")!,
      id: "5",
      state: "needs-attention",
      reason: "agent run failed",
    };

    http.json("GET", "/api/tasks/state", { ...state, items: [...state.items, earlier] });
    http.json("GET", "/api/tasks/runs", {
      runs: runsFixture(NOW).map((run) => (run.id === failedID ? { ...run, item: "5" } : run)),
    });
    http.json("GET", `/api/tasks/runs/${failedID}`, { ...runDetailFixture(NOW), events: [] });
    open(`/tasks/docs-drift/runs/${failedID}`);
    render(<TasksWorkspace />);

    // Item 7 is ready (no Run); item 5 needs attention, so Run is offered.
    expect(await screen.findByRole("button", { name: "Run" })).toBeVisible();
  });

  it("polls live state after Run until the launched run appears", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const launchedAt = new Date(NOW).toISOString();
    let live = stateFixture(NOW);
    http.on("GET", "/api/tasks/state", () => jsonReply(live));
    http.json("POST", "/api/tasks/items/9/run", { launchedAt });
    open("/tasks/dependency-updates");
    render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    await waitFor(() => expect(http.count("POST", "/api/tasks/items/9/run")).toBe(1));
    expect(await screen.findByText("Starting the run…")).toBeVisible();
    const afterLaunch = http.count("GET", "/api/tasks/state");

    await act(() => vi.advanceTimersByTimeAsync(4_100));
    expect(http.count("GET", "/api/tasks/state")).toBeGreaterThanOrEqual(afterLaunch + 2);

    // The run shows up, then finishes: polling falls back to the idle rate.
    live = {
      ...live,
      recent: [
        {
          id: "20261031T170001Z-00000001",
          task: "dependency-updates",
          startedAt: launchedAt,
          at: launchedAt,
          outcome: "notified",
        },
        ...live.recent,
      ],
    };
    await act(() => vi.advanceTimersByTimeAsync(2_100));
    await waitFor(() => expect(screen.queryByText("Starting the run…")).not.toBeInTheDocument());
    const settled = http.count("GET", "/api/tasks/state");
    await act(() => vi.advanceTimersByTimeAsync(20_000));
    expect(http.count("GET", "/api/tasks/state")).toBe(settled);
  });

  it("runs a task that has no inbox item from Run now", async () => {
    http.json("POST", "/api/tasks/run/changelog", {
      launchedAt: new Date(NOW).toISOString(),
      item: "12",
    });
    open("/tasks/changelog");
    const { unmount } = render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Run now" }));
    await waitFor(() => expect(http.count("POST", "/api/tasks/run/changelog")).toBe(1));
    unmount();

    // A task with an open item runs from the item instead.
    open("/tasks/dependency-updates");
    render(<TasksWorkspace />);
    expect(await screen.findByRole("button", { name: "Run" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Run now" })).not.toBeInTheDocument();
  });

  it("stops awaiting a launch after 30 seconds", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    http.json("POST", "/api/tasks/items/9/run", { launchedAt: new Date(NOW).toISOString() });
    open("/tasks/dependency-updates");
    render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    expect(await screen.findByText("Starting the run…")).toBeVisible();
    await act(() => vi.advanceTimersByTimeAsync(31_000));
    expect(screen.queryByText("Starting the run…")).not.toBeInTheDocument();
    const stopped = http.count("GET", "/api/tasks/state");
    await act(() => vi.advanceTimersByTimeAsync(20_000));
    expect(http.count("GET", "/api/tasks/state")).toBe(stopped);
  });

  it("shows a refused Run and a launch error on the item", async () => {
    http.json(
      "POST",
      "/api/tasks/items/9/run",
      { error: "a task run is in progress in this repository; try again when it finishes" },
      409,
    );
    open("/tasks/dependency-updates");
    const { unmount } = render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "a task run is in progress in this repository; try again when it finishes",
    );
    unmount();

    const state = stateFixture(NOW);
    http.json("GET", "/api/tasks/state", {
      ...state,
      items: state.items.map((item) =>
        item.id === "9" ? { ...item, launchError: "rzm: executable not found" } : item,
      ),
    });
    render(<TasksWorkspace />);
    expect(
      await screen.findByText("The run could not start: rzm: executable not found"),
    ).toBeVisible();
  });

  it("offers only the actions an item's state allows, and sets the mode", async () => {
    http.json("POST", "/api/tasks/items/8/discard", {});
    http.json("POST", "/api/tasks/modes/flaky-tests", {});
    open("/tasks/flaky-tests");
    render(<TasksWorkspace />);

    const item = await screen.findByRole("region", { name: "Inbox item" });
    expect(
      within(item)
        .getAllByRole("button")
        .map((button) => button.textContent),
    ).toEqual(["Run", "Snooze…", "Discard", "Dismiss notice"]);
    fireEvent.click(within(item).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(http.count("POST", "/api/tasks/items/8/discard")).toBe(1));

    const mode = screen.getByRole("group", { name: "Mode" });
    expect(within(mode).getByRole("button", { name: "Auto" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    fireEvent.click(within(mode).getByRole("button", { name: /Default/ }));
    await waitFor(() => expect(http.count("POST", "/api/tasks/modes/flaky-tests")).toBe(1));
    expect(http.requests("POST", "/api/tasks/modes/flaky-tests")[0]?.body).toBe(
      '{"mode":"default"}',
    );

    http.json(
      "POST",
      "/api/tasks/modes/flaky-tests",
      { error: "mode must be auto, notify, or off" },
      400,
    );
    const off = within(mode).getByRole("button", { name: "Off" });
    await waitFor(() => expect(off).toBeEnabled());
    fireEvent.click(off);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not change the mode: mode must be auto, notify, or off",
    );
  });

  it("keeps run drafts separate from future instructions and sends the selected scope", async () => {
    open(`/tasks/docs-drift/runs/${RUN_ID}`);

    const session = {
      id: "private",
      turnRunning: false,
      title: "Docs",
      scheduledTaskId: "docs-drift",
    };

    const snapshot = { session, messages: [], events: [] };
    http
      .json("POST", "/api/tasks/chat/docs-drift", snapshot)
      .json("GET", "/api/agent/sessions/private", snapshot)
      .json("POST", "/api/agent/sessions/private/messages", { session });
    render(<TasksWorkspace />);
    const input = await screen.findByRole("textbox", { name: "Message task" });
    fireEvent.change(input, { target: { value: "Run question" } });
    fireEvent.click(screen.getByText("Future runs (instructions)"));
    expect(input).toHaveValue("");
    fireEvent.change(input, { target: { value: "Future idea" } });
    fireEvent.click(screen.getByText(/This run ·/));
    expect(input).toHaveValue("Run question");
    expect(http.count("POST", "/api/tasks/chat/docs-drift")).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    const messages = () =>
      http
        .requests("POST", "/api/agent/sessions/private/messages")
        .map((req) => JSON.parse(req.body!));

    await waitFor(() =>
      expect(messages()[0]?.taskRunRef).toEqual({
        scope: "run",
        taskId: "docs-drift",
        runId: RUN_ID,
      }),
    );
    fireEvent.click(screen.getByText("Future runs (instructions)"));
    expect(input).toHaveValue("Future idea");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() =>
      expect(messages()[1]?.taskRunRef).toEqual({ scope: "future", taskId: "docs-drift" }),
    );
    expect(http.count("POST", "/api/tasks/chat/docs-drift")).toBe(1);
  });

  it("offers Start and Open worktree only in Rhizome Desktop, and hands them to the app", async () => {
    const worktree = "/repo/.rhizome/task-state/worktrees/flaky-tests-2026-10-31";

    const withWorktree = <T extends { id: string; worktree?: string }>(item: T) =>
      item.id === "8" ? { ...item, worktree } : item;

    const report = reportFixture(NOW);

    http
      .json("GET", "/api/tasks", {
        ...report,
        tasks: report.tasks.map((task) =>
          task.item ? { ...task, item: withWorktree(task.item) } : task,
        ),
      })
      .json("GET", "/api/tasks/state", {
        ...stateFixture(NOW),
        items: stateFixture(NOW).items.map(withWorktree),
      });

    const buttons = async (path: string) => {
      open(path);

      const view = render(
        <>
          <TasksWorkspace />
          <RequestProbe />
        </>,
      );

      const item = await screen.findByRole("region", { name: "Inbox item" });

      const labels = within(item)
        .getAllByRole("button")
        .map((button) => button.textContent);

      return { item, labels, view };
    };

    // A browser keeps only the worktree path and its copy button.
    const browser = await buttons("/tasks/flaky-tests");

    expect(browser.labels).toEqual(["Run", "Snooze…", "Discard", "Dismiss notice"]);
    browser.view.unmount();

    window.__RHIZOME_DESKTOP__ = true;

    try {
      const attention = await buttons("/tasks/flaky-tests");

      expect(attention.labels).toEqual([
        "Run",
        "Start",
        "Open worktree",
        "Snooze…",
        "Discard",
        "Dismiss notice",
      ]);

      const request = () =>
        JSON.parse(screen.getByRole("status", { name: "Desktop request" }).textContent!);

      fireEvent.click(within(attention.item).getByRole("button", { name: "Start" }));

      const started = request();

      expect(started).toEqual({ action: "startTask", item: "8", n: started.n });
      fireEvent.click(within(attention.item).getByRole("button", { name: "Open worktree" }));
      expect(request()).toEqual({ action: "openTaskWorktree", path: worktree, n: started.n + 1 });
      attention.view.unmount();

      // A ready item has nothing to start; a due one has no worktree yet.
      const ready = await buttons("/tasks/docs-drift");

      expect(ready.labels).toEqual(["Open worktree", "Snooze…", "Discard", "Dismiss notice"]);
      ready.view.unmount();

      const due = await buttons("/tasks/dependency-updates");

      expect(due.labels).toEqual(["Run", "Start", "Snooze…", "Skip", "Dismiss notice"]);
    } finally {
      delete window.__RHIZOME_DESKTOP__;
    }
  });

  it("offers no prompt actions on an item from a task without a prompt", async () => {
    const report = reportFixture(NOW);

    http.json("GET", "/api/tasks", {
      ...report,
      tasks: report.tasks.map((task) =>
        task.id === "dependency-updates" ? { ...task, checkOnly: true } : task,
      ),
    });
    window.__RHIZOME_DESKTOP__ = true;

    try {
      open("/tasks/dependency-updates");
      render(<TasksWorkspace />);

      const item = await screen.findByRole("region", { name: "Inbox item" });

      expect(
        within(item)
          .getAllByRole("button")
          .map((button) => button.textContent),
      ).toEqual(["Snooze…", "Skip", "Dismiss notice"]);
    } finally {
      delete window.__RHIZOME_DESKTOP__;
    }
  });

  it("reports an interrupted run once the run lock holder is gone", async () => {
    const running = { ...runsFixture(NOW)[0]!, outcome: "", stage: "agent" as const };
    http.json("GET", "/api/tasks/state", { ...stateFixture(NOW), running, stale: true });
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    expect(
      await screen.findByText("Interrupted", { selector: ".task-run__head .status-mark__label" }),
    ).toBeVisible();
  });

  it("labels the run in progress in history when the runs list already has it", async () => {
    const running = { ...runsFixture(NOW)[0]!, outcome: "", stage: "agent" as const };
    http.json("GET", "/api/tasks/state", { ...stateFixture(NOW), running, stale: true });
    http.json("GET", "/api/tasks/runs", { runs: [running, ...runsFixture(NOW).slice(1)] });
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    const history = await screen.findByRole("region", { name: "Run history" });
    const row = await waitFor(() => history.querySelector<HTMLElement>(".is-selected")!);

    expect(within(row).getByText("Interrupted")).toBeVisible();
  });

  it("shows check stderr written after the run view opened", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const running = { ...runsFixture(NOW)[0]!, outcome: "", stage: "check" as const };
    http.json("GET", "/api/tasks/state", { ...stateFixture(NOW), running });
    let checkLog = "scanning";
    http.on("GET", `/api/tasks/runs/${RUN_ID}`, () =>
      jsonReply({ run: running, events: [], next: 0, checkLog }),
    );
    open(`/tasks/docs-drift/runs/${RUN_ID}`);
    render(<TasksWorkspace />);

    fireEvent.click(await waitFor(() => summaryRow("Check stderr")));
    checkLog = "scanning\ncheck failed: no such file";
    await act(() => vi.advanceTimersByTimeAsync(2_100));

    expect(await screen.findByText(/check failed: no such file/)).toBeVisible();
  });

  it("keeps awaiting a retried launch while the item shows an earlier launch error", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const state = stateFixture(NOW);
    // Same second as the retry: only sub-second precision tells them apart.
    const earlier = new Date(NOW + 100).toISOString();
    http.json("GET", "/api/tasks/state", {
      ...state,
      items: state.items.map((item) =>
        item.id === "9" ? { ...item, launchError: "busy", updated: earlier } : item,
      ),
    });
    http.json("POST", "/api/tasks/items/9/run", {
      launchedAt: new Date(NOW + 700).toISOString(),
    });
    open("/tasks/dependency-updates");
    render(<TasksWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    expect(await screen.findByText("Starting the run…")).toBeVisible();
    await act(() => vi.advanceTimersByTimeAsync(4_100));

    expect(screen.getByText("Starting the run…")).toBeVisible();
  });

  it("explains an empty registry and a load failure", async () => {
    http.json("GET", "/api/tasks", { ...reportFixture(NOW), tasks: [] });
    open("/tasks");
    const { unmount } = render(<TasksWorkspace />);
    expect(await screen.findByRole("heading", { name: "No tasks are registered" })).toBeVisible();
    unmount();

    http.json("GET", "/api/tasks", { error: "state.json is unreadable" }, 500);
    render(<TasksWorkspace />);
    expect(await screen.findByRole("heading", { name: "Could not load tasks" })).toBeVisible();
    expect(screen.getByText("state.json is unreadable")).toBeVisible();
  });

  it("auto-selects the first run without hiding an active instructions draft", async () => {
    http.json("GET", "/api/tasks/runs", { runs: [] });
    open("/tasks/docs-drift");
    const { queryClient } = render(<TasksWorkspace />);

    const history = await screen.findByRole("region", { name: "Run history" });
    expect(await within(history).findByText(/No runs yet\./)).toBeVisible();
    const input = screen.getByRole("textbox", { name: "Message task" });
    fireEvent.change(input, { target: { value: "Also check README.md" } });

    const first = runsFixture(NOW)[0]!;
    act(() => queryClient.setQueryData(queryKeys.tasks.runs("docs-drift"), { runs: [first] }));

    const result = await screen.findByRole("region", { name: "Result" });
    expect(await within(result).findByText(/Replaced the removed/)).toBeVisible();
    expect(input).toHaveValue("Also check README.md");
    expect(screen.getByRole("button", { name: "Future runs (instructions)" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(screen.getByRole("button", { name: /This run ·/ })).toHaveAttribute(
      "aria-pressed",
      "false",
    );
  });
});
