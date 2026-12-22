import type { Locator } from "@playwright/test";

/**
 * What a chat composer's message field shows, line by line: its text, each
 * chip as its label, and nothing for the placeholder. `field` is its textbox.
 */
export const draftText = (field: Locator) =>
  field.evaluate((content) =>
    Array.from(content.querySelectorAll(".cm-line"), (line) =>
      Array.from(line.childNodes, (node) =>
        node instanceof Element && node.matches(".cm-placeholder") ? "" : node.textContent,
      ).join(""),
    ).join("\n"),
  );
