import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, expect, it, onTestFinished, vi } from "vitest";
import { request, type LinkInfo } from "./api";
import { Settings } from "./Settings";

vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  request: vi.fn(),
}));
// ChatSettings.test.tsx covers the chat section and its own requests.
vi.mock("./ChatSettings", () => ({ ChatSettings: () => null }));
const call = vi.mocked(request);
beforeEach(() => {
  call.mockReset();
  call.mockResolvedValue({ enabled: false, always: false });
});

const props = () => ({
  info: null,
  link: null,
  update: null,
  busy: false,
  onRefresh: vi.fn(),
  onLink: vi.fn(),
  onCheckUpdates: vi.fn(),
  onInstallUpdate: vi.fn(),
  onSelect: vi.fn(),
  onPick: vi.fn(),
  onClose: vi.fn(),
  appearance: { theme: "graphite", appearance: "auto" } as const,
  onAppearance: vi.fn(),
});
const link = (state: LinkInfo["state"], shell: LinkInfo["shell"] = { isApp: false }): LinkInfo => ({
  linkPath: "/usr/local/bin/rzm",
  state,
  shell,
});

/** Opens a closed group of technical settings by its summary, as a person would. */
function openGroup(title: string) {
  fireEvent.click(screen.getByText(title));
  expect(screen.getByText(title).closest("details")).toHaveAttribute("open");
}

function portableWindow(platform?: "linux" | "windows") {
  window.__RHIZOME_MACOS__ = false;
  window.__RHIZOME_PLATFORM__ = platform;
  onTestFinished(() => {
    delete window.__RHIZOME_MACOS__;
    delete window.__RHIZOME_PLATFORM__;
  });
}

it("keeps desktop integration removal out of the macOS settings", () => {
  window.__RHIZOME_MACOS__ = true;
  onTestFinished(() => {
    delete window.__RHIZOME_MACOS__;
  });
  render(<Settings {...props()} link={link("installed")} />);
  expect(screen.queryByRole("button", { name: "Remove Desktop Integration" })).toBeNull();
  expect(screen.getByRole("button", { name: "Remove Command-Line Tool" })).toBeEnabled();
});

it("keeps ordinary portable CLI unlink separate from full integration removal", () => {
  portableWindow();
  const base = props();
  render(<Settings {...base} link={link("installed")} />);
  fireEvent.click(screen.getByRole("button", { name: "Remove Command-Line Tool" }));
  expect(base.onLink).toHaveBeenCalledWith("remove");
  expect(call).not.toHaveBeenCalledWith("desktop-integration-remove", {});
});

it("shows a preserved-launcher problem while keeping CLI controls available", () => {
  portableWindow();
  render(
    <Settings
      {...props()}
      link={{
        ...link("installed"),
        desktopIntegrationError: "The desktop launcher was edited and was left in place.",
      }}
    />,
  );
  expect(screen.getByRole("alert")).toHaveTextContent("desktop launcher was edited");
  expect(screen.getByRole("button", { name: "Remove Command-Line Tool" })).toBeEnabled();
});

it("removes portable desktop integration through the explicit action and refreshes", async () => {
  portableWindow();
  let finish: (value: LinkInfo) => void = () => {};
  const pending = new Promise<LinkInfo>((resolve) => (finish = resolve));
  call.mockImplementation(async (operation) =>
    operation === "desktop-integration-remove" ? pending : { enabled: false, always: false },
  );
  const base = props();
  render(<Settings {...base} link={link("installed")} />);
  openGroup("Command-line tool");
  const button = screen.getByRole("button", { name: "Remove Desktop Integration" });
  fireEvent.click(button);
  expect(button).toBeDisabled();
  expect(call).toHaveBeenCalledWith("desktop-integration-remove", {});
  finish(link("absent"));
  await waitFor(() => expect(base.onRefresh).toHaveBeenCalledTimes(1));
  expect(screen.getByText("Desktop integration removed. You can delete the app.")).toBeVisible();
  expect(button).toBeEnabled();
  expect(base.onLink).not.toHaveBeenCalled();
});

it("keeps a partial-removal error visible while refreshing the actual link state", async () => {
  portableWindow();
  call.mockImplementation(async (operation) => {
    if (operation === "desktop-integration-remove")
      throw new Error(
        "The command-line tool is unlinked, but desktop integration could not be disabled.",
      );
    return { enabled: false, always: false };
  });
  const base = props();
  const { rerender } = render(<Settings {...base} link={link("installed")} />);
  fireEvent.click(screen.getByRole("button", { name: "Remove Desktop Integration" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("command-line tool is unlinked");
  await waitFor(() => expect(base.onRefresh).toHaveBeenCalledTimes(1));
  rerender(<Settings {...base} link={link("absent")} />);
  expect(screen.getByRole("alert")).toHaveTextContent("desktop integration could not be disabled");
  expect(screen.getByRole("button", { name: "Remove Desktop Integration" })).toBeEnabled();
});

it("replaces the editable path when Browse selects another executable", () => {
  const base = props();
  const { rerender } = render(<Settings {...base} selected="/previous/rzm" />);
  fireEvent.change(screen.getByLabelText("Global executable path"), {
    target: { value: "/typed/rzm" },
  });
  rerender(<Settings {...base} selected="/chosen/rzm" />);
  expect(screen.getByLabelText("Global executable path")).toHaveValue("/chosen/rzm");
  fireEvent.click(screen.getByRole("button", { name: "Use executable" }));
  expect(base.onSelect).toHaveBeenCalledWith("/chosen/rzm");
});

it("installs the command-line tool when it is missing or points elsewhere", () => {
  for (const [state, label] of [
    ["absent", "Install Command-Line Tool"],
    ["other-bundle", "Use This App's rzm"],
    ["dangling", "Repair Command-Line Tool"],
  ] as const) {
    const base = props();
    const { unmount } = render(<Settings {...base} link={link(state)} />);
    fireEvent.click(screen.getByRole("button", { name: label }));
    expect(base.onLink).toHaveBeenCalledWith("install");
    unmount();
  }
});

it("leaves a foreign rzm alone and offers nothing in a development build", () => {
  for (const state of ["foreign", "unsupported"] as const) {
    const { unmount } = render(<Settings {...props()} link={link(state)} />);
    expect(screen.queryByRole("button", { name: /Command-Line Tool|This App/ })).toBeNull();
    unmount();
  }
});

it("names a Homebrew rzm that comes before the installed link", () => {
  const base = props();
  render(
    <Settings
      {...base}
      link={link("installed", {
        path: "/opt/homebrew/bin/rzm",
        version: "rzm version v0.50.0",
        isApp: false,
      })}
    />,
  );
  expect(screen.getByText(/brew uninstall rhizome/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Remove Command-Line Tool" }));
  expect(base.onLink).toHaveBeenCalledWith("remove");
});

it("restarts into a ready update and checks otherwise", () => {
  const base = props();
  const { rerender } = render(
    <Settings {...base} update={{ state: "current", version: "0.51.0" }} />,
  );
  expect(screen.getByRole("status")).toHaveTextContent("Rhizome 0.51.0 is up to date.");
  fireEvent.click(screen.getByRole("button", { name: "Check for Updates" }));
  expect(base.onCheckUpdates).toHaveBeenCalled();
  rerender(<Settings {...base} update={{ state: "ready", version: "0.52.0" }} />);
  fireEvent.click(screen.getByRole("button", { name: "Restart to Update" }));
  expect(base.onInstallUpdate).toHaveBeenCalled();
});

it("records render timings in new windows once turned on", async () => {
  call.mockImplementation(async (operation, args) =>
    operation === "set-render-profiling"
      ? { enabled: (args as { enabled: boolean }).enabled, always: false }
      : { enabled: false, always: false },
  );
  render(<Settings {...props()} />);
  openGroup("Diagnostics");
  const box = screen.getByRole("checkbox", { name: "Record render timings" });
  await waitFor(() => expect(box).toBeEnabled());
  expect(box).not.toBeChecked();
  expect(screen.getByText("Applies to windows opened after you change it.")).toBeVisible();
  fireEvent.click(box);
  await waitFor(() => expect(box).toBeChecked());
  expect(call).toHaveBeenCalledWith("set-render-profiling", { enabled: true });
});

it("keeps render timings on in Rhizome Dev", async () => {
  call.mockResolvedValue({ enabled: true, always: true });
  render(<Settings {...props()} />);
  openGroup("Diagnostics");
  expect(await screen.findByText("Always on in Rhizome Dev.")).toBeVisible();
  const box = screen.getByRole("checkbox", { name: "Record render timings" });
  expect(box).toBeChecked();
  expect(box).toBeDisabled();
});

vi.mock("./CredentialImport", () => ({ CredentialImport: () => null }));

it("shows the signed-in team account with its sign-out action", async () => {
  call.mockImplementation(async (operation) =>
    operation === "team-status"
      ? {
          signed_in: true,
          email: "ada@example.test",
          origin: "https://team.example.test",
          session_expires_at: "2026-11-07T12:00:00Z",
        }
      : { enabled: false, always: false },
  );
  render(<Settings {...props()} />);
  openGroup("Search and evaluation services");
  expect(await screen.findByText("ada@example.test")).toBeVisible();
  expect(screen.getByRole("heading", { name: "Atomic Object server" })).toBeVisible();
  expect(screen.getByRole("button", { name: "Sign out" })).toBeEnabled();
});

it("offers the current Omarchy palette alongside presets and sends only the theme choice", () => {
  const base = props();
  const omarchy = {
    mode: "dark" as const,
    background: "#05182e",
    foreground: "#f6dcac",
    accent: "#faa968",
    emphasis: "#faa968",
  };
  const { rerender } = render(<Settings {...base} appearance={{ ...base.appearance, omarchy }} />);
  const follow = screen.getByRole("radio", { name: "Follow Omarchy" });
  expect(follow).not.toBeChecked();
  fireEvent.click(follow);
  expect(base.onAppearance).toHaveBeenCalledWith({ theme: "omarchy" });
  rerender(<Settings {...base} appearance={{ theme: "omarchy", appearance: "auto", omarchy }} />);
  expect(follow).toBeChecked();
  fireEvent.click(screen.getByRole("radio", { name: "Graphite" }));
  expect(base.onAppearance).toHaveBeenLastCalledWith({ theme: "graphite" });
});

it("chooses the app-wide appearance and theme", () => {
  const base = props();
  render(<Settings {...base} />);
  const appearance = screen.getByRole("radiogroup", { name: "Appearance" });
  expect(within(appearance).getByLabelText("Match System")).toBeChecked();
  fireEvent.click(within(appearance).getByLabelText("Dark"));
  expect(base.onAppearance).toHaveBeenCalledWith({ appearance: "dark" });
  const themes = screen.getByRole("radiogroup", { name: "Theme" });
  expect(within(themes).getAllByRole("radio")).toHaveLength(5);
  expect(within(themes).getByLabelText("Graphite")).toBeChecked();
  fireEvent.click(within(themes).getByLabelText("Spruce"));
  expect(base.onAppearance).toHaveBeenCalledWith({ theme: "spruce" });
});

it("closes on Escape like Done", () => {
  const onClose = vi.fn();
  render(<Settings {...props()} onClose={onClose} />);
  fireEvent.keyDown(window, { key: "Escape" });
  expect(onClose).toHaveBeenCalledOnce();
});

it("keeps Rhizome in the menu bar by default and saves the menu bar settings", async () => {
  call.mockImplementation(async (operation, args) => {
    if (operation === "menu-bar-settings") return { keepInMenuBar: true, launchAtLogin: false };
    if (operation === "set-menu-bar-settings")
      return { keepInMenuBar: true, launchAtLogin: false, ...args };
    return { enabled: false, always: false };
  });
  render(<Settings {...props()} />);
  const keep = await screen.findByRole("checkbox", {
    name: "Keep running in the menu bar when you quit",
  });
  await waitFor(() => expect(keep).toBeEnabled());
  expect(keep).toBeChecked();
  const login = screen.getByRole("checkbox", { name: "Launch at login, in the menu bar" });
  expect(login).not.toBeChecked();
  fireEvent.click(login);
  await waitFor(() => expect(login).toBeChecked());
  expect(call).toHaveBeenCalledWith("set-menu-bar-settings", { launchAtLogin: true });
});

it("saves the system tray settings on Linux", async () => {
  portableWindow("linux");
  call.mockImplementation(async (operation, args) => {
    if (operation === "menu-bar-settings") return { keepInMenuBar: true, launchAtLogin: false };
    if (operation === "set-menu-bar-settings")
      return { keepInMenuBar: true, launchAtLogin: false, ...args };
    return { enabled: false, always: false };
  });
  render(<Settings {...props()} />);
  expect(await screen.findByRole("heading", { name: "System tray" })).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Menu bar" })).toBeNull();
  const keep = screen.getByRole("checkbox", {
    name: "Keep running in the system tray when you quit",
  });
  expect(keep).toBeChecked();
  fireEvent.click(keep);
  await waitFor(() => expect(keep).not.toBeChecked());
  expect(call).toHaveBeenCalledWith("set-menu-bar-settings", { keepInMenuBar: false });
  const login = screen.getByRole("checkbox", { name: "Launch at login, in the system tray" });
  fireEvent.click(login);
  await waitFor(() => expect(login).toBeChecked());
  expect(call).toHaveBeenCalledWith("set-menu-bar-settings", { launchAtLogin: true });
});

it("refreshes the Linux system tray checkbox after removing desktop integration", async () => {
  portableWindow("linux");
  let launchAtLogin = true;
  call.mockImplementation(async (operation) => {
    if (operation === "menu-bar-settings") return { keepInMenuBar: true, launchAtLogin };
    if (operation === "desktop-integration-remove") {
      launchAtLogin = false;
      return link("absent");
    }
    return { enabled: false, always: false };
  });
  render(<Settings {...props()} link={link("installed")} />);
  const login = await screen.findByRole("checkbox", {
    name: "Launch at login, in the system tray",
  });
  await waitFor(() => expect(login).toBeChecked());
  fireEvent.click(screen.getByRole("button", { name: "Remove Desktop Integration" }));
  await waitFor(() => expect(login).not.toBeChecked());
  expect(call).toHaveBeenCalledWith("desktop-integration-remove", {});
});

it("shows no system tray settings on Linux without a tray", async () => {
  portableWindow("linux");
  call.mockImplementation(async (operation) =>
    operation === "menu-bar-settings" ? null : { enabled: false, always: false },
  );
  render(<Settings {...props()} />);
  await waitFor(() => expect(call).toHaveBeenCalledWith("menu-bar-settings", {}));
  expect(screen.queryByRole("heading", { name: "System tray" })).toBeNull();
});

it("has no menu bar or system tray settings on Windows", () => {
  portableWindow("windows");
  render(<Settings {...props()} />);
  expect(screen.queryByRole("heading", { name: "Menu bar" })).toBeNull();
  expect(screen.queryByRole("heading", { name: "System tray" })).toBeNull();
  expect(call).not.toHaveBeenCalledWith("menu-bar-settings", {});
});

it("displays Rhizome Dev build identity and branch in the header", () => {
  render(
    <Settings
      {...props()}
      info={{
        path: "/Applications/Rhizome Dev.app/Contents/MacOS/rzm",
        version: "v0.56.0",
        bundled: true,
        channel: "dev",
        isDevApp: true,
        commit: "abc1234",
        branch: "feat/dev-pinning",
      }}
    />,
  );
  expect(screen.getByText(/Rhizome Dev v0\.56\.0 \(abc1234\)/)).toBeVisible();
  expect(screen.getByText(/feat\/dev-pinning/)).toBeVisible();
});

it("keeps technical groups closed and opens one that needs attention", () => {
  const { rerender } = render(<Settings {...props()} link={link("absent")} />);
  const group = (title: string) => screen.getByText(title).closest("details");
  for (const title of [
    "Search and evaluation services",
    "Command-line tool",
    "Rhizome runtime",
    "Diagnostics",
  ])
    expect(group(title)).not.toHaveAttribute("open");
  expect(screen.getByText("Not installed")).toBeVisible();
  rerender(<Settings {...props()} link={link("dangling")} />);
  expect(group("Command-line tool")).toHaveAttribute("open");
  expect(screen.getByText("Needs repair")).toBeVisible();
  expect(screen.getByRole("button", { name: "Repair Command-Line Tool" })).toBeVisible();
});

it("tells an rzm the shell already runs apart from this app's missing copy", () => {
  render(
    <Settings
      {...props()}
      link={link("absent", { path: "/opt/homebrew/bin/rzm", version: "v0.50.0", isApp: false })}
    />,
  );
  expect(screen.getByText("Not installed. Your shell already runs another rzm.")).toBeVisible();
  expect(screen.getByText("Command-line tool").closest("details")).not.toHaveAttribute("open");
});

it("opens the runtime group when no Rhizome executable is found", () => {
  render(<Settings {...props()} info={{ path: "", version: "", bundled: false }} />);
  expect(screen.getByRole("heading", { name: "No Rhizome executable found" })).toBeVisible();
  expect(screen.getByLabelText("Global executable path")).toBeVisible();
  expect(screen.getByRole("button", { name: "Browse…" })).toBeVisible();
});

it("names the App tab and the project tab with its changes", () => {
  const onTab = vi.fn();
  render(
    <Settings
      {...props()}
      onTab={onTab}
      repository={{ name: "birdlog", branch: "main", changed: true, content: <p>Project</p> }}
    />,
  );
  expect(screen.getByRole("tab", { name: "App" })).toHaveAttribute("aria-selected", "true");
  const project = screen.getByRole("tab", { name: /This project · birdlog/ });
  expect(within(project).getByRole("img", { name: "Changes not applied" })).toBeVisible();
  expect(screen.getByText(/Settings stored in birdlog are under This project/)).toBeVisible();
  fireEvent.keyDown(project, { key: "ArrowRight" });
  expect(onTab).toHaveBeenCalledWith("repository");
});
