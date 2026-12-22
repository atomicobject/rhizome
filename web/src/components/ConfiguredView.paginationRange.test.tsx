import { act, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { type ViewHeaderSlots, ViewHeaderSlotsProvider } from "./ConfiguredViewHeader";
import { executedWith, STATUS, typeExecution, typeView } from "./ConfiguredView.typeFixtures";

it("says how many of the records are loaded, on every layout", () => {
  for (const variant of ["table", "card", "kanban"] as const) {
    const mounted = render(
      typeView({
        state: { variant },
        execution: typeExecution({
          pageInfo: { total: 4, offset: 0, first: 2, returned: 2, hasMore: true },
        }),
      }),
    );

    expect(screen.getByText("2 of 4 records")).toBeInTheDocument();
    mounted.unmount();
  }

  render(typeView());
  expect(screen.getByText("2 records")).toBeInTheDocument();
});

it("counts a record once in the header when a list puts it in several bands", async () => {
  const count = document.createElement("span");
  document.body.append(count);

  const slots: ViewHeaderSlots = {
    count,
    tools: null,
    subtitle: null,
    tabTools: null,
    tabs: null,
    setOwnParent: () => {},
  };

  const base = typeExecution();
  const [alpha, bravo] = base.rows;

  const execution = {
    ...executedWith({ group: { field: STATUS } }),
    // Alpha is in both bands, so the server returns three rows for two records.
    rows: [alpha, alpha, bravo],
    groups: [
      { ...base.groups![0], count: 1, rowStart: 0, rowEnd: 1 },
      { ...base.groups![1], count: 2, rowStart: 1, rowEnd: 3 },
    ],
    pageInfo: { total: 3, records: 2, offset: 0, first: 25, returned: 3, hasMore: false },
  };

  render(
    <ViewHeaderSlotsProvider value={slots}>{typeView({ execution })}</ViewHeaderSlotsProvider>,
  );
  await act(async () => {});

  expect(count).toHaveTextContent("2");
  expect(screen.getByText("2 records")).toBeInTheDocument();
  // A band still counts every record in it.
  expect(screen.getByRole("button", { name: "Active 1" })).toBeVisible();
  expect(screen.getByRole("button", { name: "Draft 2" })).toBeVisible();
  count.remove();
});
