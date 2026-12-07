// The Atlas's one extra read past the claim cap (SPEC-0145 US6): how many claims stand out in
// each area's countryside (they name no concept), by kind and confidence, from one grouped
// count. The sampled map (sample.ts) draws its countryside from it; under the cap the claims
// themselves are loaded and this never runs.
import { useQuery } from "@tanstack/react-query";
import { graphql } from "@rhizome/kit";
// @ts-ignore -- plain browser-safe .mjs module shared with Node scripts
import * as core from "../lib/areas-core.mjs";
import type { GroupCounts } from "../lib/outline.ts";
import type { VaultOutline } from "../vault/model.ts";
import { wildOf, type Wild } from "./sample.ts";

/** A claim naming no concept takes the one class; `required` drops every other claim. */
const NO_CONCEPT = {
  field: "memberConcepts",
  classes: '[{label: "wild", values: [], missing: true}]',
  required: true,
};

export function useWild(outline: VaultOutline, enabled: boolean) {
  return useQuery<Wild>({
    queryKey: ["kb-atlas-wild", outline.product, outline.areas.length],
    enabled,
    staleTime: 60_000,
    queryFn: async () => {
      const tree = core.buildTree(
        outline.areas.map((a) => ({
          path: a.id,
          id: a.id,
          parent: a.parentId,
          children: a.childIds,
          concepts: a.conceptIds,
          domains: a.domains,
        })),
      );
      const { query, variables } = core.groupCountsQuery(
        [
          core.groupCountsCall(
            "wild",
            core.scopedKeys(
              [core.HOME, NO_CONCEPT, { field: "kind" }, { field: "confidence" }],
              outline.product,
            ),
          ),
        ],
        core.areaVariables(tree),
      );
      const data = await graphql<{ wild: GroupCounts }>(query, variables);

      return wildOf(data.wild.groups.filter((g) => core.inProduct(g, outline.product)));
    },
  });
}
