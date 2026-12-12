import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { request, type Scope, type SetupChoices, type SetupPlan, type SetupResult } from "./api";
import { ScopePage } from "./IndexScope";
import { SetupSheet } from "./SetupSheet";

vi.mock("./api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./api")>()),
  request: vi.fn(),
}));
const call = vi.mocked(request);

const id = "a".repeat(64);
const worktree = "/work/acme";
const scope: Scope = {
  builtInApplies: false,
  keepIndexed: [],
  rules: [
    { layer: "gitignore", source: "web/.gitignore", line: 1, pattern: "*.log", folder: "web" },
    {
      layer: "rhizome",
      source: ".rhizome/ignore",
      line: 16,
      pattern: "node_modules/",
      planned: true,
    },
    {
      layer: "rhizome",
      source: ".rhizome/ignore",
      line: 36,
      pattern: "/testdata/",
      reason: "test fixtures",
      planned: true,
    },
  ],
};
const plan: SetupPlan = {
  root: worktree,
  name: "acme",
  configured: false,
  findings: {
    docs: "all Markdown (3 notes in docs/)",
    code: "Go (2 files)",
    skip: "testdata/ (1 file)",
  },
  workflow: "agentic-engineering",
  workflows: [
    {
      id: "agentic-engineering",
      label: "Agentic Engineering",
      description: "Specs and efforts",
      recommended: true,
    },
    {
      id: "none",
      label: "Search and agent guidance only",
      description: "No workflow docs",
      recommended: false,
    },
  ],
  addons: [
    {
      id: "action-items",
      label: "Action items",
      description: "Track commitments",
      defaultFor: ["agentic-engineering"],
      enabled: true,
    },
  ],
  agents: [
    { id: "claude", label: "Claude Code", enabled: true, detected: "installed" },
    { id: "codex", label: "Codex", enabled: false },
    { id: "cursor", label: "Cursor", enabled: false },
  ],
  search: {
    provider: "voyage",
    ready: false,
    providers: [
      {
        id: "voyage",
        label: "Voyage AI",
        ready: false,
        key: "VOYAGE_API_KEY",
        keyLabel: "Voyage API Key",
      },
      { id: "off", label: "Off", ready: true },
    ],
  },
  ignoredRepositories: [{ path: "tools/sdk", included: false, source: ".gitignore", line: 1 }],
  pin: "v0.50.5",
  scope,
  writes: {
    summary: [".rhizome/config.yml", "Rhizome guidance in AGENTS.md"],
    files: [".rhizome/config.yml", "AGENTS.md"],
  },
};
const done: SetupResult = {
  root: worktree,
  created: [],
  updated: [],
  summary: [".rhizome/config.yml", "Voyage API Key saved to ~/.config/rhizome/config.yml"],
  commit: [".rhizome/", "AGENTS.md"],
  warnings: [],
  kept: [],
  pin: { version: "v0.50.5" },
};

/** What the worktree's Rhizome reports for the choices it is asked about. */
function reportFor(base: SetupPlan, choices?: SetupChoices): SetupPlan {
  if (!choices) return base;
  const reported = {
    ...base,
    workflow: choices.workflow,
    addons: base.addons.map((a) => ({ ...a, enabled: choices.addons.includes(a.id) })),
    agents: base.agents.map((a) => ({ ...a, enabled: choices.agents.includes(a.id) })),
    search: { ...base.search, provider: choices.search },
    agentFiles: !choices.agents.includes("none"),
  };
  return reported;
}

function serve(overrides: Partial<Record<string, (args: unknown) => unknown>> = {}) {
  call.mockImplementation(async (operation, args) => {
    const handle = overrides[operation];
    if (handle) return handle(args) as never;
    if (operation === "preview") return { root: worktree, notes: [] };
    if (operation === "credential-status") return { available: true, ready: [] };
    if (operation === "team-status") return { signed_in: false, origin: "https://team.test" };
    if (operation === "setup-report")
      return reportFor(plan, (args as { choices?: SetupChoices }).choices) as never;
    if (operation === "initialize") return { result: done, folder: {} };
    throw new Error(`Unexpected operation: ${operation}`);
  });
}
function sheet(onOpen = vi.fn(), onManageInstallation = vi.fn(), compare = false) {
  render(
    <SetupSheet
      repository={id}
      worktree={worktree}
      onOpen={onOpen}
      onManageInstallation={onManageInstallation}
    />,
  );
  fireEvent.click(
    screen.getByRole("button", { name: compare ? "Compare starters" : "Review setup…" }),
  );
  return { onOpen, onManageInstallation };
}
function calls(operation: string) {
  return call.mock.calls.filter(([name]) => name === operation).map(([, args]) => args);
}
function disclose(name: string) {
  const summary = screen.getByText(name, { selector: "summary" });
  (summary.parentElement as HTMLDetailsElement).open = true;
}
/** Waits for the report of the latest choices, which Set up needs. */
async function setUp() {
  const button = screen.getByRole("button", { name: "Set up Rhizome" });
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
}
const quick = {
  workflow: "none",
  addons: [],
  agents: ["none"],
  search: "off",
  skip: [],
  keepIndexed: [],
  includeIgnored: [],
};
beforeEach(() => vi.resetAllMocks());

describe("setup sheet", () => {
  it("compares starters from the preview and preserves the draft when revisiting notes", async () => {
    serve();
    sheet(undefined, undefined, true);
    fireEvent.click(await screen.findByRole("checkbox", { name: /Shared guidance/ }));
    fireEvent.click(screen.getByRole("button", { name: "Back to setup" }));
    fireEvent.click(screen.getByRole("button", { name: "Back to preview" }));
    fireEvent.click(screen.getByRole("button", { name: "Review setup…" }));
    await waitFor(() =>
      expect(calls("setup-report").at(-1)).toMatchObject({ choices: { agents: [] } }),
    );
    expect(calls("initialize")).toHaveLength(0);
  });

  it("starts with search alone and writes no starter or agent files", async () => {
    serve();
    const { onOpen } = sheet();
    expect(await screen.findByRole("heading", { name: "Set up Rhizome in acme" })).toBeVisible();
    expect(calls("setup-report")).toEqual([{ id, worktree, choices: quick }]);
    const summary = screen.getByRole("region", { name: "Quick setup" });
    expect(
      within(summary).getByText("all Markdown (3 notes in docs/). Go (2 files)."),
    ).toBeVisible();
    expect(within(summary).getByText("Search only")).toBeVisible();
    expect(within(summary).getByText("Off")).toBeVisible();
    expect(
      within(summary).getByText("Keywords and filenames. Search by meaning stays off."),
    ).toBeVisible();
    expect(
      screen.getByText(
        "Pins Rhizome v0.50.5 for this repository and trusts this worktree to run it.",
      ),
    ).toBeVisible();

    await setUp();
    expect(await screen.findByRole("heading", { name: "Rhizome is set up in acme" })).toBeVisible();
    expect(calls("initialize")).toEqual([{ id, worktree, choices: quick }]);
    expect(
      screen.getByText(
        "Open the workspace and search for a term you know is in your notes or code.",
      ),
    ).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Open workspace" }));
    expect(onOpen).toHaveBeenCalled();
  });

  it("sets up with the changed choices and sends the key only with setup", async () => {
    serve();
    sheet();
    await screen.findByRole("heading", { name: "Set up Rhizome in acme" });
    disclose("Change choices");
    fireEvent.click(screen.getByRole("checkbox", { name: /Action items/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /Codex/ }));
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "voyage" } });
    fireEvent.change(screen.getByLabelText("Voyage API Key"), { target: { value: "  pa-test  " } });
    await waitFor(() => expect(calls("setup-report")).toHaveLength(2));
    expect(calls("setup-report")[1]).toMatchObject({
      choices: { addons: ["action-items"], agents: ["codex"], search: "voyage" },
    });

    await setUp();
    expect(await screen.findByRole("heading", { name: "Rhizome is set up in acme" })).toBeVisible();
    expect(calls("initialize")).toEqual([
      {
        id,
        worktree,
        key: "pa-test",
        choices: { ...quick, addons: ["action-items"], agents: ["codex"], search: "voyage" },
      },
    ]);
    expect(JSON.stringify(calls("setup-report"))).not.toContain("pa-test");
    expect(screen.getByText("Voyage API Key saved to ~/.config/rhizome/config.yml")).toBeVisible();
    expect(screen.getByText(/Commit .rhizome\/ and AGENTS.md so your team shares/)).toBeVisible();
    expect(
      screen.getByText("Add a Person note for each assignee before you assign a checkbox to them."),
    ).toBeVisible();
  });

  it("holds Set up until the report describes the latest choices", async () => {
    let answer: (plan: SetupPlan) => void = () => {};
    serve({
      "setup-report": (args) => {
        const { choices } = args as { choices: SetupChoices };
        if (choices.agents.includes("none")) return reportFor(plan, choices);
        return new Promise<SetupPlan>((resolve) => (answer = resolve));
      },
    });
    sheet();
    const button = await screen.findByRole("button", { name: "Set up Rhizome" });
    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(screen.getByRole("checkbox", { name: /Shared guidance/ }));
    expect(button).toBeDisabled();
    await waitFor(() => expect(calls("setup-report")).toHaveLength(2));
    expect(button).toBeDisabled();
    answer(reportFor(plan, { ...quick, agents: [] }));
    await waitFor(() => expect(button).toBeEnabled());
    expect(screen.getByText("Shared files only")).toBeVisible();
    fireEvent.click(button);
    await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
    expect(calls("initialize")[0]).toMatchObject({ choices: { agents: [] } });
  });

  it("stages both starters from the guide and keeps other choices", async () => {
    const kb = {
      id: "kb",
      label: "Knowledge Base",
      description: "Claims and sources",
      defaultFor: [],
      enabled: false,
    };
    const withKb = { ...plan, addons: [...plan.addons, kb] };
    serve({
      "setup-report": (args) => reportFor(withKb, (args as { choices: SetupChoices }).choices),
    });
    sheet();
    await screen.findByRole("heading", { name: "Set up Rhizome in acme" });
    disclose("Change choices");
    fireEvent.click(screen.getByRole("checkbox", { name: /Cursor/ }));
    fireEvent.click(screen.getByRole("button", { name: "Compare starters…" }));

    expect(screen.getByRole("heading", { name: "Search Selected" })).toBeVisible();
    expect(screen.getByRole("heading", { name: "Knowledge Base" })).toBeVisible();
    expect(screen.getByRole("heading", { name: "Agentic Engineering" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Use both" }));
    expect(screen.getByRole("status")).toHaveTextContent(
      "Selected · Agentic Engineering, Action items, and Knowledge Base",
    );
    expect(calls("initialize")).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Back to setup" }));

    const summary = screen.getByRole("region", { name: "Quick setup" });
    expect(
      within(summary).getByText("Agentic Engineering, Action items, and Knowledge Base"),
    ).toBeVisible();
    expect(within(summary).getByText("Shared files and Cursor")).toBeVisible();
    await setUp();
    await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
    expect(calls("initialize")[0]).toMatchObject({
      choices: {
        workflow: "agentic-engineering",
        addons: ["action-items", "kb"],
        agents: ["cursor"],
      },
    });
    expect(screen.getByText(/Record the current behavior as claims/)).toBeVisible();
  });

  it("never sends a key typed for another provider", async () => {
    serve();
    sheet();
    fireEvent.change(await screen.findByLabelText("Search"), { target: { value: "voyage" } });
    fireEvent.change(screen.getByLabelText("Voyage API Key"), {
      target: { value: "pa-voyage" },
    });
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "off" } });
    await setUp();
    await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
    expect(calls("initialize")[0]).not.toHaveProperty("key");
    expect(calls("initialize")[0]).toMatchObject({ choices: { search: "off" } });
  });

  it("follows a workflow's default add-ons when the workflow changes", async () => {
    serve();
    sheet();
    fireEvent.click(await screen.findByRole("radio", { name: /Agentic Engineering/ }));
    expect(screen.getByRole("checkbox", { name: /Action items/ })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: /No engineering workflow/ }));
    expect(screen.getByRole("checkbox", { name: /Action items/ })).not.toBeChecked();
  });

  it("offers an optional add-on unchecked and sets it up only when checked", async () => {
    const compounding = {
      id: "compounding",
      label: "Compounding",
      description: "Review agent sessions for recurring friction",
      defaultFor: [],
      optional: true,
      enabled: false,
    };
    const withCompounding = { ...plan, addons: [...plan.addons, compounding] };
    serve({
      "setup-report": (args) =>
        reportFor(withCompounding, (args as { choices: SetupChoices }).choices),
    });
    sheet();
    const box = await screen.findByRole("checkbox", { name: /Compounding/ });
    expect(box).not.toBeChecked();
    disclose("Change choices");
    expect(screen.getByText("Review agent sessions for recurring friction.")).toBeVisible();
    fireEvent.click(screen.getByRole("radio", { name: /Agentic Engineering/ }));
    fireEvent.click(screen.getByRole("radio", { name: /No engineering workflow/ }));
    fireEvent.click(screen.getByRole("radio", { name: /Agentic Engineering/ }));
    expect(box).not.toBeChecked();

    fireEvent.click(box);
    await waitFor(() =>
      expect(calls("setup-report").at(-1)).toMatchObject({
        choices: { addons: ["action-items", "compounding"] },
      }),
    );
    await setUp();
    await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
    expect(calls("initialize")[0]).toMatchObject({
      choices: { addons: ["action-items", "compounding"] },
    });
  });

  it("keeps a checked optional add-on when the workflow changes", async () => {
    const knowledge = {
      id: "aokb",
      label: "AO KB knowledge",
      description: "Search Atomic Object's knowledge base",
      defaultFor: [],
      enabled: false,
    };
    const withKnowledge = { ...plan, addons: [...plan.addons, knowledge] };
    serve({
      "setup-report": (args) =>
        reportFor(withKnowledge, (args as { choices: SetupChoices }).choices),
    });
    sheet();
    fireEvent.click(await screen.findByRole("radio", { name: /Agentic Engineering/ }));
    const box = screen.getByRole("checkbox", { name: /AO KB knowledge/ });
    fireEvent.click(box);
    fireEvent.click(screen.getByRole("radio", { name: /No engineering workflow/ }));
    expect(box).toBeChecked();
    expect(screen.getByRole("checkbox", { name: /Action items/ })).not.toBeChecked();

    await setUp();
    await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
    expect(calls("initialize")[0]).toMatchObject({
      choices: { workflow: "none", addons: ["aokb"] },
    });
  });

  it("holds What gets indexed edits until setup", async () => {
    serve();
    sheet();
    fireEvent.click(await screen.findByRole("button", { name: "What gets indexed…" }));
    expect(screen.getByRole("heading", { name: "What gets indexed in acme" })).toBeVisible();
    const inherited = screen.getByRole("region", { name: "Inherited from .gitignore" });
    expect(within(inherited).getByText("inside web/")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Keep indexed: node_modules/" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Keep indexed: /testdata/" }));
    fireEvent.change(screen.getByLabelText("Folder or file"), { target: { value: "web/gen" } });
    fireEvent.click(screen.getByRole("button", { name: "Skip" }));
    fireEvent.change(screen.getByLabelText("Folder or file"), { target: { value: "tools/sdk" } });
    fireEvent.click(screen.getByRole("button", { name: "Index ignored folder" }));
    fireEvent.click(screen.getByRole("button", { name: "Back to setup" }));
    await setUp();

    await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
    expect(calls("initialize")[0]).toMatchObject({
      choices: { skip: ["web/gen"], keepIndexed: ["testdata"], includeIgnored: ["tools/sdk"] },
    });
  });

  it("asks for trust before reporting when setup runs the worktree's own Rhizome", async () => {
    let trusted = false;
    serve({
      "setup-report": () => {
        if (!trusted) throw { code: "trust_required", message: "Confirm trust" };
        return plan;
      },
      trust: () => {
        trusted = true;
        return null;
      },
    });
    sheet();
    fireEvent.click(await screen.findByRole("button", { name: "Trust and continue" }));
    expect(await screen.findByRole("heading", { name: "Set up Rhizome in acme" })).toBeVisible();
    expect(calls("trust")).toEqual([{ id, worktree }]);
  });

  it("can leave a slow setup check and return to the preview", async () => {
    serve({ "setup-report": () => new Promise(() => {}) });
    sheet();
    fireEvent.click(await screen.findByRole("button", { name: "Back to preview" }));
    expect(await screen.findByText("Read-only preview")).toBeVisible();
    expect(calls("initialize")).toHaveLength(0);
  });

  it("explains an executable that cannot set up from the app", async () => {
    let retrying = false;
    serve({
      "setup-report": () => {
        if (retrying) return new Promise(() => {});
        throw {
          code: "setup_unsupported",
          message: "This Rhizome version cannot set up from the app.",
        };
      },
    });
    const { onManageInstallation } = sheet();
    expect(
      await screen.findByRole("heading", {
        name: "Rhizome needs an update to set up from the app",
      }),
    ).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Manage installation" }));
    expect(onManageInstallation).toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Back to preview" }));
    expect(await screen.findByText("Read-only preview")).toBeVisible();
    retrying = true;
    fireEvent.click(screen.getByRole("button", { name: "Review setup…" }));
    expect(screen.getByText("Checking what Rhizome would set up…")).toBeVisible();
    expect(calls("initialize")).toHaveLength(0);
  });

  it("reports a pinned install that failed after setup wrote its files", async () => {
    serve({
      initialize: () => ({
        result: { ...done, pin: { version: "v0.50.5", error: "404 Not Found" } },
        folder: {},
      }),
    });
    sheet();
    fireEvent.click(await screen.findByRole("button", { name: "Set up Rhizome" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Rhizome v0.50.5 could not be installed for this repository: 404 Not Found.",
    );
  });

  it("lets a refused held edit be undone", async () => {
    serve({
      "setup-report": (args) => {
        const { choices } = args as { choices?: { skip: string[] } };
        if (choices?.skip.includes("nope")) {
          throw {
            code: "setup_failed",
            message: "nope is not a folder or file in this repository",
          };
        }
        return reportFor(plan, choices as SetupChoices);
      },
    });
    sheet();
    fireEvent.click(await screen.findByRole("button", { name: "What gets indexed…" }));
    fireEvent.change(screen.getByLabelText("Folder or file"), { target: { value: "nope" } });
    fireEvent.click(screen.getByRole("button", { name: "Skip" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("nope is not a folder or file");

    fireEvent.click(screen.getByRole("button", { name: "Undo skip: nope" }));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Back to setup" }));
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Set up Rhizome" })).toBeEnabled(),
    );
  });

  it("offers only Open workspace when setup wrote part of the configuration", async () => {
    serve({
      initialize: () => {
        throw { code: "setup_partial", message: "later write failed" };
      },
    });
    const { onOpen } = sheet();
    fireEvent.click(await screen.findByRole("button", { name: "Set up Rhizome" }));
    expect(await screen.findByText("Setup failed: later write failed")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    expect(calls("setup-report")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Open workspace" }));
    expect(onOpen).toHaveBeenCalled();
  });

  it("keeps the sheet and its choices when setup fails", async () => {
    serve({
      initialize: () => {
        throw { code: "setup_failed", message: "disk full" };
      },
    });
    sheet();
    fireEvent.click(await screen.findByRole("checkbox", { name: /Action items/ }));
    await setUp();
    expect(await screen.findByText("Setup failed: disk full")).toBeVisible();
    expect(screen.getByRole("checkbox", { name: /Action items/ })).toBeChecked();
    expect(screen.getByRole("button", { name: "Try again" })).toBeEnabled();
  });
});

describe("what gets indexed after setup", () => {
  const configured: Scope = {
    builtInApplies: false,
    keepIndexed: ["docs/generated"],
    rules: [
      {
        layer: "rhizome",
        source: ".rhizome/ignore",
        line: 6,
        pattern: "/testdata/",
        reason: "test fixtures",
      },
      { layer: "config", source: ".rhizome/config.yml", pattern: "drafts/**" },
    ],
  };

  it("writes each edit through the worktree's Rhizome and shows what it refuses", async () => {
    call.mockImplementation(async (operation, args) => {
      if (operation === "scope") return { ...configured, root: worktree };
      if (operation === "scope-edit") {
        const { edits } = args as { edits: { skip: string[] } };
        if (edits.skip.includes("nope"))
          throw { code: "scope_failed", message: "nope is not a folder or file" };
        return { ...configured, rules: [], root: worktree };
      }
      throw new Error(`Unexpected operation: ${operation}`);
    });
    render(
      <ScopePage
        repository={id}
        worktree={worktree}
        name="acme"
        onClose={vi.fn()}
        onManageInstallation={vi.fn()}
      />,
    );
    expect(await screen.findByText("docs/generated")).toBeVisible();
    const excludes = screen.getByRole("region", { name: "Notes excludes" });
    expect(within(excludes).queryByRole("button")).toBeNull();

    fireEvent.change(screen.getByLabelText("Folder or file"), { target: { value: "nope" } });
    fireEvent.click(screen.getByRole("button", { name: "Skip" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("nope is not a folder or file");
    expect(screen.getByText("/testdata/")).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "Index again: /testdata/" }));
    await waitFor(() => expect(screen.queryByText("/testdata/")).toBeNull());
    expect(calls("scope-edit")[1]).toEqual({
      id,
      worktree,
      edits: { skip: [], removeRules: ["/testdata/"], includeIgnored: [] },
    });
  });
});

it("refreshes current setup choices when an earlier import completes", async () => {
  let finishImport: () => void = () => {};
  const credentials = {
    available: true,
    ready: [],
    source: {
      account: "example.1password.com",
      environment: "a".repeat(26),
      keys: ["VOYAGE_API_KEY"],
    },
  };
  serve({
    "credential-status": () => credentials,
    "credential-import": () =>
      new Promise((resolve) => {
        finishImport = () => resolve(credentials);
      }),
  });
  sheet();
  fireEvent.click(await screen.findByRole("button", { name: "Re-import selected keys" }));
  fireEvent.click(screen.getByRole("radio", { name: /Agentic Engineering/ }));
  await waitFor(() => expect(calls("setup-report")).toHaveLength(2));
  finishImport();
  await waitFor(() => expect(calls("setup-report")).toHaveLength(3));
  const staged = { workflow: "agentic-engineering", addons: ["action-items"] };
  expect(calls("setup-report")[2]).toMatchObject({ choices: staged });
  await setUp();
  await screen.findByRole("heading", { name: "Rhizome is set up in acme" });
  expect(calls("initialize")[0]).toMatchObject({ choices: staged });
});

it.each(["failure", "cancel"])("preserves a typed search key after import %s", async (outcome) => {
  let rejectImport: () => void = () => {};
  const credentials = {
    available: true,
    ready: [],
    source: {
      account: "example.1password.com",
      environment: "a".repeat(26),
      keys: ["VOYAGE_API_KEY"],
    },
  };
  serve({
    "credential-status": () => credentials,
    "credential-import": () =>
      new Promise((_resolve, reject) => {
        rejectImport = () => reject(new Error("Import failed"));
      }),
    "credential-cancel": () => {
      rejectImport();
      return null;
    },
  });
  sheet();
  fireEvent.change(await screen.findByLabelText("Search"), { target: { value: "voyage" } });
  fireEvent.change(screen.getByLabelText("Voyage API Key"), {
    target: { value: "synthetic-manual-key" },
  });
  await waitFor(() => expect(calls("setup-report")).toHaveLength(2));
  fireEvent.click(await screen.findByRole("button", { name: "Re-import selected keys" }));
  if (outcome === "cancel") fireEvent.click(screen.getByRole("button", { name: "Cancel import" }));
  else rejectImport();
  await waitFor(() => expect(calls("setup-report")).toHaveLength(3));
  expect(screen.getByLabelText("Voyage API Key")).toHaveValue("synthetic-manual-key");
});

it("offers team sign-in beside key import and refreshes the plan after it", async () => {
  let finishStatus: () => void = () => {};
  serve({
    "team-status": () =>
      new Promise((resolve) => {
        finishStatus = () => resolve({ signed_in: false, origin: "https://team.test" });
      }),
    "team-sign-in": () => ({
      signed_in: true,
      email: "ada@example.test",
      origin: "https://team.test",
      session_expires_at: "2026-11-07T12:00:00Z",
    }),
  });
  sheet();
  await screen.findByRole("heading", { name: "Set up Rhizome in acme" });
  disclose("Search keys and sign-in");
  expect(await screen.findByText(/import your own keys from 1Password below/)).toBeVisible();
  await waitFor(() => expect(calls("setup-report")).toHaveLength(1));
  const signIn = screen.getByRole("button", { name: "Sign in with Atomic Object" });
  expect(signIn).toBeDisabled();
  finishStatus();
  await waitFor(() => expect(signIn).toBeEnabled());
  fireEvent.click(signIn);
  expect(await screen.findByText("ada@example.test")).toBeVisible();
  await waitFor(() => expect(calls("setup-report")).toHaveLength(2));
});
