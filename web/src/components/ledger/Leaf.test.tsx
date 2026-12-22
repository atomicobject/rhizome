import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Ask, Leaf, LeafAction, LeafItem } from "./Leaf";
import { LEAF_RANGE, setLeafWidth, useLeafWidth } from "./leafWidth";
import { DayTile, Initials, initialsOf, Mark } from "./marks";
import {
  Panel,
  PanelFind,
  PanelFooter,
  PanelGroup,
  PanelMessage,
  PanelRow,
  PanelSection,
} from "./panel";
import { Section } from "./section";

afterEach(() => {
  window.localStorage.clear();
});

describe("Leaf", () => {
  it("shows the facts a record has and drops the blank ones", () => {
    render(
      <Leaf
        title="A spec"
        facts={[
          { label: "Status", value: "Active" },
          { label: "Owner", value: null },
          { label: "Branch", value: "" },
          { label: "Reviewers", value: [] },
          { label: "Open checks", value: 0 },
          { label: "Specs", value: "Two", count: 2 },
        ]}
      />,
    );

    expect(screen.getAllByRole("term").map((each) => each.textContent)).toEqual([
      "Status",
      "Open checks",
      "Specs 2",
    ]);
  });

  it("keeps a named fact's editor with its own field when one above it goes", () => {
    const fact = (id: string) => ({ id, label: id, value: <input aria-label={id} /> });
    const { rerender } = render(<Leaf title="A spec" facts={["due", "owner", "team"].map(fact)} />);

    fireEvent.change(screen.getByLabelText("owner"), { target: { value: "Ann" } });
    rerender(<Leaf title="A spec" facts={["owner", "team"].map(fact)} />);
    expect(screen.getByLabelText("owner")).toHaveValue("Ann");
    expect(screen.getByLabelText("team")).toHaveValue("");
  });

  it("puts its sections under its title", () => {
    render(
      <Leaf title="A spec">
        <Section title="Scope">Text</Section>
      </Leaf>,
    );

    expect(screen.getByRole("article", { name: "A spec" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "A spec", level: 2 })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Scope", level: 3 })).toBeTruthy();
  });

  it("keeps its cover over the title while the record loads", () => {
    const { container } = render(
      <Leaf title="A spec" cover={<svg aria-label="Map" />} status={{ status: "loading" }} />,
    );

    const cover = container.querySelector(".rz-leaf-cover");

    expect(cover?.contains(screen.getByLabelText("Map"))).toBe(true);
    expect(cover?.nextElementSibling?.contains(screen.getByRole("heading"))).toBe(true);
  });

  it("keeps the title while the record loads or fails", () => {
    const { rerender } = render(<Leaf title="A spec" status={{ status: "loading" }} lead="Lead" />);

    expect(screen.getByRole("heading", { name: "A spec" })).toBeTruthy();
    expect(screen.queryByText("Lead")).toBeNull();

    rerender(
      <Leaf
        title="A spec"
        status={{ status: "error", error: new Error("Offline"), retry: () => undefined }}
      />,
    );
    expect(screen.getByRole("alert").textContent).toContain("Offline");
  });

  it("names an action's key, and opens beside with Cmd", () => {
    const onOpen = vi.fn();
    render(
      <LeafAction shortcut="Enter" href="#record" onOpen={onOpen}>
        Open
      </LeafAction>,
    );

    const link = screen.getByRole("link", { name: "Open" });

    expect(link.getAttribute("aria-keyshortcuts")).toBe("Enter");
    fireEvent.click(link, { metaKey: true });
    expect(onOpen).toHaveBeenCalledWith({ beside: true });
  });

  it("asks chat with a draft by default", async () => {
    const send = vi.fn(() => Promise.resolve());

    render(<Ask text="Help me decide" send={send} />);
    fireEvent.click(screen.getByRole("button", { name: "Ask" }));
    expect((await screen.findByRole("status")).textContent).toBe("Drafted in Rhizome chat.");
    expect(send).toHaveBeenCalledWith("Help me decide", "draft");
  });

  it("sends a request with its own verb and icon, in line with the other actions", async () => {
    const send = vi.fn(() => Promise.resolve());

    const { container } = render(
      <Ask
        text="Approve this"
        mode="send"
        label="Approve"
        shortcut="Y"
        icon={<svg data-testid="check" />}
        end={false}
        send={send}
      />,
    );

    const action = screen.getByRole("button", { name: "Approve" });

    expect(action.getAttribute("aria-keyshortcuts")).toBe("Y");
    expect(action.contains(screen.getByTestId("check"))).toBe(true);
    expect(container.querySelector("[data-end]")).toBeNull();
    fireEvent.click(action);
    expect((await screen.findByRole("status")).textContent).toBe("Sent to Rhizome chat.");
    expect(send).toHaveBeenCalledWith("Approve this", "send");
  });

  it("shows no key for Ask where no key works", () => {
    render(<Ask text="Help me decide" shortcut={null} send={() => Promise.resolve()} />);

    const action = screen.getByRole("button", { name: "Ask" });

    expect(action.hasAttribute("aria-keyshortcuts")).toBe(false);
    expect(action.querySelector("kbd")).toBeNull();
  });

  it("explains an action on hover without changing its name", () => {
    render(
      <LeafAction title="Remove the worktree and its branch" disabled>
        Discard
      </LeafAction>,
    );

    const action = screen.getByRole("button", { name: "Discard" });

    expect(action.getAttribute("title")).toBe("Remove the worktree and its branch");
    expect(action.hasAttribute("disabled")).toBe(true);
  });

  it("lists items with a note and a second line", () => {
    render(
      <ul>
        <LeafItem note="Proposed" detail="Technical spec">
          Design system
        </LeafItem>
      </ul>,
    );
    expect(screen.getByRole("listitem").textContent).toBe("Design systemTechnical specProposed");
  });
});

describe("leaf width", () => {
  function Width() {
    return <output>{useLeafWidth()}</output>;
  }

  it("is remembered, kept in range, and shared with other frames", () => {
    render(<Width />);
    expect(screen.getByRole("status").textContent).toBe(String(LEAF_RANGE.initial));

    fireEvent.click(document.body);
    setLeafWidth(9999);
    window.dispatchEvent(new StorageEvent("storage", { key: "rhizome:ledger:leaf:v1" }));

    return vi.waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(String(LEAF_RANGE.max)),
    );
  });
});

describe("marks", () => {
  it("takes the first and last initials of a name", () => {
    expect(
      ["Ada Lovelace", "Ada", "Ada B. (Guest) Lovelace", "émile zola", "", "—"].map(initialsOf),
    ).toEqual(["AL", "A", "AL", "ÉZ", "?", "?"]);
  });

  it("always has a name, shown or not", () => {
    render(
      <>
        <Mark kind="decision" fill="half" label="Yours and the team's" />
        <Mark fill="done" label="Complete" showLabel />
        <Initials name="Ada Lovelace" />
      </>,
    );
    expect(screen.getByTitle("Yours and the team's").textContent).toBe("Yours and the team's");
    expect(screen.getByText("Complete").className).toBe("rz-mark-label");
    expect(screen.getByTitle("Ada Lovelace").textContent).toBe("ALAda Lovelace");
  });

  it("shows a date's own day in every time zone, and text that is not a date as it is", () => {
    render(
      <>
        <DayTile date="2026-12-01" />
        <DayTile date="soon" />
      </>,
    );
    expect(screen.getByText("1").tagName).toBe("B");
    expect(screen.getByText("soon")).toBeTruthy();
  });
});

describe("panel", () => {
  it("groups rows under counted headings, over one footer line", () => {
    const onOpen = vi.fn();

    render(
      <Panel label="In hand">
        <PanelSection title="Decide" count={2}>
          <PanelRow note="4d" onOpen={onOpen}>
            First
          </PanelRow>
        </PanelSection>
        <PanelFooter>149 stories to settle</PanelFooter>
      </Panel>,
    );

    fireEvent.click(screen.getByRole("button", { name: "First 4d" }));
    expect(onOpen).toHaveBeenCalledWith({ beside: false });
    expect(screen.getByRole("region", { name: "Decide" })).toBeTruthy();
  });

  it("finds, browses, and says when a read failed", () => {
    const onRetry = vi.fn();
    const onSubmit = vi.fn();
    const onChange = vi.fn();

    render(
      <Panel label="Knowledge">
        <PanelFind label="Find by title" onSubmit={onSubmit} onChange={onChange} />
        <PanelGroup title="Folders" count={2}>
          <ul>
            <PanelRow note={3} href="/docs" label="sources/docs, 3 sources">
              docs
            </PanelRow>
          </ul>
        </PanelGroup>
        <PanelMessage tone="risk" onRetry={onRetry}>
          Could not read the KB.
        </PanelMessage>
        <PanelMessage>No title matches.</PanelMessage>
      </Panel>,
    );

    const find = screen.getByRole("searchbox", { name: "Find by title" });
    fireEvent.change(find, { target: { value: "tick" } });
    expect(onChange).toHaveBeenCalled();
    fireEvent.submit(find);
    expect(onSubmit).toHaveBeenCalledTimes(1);

    const row = screen.getByRole("link", { name: "sources/docs, 3 sources", hidden: true });
    expect(row.closest("details")?.open).toBe(false);
    // No mark was given, so the row keeps no column for one.
    expect(row.querySelector(".rz-panel-mark")).toBeNull();
    expect(screen.getByRole("alert").textContent).toBe("Could not read the KB. Retry");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});
