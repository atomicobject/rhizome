// A concept's board on the canvas: its own note up top (headline and prose), then a board per
// neighborhood when the concept is split into them, else per kind, each with its claims as
// readable cards. A kind's board opens its paged claims; anything else lists its claims.
import { NoteLink } from "@rhizome/kit";
import { useCityNeighborhoods } from "../atlas/nbhd-panel.tsx";
import { splitOf } from "../atlas/neighborhoods.ts";
import type { ClaimDotVM, ConceptVM, VaultOutline } from "../vault/model.ts";
import { inProduct } from "../lib/decisions.ts";
import { useClaimNote } from "../vault/data.ts";
import { PaperBoard, slotUnits } from "./area.tsx";
import { PHONE, READABLE, useFrame } from "./canvas.tsx";
import { conceptSlots, firstSentence, readableCols } from "./layout.ts";
import { plural } from "./model.ts";
import { spacingFor, type OpenSteps } from "./top.tsx";
import { conceptCite } from "../lib/cite.ts";

/** Rows of readable cards a board shows before its count tile: the claims are the point here. */
const CARD_ROWS = 4;

export function ConceptCanvas({
  outline,
  concept: c,
  dots,
  picked,
  onOpen,
}: {
  outline: VaultOutline;
  concept: ConceptVM;
  dots: ClaimDotVM[] | null;
  picked: string;
  onOpen: OpenSteps;
}) {
  const frame = useFrame();
  const s = spacingFor(frame.w, 400, 36);
  const most = frame.w < PHONE ? 1 : readableCols(frame.w, s, READABLE, { min: 1, max: 6 });
  const note = useClaimNote(c.id);
  const product = outline.product;
  const read = useCityNeighborhoods(c.id, product).data;
  // The read keeps a neighborhood tagged for another product (its claims show as stale there);
  // the board drops it, so its title and summary never show under this product.
  const city =
    read?.concept === c.id
      ? {
          ...read,
          neighborhoods: read.neighborhoods.filter(
            (n) => !n.products?.length || inProduct(n.products, product),
          ),
        }
      : null;
  // Neighborhoods need every claim to place; past the dot cap the board falls back to kinds.
  const split = dots ? splitOf(city) : null;
  const notes = new Map(
    (city?.neighborhoods ?? []).map((n) => [
      `n:${n.id}`,
      n.clientWithheld ? null : firstSentence(n.summary, 220),
    ]),
  );
  const slots = conceptSlots(c, dots, split, notes);
  const areas = outline.areas.filter((a) => c.areaIds.includes(a.id)).map((a) => a.title);
  const items = slotUnits(
    slots,
    most,
    CARD_ROWS,
    picked,
    onOpen,
    (slot) => (slot.key.startsWith("k:") ? slot.key : null),
    { product, owner: c.id },
  );

  return (
    <PaperBoard
      s={s}
      most={most}
      items={items}
      head={(width, ref) => (
        <header
          ref={ref}
          className="kbb-area-head"
          style={{ left: s.margin, top: s.margin, width }}
          {...conceptCite(c, { claims: dots?.map((d) => d.path), product })}
        >
          <div className="kbb-head">
            <h2 id="kbb-title" tabIndex={-1} data-board-title className="kbb-hand">
              {c.title}
            </h2>
            <NoteLink path={c.id} className="kbb-open">
              Open note
            </NoteLink>
          </div>
          {c.headline && <p className="kbb-headline">{c.headline}</p>}
          {note.data?.text && <p className="kbb-lede">{note.data.text}</p>}
          <p className="kbb-caption">
            {plural(c.members, "claim")}
            {areas.length > 0 && ` · in ${areas.join(", ")}`}
          </p>
          {dots && !slots.length && <p className="kbb-none">No claims yet</p>}
        </header>
      )}
    />
  );
}
