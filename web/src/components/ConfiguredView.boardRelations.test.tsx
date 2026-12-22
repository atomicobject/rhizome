import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ConfiguredViewBoard } from "./ConfiguredViewBoard";
import { idea, ideaBoard } from "./ConfiguredView.profileFixtures";
import { rendererProps } from "./ConfiguredView.testFixtures";

it("opens a card's first linked record without opening, selecting, or dragging the card", () => {
  const onOpenRow = vi.fn();

  const { container } = render(
    <ConfiguredViewBoard
      {...rendererProps({
        execution: ideaBoard(
          [idea("Alpha", "captured", { opportunities: ["One", "Two", "Three"] })],
          { lanes: false },
        ),
        onOpenRow,
        onStageOps: vi.fn(async () => {}),
      })}
    />,
  );

  const card = within(screen.getByRole("article"));
  const link = card.getByRole("link", { name: "One" });

  // One link and how many more there are; the open record lists them all.
  expect(card.getByText("+2")).toBeVisible();
  expect(card.queryByText("Two")).toBeNull();
  expect(card.getByTitle("Opportunities: One, Two, Three")).toBeVisible();

  expect(fireEvent.dragStart(link)).toBe(false);
  fireEvent.click(link);
  expect(onOpenRow).toHaveBeenCalledTimes(1);
  expect(onOpenRow.mock.calls[0]?.[0]).toMatchObject({ path: "opps/One.md" });
  expect(container.querySelector(".collection-leaf")).toBeNull();
});
