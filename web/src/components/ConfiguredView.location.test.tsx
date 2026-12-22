import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { useEffect, useState } from "react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import type { ViewExecuteResponse, ViewTableRow } from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { nativePreferenceScope } from "../viewPreferences/native";
import { clearPreferenceStores } from "../viewPreferences/store";
import { preferenceServer } from "../viewPreferences/testServer";
import { ConfiguredView, type ConfiguredViewProps } from "./ConfiguredView";
import {
  baseView,
  execution,
  firstRow,
  holdRecordRead,
  leaf,
  secondRow,
} from "./ConfiguredView.testFixtures";
import type { RecordLocation } from "./useCollectionSelection";

const ALPHA = "docs/specs/alpha.md";

const BRAVO = "docs/specs/bravo.md";

const FIELD = "frontmatter.spec-status";

const CONTEXT = { kind: "type", type: "ProductSpec" } as const;

const charlie: ViewTableRow = {
  ...secondRow,
  ref: { notePath: "docs/specs/charlie.md", kind: "NOTE" },
  path: "docs/specs/charlie.md",
  title: "Charlie Spec",
};

/** One group per list of rows. A record in two of them repeats, as under a field of several values. */
function grouped(groups: Record<string, ViewTableRow[]>): ViewExecuteResponse {
  const result = execution(Object.values(groups).flat());
  let rowStart = 0;

  return {
    ...result,
    state: Object.assign(result.state, { group: { field: FIELD } }),
    groups: Object.entries(groups).map(([value, rows]) => {
      const start = rowStart;
      rowStart += rows.length;

      return {
        field: FIELD,
        key: `${FIELD}=${value}`,
        label: value,
        value,
        count: rows.length,
        depth: 0,
        rowStart: start,
        rowEnd: rowStart,
      };
    }),
  };
}

const http = withFakeFetch();

beforeEach(() => holdRecordRead(http));

afterEach(() => clearPreferenceStores());

type Shown = Partial<ConfiguredViewProps> & Pick<RecordLocation, "record" | "row">;

/** The view with its open record on a URL, as a page keeps it. */
function openAt(record: string | null, start: ViewExecuteResponse) {
  const url = { record };
  let change = (_next: Partial<Shown>) => {};

  function Page() {
    const [{ record: open, row, ...props }, setShown] = useState<Shown>({
      record,
      execution: start,
    });

    change = (next) => act(() => setShown((before) => ({ ...before, ...next })));

    useEffect(() => {
      url.record = open;
    });

    return (
      <ConfiguredView
        view={baseView}
        execution={null}
        loading={false}
        error={null}
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
        location={{
          record: open,
          row,
          onRecordChange: (id) => setShown((before) => ({ ...before, record: id })),
        }}
        {...props}
      />
    );
  }

  renderWithQueryClient(<Page />);

  /** `change` stands for Back, a link, or a new answer from the server. */
  return { url, change: (next: Partial<Shown>) => change(next) };
}

const chosen = () => screen.queryByRole("link", { name: /Spec$/, current: true });

const band = (name: string) => screen.getByRole("button", { name: new RegExp(`^${name}`) });

describe("a collection's record on the URL", () => {
  it("opens a record further down than the rows read, and no other while it is looked up", () => {
    const { url, change } = openAt("docs/specs/charlie.md", execution());

    expect(screen.queryByRole("region", { name: "Open record" })).toBeNull();
    expect(chosen()).toBeNull();

    change({ row: charlie });
    expect(leaf()).toHaveTextContent("Charlie Spec");
    expect(chosen()).toBeNull();
    expect(url.record).toBe("docs/specs/charlie.md");

    fireEvent.keyDown(document.body, { key: "j" });
    expect(leaf()).toHaveTextContent("Alpha Spec");
    expect(url.record).toBe(ALPHA);
  });

  it("opens the closed group of a record that a link or Back names, and saves nothing", async () => {
    const server = preferenceServer(http);
    const saved = () => server.read(nativePreferenceScope(baseView, CONTEXT)).values;
    const { change } = openAt(ALPHA, grouped({ Active: [firstRow], Draft: [secondRow] }));

    change({ vaultKey: "vault", context: CONTEXT });
    fireEvent.click(band("Draft"));
    await waitFor(() => expect(saved()).toHaveProperty("native.tableGroups"));
    const before = structuredClone(saved());

    change({ record: BRAVO });
    expect(band("Draft")).toHaveAttribute("aria-expanded", "true");
    expect(leaf()).toHaveTextContent("Bravo Spec");
    expect(saved()).toEqual(before);

    // The reader can still close it, and Back opens it again.
    fireEvent.click(band("Draft"));
    expect(band("Draft")).toHaveAttribute("aria-expanded", "false");
    change({ record: ALPHA });
    change({ record: BRAVO });
    expect(band("Draft")).toHaveAttribute("aria-expanded", "true");
  });

  it("names the record, whichever of its rows was chosen, and keeps that row", () => {
    const { url } = openAt(null, grouped({ Active: [firstRow, secondRow], Draft: [firstRow] }));
    const [, again] = screen.getAllByRole("link", { name: "Alpha Spec" });

    fireEvent.click(again);
    expect(url.record).toBe(ALPHA);
    expect(chosen()).toBe(again);
  });

  it("names the record that takes the place of one an edit took off the list, once it is certain", () => {
    const { url, change } = openAt(ALPHA, execution());

    change({ execution: execution([secondRow]), stagedEditsPending: true });
    expect(leaf()).toHaveTextContent("Bravo Spec");
    expect(url.record).toBe(ALPHA);

    change({ stagedEditsPending: false });
    expect(url.record).toBe(BRAVO);
  });
});
