// An area page's title and its perspectives as the page's primary tab bar, drawn like the
// workspace's own view tabs (underline on the chosen one) rather than a segmented control. Also
// the product filter the areas share, labelled from the products registry.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Segmented, useViewHeader } from "@rhizome/kit";
import { readVaultText } from "./lib/passage.ts";
import { parseProducts, productLabel } from "./lib/decisions.ts";
import "./areas.css";

export type AreaTab = { value: string; label: string; count?: number };

export function AreaHeader({ title, children }: { title: string; children?: ReactNode }) {
  const { shown } = useViewHeader(null);
  return (
    <header className="ak-area-head">
      <h1 className={shown ? "sr-only" : undefined}>{title}</h1>
      {children && <p>{children}</p>}
    </header>
  );
}

export function AreaTabs({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: AreaTab[];
  onChange: (value: string) => void;
}) {
  return (
    <div role="tablist" aria-label={label} className="ak-areatabs">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="tab"
          aria-selected={o.value === value}
          className="ak-areatab"
          onClick={() => onChange(o.value)}
        >
          {o.label}
          {o.count !== undefined && <span className="ak-areatab-count">{o.count}</span>}
        </button>
      ))}
    </div>
  );
}

// ponytail: the products registry is read as a file until AO KB gives it a type.
/** Product labels by slug, from the table in .kb/config/products.md. */
export function useProductLabels() {
  return useQuery({
    queryKey: ["ao-kb", "product-labels"],
    queryFn: async () => parseProducts((await readVaultText(".kb/config/products.md")) ?? ""),
    staleTime: 60_000,
  }).data;
}

/** The product filter: All, then each product by its label. Hidden when there is only one product. */
export function ProductFilter({
  products,
  value,
  onChange,
}: {
  products: string[];
  value: string;
  onChange: (value: string) => void;
}) {
  const labels = useProductLabels();
  if (products.length < 2) return null;
  return (
    <div className="ak-filters">
      <Segmented
        label="Product"
        showLabel
        value={value}
        onChange={onChange}
        options={[
          { value: "", label: "All" },
          ...products.map((p) => ({ value: p, label: productLabel(labels, p) })),
        ]}
      />
    </div>
  );
}
