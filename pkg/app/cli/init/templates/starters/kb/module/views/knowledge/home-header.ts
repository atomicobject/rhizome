import { useRef } from "react";
import { usePageNavigation, useViewHeader } from "@rhizome/kit";
import { useProductLabels } from "./area-tabs.tsx";
import { productLabel } from "./lib/decisions.ts";

/** The group header's subtitle (the product a single-product KB covers), Search the KB, and the
 * way back to the vault's Home. */
export function useHomeHeader<T extends { focus(): void }>() {
  const labels = useProductLabels();
  const { openView } = usePageNavigation();
  const searchRef = useRef<T>(null);
  const [only] = labels?.size === 1 ? labels.keys() : [];
  useViewHeader({
    subtitle: only ? productLabel(labels, only) : undefined,
    actions: [
      {
        id: "search",
        label: "Search the KB",
        icon: "search",
        onSelect: () => searchRef.current?.focus(),
      },
      {
        id: "vault-home",
        label: "Back to vault Home",
        icon: "arrow-up-left",
        place: "tabs",
        onSelect: () => openView("builtin:home", { kind: "workspace" }),
      },
    ],
  });
  return searchRef;
}
