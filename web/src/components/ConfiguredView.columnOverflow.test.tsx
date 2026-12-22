import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { inLeaf, inSheet, rowTitles } from "./ConfiguredView.testFixtures";
import { typeExecution, typeView as view } from "./ConfiguredView.typeFixtures";

/** Lays the list out at `width` pixels and reports it to its observer. */
function tableWidth(width: number) {
  const original = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientWidth");
  const originalObserver = globalThis.ResizeObserver;

  Object.defineProperty(HTMLElement.prototype, "clientWidth", {
    configurable: true,
    get(this: HTMLElement) {
      return this.matches(".rz-sheet, .configured-view__list") ? width : 0;
    },
  });

  globalThis.ResizeObserver = class {
    constructor(private readonly callback: ResizeObserverCallback) {}

    observe() {
      this.callback([], this);
    }

    unobserve() {}
    disconnect() {}
  };

  return () => {
    if (original) Object.defineProperty(HTMLElement.prototype, "clientWidth", original);
    globalThis.ResizeObserver = originalObserver;
  };
}

describe("columns that do not fit", () => {
  let restore = () => {};

  afterEach(() => restore());

  describe("in a narrow list", () => {
    beforeEach(() => {
      restore = tableWidth(330);
    });

    it("leaves the ID out of the row and keeps it on the open record", () => {
      render(view({ execution: typeExecution({ groups: [] }) }));

      expect(rowTitles()).toEqual(["Alpha Spec", "Bravo Spec"]);
      expect(screen.queryByRole("columnheader", { name: "ID" })).toBeNull();
      expect(inSheet().queryByText("SPEC-0001")).toBeNull();
      expect(inSheet().getAllByText("Active")[0]).toBeVisible();
      expect(inLeaf().getByText("SPEC-0001")).toBeVisible();
    });
  });

  describe("in a wide list", () => {
    beforeEach(() => {
      restore = tableWidth(1200);
    });

    it("keeps every column but the grouped one, and lets the title take the slack", () => {
      render(view());

      expect(
        screen.getAllByRole("columnheader").map((head) => head.getAttribute("aria-label")),
      ).toEqual(["Product spec", "ID", "Updated"]);

      const columns = document
        .querySelector<HTMLElement>(".rz-ledger")!
        .style.getPropertyValue("--columns");

      expect(columns).toMatch(/^16px minmax\(0, 1fr\) \d+px \d+px$/);
    });

    it("makes a short number column at least as wide as its own name", () => {
      const base = typeExecution();

      const execution = {
        ...base,
        columns: [
          { field: "title", label: "Title" },
          { field: "evidenceCount", label: "Evidence" },
        ],
        capabilities: [
          ...base.capabilities!,
          {
            key: "evidenceCount",
            label: "Evidence",
            valueKind: "number",
            sortable: true,
            groupable: false,
          },
        ],
        rows: base.rows.map((row) => ({ ...row, fields: { ...row.fields, evidenceCount: 3 } })),
        groups: [],
      };

      render(view({ execution }));

      const columns = document
        .querySelector<HTMLElement>(".rz-ledger")!
        .style.getPropertyValue("--columns");

      const width = Number(/ (\d+)px$/.exec(columns)?.[1]);
      // "Evidence" at 13px is about 56px wide, and a sortable head adds its arrow.
      expect(width).toBeGreaterThanOrEqual(68);
    });
  });
});
