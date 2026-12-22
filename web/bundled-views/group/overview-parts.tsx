// Small pieces the Overview's table, map, and leaf share.
import { useTypeColors } from "@rhizome/kit";
import type { ReactNode } from "react";

import { UNTYPED } from "./aggregate.ts";
import { plural } from "./briefing-parts.tsx";
import type { ScopeNode } from "./scope.ts";

import "./overview-style.css";

export const fmt = (count: number) => count.toLocaleString("en-US");

/** A type's dot, in the colour it has everywhere: hollow for no type, a ring for a closed band. */
export function TypeDot({ node, type }: { node?: ScopeNode; type?: string }) {
  const color = useTypeColors();
  const name = type ?? node?.id ?? UNTYPED;

  if (node?.kind === "band") return <i className="ov-dot" data-kind="band" aria-hidden="true" />;

  return (
    <i
      className="ov-dot"
      data-kind={name === UNTYPED ? "none" : undefined}
      style={name === UNTYPED ? undefined : { background: color(name) }}
      aria-hidden="true"
    />
  );
}

export type Bar = {
  key: string;
  mark: ReactNode;
  label: string;
  count: number;
  title?: string;
  onOpen: () => void;
};

/** Link counts as bars, longest first: what a type or a folder links with. */
export function Bars({ bars }: { bars: readonly Bar[] }) {
  const most = Math.max(1, ...bars.map((bar) => bar.count));

  return (
    <ul className="ov-bars">
      {bars.map((bar) => (
        <li key={bar.key}>
          <button type="button" title={bar.title} onClick={bar.onOpen}>
            {bar.mark}
            <span className="ov-bar-name">{bar.label}</span>
            <span className="ov-bar" aria-hidden="true">
              <i style={{ inlineSize: `${(bar.count / most) * 100}%` }} />
            </span>
            <span className="ov-bar-count">
              {fmt(bar.count)}
              <span className="sr-only"> {plural(bar.count, "link", "links")}</span>
            </span>
          </button>
        </li>
      ))}
    </ul>
  );
}
