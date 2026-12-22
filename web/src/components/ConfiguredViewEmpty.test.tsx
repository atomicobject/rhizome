import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { TypeDoc, ViewTableRow } from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredView } from "./ConfiguredView";
import {
  baseView,
  execution,
  firstRow,
  holdRecordRead,
  inSheet,
  renderView,
  rowTitle,
  secondRow,
} from "./ConfiguredView.testFixtures";
import { holds, howMade } from "./ConfiguredViewEmpty";
import { useOntologyTypeMetadataQuery } from "./useNotesQueries";

const http = withFakeFetch();

const spec: TypeDoc = {
  name: "ProductSpec",
  role: "NOTE",
  description: "What a product does\nand why.",
  paths: ["docs/specs/**"],
  fields: [
    { name: "status", kind: "scalar", required: true, summary: "Where the spec stands" },
    { name: "governs", kind: "link", typeName: "Effort", list: true },
    { name: "efforts", kind: "reverse", typeName: "Effort" },
  ],
};

describe("a type with no records", () => {
  it("says what the type is for, what it records, and how one is made", async () => {
    http.json("GET", "/api/v1/ontology/types/ProductSpec", { count: 0, type: spec });
    renderView({ execution: execution([]) });

    expect(
      await screen.findByRole("heading", { name: "No product spec records yet" }),
    ).toBeVisible();
    expect(await screen.findByText("What a product does and why.")).toBeVisible();

    const table = screen.getByRole("table", { name: "What a product spec records" });
    expect(await within(table).findByText("Where the spec stands")).toBeVisible();
    expect(within(table).getByText("Any number of effort")).toBeVisible();
    // Records that link here are written on the other side.
    expect(within(table).queryByText("Efforts")).toBeNull();
    expect(within(table).getByText("2 fields")).toBeVisible();

    const made = screen.getByRole("region", { name: "Open record" });
    expect(made).toHaveTextContent("A note saved in the right place becomes one");
    expect(made).toHaveTextContent("docs/specs/**");
    expect(within(made).getByRole("link", { name: /Open schema/ })).toHaveAttribute(
      "href",
      "/ontology/type/ProductSpec",
    );
  });

  it("keeps the way back for a filter that matches nothing", () => {
    const onStateChange = vi.fn();
    renderView({
      execution: execution([]),
      state: { filters: [{ field: "title", op: "contains", value: "zzz" }] },
      onStateChange,
    });

    expect(screen.getByText("No product spec records match")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Clear search and filters" }));
    expect(onStateChange).toHaveBeenCalledWith(expect.objectContaining({ filters: [] }));
    expect(http.count("GET", "/api/v1/ontology/types/ProductSpec")).toBe(0);
  });
});

describe("a type with only a few records", () => {
  /** The page's own read of the type, which its header makes. */
  function Page({ rows }: { rows: ViewTableRow[] }) {
    useOntologyTypeMetadataQuery("ProductSpec", null);

    return <ConfiguredView view={baseView} execution={execution(rows)} loading={false} {...page} />;
  }

  const page = {
    error: null,
    state: {},
    vaultKey: null,
    onStateChange: () => {},
    onRefresh: () => {},
    onOpenRow: () => {},
  };

  const about = () => screen.queryByRole("heading", { name: "About product spec records" });

  beforeEach(() => holdRecordRead(http));

  it("follows them with what the type is about", async () => {
    http.json("GET", "/api/v1/ontology/types/ProductSpec", {
      count: 2,
      type: { ...spec, authoring: "Write one under `docs/specs`." },
    });
    render(<Page rows={[firstRow, secondRow]} />);

    expect(await screen.findByText("Write one under docs/specs.")).toBeVisible();
    expect(about()).toBeVisible();
    expect(inSheet().getByText("Where the spec stands")).toBeVisible();
    expect(rowTitle("Alpha Spec")).toBeVisible();
  });

  it("leaves a longer list to its records", async () => {
    http.json("GET", "/api/v1/ontology/types/ProductSpec", { count: 4, type: spec });
    render(
      <Page
        rows={[1, 2, 3, 4].map((n) => ({
          ...firstRow,
          ref: { ...firstRow.ref, notePath: `docs/${n}.md` },
          path: `docs/${n}.md`,
        }))}
      />,
    );

    await waitFor(() => expect(http.count("GET", "/api/v1/ontology/types/ProductSpec")).toBe(1));
    expect(about()).toBeNull();
  });
});

it("says how a record is made from its schema", () => {
  const source = (marker: string) => ({
    // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- source.shape is the schema annotation's own key.
    source: { shape: "CHECKBOX_ITEM", marker },
  });

  expect(
    howMade({ ...spec, role: "EMBEDDED", annotations: source("#action-item") }, "Action item"),
  ).toBe("A checkbox tagged #action-item becomes one");
  expect(howMade({ ...spec, role: "INTERFACE", paths: [] }, "Spec")).toBe(
    "Several kinds of note count as one",
  );
  expect(howMade({ ...spec, role: "EMBEDDED" }, "User story")).toBe(
    "Each user story is written inside a note",
  );
  expect(howMade({ ...spec, paths: [] }, "Idea")).toBe("Each idea is a note of its own");
});

it("says what a field holds when the schema does not", () => {
  const typeLabel = (name: string | null | undefined, plural = false) =>
    `${name}${plural ? "s" : ""}`;

  expect(
    holds(
      {
        name: "stage",
        kind: "scalar",
        enum: { values: [{ name: "draft" }, { name: "in_review" }, { name: "QA" }] },
      },
      typeLabel,
    ),
  ).toBe("Draft, in review or QA");
  expect(holds({ name: "due", kind: "scalar", typeName: "Date" }, typeLabel)).toBe("A date");
  expect(holds({ name: "tags", kind: "scalar", typeName: "String", list: true }, typeLabel)).toBe(
    "Text, any number of values",
  );
  expect(holds({ name: "spec", kind: "link", typeName: "Spec" }, typeLabel)).toBe("One spec");
});
