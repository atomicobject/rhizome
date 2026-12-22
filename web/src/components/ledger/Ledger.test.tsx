import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { Fragment, useState, type ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Answer, Band, Card, Empty, Flag, Row, RowAction } from "./rows";
import { Ledger, type LedgerProps } from "./Ledger";
import { Leaf, LeafAction } from "./Leaf";
import { useLedgerSelection } from "./useLedgerSelection";

const COLUMNS = [
  { label: "Effort" },
  { label: "Spec" },
  { label: "Changed", align: "end" as const },
];

function List({
  count = 4,
  onOpen,
  onDone = () => undefined,
  children,
  ...props
}: {
  count?: number;
  onOpen?: (id: string, options: { beside: boolean }) => void;
  onDone?: (id: string) => void;
  children?: ReactNode;
} & Partial<LedgerProps>) {
  const ids = Array.from({ length: count }, (_, index) => `r${index + 1}`);
  const selection = useLedgerSelection({ ids });
  const { selected } = selection;

  return (
    <Ledger
      label="Efforts"
      columns={COLUMNS}
      selection={selection}
      leaf={
        selected && (
          <Leaf
            title={`Leaf ${selected}`}
            actions={
              <>
                <LeafAction shortcut="Enter" onOpen={(options) => onOpen?.(selected, options)}>
                  Open
                </LeafAction>
                <LeafAction shortcut="D" onClick={() => onDone(selected)}>
                  Done
                </LeafAction>
              </>
            }
          />
        )
      }
      {...props}
    >
      <Fragment key="group">
        <Band title="Active" count={count} />
        {ids.map((id) => (
          <Row key={id} id={id} title={`Row ${id}`} href={`#${id}`}>
            Spec
            {"4d"}
          </Row>
        ))}
      </Fragment>
      {children}
    </Ledger>
  );
}

const press = (key: string, init: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { key, ...init });

const leafTitle = () => screen.getByRole("heading", { name: /^Leaf / }).textContent;

/** The ledger measures itself; jsdom has no layout, so a test names the width. */
function setWidth(width: number) {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(width);
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("Ledger", () => {
  it("is a table whose open row is marked, with its record beside it", () => {
    render(<List />);

    const table = screen.getByRole("table", { name: "Efforts" });

    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((each) => each.textContent),
    ).toEqual(["Effort", "Spec", "Changed"]);
    expect(within(table).getByRole("heading", { name: "Active 4" })).toBeTruthy();
    expect(screen.getByRole("link", { current: true }).textContent).toBe("Row r1");
    expect(leafTitle()).toBe("Leaf r1");
  });

  it("keeps its width on itself for the gutters, through a change of its other sizes", () => {
    setWidth(1500);
    const { rerender } = render(<List />);
    const ledger = screen.getByRole("table").closest<HTMLElement>(".rz-ledger");

    expect(ledger?.style.getPropertyValue("--ledger-width")).toBe("1500px");
    rerender(<List markWidth={34} />);
    expect(ledger?.style.getPropertyValue("--mark")).toBe("34px");
    expect(ledger?.style.getPropertyValue("--ledger-width")).toBe("1500px");
  });

  it("opens the record a click names, and leaves Cmd+click to open it beside", () => {
    const beside = vi.fn();

    render(
      <List>
        <Row id="node" title="A record" href="#node" onOpen={beside} />
      </List>,
    );

    fireEvent.click(screen.getByRole("link", { name: "Row r3" }));
    expect(leafTitle()).toBe("Leaf r3");

    fireEvent.click(screen.getByRole("link", { name: "A record" }), { metaKey: true });
    expect(beside).toHaveBeenCalledWith({ beside: true });
    expect(leafTitle()).toBe("Leaf r3");
  });

  it("moves with J, K, and the arrows, with focus on the row, and stops at the ends", () => {
    render(<List />);

    press("j");
    press("ArrowDown");
    expect(leafTitle()).toBe("Leaf r3");
    expect(document.activeElement?.textContent).toBe("Row r3");

    press("k");
    press("ArrowUp");
    press("K");
    expect(leafTitle()).toBe("Leaf r1");
  });

  it("opens the full record with Enter and runs a leaf action by its key", () => {
    const onOpen = vi.fn();
    const onDone = vi.fn();
    render(<List onOpen={onOpen} onDone={onDone} />);

    press("j");
    press("Enter");
    press("Enter", { metaKey: true });
    expect(onOpen.mock.calls).toEqual([
      ["r2", { beside: false }],
      ["r2", { beside: true }],
    ]);

    press("d");
    expect(onDone).toHaveBeenCalledWith("r2");

    // With a modifier the key belongs to the browser or the shell.
    press("d", { metaKey: true });
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("reports the record a run of J reached before Enter leaves the page", () => {
    const log: string[] = [];

    function Reported() {
      const [value, setValue] = useState<string | null>(null);

      const selection = useLedgerSelection({
        ids: ["a", "b", "c"],
        value,
        onChange: (id) => {
          log.push(`record ${id}`);
          setValue(id);
        },
      });

      return (
        <Ledger
          label="Efforts"
          columns={COLUMNS}
          selection={selection}
          leaf={
            <Leaf
              title="Leaf"
              actions={
                <LeafAction shortcut="Enter" onOpen={() => log.push(`open ${selection.selected}`)}>
                  Open
                </LeafAction>
              }
            />
          }
        >
          {["a", "b", "c"].map((id) => (
            <Row key={id} id={id} title={id} />
          ))}
        </Ledger>
      );
    }

    render(<Reported />);
    press("j");
    press("j");
    press("Enter");
    expect(log).toEqual(["record b", "record c", "open c"]);
  });

  it("leaves keys alone in a field, a dialog, and once something else has handled them", () => {
    const onDone = vi.fn();

    render(
      <>
        <input aria-label="Find" />
        <div role="dialog">
          <button type="button">Close</button>
        </div>
        <List onDone={onDone} />
      </>,
    );

    for (const element of [
      screen.getByLabelText("Find"),
      screen.getByRole("button", { name: "Close" }),
    ]) {
      act(() => element.focus());
      press("j");
      press("d");
    }

    expect(leafTitle()).toBe("Leaf r1");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("returns focus from the leaf to its row with Escape", () => {
    render(<List />);
    act(() => screen.getByRole("button", { name: /^Done/ }).focus());

    press("Escape");
    expect(document.activeElement?.textContent).toBe("Row r1");
  });

  it("follows a row's link when the list has no selection", () => {
    const onOpen = vi.fn();

    render(
      <Ledger label="Changes" columns={COLUMNS}>
        <Row id="a" title="A note" onOpen={onOpen} />
      </Ledger>,
    );

    fireEvent.click(screen.getByRole("button", { name: "A note" }));
    expect(onOpen).toHaveBeenCalledWith({ beside: false });
  });

  it("opens a row that leads away instead of selecting it", () => {
    const onOpen = vi.fn();

    render(
      <List>
        <Row id="next" title="Where this went" onOpen={onOpen} away />
      </List>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Where this went" }));
    expect(onOpen).toHaveBeenCalledWith({ beside: false });
    expect(leafTitle()).toBe("Leaf r1");
  });
});

describe("Ledger on a narrow page", () => {
  it("shows the list first, and moving only moves focus until Enter opens a record", () => {
    setWidth(390);
    const { container } = render(<List />);
    const ledger = container.querySelector(".rz-ledger");

    expect(ledger?.hasAttribute("data-reading")).toBe(false);

    press("j");
    expect(document.activeElement?.textContent).toBe("Row r2");
    expect(ledger?.hasAttribute("data-reading")).toBe(false);

    press("Enter");
    expect(ledger?.hasAttribute("data-reading")).toBe(true);
    expect(leafTitle()).toBe("Leaf r2");
    // The page that opened takes focus, so it is read out.
    expect(document.activeElement).toBe(screen.getByRole("region", { name: "Open record" }));

    press("j");
    expect(leafTitle()).toBe("Leaf r3");
    expect(document.activeElement).toBe(screen.getByRole("region", { name: "Open record" }));
  });

  it("leaves Enter to a row that leads to another page", () => {
    setWidth(390);

    const { container } = render(
      <List>
        <Row id="elsewhere" title="Where this went" href="#elsewhere" away />
      </List>,
    );

    screen.getByRole("link", { name: "Where this went" }).focus();

    // Not prevented, so the browser follows the link.
    expect(press("Enter")).toBe(true);
    expect(container.querySelector(".rz-ledger")?.hasAttribute("data-reading")).toBe(false);
  });

  it("moves past the last mounted row of a long list", () => {
    setWidth(390);
    const { container } = render(<List count={1000} />);
    const last = [...container.querySelectorAll<HTMLElement>("[data-row]")].at(-1);
    const next = Number(last?.dataset.row?.slice(1)) + 1;

    expect(next).toBeLessThan(1000);
    last?.querySelector<HTMLElement>(".rz-row-title")?.focus();
    press("j");
    expect(document.activeElement?.textContent).toBe(`Row r${next}`);
  });

  it("opens the full record with Enter from the page that just opened", () => {
    setWidth(390);
    const onOpen = vi.fn();
    render(<List onOpen={onOpen} />);

    fireEvent.click(screen.getByRole("link", { name: "Row r3" }));
    press("Enter");
    expect(onOpen).toHaveBeenCalledWith("r3", { beside: false });
  });

  it("goes back to the row it came from, by Back and by Escape", () => {
    setWidth(390);
    const { container } = render(<List />);
    const ledger = container.querySelector(".rz-ledger");

    fireEvent.click(screen.getByRole("link", { name: "Row r3" }));
    fireEvent.click(screen.getByRole("button", { name: "Back to list" }));
    expect(ledger?.hasAttribute("data-reading")).toBe(false);
    expect(document.activeElement?.textContent).toBe("Row r3");

    press("Enter");
    press("Escape");
    expect(ledger?.hasAttribute("data-reading")).toBe(false);
  });

  it("names the way back when the page says what the list is", () => {
    setWidth(390);
    render(<List back="Action items in this note" />);

    fireEvent.click(screen.getByRole("link", { name: "Row r2" }));
    expect(screen.getByRole("button", { name: "Action items in this note" })).toBeVisible();
  });
});

describe("Ledger with thousands of rows", () => {
  const mounted = () => document.querySelectorAll("[data-row]").length;

  it("mounts the rows in reach, more as the reader scrolls, and always the open one", () => {
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(() => mounted() * 36);

    function Far() {
      const [far, setFar] = useState(false);
      const ids = Array.from({ length: 5000 }, (_, index) => `r${index}`);
      const selection = useLedgerSelection({ ids, value: far ? "r3000" : null });

      return (
        <>
          <button type="button" onClick={() => setFar(true)}>
            Far
          </button>
          <Ledger label="Many" columns={COLUMNS} selection={selection} leaf={<Leaf title="One" />}>
            {ids.map((id) => (
              <Row key={id} id={id} title={id} href={`#${id}`} />
            ))}
          </Ledger>
        </>
      );
    }

    const { container } = render(<Far />);

    expect(mounted()).toBe(200);
    expect(screen.getByRole("table").getAttribute("aria-rowcount")).toBe("5001");

    const sheet = container.querySelector(".rz-sheet")!;
    sheet.scrollTop = 6300;
    fireEvent.scroll(sheet);
    expect(mounted()).toBe(400);

    fireEvent.click(screen.getByRole("button", { name: "Far" }));
    expect(document.querySelector("[data-selected]")?.textContent).toBe("r3000");
    expect(mounted()).toBeGreaterThan(3001);
  });

  it("mounts every row to print", () => {
    render(<List count={900} />);
    expect(mounted()).toBeLessThan(900);
    fireEvent(window, new Event("beforeprint"));
    expect(mounted()).toBe(900);
  });

  it("scrolls to a record chosen elsewhere, and stays put for one chosen above the rows", () => {
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(800);
    const scrolled = vi.fn();
    HTMLElement.prototype.scrollIntoView = scrolled;

    function Chart() {
      const [value, setValue] = useState<string | null>(null);
      const selection = useLedgerSelection({ ids: ["a", "b", "c"], value });

      return (
        <>
          <button type="button" onClick={() => setValue("b")}>
            Elsewhere
          </button>
          <Ledger
            label="Few"
            columns={COLUMNS}
            selection={selection}
            leaf={<Leaf title="One" />}
            answer={
              <button type="button" onClick={() => setValue("c")}>
                On the chart
              </button>
            }
          >
            {selection.ids.map((id) => (
              <Row key={id} id={id} title={id} href={`#${id}`} />
            ))}
          </Ledger>
        </>
      );
    }

    render(<Chart />);
    fireEvent.click(screen.getByRole("button", { name: "On the chart" }));
    expect(document.querySelector("[data-selected]")?.textContent).toBe("c");
    expect(scrolled).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Elsewhere" }));
    expect(scrolled).toHaveBeenCalledOnce();
    Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
  });

  it("asks for more rows once every row it has is mounted", () => {
    const onLoadMore = vi.fn();

    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(800);
    render(<List onLoadMore={onLoadMore} />);
    expect(onLoadMore).toHaveBeenCalled();
  });

  it("measures the rows it was just given, not the shorter list they replace", () => {
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(() => mounted() * 36);

    function Windowed() {
      const [one, setOne] = useState(true);
      const [limit, setLimit] = useState(40);
      const ids = Array.from({ length: one ? 1 : limit }, (_, index) => `r${index}`);

      return (
        <>
          <button type="button" onClick={() => setOne(false)}>
            Clear the search
          </button>
          <Ledger
            label="Many"
            columns={COLUMNS}
            onLoadMore={one || limit > 400 ? undefined : () => setLimit(limit + 40)}
          >
            {ids.map((id) => (
              <Row key={id} id={id} title={id} href={`#${id}`} />
            ))}
          </Ledger>
        </>
      );
    }

    render(<Windowed />);
    expect(mounted()).toBe(1);
    fireEvent.click(screen.getByRole("button", { name: "Clear the search" }));
    expect(mounted()).toBe(40);
  });

  it("asks for no more rows while a failed read keeps the ones it has off the page", () => {
    const onLoadMore = vi.fn();

    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(800);
    render(
      <List
        status={{ status: "error", error: new Error("Offline"), retry: vi.fn() }}
        onLoadMore={onLoadMore}
      />,
    );
    expect(onLoadMore).not.toHaveBeenCalled();
  });
});

describe("Ledger states", () => {
  it("says what it is loading, and what failed with a retry", () => {
    const retry = vi.fn();
    const { rerender } = render(<List status={{ status: "loading" }} what="efforts" />);

    expect(screen.getByRole("status").textContent).toBe("Loading efforts…");
    expect(screen.queryByRole("link", { name: "Row r1" })).toBeNull();

    rerender(
      <List status={{ status: "error", error: new Error("Offline"), retry }} what="efforts" />,
    );

    const alert = screen.getByRole("alert");

    expect(alert.textContent).toContain("Could not load efforts");
    expect(alert.textContent).toContain("Offline");
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalled();
  });

  it("says what is missing above the rows it does have", () => {
    render(<List partial="Two efforts could not be read." />);
    expect(screen.getByRole("status").textContent).toContain("Two efforts could not be read.");
    expect(screen.getByRole("link", { name: "Row r1" })).toBeTruthy();
  });

  it("drops the leaf when there is no record to open", () => {
    render(
      <List count={0} leaf={<Leaf title="Stale" />}>
        <Empty title="Nothing is waiting for you">The last one closed on Dec 4.</Empty>
      </List>,
    );
    expect(screen.queryByRole("heading", { name: "Stale" })).toBeNull();
    expect(screen.getByText("Nothing is waiting for you")).toBeTruthy();
  });
});

describe("What sits around the rows", () => {
  it("keeps the line under the list and the answer's action out of the table", () => {
    const onCheck = vi.fn();

    render(
      <List
        answer={
          <Answer
            verdict="Nothing needs fixing."
            action={
              <button type="button" onClick={onCheck}>
                Check again
              </button>
            }
          >
            All 4 efforts were checked.
          </Answer>
        }
        foot={<a href="#all">In this vault</a>}
      />,
    );

    const table = screen.getByRole("table", { name: "Efforts" });

    fireEvent.click(screen.getByRole("button", { name: "Check again" }));
    expect(onCheck).toHaveBeenCalled();
    expect(within(table).queryByRole("button", { name: "Check again" })).toBeNull();
    expect(screen.getByRole("link", { name: "In this vault" }).closest("table, .rz-sheet")).toBe(
      null,
    );
  });
});

describe("Row and Band", () => {
  it("lets the title run on over empty cells and keeps later cells in their columns", () => {
    render(
      <Ledger label="Checks" columns={COLUMNS}>
        <Row id="a" title="A long one" href="#a">
          {null}
          {"Nov 9"}
        </Row>
      </Ledger>,
    );

    const cells = within(screen.getAllByRole("row")[1]).getAllByRole("cell");

    expect(cells.map((cell) => cell.textContent)).toEqual(["", "A long one", "Nov 9"]);
    expect(cells[1].style.getPropertyValue("--span")).toBe("2");
    expect(cells[2].dataset.align).toBe("end");
  });

  it("opens and closes a band, and names the reason a value is flagged", () => {
    const onToggle = vi.fn();

    render(
      <Ledger label="Checks" columns={COLUMNS}>
        <Band title="Later" count={2} open={false} onToggle={onToggle} />
        <Row
          id="a"
          title="Late"
          href="#a"
          actions={<RowAction icon={null} label="Mark done" onClick={onToggle} />}
        >
          <Flag tone="risk" label="past its date">
            Nov 9
          </Flag>
        </Row>
      </Ledger>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Later 2", expanded: false }));
    fireEvent.click(screen.getByRole("button", { name: "Mark done" }));
    expect(onToggle).toHaveBeenCalledTimes(2);
    expect(screen.getByText("Nov 9").textContent).toBe("Nov 9, past its date");
  });

  it("sorts by a column head", () => {
    const onSort = vi.fn();

    render(
      <Ledger
        label="Checks"
        columns={[{ label: "Effort" }, { label: "Changed", sort: "descending", onSort }]}
      />,
    );

    const head = screen.getByRole("columnheader", { name: "Changed" });

    expect(head.getAttribute("aria-sort")).toBe("descending");
    fireEvent.click(within(head).getByRole("button"));
    expect(onSort).toHaveBeenCalled();
  });

  it("reads out an answer that follows work in progress, and no other", () => {
    const { rerender } = render(<Answer verdict="Nothing waits on you." />);

    expect(screen.queryByRole("status")).toBeNull();
    rerender(
      <Answer live verdict="44 issues">
        in 7 files.
      </Answer>,
    );
    expect(screen.getByRole("status").textContent).toBe("44 issues in 7 files.");
  });
});

describe("Band marks, column controls, and cards", () => {
  it("keeps a band's own mark beside its toggle, and names the band and its depth in the DOM", () => {
    const onToggle = vi.fn();

    render(
      <Ledger label="Efforts" columns={COLUMNS}>
        <Band
          id="done"
          title="Complete"
          count={9}
          depth={1}
          mark={<i data-testid="mark" />}
          open={false}
          onToggle={onToggle}
        />
      </Ledger>,
    );

    const toggle = screen.getByRole("button", { name: "Complete 9", expanded: false });

    expect(screen.getByTestId("mark").closest(".rz-gutter-mark")).toBeTruthy();
    expect(toggle.querySelector(".rz-chevron")).toBeTruthy();
    expect(toggle.closest<HTMLElement>("[data-band]")?.dataset).toMatchObject({
      band: "done",
      depth: "1",
    });
    fireEvent.click(toggle);
    expect(onToggle).toHaveBeenCalled();
  });

  it("names a column whose head holds controls, and heads the mark column", () => {
    render(
      <Ledger
        label="Efforts"
        columns={[
          { label: "Effort" },
          { label: <button type="button">Sort Spec</button>, name: "Spec", sort: "ascending" },
        ]}
        markHead={<input type="checkbox" aria-label="Select all" />}
      >
        <Row id="a" title="A" busy>
          Spec
        </Row>
      </Ledger>,
    );

    expect(screen.getByRole("columnheader", { name: "Spec" }).getAttribute("aria-sort")).toBe(
      "ascending",
    );
    expect(screen.getByRole("checkbox", { name: "Select all" })).toBeTruthy();
    expect(screen.getByRole("row", { name: /^A/ }).getAttribute("aria-busy")).toBe("true");
  });

  it("opens and moves through cards as it does rows, without calling them a table", () => {
    function Cards() {
      const selection = useLedgerSelection({ ids: ["a", "b"] });

      return (
        <Ledger
          cards
          label="Specs"
          columns={[]}
          selection={selection}
          leaf={<Leaf title={`Leaf ${selection.selected}`} />}
        >
          <Band title="Active" count={2} />
          {["a", "b"].map((id) => (
            <Card
              key={id}
              id={id}
              href={`#${id}`}
              title={`Card ${id}`}
              draggable={id === "a"}
              shortcuts="M"
            >
              {(title) => <h3>{title}</h3>}
            </Card>
          ))}
        </Ledger>
      );
    }

    render(<Cards />);
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByRole("row")).toBeNull();
    expect(screen.getByRole("link", { current: true }).textContent).toBe("Card a");
    expect(screen.getByRole("link", { current: true }).ariaKeyShortcuts).toBe("M");
    // Only a card that says so can be picked up.
    expect(
      screen.getAllByRole("article").map((card) => card.getAttribute("draggable") === "true"),
    ).toEqual([
      true,
      ...screen
        .getAllByRole("article")
        .slice(1)
        .map(() => false),
    ]);

    press("j");
    expect(leafTitle()).toBe("Leaf b");
    expect(document.activeElement?.textContent).toBe("Card b");
  });
});
