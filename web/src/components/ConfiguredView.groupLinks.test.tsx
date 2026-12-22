import { within } from "@testing-library/react";
import { expect, it } from "vitest";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredViewCards } from "./ConfiguredViewCards";
import { ConfiguredViewBoard } from "./ConfiguredViewBoard";
import { ideaBoard } from "./ConfiguredView.profileFixtures";
import { inSheet, rendererProps } from "./ConfiguredView.testFixtures";

it.each(["cards", "board"])("names every link of a record on grouped %s", (mode) => {
  const execution = ideaBoard();
  execution.groups = [
    {
      depth: 0,
      key: "agents",
      field: "opportunities",
      value: "agents",
      label: "Agents",
      count: 3,
      rowStart: 0,
      rowEnd: 3,
    },
  ];
  const props = rendererProps({ execution });
  render(
    mode === "cards" ? <ConfiguredViewCards {...props} /> : <ConfiguredViewBoard {...props} />,
  );

  const titles = inSheet().getAllByRole("link", { name: "Bravo" });
  expect(titles.length).toBeGreaterThan(0);

  for (const title of titles) {
    const card = title.closest("article")!;
    expect(within(card).getByRole("link", { name: "Agents" })).toBeVisible();
    expect(within(card).getByTitle("Opportunities: Agents, Products")).toBeVisible();
  }
});
