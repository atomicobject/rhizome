import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";

import { DiffStat, FileDiff } from "./FileDiff";

it("counts the lines a file gains and loses, and says nothing without any", () => {
  const { container, rerender } = render(
    <DiffStat diff={"--- a/a.md\n+++ b/a.md\n@@ -1,2 +1,3 @@\n-old\n+new\n+more\n same"} />,
  );

  expect(container).toHaveTextContent("+2 −1");
  expect(screen.getByText("2 added, 1 removed")).toBeInTheDocument();

  rerender(<DiffStat diff="" />);
  expect(container).toBeEmptyDOMElement();
});

it("draws the start of a very long diff until the rest is asked for", () => {
  const diff = [
    "@@ -0,0 +1,999 @@",
    ...Array.from({ length: 999 }, (_, index) => `+line ${index + 1}`),
  ].join("\n");

  render(<FileDiff diff={diff} />);

  expect(screen.queryByText(/line 999/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Show all 1,000 lines" }));
  expect(screen.getByText(/line 999/)).toBeInTheDocument();
  expect(screen.queryByRole("button")).toBeNull();
});
