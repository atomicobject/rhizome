import { resolveBoard, splitPath, step } from "../boards/model.ts";
import type { VaultOutline } from "../vault/model.ts";

type Params = Record<string, unknown>;

/** Boards nests its place in the drill path. The other modes share area and concept paths. */
function boardPlace(path: string, outline?: VaultOutline) {
  if (!outline || !path) return {};
  const resolved = resolveBoard(outline, path).path;
  for (const part of splitPath(resolved).reverse()) {
    if (part.startsWith("a:")) return { area: part.slice(2) };
    if (part.startsWith("c:")) return { concept: part.slice(2) };
  }
  return {};
}

/** A mode change is a patch to the current URL. Clear mode-specific filters, including
 * Atlas and Strata's incompatible date ranges. Keep the product and claim cap. */
export function changeMode(params: Params, mode: string, outline?: VaultOutline) {
  const patch: Record<string, string | null> = {};
  for (const key of Object.keys(params)) {
    if (key !== "product" && key !== "dots") patch[key] = null;
  }
  patch.mode = mode;
  const { area, concept } =
    params.mode === "boards" ? boardPlace(String(params.board ?? ""), outline) : params;
  if (typeof concept === "string" && concept) {
    if (mode === "boards") patch.board = step.concept(concept);
    else patch.concept = concept;
  } else if (typeof area === "string" && area) {
    if (mode === "boards") patch.board = step.area(area);
    else patch.area = area;
  }
  return patch;
}
