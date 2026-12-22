import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { AgentHarnessStatus } from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { AgentWorkspace } from "./AgentWorkspace";
import { capabilities, readyStatus, setup } from "./AgentWorkspace.test-support";

describe("AgentWorkspace harness status", () => {
  const http = withFakeFetch();

  const signedOut = {
    installed: true,
    loggedIn: false,
    loginHint: "codex login --device-auth",
    capabilities,
  };

  const renderWith = (status: AgentHarnessStatus) => {
    setup(http, { status });
    render(<AgentWorkspace />);
  };

  it("links a missing agent's install steps, never the raw error", async () => {
    const lastError = "exec: codex: executable file not found";

    renderWith({ installed: false, loggedIn: false, lastError, capabilities });
    expect(await screen.findByText(/Codex isn't installed/)).toBeVisible();
    expect(screen.getByRole("status", { hidden: true })).not.toHaveTextContent(lastError);
  });

  it("gives a signed-out agent's login command to copy", async () => {
    renderWith(signedOut);
    expect(await screen.findByText(/Codex is signed out/)).toBeVisible();
    expect(screen.getByText(signedOut.loginHint).tagName).toBe("CODE");
    expect(screen.getByRole("button", { name: `Copy ${signedOut.loginHint}` })).toBeVisible();
  });

  it.each<[string, AgentHarnessStatus]>([
    ["before login", { ...signedOut, lastError: "codex 0.149.0 is older than minimum 0.150.0" }],
    ["once ready", { ...readyStatus, lastError: "status probe timed out" }],
  ])("keeps a failed status check %s behind the info mark", async (_name, status) => {
    renderWith(status);
    const about = await screen.findByRole("button", { name: "About this page" });

    await waitFor(() =>
      expect(about).toHaveAccessibleDescription(expect.stringContaining(status.lastError ?? "")),
    );
    expect(screen.queryByText(signedOut.loginHint)).not.toBeInTheDocument();
  });
});
