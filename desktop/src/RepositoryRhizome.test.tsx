import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { RepositoryRhizome, type RepositoryRhizomeProps } from "./RepositoryRhizome";

function props(overrides: Partial<RepositoryRhizomeProps> = {}): RepositoryRhizomeProps {
  return {
    name: "acme",
    worktree: {
      path: "/work/acme",
      configured: true,
      hasDatabase: true,
      trusted: true,
      trustRequired: false,
      authority: "managed",
      pinnedVersion: "v0.51.0",
    },
    app: { path: "/app/rzm", version: "v0.51.0", bundled: true },
    onSelect: vi.fn().mockResolvedValue(undefined),
    onChoose: vi.fn().mockResolvedValue(true),
    onAdvance: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  };
}
function show(p = props(), unsupported = true) {
  const onReload = vi.fn().mockResolvedValue(undefined);
  const view = render(
    <RepositoryRhizome {...p} unsupported={unsupported} disabled={false} onReload={onReload} />,
  );
  const version = screen.getByText("Rhizome version").closest("details")!;
  if (!version.open) fireEvent.click(screen.getByText("Rhizome version"));
  return { ...view, onReload };
}

describe("repository Rhizome version", () => {
  it("shows trust progress separately from changing the executable", async () => {
    let finish!: () => void;
    const onTrust = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const p = props({ onTrust });
    p.worktree = { ...p.worktree, trusted: false };
    const { onReload } = show(p, false);
    expect(screen.getByText("Not trusted on this Mac")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Trust this worktree" }));
    expect(screen.getByRole("button", { name: "Trusting…" })).toBeDisabled();
    expect(screen.queryByText("Changing Rhizome…")).toBeNull();
    finish();
    await waitFor(() => expect(onReload).toHaveBeenCalledOnce());
  });

  it("offers the app when no newer pin exists and reloads after selecting it", async () => {
    const p = props();
    const { onReload } = show(p);
    expect(screen.getByRole("radio", { name: /Pinned version, v0.51.0/ })).toBeChecked();
    expect(screen.getByText("Trusted on this Mac")).toBeVisible();
    const action = screen.getByRole("button", {
      name: "Use the app's Rhizome for this repository",
    });
    expect(action).toHaveClass("primary");
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    expect(screen.getByText("v0.51.0 cannot report these settings for acme.")).toBeVisible();
    fireEvent.click(action);
    await waitFor(() => expect(onReload).toHaveBeenCalledOnce());
    expect(p.onSelect).toHaveBeenCalledWith("/app/rzm", true);
    expect(vi.mocked(p.onSelect).mock.invocationCallOrder[0]).toBeLessThan(
      onReload.mock.invocationCallOrder[0],
    );
  });

  it("leads with the pin advance when one is available", async () => {
    const p = props();
    p.worktree.pinOffer = { state: "advance", pinned: "v0.51.0", available: "v0.52.0" };
    const { onReload } = show(p);
    const action = screen.getByRole("button", { name: "Update acme to v0.52.0" });
    expect(action).toHaveClass("primary");
    expect(screen.getByRole("button", { name: "Use the app's Rhizome instead" })).not.toHaveClass(
      "primary",
    );
    fireEvent.click(action);
    await waitFor(() => expect(p.onAdvance).toHaveBeenCalledOnce());
    expect(onReload).not.toHaveBeenCalled();
  });

  it("reflects app and custom choices, restores the pin, and opens the picker", async () => {
    const p = props({ chosen: "/app/rzm" });
    const { rerender, onReload } = show(p, false);
    expect(screen.getByRole("radio", { name: /The app's Rhizome/ })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: /Pinned version/ }));
    await waitFor(() => expect(p.onSelect).toHaveBeenCalledWith(null));
    await waitFor(() => expect(onReload).toHaveBeenCalledOnce());
    rerender(
      <RepositoryRhizome
        {...p}
        chosen="/custom/rzm"
        unsupported={false}
        disabled={false}
        onReload={onReload}
      />,
    );
    expect(screen.getByRole("radio", { name: /Another executable/ })).toBeChecked();
    expect(screen.getByText("/custom/rzm")).toBeVisible();
    fireEvent.click(screen.getByRole("radio", { name: /Another executable/ }));
    await waitFor(() => expect(p.onChoose).toHaveBeenCalledOnce());
  });

  it("saves app following when a legacy selection already uses the app path", async () => {
    const p = props({ chosen: "/app/rzm" });
    show(p, false);
    const choice = screen.getByRole("radio", { name: /The app's Rhizome/ });
    expect(choice).toBeChecked();
    fireEvent.click(choice);
    await waitFor(() => expect(p.onSelect).toHaveBeenCalledExactlyOnceWith("/app/rzm", true));
  });

  it("keeps the actual bundled executable available with a global override", async () => {
    const p = props({
      app: {
        path: "/custom/global-rzm",
        version: "v0.50.0",
        bundled: false,
        bundledPath: "/app/rzm",
      },
    });
    show(p);
    fireEvent.click(
      screen.getByRole("button", { name: "Use the app's Rhizome for this repository" }),
    );
    await waitFor(() => expect(p.onSelect).toHaveBeenCalledWith("/app/rzm", true));
  });

  it.each([
    ["0.55.0", false],
    ["0.54.0", true],
  ])("compares the pinned release to serving version %s", (version, differs) => {
    const p = props({ runtime: { state: "running", mode: "headless", version } });
    p.worktree.pinnedVersion = "v0.55.0";
    show(p, false);
    const warning = screen.queryByText("The serving build differs from the selected build.");
    if (differs) expect(warning).toBeVisible();
    else expect(warning).toBeNull();
  });

  it("shows different builds even when selected and serving versions match", () => {
    show(
      props({
        chosen: "/app/rzm",
        app: {
          path: "/custom/global-rzm",
          version: "v0.50.0",
          bundled: false,
          bundledPath: "/app/rzm",
          bundledVersion: "v0.55.0",
          bundledBuildId: "0123456789abcdef",
        },
        runtime: {
          state: "running",
          mode: "headless",
          version: "v0.55.0",
          buildId: "fedcba9876543210",
          executable: "/work/acme/.rhizome/bin/rzm",
        },
      }),
      false,
    );
    expect(screen.getByText("Selected").parentElement).toHaveTextContent(
      "v0.55.0 · build 01234567",
    );
    expect(screen.getByText("Serving").parentElement).toHaveTextContent("v0.55.0 · build fedcba98");
    expect(screen.getByText("/work/acme/.rhizome/bin/rzm")).toBeVisible();
    expect(screen.getByText("The serving build differs from the selected build.")).toBeVisible();
  });

  it("shows the global build and only shows a serving build while running", () => {
    const p = props({
      app: { path: "/app/rzm", version: "v0.55.0", bundled: true, buildId: "0123456789abcdef" },
      runtime: {
        state: "running",
        mode: "attached",
        version: "v0.55.0",
        buildId: "0123456789abcdef",
        executable: "/app/rzm",
      },
    });
    p.worktree = { ...p.worktree, authority: "global", pinnedVersion: undefined };
    const { rerender, onReload } = show(p, false);
    expect(screen.getByText("Selected").parentElement).toHaveTextContent(
      "v0.55.0 · build 01234567",
    );
    expect(screen.getByText("Serving").parentElement).toHaveTextContent("v0.55.0 · build 01234567");
    expect(screen.queryByText(/serving build differs/)).toBeNull();
    rerender(
      <RepositoryRhizome
        {...p}
        runtime={{ state: "stopped", mode: null }}
        unsupported={false}
        disabled={false}
        onReload={onReload}
      />,
    );
    expect(screen.queryByText("Serving")).toBeNull();
  });

  it("shows source authority without offering ineffective overrides", () => {
    const p = props();
    p.worktree = { ...p.worktree, authority: "development", executable: "/source/bin/rzm" };
    show(p, false);
    expect(screen.getByText(/Development source checkout/)).toBeVisible();
    expect(screen.getByText("/source/bin/rzm")).toBeVisible();
    expect(screen.queryByRole("radio")).toBeNull();
  });

  it.each(["external", "global"] as const)(
    "adapts %s authority and hides an unavailable app",
    (authority) => {
      const p = props({ app: null });
      p.worktree = { ...p.worktree, authority, pinnedVersion: undefined };
      show(p, false);
      expect(
        screen.getByRole("radio", {
          name: authority === "external" ? /External binary manager/ : /Global Rhizome/,
        }),
      ).toBeChecked();
      expect(screen.queryByRole("radio", { name: /Pinned version/ })).toBeNull();
      expect(screen.queryByRole("radio", { name: /The app's Rhizome/ })).toBeNull();
    },
  );

  it("reports a failed selection and reloads settings the saved choice may have made stale", async () => {
    const p = props({
      onSelect: vi.fn().mockRejectedValue({
        code: "runtime_error",
        message: "Cannot restart an attached runtime.",
      }),
    });
    const { onReload } = show(p);
    fireEvent.click(
      screen.getByRole("button", { name: "Use the app's Rhizome for this repository" }),
    );
    expect(await screen.findByText("Cannot restart an attached runtime.")).toBeVisible();
    await waitFor(() => expect(onReload).toHaveBeenCalledOnce());
  });

  it("shows interactive radio controls for devBinaryDir repositories and keeps source checkouts read-only", () => {
    const devApp = {
      path: "/Applications/Rhizome Dev.app/Contents/MacOS/rzm",
      version: "v0.56.0",
      bundled: true,
      channel: "dev" as const,
      isDevApp: true,
      build: { version: "v0.56.0", channel: "dev" as const, commit: "abc1234", branch: "feat/dev" },
    };
    const devDirProps = props({
      app: devApp,
      worktree: {
        ...props().worktree,
        authority: "development",
        repoAuthority: "development",
        configuredDevelopment: true,
        sourceCheckout: false,
        pinnedVersion: undefined,
        executable: "/work/rhizome/bin/darwin/rzm",
      },
    });
    const { unmount } = show(devDirProps, false);
    expect(screen.getByRole("radiogroup", { name: "Rhizome executable" })).toBeVisible();
    expect(
      screen.getByRole("radio", { name: /Configured dev binary \(devBinaryDir\)/ }),
    ).toBeChecked();
    expect(screen.getByRole("radio", { name: /Rhizome Dev \(this app\)/ })).not.toBeChecked();
    expect(screen.getByText("Selected").parentElement).toHaveTextContent(
      /^Selected Build unavailable$/,
    );
    unmount();

    const sourceProps = props({
      app: devApp,
      worktree: {
        ...props().worktree,
        authority: "development",
        repoAuthority: "development",
        sourceCheckout: true,
        pinnedVersion: undefined,
      },
    });
    show(sourceProps, false);
    expect(screen.queryByRole("radiogroup", { name: "Rhizome executable" })).toBeNull();
    expect(screen.getByText("Development source checkout")).toBeVisible();
  });

  it("shows attached runtime guidance and inline headless restart action when runtime differs", async () => {
    const onRestart = vi.fn().mockResolvedValue(undefined);
    const { unmount } = show(
      props({
        worktree: { ...props().worktree, executable: "/new/rzm" },
        runtime: { state: "running", mode: "headless", executable: "/old/rzm" },
        onRestart,
      }),
      false,
    );
    const restart = screen.getByRole("button", { name: "Restart runtime" });
    fireEvent.click(restart);
    await waitFor(() => expect(onRestart).toHaveBeenCalledOnce());
    unmount();

    show(
      props({
        worktree: { ...props().worktree, executable: "/new/rzm" },
        runtime: { state: "running", mode: "attached", executable: "/old/rzm" },
      }),
      false,
    );
    expect(screen.getByText(/terminal runtime/i)).toBeVisible();
  });

  it("does not select this app when a release app views a worktree overridden to Rhizome Dev", () => {
    const devTarget = "/Applications/Rhizome Dev.app/Contents/MacOS/rzm";
    show(
      props({
        app: {
          path: "/Applications/Rhizome.app/Contents/MacOS/rzm",
          bundledPath: "/Applications/Rhizome.app/Contents/MacOS/rzm",
          version: "v0.56.0",
          bundled: true,
          channel: "release",
          isDevApp: false,
        },
        worktree: {
          ...props().worktree,
          authority: "local-override",
          repoAuthority: "managed",
          pinnedVersion: "v0.56.0",
          executable: devTarget,
          override: {
            mode: "dev-app",
            appRoot: "/Applications/Rhizome Dev.app",
            target: devTarget,
          },
          selectedBuild: { version: "v0.56.0", channel: "dev", commit: "abc1234" },
        },
      }),
      false,
    );
    expect(screen.getByRole("radio", { name: /The app's Rhizome/ })).not.toBeChecked();
    expect(screen.getByRole("radio", { name: /Another executable/ })).toBeChecked();
    expect(screen.getByText(devTarget)).toBeVisible();
  });
});
