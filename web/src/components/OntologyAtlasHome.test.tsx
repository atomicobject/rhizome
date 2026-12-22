import { createEvent, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import { withFakeLayout } from "../test/fakeLayout";
import { OntologyAtlasHome } from "./OntologyAtlasHome";

describe("OntologyAtlasHome", () => {
  withFakeLayout();

  beforeEach(async () => {
    // Load the real lazy dependency before assertions, regardless of test order.
    await import("./OntologyGraph");
  });

  it("uses the visualization as the atlas survey surface", async () => {
    const { container } = render(
      <OntologyAtlasHome
        atlas={{
          schemaPresent: true,
          vaultName: "testvault",
          types: [
            {
              type: {
                name: "Spec",
                description: "Governing artifact.",
                fields: [],
              },
              count: 3,
            },
          ],
          interfaces: [{ name: "SpecLike", fields: [] }],
        }}
        onNavigate={() => {}}
      />,
    );

    await waitFor(() => expect(container.querySelector(".react-flow")).not.toBeNull(), {
      timeout: 5000,
    });

    expect(screen.getByRole("heading", { name: "Ontology Atlas" })).toBeDefined();
    expect(screen.getByRole("tab", { name: "Map" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("button", { name: "About this page" })).toHaveAccessibleDescription(
      /1 type and 1 interface, for 3 notes/,
    );
    const find = await screen.findByRole("searchbox", { name: "Find a type" });
    fireEvent.change(find, { target: { value: "spec" } });
    expect(await screen.findByRole("button", { name: "Focus Spec" })).toBeVisible();
    // Enter focuses the first match and clears the query.
    fireEvent.keyDown(find, { key: "Enter" });
    expect(await screen.findByText("Tracing")).toHaveTextContent("Tracing Spec");
    expect(find).toHaveValue("");
  });

  it("zooms the map around a pinch at the same speed on every platform", async () => {
    const { container } = render(
      <OntologyAtlasHome
        atlas={{ schemaPresent: true, types: [{ type: { name: "Spec", fields: [] }, count: 1 }] }}
        onNavigate={() => {}}
      />,
    );

    const viewport = () => {
      const transform =
        container.querySelector<HTMLElement>(".react-flow__viewport")!.style.transform;

      const [x, y, zoom] = [...transform.matchAll(/-?[\d.]+/g)].map(Number);

      return { x, y, zoom };
    };

    await waitFor(() => expect(container.querySelector(".react-flow__node")).not.toBeNull(), {
      timeout: 5000,
    });
    const before = viewport();

    const pane = container.querySelector(".react-flow__pane")!;
    const at = { ctrlKey: true, clientX: 200, clientY: 150 };
    const pinch = createEvent.wheel(pane, { ...at, deltaY: 10 });

    fireEvent(pane, pinch);

    expect(pinch.defaultPrevented).toBe(true);
    const ratio = 2 ** -0.2;
    await waitFor(() => expect(viewport().zoom).toBeCloseTo(before.zoom * ratio));
    expect(viewport().x).toBeCloseTo(200 - (200 - before.x) * ratio);
    expect(viewport().y).toBeCloseTo(150 - (150 - before.y) * ratio);

    // One mouse notch is a step, not a leap across the whole range.
    const pinched = viewport().zoom;
    fireEvent.wheel(pane, { ...at, deltaY: -120 });
    await waitFor(() => expect(viewport().zoom).toBeGreaterThan(pinched));
    expect(viewport().zoom).toBeLessThan(pinched * 1.25);
  });

  it("clears obsolete cards during schema refresh and resets a removed focus", async () => {
    const { rerender, container } = render(
      <OntologyAtlasHome
        atlas={{
          schemaPresent: true,
          types: [{ type: { name: "OldType", fields: [] }, count: 1 }],
        }}
        onNavigate={() => {}}
      />,
    );

    fireEvent.change(await screen.findByRole("searchbox", { name: "Find a type" }), {
      target: { value: "type" },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Focus Old type" }));
    expect(screen.getByRole("button", { name: "Show all types" })).toBeVisible();
    rerender(
      <OntologyAtlasHome
        atlas={{
          schemaPresent: true,
          types: [{ type: { name: "NewType", fields: [] }, count: 2 }],
        }}
        onNavigate={() => {}}
      />,
    );
    fireEvent.change(screen.getByRole("searchbox", { name: "Find a type" }), {
      target: { value: "type" },
    });
    expect(screen.queryByRole("button", { name: "Focus Old type" })).toBeNull();
    expect(await screen.findByRole("button", { name: "Focus New type" })).toBeVisible();
    // The removed focus resets, so nothing is traced.
    expect(screen.queryByRole("button", { name: "Show all types" })).toBeNull();
    expect(container.querySelector(".atlas-node--dimmed")).toBeNull();
  });
});
