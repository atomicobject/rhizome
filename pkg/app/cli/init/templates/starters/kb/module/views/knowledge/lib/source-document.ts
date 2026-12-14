import { readPassage, readVaultText } from "./passage.ts";
import type { ReadText } from "./passage.ts";
import { citations, sourceText } from "./knowledge.ts";
import type { Knowledge, Source } from "./knowledge.ts";
import { safeLocalPath, splitLines, TEXT_FILE_EXT } from "./locators.ts";

export async function loadSourceDocument(
  source: Source,
  data: Pick<Knowledge, "assertion" | "source">,
  readText: ReadText = readVaultText,
) {
  const text = sourceText(source);
  const raw = new Map<string, ReturnType<ReadText>>();
  const slots = await Promise.all(
    text.paths.map(async (path, index) => {
      if (!safeLocalPath(path) || !TEXT_FILE_EXT.test(path))
        return { slot: index + 1, path, status: "Not an eligible local text file" };
      try {
        if (!raw.has(path)) raw.set(path, readText(path));
        const content = await raw.get(path);
        return {
          slot: index + 1,
          path,
          status: content === undefined ? "Unavailable" : "Available",
          content,
        };
      } catch {
        return { slot: index + 1, path, status: "Read refused or failed" };
      }
    }),
  );
  const files = slots
    .filter((s) => s.content !== undefined)
    .map((s) => ({ path: s.path, content: s.content ?? "", fallback: false }));
  // A read refusal must never enable fallback to a different source.
  if (
    !files.length &&
    !slots.some((s) => s.status === "Read refused or failed") &&
    text.body.trim()
  )
    files.push({ path: source.path, content: text.body, fallback: true });
  const lines = new Map<string, string[]>();
  const byPath = new Map(slots.map((slot) => [slot.path, slot]));
  const citers = await Promise.all(
    data.assertion.flatMap((a) =>
      citations(a, data.source)
        .filter((c) => c.source?.path === source.path)
        .map(async (c) => ({
          a,
          citation: c,
          passage: await readPassage(
            text,
            c.locator,
            c.raw,
            async (path) => {
              const slot = byPath.get(path);
              if (slot?.status === "Read refused or failed")
                throw new Error("Source read refused or failed");
              return slot?.content;
            },
            lines,
          ),
        })),
    ),
  );
  return { slots, files, citers };
}

type Citer = Awaited<ReturnType<typeof loadSourceDocument>>["citers"][number];

export function sourceLines(file: { content: string; path: string }, citers: Citer[]) {
  const starts = new Map<number, Citer[]>();
  for (const citer of citers) {
    const p = citer.passage;
    if (p.status !== "resolved" || p.path !== file.path) continue;
    if (!starts.has(p.startLine)) starts.set(p.startLine, []);
    starts.get(p.startLine)!.push(citer);
  }
  let through = 0;
  return splitLines(file.content).map((line, i) => {
    const rows = starts.get(i + 1) ?? [];
    for (const { passage } of rows)
      if (passage.status === "resolved") through = Math.max(through, passage.endLine);
    return { line, rows, recorded: i < through };
  });
}
