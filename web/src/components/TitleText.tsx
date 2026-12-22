import type { ReactNode } from "react";

import { displayTitle } from "../lib/labels";

// A private-use character, which no title has.
const MARK = "\uE000";

/** A title as readers see it, with its code spans still set as code. */
export function titleText(title: string): ReactNode {
  const spans: string[] = [];

  const plain = displayTitle(
    title.replace(/`([^`]+)`/g, (_match, code: string) => `${MARK}${spans.push(code) - 1}${MARK}`),
  );

  return spans.length > 0
    ? plain
        .split(MARK)
        .map((part, index) => (index % 2 ? <code key={index}>{spans[Number(part)]}</code> : part))
    : plain;
}
