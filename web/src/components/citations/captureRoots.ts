import type { AgentViewContext } from "../../api/types";
import { MESSAGE_ROOT, shown, type CiteSource } from "./citeTargets";
import type { FrameCitation } from "./frameCitation";

/** Where capture reads from, and whose page it is. */
export type CaptureRoot = {
  element: Element;
  source: () => CiteSource;
  /** How the host obtained a declared target's references. */
  provenance: string;
  /** Chat messages are quoted, never picked. */
  quoteOnly: boolean;
  /** False once the page that offered a capture left the screen. */
  valid: () => boolean;
  stamp?: string;
};

/** The source without its empty optional fields. */
function compact(source: CiteSource): CiteSource {
  const entries = Object.entries(source).filter(([, value]) => value);

  // SAFETY: dropping empty optional fields keeps every required one of the same type.
  return Object.fromEntries(entries) as CiteSource;
}

export function pageSource(context: AgentViewContext): CiteSource {
  return compact({
    kind: context.kind,
    title: context.title,
    route: context.route,
    path: context.path,
    viewId: context.viewId,
  });
}

export const isElement = (target: EventTarget | null): target is Element =>
  target !== null && "nodeType" in target && target.nodeType === 1;

function messageRoot(message: HTMLElement): CaptureRoot {
  const data = message.dataset;

  return {
    element: message,
    quoteOnly: true,
    provenance: "chat",
    source: () =>
      compact({
        kind: "chat",
        title: data.citeTitle || "Chat message",
        sessionId: data.citeSessionId,
        messageId: data.citeMessageId,
        role: data.citeRole,
      }),
    valid: () => message.isConnected && shown(message),
  };
}

/** The workbench's own document: a chat message, or the main reading area. */
export function hostRoot(node: Node, page: () => CiteSource): CaptureRoot | null {
  const element = isElement(node) ? node : node.parentElement;

  if (!element) return null;
  const message = element.closest<HTMLElement>(MESSAGE_ROOT);

  if (message) return messageRoot(message);
  const shell = element.ownerDocument.querySelector(".app-shell");

  const main = shell
    ? element.closest("[data-cite-reading-panel], .app-shell__main")
    : element.ownerDocument.body;

  if (!main) return null;

  const pane = element.closest<HTMLElement>("[data-cite-note-path]");
  const view = element.closest<HTMLElement>("[data-cite-view-id]");

  return {
    element: view ?? pane ?? main,
    quoteOnly: false,
    provenance: "native",
    source: () => {
      const ambient = page();
      const path = pane?.dataset.citeNotePath;

      const issue = element.closest<HTMLElement>(
        "[data-issue-key], [data-cite-issue-key]",
      )?.dataset;

      const issueKey = issue?.issueKey ?? issue?.citeIssueKey;

      if (issueKey) {
        const url = new URL(ambient.route ?? "/notes/issues", window.location.origin);
        url.searchParams.set("issue", issueKey);
        url.searchParams.delete("note");

        return {
          ...ambient,
          kind: "problems",
          title: "Problems",
          path: undefined,
          route: url.pathname + url.search,
        };
      }

      const base = path
        ? {
            kind: "note",
            title: ambient.path === path ? ambient.title : (path.split("/").pop() ?? path),
            path,
            route:
              pane?.closest<HTMLElement>("[data-cite-note-route]")?.dataset.citeNoteRoute ??
              `/notes?${new URLSearchParams({ note: path })}`,
          }
        : ambient;

      return view
        ? compact({
            ...base,
            kind: "view",
            title: view.dataset.citeViewTitle || base.title,
            path: view.dataset.citeRecordPath || base.path,
            viewId: view.dataset.citeViewId,
            state: view.dataset.citeViewState,
          })
        : base;
    },
    valid: () => element.isConnected && shown(element),
  };
}

export function frameRoot(frame: HTMLIFrameElement, doc: Document): CaptureRoot | null {
  const body = doc.body;
  const binding = frame.dataset.citeFrame;

  if (!body || !binding || !frame.isConnected || !shown(frame)) return null;
  // The host writes this attribute from the invocation it is showing.
  const { source }: FrameCitation = JSON.parse(binding);

  return {
    element: body,
    quoteOnly: false,
    provenance: "view-declared",
    source: () => source,
    stamp: binding,
    valid: () =>
      frame.isConnected &&
      frame.contentDocument === doc &&
      frame.dataset.citeFrame === binding &&
      shown(frame),
  };
}
