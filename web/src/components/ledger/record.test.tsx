import { act, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Leaf } from "./Leaf";
import { LEAF_RANGE, setLeafWidth } from "./leafWidth";
import { Masthead, RecordLedger } from "./record";
import { Row } from "./rows";
import { useLedgerSelection } from "./useLedgerSelection";

function Page() {
  const selection = useLedgerSelection({ ids: ["a"] });

  return (
    <RecordLedger
      label="Parts"
      columns={[{ label: "Story" }]}
      selection={selection}
      leaf={<Leaf title="Story one" />}
      masthead={
        <Masthead
          kind="Spec"
          title="Workbench"
          facts={[
            { label: "Status", value: "Active" },
            { label: "Replaced by", value: null },
          ]}
        >
          <p>
            <b>Two stories wait.</b>
          </p>
        </Masthead>
      }
    >
      <Row id="a" title="Story one" />
    </RecordLedger>
  );
}

const width = vi.spyOn(HTMLElement.prototype, "clientWidth", "get");

afterEach(() => {
  width.mockReset();
  window.localStorage.clear();
  setLeafWidth(LEAF_RANGE.initial);
});

describe("RecordLedger", () => {
  it("names the record over its parts, and leaves out a blank fact", () => {
    width.mockReturnValue(1300);
    render(<Page />);

    const head = screen.getByRole("banner");

    expect(within(head).getByRole("heading", { level: 1, name: "Workbench" })).toBeTruthy();
    expect(screen.getAllByRole("term").map((each) => each.textContent)).toEqual(["Status"]);
    expect(head.closest(".rz-sheet")).toBeNull();
    expect(screen.getByRole("article", { name: "Story one" })).toBeTruthy();
  });

  it("scrolls the masthead with the list where the leaf is a page", () => {
    width.mockReturnValue(390);
    const { container } = render(<Page />);

    expect(container.querySelector(".rz-sheet > .rz-masthead")).toBeTruthy();
    expect(container.querySelectorAll(".rz-masthead")).toHaveLength(1);
  });

  it("keeps its facts on the leaf's edge when the leaf changes width", () => {
    width.mockReturnValue(1300);
    const { container } = render(<Page />);

    const edge = () =>
      container.querySelector<HTMLElement>(".rz-masthead")?.style.getPropertyValue("--leaf-width");

    act(() => setLeafWidth(520));

    expect(edge()).toBe("520px");
  });
});
