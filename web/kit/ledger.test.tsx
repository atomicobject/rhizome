import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Leaf, LeafAction, Ledger, PanelRow, Row, useLedgerSelection } from "./ledger";
import { getViewParams } from "./viewParams";

const NODE = { kind: "note", notePath: "docs/a.md", typeName: "EffortNote" };

beforeEach(() => {
  const script = document.createElement("script");
  script.id = "rhizome-view-invocation";
  script.type = "application/json";
  script.textContent = JSON.stringify({
    view: { id: "test.list", name: "List" },
    context: { kind: "standalone" },
    params: [{ name: "record", kind: "string" }],
  });
  document.head.append(script);
  window.history.replaceState({}, "", "/views/test.list");
});

afterEach(() => {
  document.getElementById("rhizome-view-invocation")?.remove();
  vi.restoreAllMocks();
});

function List() {
  const ids = ["a", "b", "c"];
  const selection = useLedgerSelection({ ids, param: "record" });

  return (
    <Ledger
      label="Records"
      columns={[{ label: "Record" }]}
      selection={selection}
      leaf={
        <Leaf
          title={`Leaf ${selection.selected}`}
          actions={
            <LeafAction shortcut="Enter" node={NODE}>
              Open
            </LeafAction>
          }
        />
      }
    >
      {ids.map((id) => (
        <Row key={id} id={id} title={id} node={NODE} view="effort" />
      ))}
    </Ledger>
  );
}

describe("the kit's Ledger", () => {
  it("links rows, actions, and panel rows to their record", () => {
    render(
      <>
        <List />
        <PanelRow node={NODE}>In a panel</PanelRow>
      </>,
    );

    for (const name of ["a", "Open", "In a panel"])
      expect(screen.getByRole("link", { name }).getAttribute("href")).toContain(
        encodeURIComponent("docs/a.md"),
      );
    expect(screen.getByRole("link", { name: "a" }).getAttribute("href")).toContain("effort");
  });

  it("keeps the open record on the URL without a history entry for each move", () => {
    render(<List />);
    const before = window.history.length;

    fireEvent.click(screen.getByRole("link", { name: "b" }));
    expect(new URLSearchParams(window.location.search).get("record")).toBe("b");
    expect(getViewParams().record).toBe("b");
    expect(window.history.length).toBe(before);

    act(() => {
      window.history.replaceState({}, "", "/views/test.list?record=c");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(screen.getByRole("heading").textContent).toBe("Leaf c");
  });
});
