import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { expect, it } from "vitest";

import { HeaderTabs } from "./HeaderTabs";

function Tabs() {
  const [active, setActive] = useState<"all" | "notes" | "code">("all");

  return (
    <HeaderTabs
      id="results"
      label="Search in"
      tabs={[
        { id: "all", label: "All" },
        { id: "notes", label: "Notes" },
        { id: "code", label: "Code" },
      ]}
      active={active}
      onSelect={setActive}
    />
  );
}

it("is one Tab stop that arrow keys move through, choosing as they go", () => {
  render(<Tabs />);
  const tab = (name: string) => screen.getByRole("tab", { name });

  expect(tab("All")).toHaveAttribute("aria-selected", "true");
  expect(tab("All")).toHaveAttribute("aria-controls", "results-panel");
  expect(tab("Notes")).toHaveAttribute("tabindex", "-1");

  tab("All").focus();
  fireEvent.keyDown(tab("All"), { key: "ArrowRight" });
  expect(tab("Notes")).toHaveFocus();
  expect(tab("Notes")).toHaveAttribute("aria-selected", "true");
  expect(tab("Notes")).toHaveAttribute("tabindex", "0");

  fireEvent.keyDown(tab("Notes"), { key: "End" });
  expect(tab("Code")).toHaveFocus();
});
