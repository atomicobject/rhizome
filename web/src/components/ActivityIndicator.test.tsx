import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { recordIndexProgress, resetIndexProgress } from "../query/indexProgress";
import { ActivityIndicator } from "./ActivityIndicator";
import { clearAllBackgroundActivities, setBackgroundActivity } from "./backgroundActivity";

describe("ActivityIndicator", () => {
  afterEach(() => {
    clearAllBackgroundActivities();
  });

  it("renders nothing when no background activities are running", () => {
    const { container } = render(<ActivityIndicator />);
    expect(container.firstChild).toBeNull();
  });

  it("measures indexing, and only indexing, in the popover", () => {
    render(<ActivityIndicator />);
    act(() => {
      setBackgroundActivity("index", { title: "Indexing", source: "index" });
      setBackgroundActivity("starter:ao-kb", { title: "Starter", source: "starter" });
      recordIndexProgress({ revision: 1, state: "running", done: 3, total: 12, percent: 25 });
    });
    fireEvent.mouseEnter(screen.getByTestId("activity-indicator"));
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuetext", "3 of 12");

    act(resetIndexProgress);
    expect(screen.queryByRole("progressbar")).toBeNull();
  });

  it("shows on hover and pins on click for multiple background processes", () => {
    render(<ActivityIndicator />);

    act(() => {
      setBackgroundActivity("index", {
        title: "Indexing",
        detail: "Updating index…",
        source: "index",
      });
      setBackgroundActivity("starter:ao-kb", {
        title: "AO Knowledge Base",
        detail: "Publishing the Knowledge Base index",
        source: "starter",
      });
    });

    const trigger = screen.getByTestId("activity-indicator");
    expect(trigger).toHaveTextContent("2 active");

    // Hover opens the popover; mouse leave closes it when not pinned.
    fireEvent.mouseEnter(trigger);
    const popover = screen.getByTestId("activity-popover");
    expect(popover).toHaveTextContent("Indexing");
    expect(popover).toHaveTextContent("Updating index…");
    expect(popover).toHaveTextContent("AO Knowledge Base");
    expect(popover).toHaveTextContent("Publishing the Knowledge Base index");

    fireEvent.mouseLeave(trigger);
    expect(screen.queryByTestId("activity-popover")).toBeNull();

    // Click pins the popover open even after mouse leave; Escape closes it.
    fireEvent.click(trigger);
    expect(screen.getByTestId("activity-popover")).toBeInTheDocument();
    fireEvent.mouseLeave(trigger);
    expect(screen.getByTestId("activity-popover")).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByTestId("activity-popover")).toBeNull();

    // Escape also closes a list opened by hover while the pointer stays put.
    fireEvent.mouseEnter(trigger);
    expect(screen.getByTestId("activity-popover")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByTestId("activity-popover")).toBeNull();
  });
});
