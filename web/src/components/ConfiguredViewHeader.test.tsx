import { render } from "@testing-library/react";
import { expect, it, onTestFinished, vi } from "vitest";

import { ViewSelector } from "../views/ViewSelector";
import { ViewHeader } from "./ConfiguredViewHeader";

/** Lays the title out as cut to one letter until the tools drop their labels. */
function narrowPage(title: number) {
  const scroll = vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(title);

  const client = vi
    .spyOn(HTMLElement.prototype, "clientWidth", "get")
    .mockImplementation(function (this: HTMLElement) {
      return this.closest("[data-fit=full]") ? 12 : 150;
    });

  onTestFinished(() => {
    scroll.mockRestore();
    client.mockRestore();
  });
}

const page = (
  <ViewHeader
    title="Context shards"
    tabs={
      <ViewSelector
        target={{
          choices: [{ id: "table", name: "Table", renderer: "table" }],
          defaultChoiceId: "table",
        }}
        selectedId="table"
        onSelect={() => {}}
      />
    }
    tools={<button type="button">Filter</button>}
  />
);

const fit = (container: HTMLElement) =>
  container.querySelector(".view-header__title-row")?.getAttribute("data-fit");

it("drops the tools' labels before it cuts the title of a page with one view", () => {
  narrowPage(150);
  expect(fit(render(page).container)).toBe("icons");
});

it("gives the tools their own line when icons still leave the title unreadable", () => {
  narrowPage(420);
  expect(fit(render(page).container)).toBe("stack");
});
