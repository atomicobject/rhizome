/** On-demand browser IO for AO citations. Supply SourceText metadata and the
 * assertion's provenanceLocator field to readPassage. Source body should
 * come from noteBody(raw source note), not unprocessed GraphQL content (which may include frontmatter).
 * No raw evidence is indexed. No kit dependency; readText can be injected in tests.
 */
import {
  resolvePassage,
  safeLocalPath,
  selectLocator,
  HASH_STATUS,
  RAW_EVIDENCE_PATH,
  TEXT_FILE_EXT,
} from "./locators.ts";
import type { SourceText, PassageResult } from "./locators.ts";
export type ReadText = (path: string) => Promise<string | undefined>;
/** A KB may hide `.kb/index/` from the files API, and raw evidence is never indexed; the
 * read-evidence action reads either when the files API cannot. */
const SAVED = /^\.kb\/index\//i;
/** Missing files return undefined; refusals and read failures throw, never enable fallback. */
export async function readVaultText(spelled: string): Promise<string | undefined> {
  if (!safeLocalPath(spelled.trim())) return undefined;
  // The files API cleans the path it reads, so classify and request that same path on both routes.
  const path = spelled
    .trim()
    .split(/[\\/]/)
    .filter((part) => part && part !== ".")
    .join("/");
  if (!path) return undefined;
  const response = await fetch(`/api/v1/files/view?path=${encodeURIComponent(path)}`);
  if (response.status === 404 && !SAVED.test(path)) return undefined;
  const data: unknown = await response.json();
  if (
    response.ok &&
    data &&
    typeof data === "object" &&
    "content" in data &&
    typeof data.content === "string"
  ) {
    // The files API follows an in-vault symlink and names its target; the read-evidence action
    // refuses one, so evidence refuses it on this route too.
    if ((SAVED.test(path) || RAW_EVIDENCE_PATH.test(path)) && "resolvedPath" in data && data.resolvedPath)
      throw new Error("Evidence symlinks are not supported");
    return data.content;
  }
  if (
    !SAVED.test(path) &&
    data &&
    typeof data === "object" &&
    "error" in data &&
    typeof data.error === "string" &&
    /no such file or directory/i.test(data.error)
  )
    return undefined;
  if (!SAVED.test(path) && !RAW_EVIDENCE_PATH.test(path)) throw new Error("Source text could not be read");
  const action = await fetch("/api/v1/actions/kb/read-evidence", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ path }),
  });
  const envelope: unknown = await action.json();
  if (action.ok && envelope && typeof envelope === "object") {
    if ("status" in envelope && envelope.status === "ok" && "result" in envelope) {
      const value = envelope.result;
      if (
        value &&
        typeof value === "object" &&
        "content" in value &&
        typeof value.content === "string"
      )
        return value.content;
    }
    if (
      "reason" in envelope &&
      typeof envelope.reason === "string" &&
      /ENOENT:.*no such file or directory/.test(envelope.reason)
    )
      return undefined;
  }
  throw new Error("Source text could not be read");
}
export async function readPassage(
  source: SourceText | undefined,
  locator: string | undefined,
  sourceRef?: string,
  readText: ReadText = readVaultText,
  lineCache?: Map<string, string[]>,
): Promise<PassageResult> {
  const files = new Map<string, string>();
  if (source && locator && !sourceRef?.startsWith("view:") && !sourceRef?.startsWith("review:")) {
    const selection = selectLocator(source.paths, locator);
    if (selection.status !== "selected") return resolvePassage(source, locator, files, sourceRef);
    const candidates = selection.entry === undefined ? source.paths : [selection.entry];
    for (const path of candidates) {
      if (!safeLocalPath(path) || !TEXT_FILE_EXT.test(path)) continue;
      try {
        const text = await readText(path);
        if (text !== undefined) {
          files.set(path, text);
          break;
        }
      } catch {
        return { status: "unresolved", reason: "not a local text file", hashStatus: HASH_STATUS };
      }
    }
  }
  return resolvePassage(source, locator, files, sourceRef, lineCache);
}
