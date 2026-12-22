import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { OntologyAtlasResponse, OntologyTypeResponse } from "../api/types";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { OntologyTypeDetail } from "./OntologyTypeDetail";
import type { NavigateOntology } from "./OntologyTypeList";

const http = withFakeFetch();

describe("OntologyTypeDetail", () => {
  it("shows a reverse relation and its authored source field", async () => {
    const response: OntologyTypeResponse = {
      count: 1,
      type: {
        name: "Opportunity",
        fields: [
          {
            name: "evidence",
            kind: "reverse",
            typeName: "Evidence",
            reverseField: "opportunities",
            list: true,
          },
        ],
      },
    };

    http.json("GET", "/api/v1/ontology/types/Opportunity", response);
    render(<OntologyTypeDetail name="Opportunity" atlas={null} onNavigate={() => {}} />);

    expect(await screen.findByRole("heading", { name: /^Relations/ })).toBeVisible();
    expect(screen.getByRole("link", { name: "Evidence" })).toBeVisible();
    fireEvent.click(screen.getByRole("tab", { name: "Schema" }));
    expect(screen.getByText("@reverse")).toBeVisible();
    expect(screen.getByText('"opportunities"')).toBeVisible();

    // The tab pattern: one Tab stop on the selected tab, arrows and Home move and select.
    const schema = screen.getByRole("tab", { name: "Schema" });
    expect(schema).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tabpanel")).toHaveAttribute("aria-labelledby", schema.id);
    expect(schema).toHaveAttribute("aria-controls", screen.getByRole("tabpanel").id);
    fireEvent.keyDown(schema, { key: "Home" });
    const overview = screen.getByRole("tab", { name: "Overview" });
    expect(overview).toHaveAttribute("aria-selected", "true");
    expect(overview).toHaveFocus();
    expect(schema).toHaveAttribute("tabindex", "-1");
    fireEvent.keyDown(overview, { key: "ArrowLeft" });
    expect(screen.getByRole("tab", { name: "Schema" })).toHaveFocus();
  });

  it("shows typed relations and previews example links by canonical identity", async () => {
    const response: OntologyTypeResponse = {
      count: 2,
      issueCount: 0,
      type: {
        name: "SpecLike",
        fields: [
          {
            name: "summary",
            kind: "text",
            required: true,
            list: false,
          },
          {
            name: "requirements",
            kind: "link",
            typeName: "ReferenceDoc",
            direction: "outgoing",
            required: false,
            list: true,
            description: "Related references",
          },
          {
            name: "stories",
            kind: "section",
            typeName: "UserStory",
            direction: "contains",
            required: false,
            list: true,
            description: "Embedded stories",
          },
        ],
      },
      notes: [
        {
          ref: {
            notePath: "specs/100-demo/spec.md",
            fragment: "item-17",
            kind: "EMBEDDED",
            structuralFingerprint: "criterion-fingerprint",
          },
          path: "specs/100-demo/spec.md#item-17",
          title: "Demo Spec",
          relationCount: 3,
          hasIssues: false,
        },
      ],
    };

    http.json("GET", "/api/v1/ontology/types/SpecLike", response);
    http.json("GET", "/api/v1/nodes/preview", {
      ref: "specs/100-demo/spec.md#struct:criterion-fingerprint",
      path: "specs/100-demo/spec.md",
      title: "Demo Spec preview",
      format: "markdown",
      fragmentResolved: true,
      fields: [],
      hasIssues: false,
    });

    render(<OntologyTypeDetail name="SpecLike" atlas={null} onNavigate={() => {}} />);

    expect(await screen.findByRole("heading", { name: /^Relations/ })).toBeVisible();
    expect(screen.getByRole("link", { name: "Reference doc" })).toBeVisible();
    expect(screen.getByRole("link", { name: "User story" })).toBeVisible();
    // A field whose identifier only repeats its human label shows the label alone.
    expect(screen.queryByText("Requirements")).not.toBeNull();
    expect(screen.queryByText("Stories")).not.toBeNull();

    const exampleLink = screen.getByRole("link", { name: "Demo Spec" });
    expect(exampleLink).toHaveAttribute(
      "href",
      "/notes?note=specs%2F100-demo%2Fspec.md#struct%3Acriterion-fingerprint",
    );
    fireEvent.focus(exampleLink);
    await waitFor(() =>
      expect(http.requests("GET", "/api/v1/nodes/preview")[0]?.query.get("ref")).toBe(
        "specs/100-demo/spec.md#struct:criterion-fingerprint",
      ),
    );
    expect(
      await screen.findByRole("region", { name: "Preview of Demo Spec preview" }),
    ).toBeVisible();
    expect(screen.getByRole("link", { name: "See all 2" })).toHaveAttribute(
      "href",
      "/notes/spec-like",
    );
  });

  it("renders implementors and inbound references on an interface page", async () => {
    const response: OntologyTypeResponse = {
      count: 5,
      issueCount: 0,
      type: {
        name: "SpecLike",
        role: "interface",
        description: "Any spec-shaped note.",
        fields: [],
      },
      notes: [],
    };

    http.json("GET", "/api/v1/ontology/types/SpecLike", response);

    const atlas: OntologyAtlasResponse = {
      schemaPresent: true,
      types: [
        {
          count: 3,
          type: {
            name: "ProcessSpec",
            description: "Workflow spec.",
            implements: ["SpecLike"],
            fields: [],
          },
        },
        {
          count: 2,
          type: {
            name: "ProductSpec",
            description: "Product spec.",
            implements: ["SpecLike"],
            fields: [],
          },
        },
        {
          count: 4,
          type: {
            name: "ArchitectureDecision",
            fields: [
              {
                name: "refines",
                kind: "link",
                typeName: "SpecLike",
                direction: "outgoing",
                required: false,
                list: false,
                description: "Upstream spec",
              },
            ],
          },
        },
      ],
      interfaces: [
        {
          name: "SpecLike",
          fields: [],
        },
      ],
    };

    render(<OntologyTypeDetail name="SpecLike" atlas={atlas} onNavigate={() => {}} />);

    expect(await screen.findByRole("heading", { name: /^Implemented by/ })).toBeVisible();
    expect(screen.getByRole("link", { name: "Process spec" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Product spec" })).toBeVisible();

    expect(screen.getByRole("heading", { name: /^Referenced by/ })).toBeVisible();
    expect(screen.getByRole("link", { name: "Architecture decision" })).toBeVisible();
    expect(screen.getByText("refines")).toBeVisible();
  });

  it("says which types exist when the schema has none by that name", async () => {
    http.on("GET", "/api/v1/ontology/types/Sepc", () => jsonReply({ error: "not found" }, 404));
    const onNavigate = vi.fn<NavigateOntology>();
    render(
      <OntologyTypeDetail
        name="Sepc"
        atlas={{ schemaPresent: true, types: [{ count: 2, type: { name: "Spec", fields: [] } }] }}
        onNavigate={onNavigate}
      />,
    );

    expect(await screen.findByText("No type named “Sepc”")).toBeVisible();
    fireEvent.click(await screen.findByRole("link", { name: "Spec" }));
    expect(onNavigate.mock.calls[0]?.[0]).toEqual({ kind: "type", name: "Spec" });
  });

  it("says so when a type has no fields, no guide, and no records", async () => {
    http.json("GET", "/api/v1/ontology/types/Marker", {
      count: 0,
      issueCount: 0,
      type: { name: "Marker", fields: [] },
      notes: [],
    });
    render(<OntologyTypeDetail name="Marker" atlas={null} onNavigate={() => {}} />);

    expect(
      await screen.findByText("The schema gives this type no fields of its own."),
    ).toBeVisible();
    expect(screen.getByText("None yet")).toBeVisible();
    fireEvent.click(screen.getByRole("tab", { name: "Authoring guide" }));
    expect(screen.getByText(/This type has no authoring guide/)).toBeVisible();
  });
});
