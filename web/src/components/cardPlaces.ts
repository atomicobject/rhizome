import type { KeyboardEvent } from "react";

import { isNarrow } from "./ledger/ledgerKeys";

/**
 * The card an arrow key reaches from `from`: the nearest one that way, and
 * among those the one most in line with it. Cards without a place on screen,
 * as in tests, are taken in order.
 */
export function cardToward<T extends HTMLElement>(cards: readonly T[], from: T, key: string) {
  const step = key === "ArrowRight" || key === "ArrowDown" ? 1 : -1;
  const sideways = key === "ArrowLeft" || key === "ArrowRight";
  const here = from.getBoundingClientRect();

  if (here.width === 0) return cards[cards.indexOf(from) + step];

  const placed = cards.flatMap((card) => {
    const { left, top, width, height } = card.getBoundingClientRect();
    const across = left + width / 2 - (here.left + here.width / 2);
    const down = top - here.top;
    const ahead = (sideways ? across : down) * step;
    const aside = Math.abs(sideways ? down : across);

    // Half a card is another line or another column, not the same one.
    return card !== from && ahead > (sideways ? width : Math.min(height, here.height)) / 2
      ? [{ card, ahead, aside }]
      : [];
  });

  const near = Math.min(...placed.map(({ ahead }) => ahead));

  return placed
    .filter(({ ahead }) => ahead < near + (sideways ? here.width / 2 : 8))
    .sort((a, b) => a.aside - b.aside)[0]?.card;
}

/**
 * Arrow keys between cards go where they point, with the open record. On a narrow page, where the
 * record would cover the list, only focus moves. Everything else is the list's own.
 */
export function moveByPlace(event: KeyboardEvent<HTMLElement>, select: (id: string) => void) {
  const { key, target } = event;

  if (event.altKey || event.metaKey || event.ctrlKey || event.shiftKey) return;

  if (!/^Arrow(Left|Right|Up|Down)$/.test(key) || !(target instanceof HTMLElement)) return;

  if (!target.matches(".rz-row-title")) return;
  const from = target.closest<HTMLElement>("[data-row]");
  const cards = [...event.currentTarget.querySelectorAll<HTMLElement>("[data-row]")];
  const next = from && cardToward(cards, from, key);

  // Up from the first card stays there and does not scroll the page away from it.
  event.preventDefault();

  if (!next?.dataset.row) return;

  if (!isNarrow(event.currentTarget)) select(next.dataset.row);
  next.querySelector<HTMLElement>(".rz-row-title")?.focus({ preventScroll: true });
  next.scrollIntoView?.({ block: "nearest", inline: "nearest" });
}
