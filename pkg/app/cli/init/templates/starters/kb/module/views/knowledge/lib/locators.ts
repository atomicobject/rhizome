/** Pure AO e9dce951 locator rules with expanded structured-text evidence extensions.
 * Re-exports the browser-safe runtime from scripts/lib/locators-core.mjs with TypeScript types.
 */
// @ts-ignore -- plain browser-safe .mjs module shared with Node scripts
import * as core from "./locators-core.mjs";

export const HASH_STATUS: "Passage hash not verified by Rhizome" =
  core.HASH_STATUS as "Passage hash not verified by Rhizome";
export const TEXT_FILE_EXT: RegExp = core.TEXT_FILE_EXT;
export const RAW_EVIDENCE_PATH: RegExp = core.RAW_EVIDENCE_PATH;

export type SourceText = { path: string; paths: string[]; body: string; scheme?: string };
export type PassageResult = (
  | {
      status: "resolved";
      path: string;
      startLine: number;
      endLine: number;
      lines: string[];
      before: string[];
      after: string[];
    }
  | { status: "document-only" }
  | { status: "unsupported"; scheme: string }
  | { status: "malformed" }
  | {
      status: "unresolved";
      reason: "unknown source" | "selector names nothing" | "not a local text file" | "span not found";
    }
  | { status: "source-text-missing" }
) & { hashStatus: typeof HASH_STATUS };
export type LocatorSelection =
  | { status: "selected"; span: string; entry: string | undefined }
  | { status: "malformed" }
  | { status: "unresolved"; reason: "selector names nothing" };

export const safeLocalPath: (path: string) => boolean = core.safeLocalPath;
export const splitLines: (text: string) => string[] = core.splitLines;
export const noteBody: (text: string) => string = core.noteBody;
export const sourceReference: (body: string, recorded?: string) => string | undefined =
  core.sourceReference;
export const linkReference: (ref: string) => string = core.linkReference;
export const selectLocator: (paths: string[], locator: string) => LocatorSelection =
  core.selectLocator as (paths: string[], locator: string) => LocatorSelection;
export const resolvePassage: (
  source: SourceText | undefined,
  locator: string | undefined,
  files: ReadonlyMap<string, string>,
  sourceRef?: string,
  lineCache?: Map<string, string[]>,
) => PassageResult = core.resolvePassage as (
  source: SourceText | undefined,
  locator: string | undefined,
  files: ReadonlyMap<string, string>,
  sourceRef?: string,
  lineCache?: Map<string, string[]>,
) => PassageResult;
export const normalizePassageText: (text: string) => string = core.normalizePassageText;
