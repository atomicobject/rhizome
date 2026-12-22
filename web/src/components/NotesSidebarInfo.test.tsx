import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { NotesSidebarInfo } from "./NotesSidebarInfo";
import {
  workspaceWithEmbeddedRelation,
  workspaceWithNavigation,
} from "./body/noteInfoFixtures.test-support";

const band = (name: string) => screen.getByRole("region", { name: new RegExp(`^${name}`) });

describe("NotesSidebarInfo", () => {
  it("keeps a linked record with the notes and opens it at its anchor", () => {
    const onOpen = vi.fn();
    render(<NotesSidebarInfo workspace={workspaceWithEmbeddedRelation()} onOpen={onOpen} />);

    fireEvent.click(
      within(band("Links to")).getByRole("button", {
        name: "Decide rain-date contingency by end of May",
      }),
    );

    expect(screen.queryByRole("heading", { name: /^Code/ })).toBeNull();
    expect(onOpen).toHaveBeenCalledWith("docs/playground/pizza-party-2026.md#item-1030", "stack");
  });

  it("leaves the file around a record and the records in it to the page that shows them", () => {
    const workspace = workspaceWithEmbeddedRelation();
    const held = { kind: "embedded", provenance: "containment", structural: true };
    workspace.relations = [
      {
        key: "structural",
        label: "Structural relations",
        items: [
          { ...held, path: "s.yaml", title: "services", relationName: "parent" },
          {
            ...held,
            path: "s.yaml",
            anchor: "a",
            title: "Job A",
            relationName: "children",
            direction: "outgoing",
          },
        ],
      },
    ];

    const { rerender } = render(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />);
    expect(screen.getByRole("button", { name: "services" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Job A" })).toBeVisible();

    rerender(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} factsShown />);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("lists each other note once, with what it is and the field that links it", () => {
    const workspace = workspaceWithEmbeddedRelation();
    workspace.relations = [
      {
        key: "structural",
        label: "Structural relations",
        items: [
          {
            path: "ideas/a.md",
            title: "Idea A",
            kind: "note",
            resolvedType: "Idea",
            relationName: "opportunities",
            provenance: "field",
            direction: "incoming",
            structural: true,
          },
          {
            path: "impacts/b.md",
            title: "Impact B",
            kind: "note",
            resolvedType: "Impact",
            relationName: "impacts",
            provenance: "field",
            direction: "outgoing",
            structural: true,
          },
        ],
      },
      {
        key: "ambient",
        label: "Ambient relations",
        items: [
          { path: "ideas/a.md", title: "Idea A", kind: "note", relationName: "related" },
          {
            path: "people/c.md",
            title: "Person C",
            kind: "note",
            resolvedType: "Person",
            relationName: "related",
            provenance: "body_link",
            direction: "outgoing",
          },
          {
            path: "people/c.md",
            title: "Person C",
            kind: "note",
            resolvedType: "Person",
            relationName: "related",
            provenance: "backlink",
            direction: "incoming",
          },
        ],
      },
      {
        key: "backlinks",
        label: "Backlinks",
        items: [
          { path: "Log/2026-10-01.md", title: "2026-10-01", kind: "note", direction: "incoming" },
          {
            path: "Log/2026-10-02.md",
            title: "2026-10-02",
            kind: "note",
            provenance: "backlink",
            direction: "outgoing",
          },
        ],
      },
    ];
    render(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />);

    // Person C links both ways and Idea A links three times; each has one row.
    const from = band("Linked from");

    const names = (group: HTMLElement) =>
      within(group)
        .getAllByRole("button")
        .map((button) => button.textContent);

    expect(names(from).sort()).toEqual(["2026-10-01", "Idea A", "Person C"]);
    expect(from).toHaveTextContent("Idea AIdea · Opportunities");
    expect(from).toHaveTextContent("2026-10-01Log/");
    const to = band("Links to");
    expect(names(to)).toEqual(["Impact B", "2026-10-02"]);
    expect(to).toHaveTextContent("Impact BImpact · Impacts");
    expect(screen.queryByText(/Nothing links here/)).toBeNull();
  });

  it("says in one line when nothing links here, and takes no space when it is quiet", () => {
    const workspace = workspaceWithEmbeddedRelation();
    workspace.relations = [];

    const { container, rerender } = render(
      <NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />,
    );

    expect(container).toHaveTextContent(/^Nothing links here, and it links to no other note\.$/);

    rerender(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} quiet />);
    expect(container).toBeEmptyDOMElement();
  });

  it("leaves out a relation the page already shows among its facts", () => {
    const workspace = workspaceWithNavigation();
    const { node, status, capabilities } = workspace;
    workspace.nodes = [
      {
        id: "field:governingSpecs",
        kind: "field",
        ref: node.ref,
        notePath: node.notePath,
        status,
        capabilities,
        field: {
          name: "governingSpecs",
          valueKind: "relation",
          present: true,
          values: ["Governing product behavior"],
          range: { start: 0, end: 0 },
          capability: {
            ownerRef: node.ref,
            ownerType: "Plan",
            typeName: "Spec",
            valueKind: "relation",
            list: true,
            required: false,
            enumValues: [],
            valueOrigin: "authored",
            identifier: false,
            preferredIdentifier: false,
            displayImportance: "NORMAL",
          },
        },
      },
    ];

    const { rerender } = render(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />);
    expect(within(band("Links to")).getAllByRole("button")).toHaveLength(1);

    rerender(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} factsShown />);
    expect(screen.queryByRole("region", { name: /^Links to/ })).toBeNull();
  });

  it("says a run of three or more of the same kind once", () => {
    const workspace = workspaceWithEmbeddedRelation();

    const spec = (index: number) => ({
      path: `docs/spec-${index}.md`,
      title: `Spec ${index}`,
      kind: "note",
      resolvedType: "Spec",
      direction: "incoming" as const,
    });

    workspace.relations = [
      {
        key: "backlinks",
        label: "Backlinks",
        items: [
          ...[1, 2, 3].map(spec),
          {
            path: "people/c.md",
            title: "Person C",
            kind: "note",
            resolvedType: "Person",
            direction: "incoming",
          },
        ],
      },
    ];
    render(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />);

    const items = within(band("Linked from")).getAllByRole("listitem");
    expect(items.map((item) => item.textContent)).toEqual([
      "Spec 3",
      "Spec 1",
      "Spec 2",
      "Spec 3",
      "Person CPerson",
    ]);
  });

  it("collapses long buckets behind a toggle", () => {
    const workspace = workspaceWithEmbeddedRelation();
    workspace.relations = [
      {
        key: "backlinks",
        label: "Backlinks",
        items: Array.from({ length: 11 }, (_, index) => ({
          path: `Log/day-${index}.md`,
          title: `Day ${index}`,
          kind: "note",
          direction: "incoming" as const,
        })),
      },
    ];
    render(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />);

    const linked = band("Linked from");
    expect(within(linked).getAllByRole("button", { name: /^Day/ })).toHaveLength(8);
    fireEvent.click(within(linked).getByRole("button", { name: "3 more" }));
    expect(within(linked).getAllByRole("button", { name: /^Day/ })).toHaveLength(11);
  });

  it("renders schema-declared workspace navigation separately and marks the current member", () => {
    const onOpen = vi.fn();
    render(<NotesSidebarInfo workspace={workspaceWithNavigation()} onOpen={onOpen} />);

    // An effort's materials start open.
    const navigation = screen.getByRole("group");
    expect(navigation).toHaveAttribute("open");
    expect(within(navigation).getByRole("heading")).toHaveTextContent("Effort materials3");
    expect(navigation).toHaveTextContent("Schema-driven navigation");
    expect(within(navigation).getByRole("button", { name: "Implementation plan" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(within(navigation).getByRole("button", { name: "Implementation plan" })).toHaveAttribute(
      "title",
      "Plan details",
    );

    const related = band("Links to");
    expect(
      within(related).getByRole("button", { name: "Governing product behavior" }),
    ).toBeTruthy();
    expect(related).toHaveTextContent("Governing specs");
    expect(within(related).queryByRole("button", { name: "Implementation plan" })).toBeNull();

    fireEvent.click(within(navigation).getByRole("button", { name: "Work log" }));
    expect(onOpen).toHaveBeenCalledWith("docs/efforts/example/work-log.md", "stack");
  });

  it("keeps an HTML page's effort materials closed, since the page links them", () => {
    const workspace = workspaceWithNavigation();
    workspace.content.format = "html";
    render(<NotesSidebarInfo workspace={workspace} onOpen={vi.fn()} />);

    const navigation = screen.getByRole("group");
    expect(navigation).not.toHaveAttribute("open");
    expect(within(navigation).getByRole("heading")).toHaveTextContent("Effort materials3");
    expect(band("Links to")).toBeVisible();
  });
});
