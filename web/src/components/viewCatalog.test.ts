import { describe, expect, it } from "vitest";

import type { ViewCatalogEntry } from "../api/types";
import { groupStandaloneViews } from "./viewCatalog";

function standaloneView(
  id: string,
  name: string,
  mount: Partial<ViewCatalogEntry["mount"]> = {},
): ViewCatalogEntry {
  const fullMount: ViewCatalogEntry["mount"] = { kind: "standalone", ...mount };

  return {
    id,
    name,
    source: { kind: "custom", entry: `${id}.tsx` },
    mount: fullMount,
    defaults: {},
    variants: {},
    definition: {
      apiVersion: "rhizome.view.v1",
      id,
      name,
      source: { kind: "custom", entry: `${id}.tsx` },
      mount: fullMount,
      variants: {},
    },
  };
}

describe("groupStandaloneViews", () => {
  it("groups views by folder at the lowest-order view's position while preserving order inside each folder", () => {
    const views = [
      standaloneView("kb.curation", "Curation", { group: "Knowledge Base", order: 30 }),
      standaloneView("kb.structure", "Structure", {
        group: "Knowledge Base",
        folder: "Experimental",
        order: 14,
      }),
      standaloneView("kb.decisions", "Decisions", { group: "Knowledge Base", order: 15 }),
      standaloneView("kb.atlas", "Atlas", {
        group: "Knowledge Base",
        folder: "Experimental",
        order: 11,
      }),
      standaloneView("kb.overview", "Knowledge", { group: "Knowledge Base", order: 10 }),
      standaloneView("kb.boards", "Boards", {
        group: "Knowledge Base",
        folder: "Experimental",
        order: 12,
      }),
      standaloneView("kb.hidden", "Hidden", {
        group: "Knowledge Base",
        folder: "Experimental",
        order: 1,
        hidden: true,
      }),
    ];

    const grouped = groupStandaloneViews(views);
    expect(grouped).toHaveLength(1);
    expect(grouped[0].group).toBe("Knowledge Base");
    expect(
      grouped[0].items.map((item) =>
        item.kind === "folder" ? `folder:${item.name}` : item.view.id,
      ),
    ).toEqual(["kb.overview", "folder:Experimental", "kb.decisions", "kb.curation"]);

    const folder = grouped[0].items[1];
    expect(folder.kind).toBe("folder");

    if (folder.kind === "folder") {
      expect(folder.views.map((view) => view.id)).toEqual([
        "kb.atlas",
        "kb.boards",
        "kb.structure",
      ]);
    }
  });

  it("treats whitespace-only folder names as top-level views and breaks equal-order ties by label", () => {
    const views = [
      standaloneView("b-in-folder", "Aardvark", { group: "Docs", folder: "Beta", order: 10 }),
      standaloneView("a-top", "Alpha", { group: "Docs", folder: "   ", order: 10 }),
      standaloneView("c-in-folder", "Zebra", { group: "Docs", folder: "Alpha", order: 10 }),
    ];

    const grouped = groupStandaloneViews(views);
    expect(
      grouped[0].items.map((item) =>
        item.kind === "folder" ? `folder:${item.name}` : `view:${item.view.name}`,
      ),
    ).toEqual(["view:Alpha", "folder:Alpha", "folder:Beta"]);
  });
});
