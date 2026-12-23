// One of Explore's canvases as a page: the header line carries its name, or Explore's tabs, and
// the canvas takes the rest of the window. In full window only the canvas is left.
import type { ReactNode } from "react";
import { Ask, Empty, useFullWindow } from "@rhizome/kit";
import { PageHead } from "./sheet.tsx";
import type { HeadProps } from "./sheet.tsx";
import "./explore.css";

/** What Explore gives the canvas it shows. A canvas opened on its own page has its own head. */
export type CanvasProps = { head?: HeadProps };

export function CanvasPage({
  className,
  children,
  ...head
}: HeadProps & { className: string; children: ReactNode }) {
  const { full } = useFullWindow();
  return (
    <main className={`ak-sheet kx-canvas ${className}`}>
      {!full && <PageHead {...head} />}
      {children}
    </main>
  );
}

/** Every canvas draws the knowledge base by area, so without one there is nothing to draw. */
export const NoAreas = ({ canvas, filtered }: { canvas: string; filtered: boolean }) => (
  <div className="ak-bare">
    {filtered ? (
      <Empty title="No area covers this product">Clear the product filter to see every area.</Empty>
    ) : (
      <Empty title="No areas yet">
        <p>
          {canvas} draws the knowledge base by area: a note that names the topics it covers and sums
          up what they say. Ingesting new content creates and updates them by itself.
        </p>
        <Ask
          text="Using the kb skill (the Areas reference), create the first areas for the topics in this knowledge base: one per broad region, each with the topics it covers, then write their summaries."
          label="Create the first areas"
          shortcut={null}
        />
      </Empty>
    )}
  </div>
);
