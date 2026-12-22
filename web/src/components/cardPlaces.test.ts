import { expect, it } from "vitest";

import { cardToward } from "./cardPlaces";

/** A card at a place on screen; jsdom lays nothing out. */
function card(name: string, left: number, top: number, height = 100) {
  const element = document.createElement("article");
  element.id = name;
  element.getBoundingClientRect = () => new DOMRect(left, top, 200, height);

  return element;
}

it("goes to the nearest card in the direction of the arrow", () => {
  // Two columns of a board; the second starts lower and its cards are taller.
  const cards = [
    card("a1", 0, 0),
    card("a2", 0, 110),
    card("a3", 0, 220),
    card("b1", 220, 20, 160),
    card("b2", 220, 190, 160),
  ];

  const go = (from: number, key: string) => cardToward(cards, cards[from], key)?.id;

  expect(go(0, "ArrowDown")).toBe("a2");
  expect(go(2, "ArrowUp")).toBe("a2");
  expect(go(0, "ArrowRight")).toBe("b1");
  expect(go(2, "ArrowRight")).toBe("b2");
  expect(go(4, "ArrowLeft")).toBe("a3");
  expect(go(0, "ArrowUp")).toBeUndefined();
  expect(go(3, "ArrowRight")).toBeUndefined();
});

it("takes cards in order where nothing is laid out", () => {
  const cards = ["a", "b"].map((id) => Object.assign(document.createElement("article"), { id }));

  expect(cardToward(cards, cards[0], "ArrowDown")?.id).toBe("b");
  expect(cardToward(cards, cards[1], "ArrowLeft")?.id).toBe("a");
});
