import { fireEvent, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredView } from "./ConfiguredView";
import { baseView, execution } from "./ConfiguredView.testFixtures";

it.each(["empty", "failed", "missing"])(
  "drops the bands after a %s result and brings them back on recovery",
  (result) => {
    const data = execution();
    data.groups = [
      {
        key: "draft",
        label: "Draft",
        value: "draft",
        field: "frontmatter.spec-status",
        depth: 0,
        count: 2,
        rowStart: 0,
        rowEnd: 2,
        collapsedByDefault: true,
      },
    ];

    const props = {
      view: baseView,
      execution: data,
      loading: false,
      error: null,
      state: {},
      onStateChange: () => {},
      onRefresh: () => {},
      onOpenRow: () => {},
    };

    const { rerender } = render(<ConfiguredView {...props} />);

    const draft = () => screen.queryByRole("button", { name: "Draft 2" });
    expect(draft()).toHaveAttribute("aria-expanded", "false");
    rerender(
      <ConfiguredView
        {...props}
        execution={result === "missing" ? null : result === "empty" ? execution([]) : data}
        error={result === "failed" ? "Failed" : null}
      />,
    );
    expect(draft()).toBeNull();
    rerender(<ConfiguredView {...props} />);
    fireEvent.click(draft()!);
    expect(draft()).toHaveAttribute("aria-expanded", "true");
  },
);
