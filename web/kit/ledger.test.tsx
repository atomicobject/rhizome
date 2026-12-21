import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { citeTarget } from "../src/components/citations/citeDescriptor";
import { elementContent, targetFor } from "../src/components/citations/citeTargets";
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

  it("lets a person attach a row or the open record to chat", () => {
    const cite = (label: string) => citeTarget({ label, inspection: { primary: NODE } });

    function Cited() {
      return (
        <Ledger
          label="Records"
          columns={[{ label: "Record" }, { label: "Owner" }]}
          selection={useLedgerSelection({ ids: ["a", "b"] })}
          leaf={<Leaf title="Its title" {...cite("The record")} />}
        >
          <Row id="a" title="First" node={NODE} {...cite("The first row")}>
            Ada
          </Row>
          <Row id="b" title="Second" node={NODE}>
            Grace
          </Row>
        </Ledger>
      );
    }

    const { container } = render(<Cited />);

    const attach = (text: string) => {
      const target = targetFor(screen.getByText(text), container);

      if (!target) throw new Error(`nothing to attach at ${text}`);

      return elementContent(target, container, "test");
    };

    expect(attach("Ada")).toMatchObject({ label: "The first row" });
    expect(attach("Its title")).toMatchObject({ label: "The record" });
    expect(attach("Grace")).toMatchObject({
      label: "Second",
      text: "Record: Second\nOwner: Grace",
    });
  });
});
