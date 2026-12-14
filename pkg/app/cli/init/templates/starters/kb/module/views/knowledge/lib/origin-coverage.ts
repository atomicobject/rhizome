import { coverage, origin, sourceText } from "./knowledge.ts";
import type { Assertion, Coverage, Source } from "./knowledge.ts";
import type { SourceText } from "./locators.ts";
import { readPassage, readVaultText, type ReadText } from "./passage.ts";

export async function readOriginCoverage(
  rows: Assertion[],
  sources: Source[],
  read: ReadText = readVaultText,
  signal?: AbortSignal,
) {
  const texts = new Map<string, Promise<string | undefined>>();
  const lines = new Map<string, string[]>();
  const documents = new Map<Source, SourceText>();
  const results = new Map<string, Coverage>();
  const readOnce = (path: string) => {
    signal?.throwIfAborted();
    let text = texts.get(path);
    if (!text) texts.set(path, (text = read(path)));
    return text;
  };
  const pending = rows.values();
  async function worker() {
    for (const row of pending) {
      signal?.throwIfAborted();
      const c = origin(row, sources);
      let document;
      if (c?.source) {
        document = documents.get(c.source);
        if (!document) documents.set(c.source, (document = sourceText(c.source)));
      }
      const passage = c
        ? await readPassage(document, c.locator, c.raw, readOnce, lines)
        : undefined;
      results.set(row.path, coverage(c, passage));
    }
  }
  await Promise.all(Array.from({ length: Math.min(6, rows.length) }, worker));
  signal?.throwIfAborted();
  return results;
}
