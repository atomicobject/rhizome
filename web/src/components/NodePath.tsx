import { Fragment } from "react";

/** A note or section that holds the one on screen. */
export type Crumb = { key: string; title: string; open: () => void };

/** What holds the page on screen, outermost first. The page and its tab carry its own title. */
export function NodePath({ crumbs }: { crumbs: Crumb[] }) {
  if (crumbs.length === 0) return null;

  return (
    <nav className="notes-crumbs" aria-label="Node path">
      in{" "}
      {crumbs.map((crumb, index) => (
        <Fragment key={crumb.key}>
          {index > 0 && <span aria-hidden="true">›</span>}
          <button type="button" onClick={crumb.open}>
            {crumb.title}
          </button>
        </Fragment>
      ))}
    </nav>
  );
}
