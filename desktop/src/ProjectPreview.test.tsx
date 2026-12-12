import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { request, type ProjectSnapshot } from "./api";
import { ProjectPreview } from "./ProjectPreview";

vi.mock("./api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./api")>()),
  request: vi.fn(),
}));
const call = vi.mocked(request);

const id = "a".repeat(64);
const worktree = "/code/birdlog";
const snapshot: ProjectSnapshot = {
  root: worktree,
  notes: [
    { path: "README.md", title: "Birdlog", text: "Record birds in the field." },
    {
      path: "docs/sync-design.md",
      title: "Sync design",
      text: "Keep the newest edit, even if the older one reaches the server last.",
      links: [
        {
          path: "app/sync/merge.ts",
          kind: "code",
          line: 18,
          snippet: "export function mergeSighting(",
        },
        { path: "docs/photo-retries.md", kind: "note" },
      ],
    },
    {
      path: "docs/photo-retries.md",
      title: "Photo retries",
      text: "Try the upload again after five seconds.",
      clipped: true,
    },
  ],
};

function show(onSetup = vi.fn(), onCompare = vi.fn(), onTrusted = vi.fn()) {
  render(
    <ProjectPreview
      repository={id}
      worktree={worktree}
      onSetup={onSetup}
      onCompare={onCompare}
      onTrusted={onTrusted}
    />,
  );
  return { onSetup, onCompare, onTrusted };
}

// A returned mock would run as the test's cleanup, so return nothing.
beforeEach(() => {
  call.mockReset();
});

it("shows the project's own notes and follows their links to code and notes", async () => {
  call.mockResolvedValue(snapshot);
  show();

  expect(await screen.findByRole("heading", { name: "Sync design" })).toBeVisible();
  expect(call).toHaveBeenCalledExactlyOnceWith("preview", { id, worktree });
  expect(screen.getByText("Read-only preview")).toBeVisible();
  const links = within(screen.getByRole("complementary", { name: "Connections" }));
  expect(links.getByText("app/sync/merge.ts:18")).toBeVisible();
  expect(links.getByText("export function mergeSighting(")).toBeVisible();

  await userEvent.click(links.getByRole("button", { name: "Photo retries" }));
  expect(screen.getByRole("heading", { name: "Photo retries" })).toBeVisible();
  expect(screen.getByText("Try the upload again after five seconds.")).toBeVisible();
  expect(screen.getByText("This is the start of a longer note.")).toBeVisible();
  expect(screen.getByText(/No connections found in this preview/)).toBeVisible();
});

it("identifies a partial connection list and keeps an unavailable source location", async () => {
  call.mockResolvedValueOnce({
    root: worktree,
    notes: [
      {
        ...snapshot.notes[1],
        linksClipped: true,
        links: [
          { kind: "code", path: "app/sync/merge.ts", line: 8750 },
          { kind: "note", path: "README.md" },
        ],
      },
    ],
  });
  show();
  expect(await screen.findByText("Showing the first 2 connections.")).toBeVisible();
  expect(screen.getByText("app/sync/merge.ts:8750")).toBeVisible();
  expect(screen.getByText("Code unavailable in this preview.")).toBeVisible();
});

it("searches note text in memory without another request", async () => {
  call.mockResolvedValue(snapshot);
  show();
  const search = await screen.findByRole("searchbox", { name: "Search notes in birdlog" });
  const notes = within(screen.getByRole("navigation", { name: "Notes" }));

  await userEvent.type(search, "FIVE seconds");
  expect(notes.getAllByRole("button")).toHaveLength(1);
  expect(notes.getByRole("button", { name: /Photo retries/ })).toBeVisible();
  expect(screen.getByText("1 of 3 notes match")).toBeVisible();
  expect(screen.getByRole("heading", { name: "Photo retries" })).toBeVisible();

  await userEvent.clear(search);
  await userEvent.type(search, "no such words");
  expect(screen.getByText("No notes match “no such words”.")).toBeVisible();
  expect(call).toHaveBeenCalledTimes(1);
});

it("shows no contents until the folder is trusted, with setup still offered", async () => {
  call.mockImplementation((operation) =>
    operation === "trust"
      ? Promise.resolve({})
      : call.mock.calls.some(([earlier]) => earlier === "trust")
        ? Promise.resolve(snapshot)
        : Promise.reject({ code: "trust_required", message: "Trust this folder first." }),
  );
  const { onSetup, onCompare, onTrusted } = show();

  expect(await screen.findByRole("heading", { name: "Trust birdlog?" })).toBeVisible();
  expect(screen.queryByText("Sync design")).toBeNull();
  expect(screen.getByRole("searchbox")).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Review setup…" }));
  await userEvent.click(screen.getByRole("button", { name: "Compare starters" }));
  expect(onSetup).toHaveBeenCalledOnce();
  expect(onCompare).toHaveBeenCalledOnce();
  expect(onTrusted).not.toHaveBeenCalled();

  await userEvent.click(screen.getByRole("button", { name: "Trust and preview" }));
  expect(await screen.findByRole("heading", { name: "Sync design" })).toBeVisible();
  expect(call.mock.calls.map(([operation]) => operation)).toEqual(["preview", "trust", "preview"]);
  expect(call).toHaveBeenCalledWith("trust", { id, worktree });
  expect(onTrusted).toHaveBeenCalledOnce();
});

it("keeps setup and comparison available when the preview fails, and can retry", async () => {
  call.mockRejectedValueOnce({ code: "folder_missing", message: "This folder is unavailable." });
  call.mockResolvedValueOnce(snapshot);
  const { onSetup, onCompare } = show();

  expect(await screen.findByRole("alert")).toHaveTextContent("This folder is unavailable.");
  await userEvent.click(screen.getByRole("button", { name: "Review setup…" }));
  await userEvent.click(screen.getByRole("button", { name: "Compare starters" }));
  expect(onSetup).toHaveBeenCalledOnce();
  expect(onCompare).toHaveBeenCalledOnce();

  await userEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("heading", { name: "Sync design" })).toBeVisible();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("says so when a trust attempt fails", async () => {
  call.mockImplementation((operation) =>
    Promise.reject(
      operation === "trust"
        ? { code: "invalid_request", message: "Confirm the canonical folder." }
        : { code: "trust_required", message: "Trust this folder first." },
    ),
  );
  const { onTrusted } = show();
  await userEvent.click(await screen.findByRole("button", { name: "Trust and preview" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Confirm the canonical folder.");
  expect(onTrusted).not.toHaveBeenCalled();
});

it("is honest about a folder without notes and about a partial snapshot", async () => {
  call.mockResolvedValueOnce({ root: worktree, notes: [] });
  const { onSetup } = show();
  expect(await screen.findByRole("heading", { name: "No notes found in birdlog" })).toBeVisible();
  await userEvent.click(screen.getByRole("button", { name: "Review setup…" }));
  expect(onSetup).toHaveBeenCalledOnce();

  call.mockResolvedValueOnce({ ...snapshot, truncated: true });
  render(
    <ProjectPreview repository={id} worktree="/code/other" onSetup={vi.fn()} onCompare={vi.fn()} />,
  );
  expect(
    await screen.findByText("3 notes. Preview incomplete. Some files may be missing."),
  ).toBeVisible();
});

it("does not call an incomplete empty scan a folder without notes", async () => {
  call.mockResolvedValueOnce({ root: worktree, notes: [], truncated: true });
  show();
  expect(await screen.findByRole("heading", { name: "Preview incomplete" })).toBeVisible();
  expect(screen.queryByText(/No notes found/)).toBeNull();
});

it("ignores a slow answer for a worktree it no longer shows", async () => {
  let answerFirst: (value: ProjectSnapshot) => void = () => {};
  call.mockReturnValueOnce(new Promise<ProjectSnapshot>((resolve) => (answerFirst = resolve)));
  call.mockResolvedValueOnce({
    root: "/code/other",
    notes: [{ path: "a.md", title: "Other project", text: "" }],
  });
  const props = { repository: id, onSetup: vi.fn(), onCompare: vi.fn() };
  const view = render(<ProjectPreview {...props} worktree={worktree} />);
  view.rerender(<ProjectPreview {...props} worktree="/code/other" />);
  expect(await screen.findByRole("heading", { name: "Other project" })).toBeVisible();

  answerFirst(snapshot);
  await Promise.resolve();
  expect(screen.getByRole("heading", { name: "Other project" })).toBeVisible();
  expect(screen.queryByText("Sync design")).toBeNull();
});
