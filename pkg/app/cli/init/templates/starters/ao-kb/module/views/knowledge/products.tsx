// The knowledge base's products: their labels from the registry, and the one product filter every
// page shares.
import { useQuery } from "@tanstack/react-query";
import { parseProducts, productLabel } from "./lib/decisions.ts";
import { readVaultText } from "./lib/passage.ts";
import { Pick } from "./sheet.tsx";

/** Product labels by slug, from the table in .kb/config/products.md. */
export function useProductLabels() {
  return useQuery({
    queryKey: ["ao-kb", "product-labels"],
    queryFn: async () => parseProducts((await readVaultText(".kb/config/products.md")) ?? ""),
    staleTime: 60_000,
  }).data;
}

/** The product filter. A knowledge base with one product has nothing to choose. */
export function ProductPick({
  products,
  value,
  onChange,
}: {
  products: string[];
  value: string;
  onChange: (value: string | null) => void;
}) {
  const labels = useProductLabels();
  if (products.length < 2 && !value) return null;
  return (
    <Pick
      label="Product"
      all="All products"
      clear="the product filter"
      value={value}
      options={products.map((p) => ({ value: p, label: productLabel(labels, p) }))}
      onChange={onChange}
    />
  );
}
