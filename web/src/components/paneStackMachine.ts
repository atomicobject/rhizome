// Pure state machine behind usePaneStack, the drill-down panes of a note tab.
// The hook runs the commands; this module decides them. Checked against the
// TLA+ model in docs/efforts/2026-12-06-09-32-web-controller-state-machines/materials/pane-stack.

import { publicWorkspaceRef } from "../api/client";
import { isString } from "../api/parse";
import type {
  NodeRef,
  NodeWorkspace,
  OntologyEditSessionResponse,
  RenderedFile,
} from "../api/types";
import { joinNoteTarget, splitNoteTarget } from "../lib/noteTarget";
import { editPathForRef, isTouched, type StagedTarget } from "../staging/stagedState";
import { canonicalNodeRefKey, nodeRefMatches } from "./nodeRef";

/** What a pane asks for: a workspace locator or a node reference. */
export type Target = string | NodeRef;

export type ReadId = number;

export type Session = OntologyEditSessionResponse | null;

/**
 * A read in flight. `stale` once the vault index advanced after it began, so a
 * failure retries. `target` is what it asked for, so a read React restarted
 * asks for exactly that again.
 */
export type Read = { readonly id: ReadId; readonly stale: boolean; readonly target: Target };

/**
 * What a pane shows. A spinner always has its read; a deleted node has no
 * read and no content, but keeps the ref it last showed so Retry reads it and
 * the URL still finds the pane. `reread` is a quiet read an edit session
 * started, which replaces the content without a spinner. A failure is `stale`
 * once the vault index advanced after its read began, so the next render
 * retries it.
 */
export type View =
  | {
      readonly status: "loading";
      readonly read: Read;
      // The content of the node already shown, kept while it refreshes.
      readonly workspace: NodeWorkspace | null;
      // The read before it failed, so its node may be gone.
      readonly afterFailure?: boolean;
    }
  | { readonly status: "shown"; readonly workspace: NodeWorkspace; readonly reread: Read | null }
  | {
      readonly status: "failed";
      readonly error: string;
      readonly workspace: NodeWorkspace | null;
      readonly reread: Read | null;
      readonly stale: boolean;
    }
  | { readonly status: "deleted"; readonly shown: NodeRef };

/**
 * `target` is what the pane's last direct read asked for: opening it, Retry,
 * a node event or a file change. Its spelling is the pane's `requestedRef`,
 * which the URL finds it by; an edit-session reread keeps it.
 */
export type Pane = { readonly id: string; readonly target: Target; readonly view: View };

export type State = {
  readonly panes: readonly Pane[]; // bottom first; the root is the note
  // The target the root was opened with; opening it again does nothing.
  readonly opened: string | null;
  // The key of the URL the stack last followed; it follows only a different one.
  readonly followed: string | null;
  readonly session: Session;
  readonly fingerprint: string;
  readonly nextPane: number;
  readonly nextRead: number;
};

export type Event =
  | { readonly type: "opened"; readonly target: Target }
  | { readonly type: "closed"; readonly from: number }
  | { readonly type: "retryPressed"; readonly pane: string }
  // The target the browser URL names now; null names the bare note. `shown`
  // is the stack React committed when it looked, which the runner may be past.
  | { readonly type: "urlChanged"; readonly want: Target | null; readonly shown: readonly Pane[] }
  | { readonly type: "readSucceeded"; readonly read: ReadId; readonly workspace: NodeWorkspace }
  | { readonly type: "readFailed"; readonly read: ReadId; readonly error: string }
  | { readonly type: "nodeChanged"; readonly ref: NodeRef; readonly canonicalRef?: NodeRef }
  | { readonly type: "nodeDeleted"; readonly ref: NodeRef }
  | { readonly type: "noteFilesChanged"; readonly paths: readonly string[] }
  // The index published another schema, which can change any note's type and fields.
  | { readonly type: "schemaPublished" }
  | { readonly type: "indexAdvanced" }
  // React committed a render of `shown`. 128679924 retried the outdated
  // failures it showed in an effect then, after the edit session's, whose
  // reread stands in for the retry.
  | { readonly type: "rendered"; readonly shown: readonly Pane[] }
  // The runner aborted every read while React tore its effects down.
  | { readonly type: "resumed" }
  | {
      readonly type: "sessionChanged";
      readonly fingerprint: string;
      readonly session: Session;
      // What the last save returned; touched panes take these once the session clears.
      readonly savedWorkspaces: readonly NodeWorkspace[];
    };

export type Command =
  | {
      readonly type: "read";
      readonly read: ReadId;
      readonly target: Target;
      readonly session: Session;
    }
  | { readonly type: "cancel"; readonly read: ReadId };

export const initialState: State = {
  panes: [],
  opened: null,
  followed: null,
  session: null,
  fingerprint: "",
  nextPane: 1,
  nextRead: 1,
};

export function workspaceOf(view: View): NodeWorkspace | null {
  return view.status === "deleted" ? null : view.workspace;
}

// The node the pane last showed, kept through a delete.
function shownRef(pane: Pane): NodeRef | undefined {
  return pane.view.status === "deleted" ? pane.view.shown : workspaceOf(pane.view)?.node.ref;
}

// What a pane re-reads: the node it last showed, else its requestedRef.
function ownTarget(pane: Pane): Target {
  return shownRef(pane) ?? publicWorkspaceRef(pane.target);
}

/**
 * The pane the URL names: the first whose requestedRef or shown node is
 * spelled as the URL, or whose shown node a node-ref URL names; else the first
 * whose `path#anchor` is the URL.
 */
function namedPane(panes: readonly Pane[], want: Target): number {
  const named = panes.findIndex((pane) => {
    const shown = shownRef(pane);

    if (!isString(want)) return nodeRefMatches(want, shown);

    return (
      publicWorkspaceRef(pane.target) === want || (!!shown && publicWorkspaceRef(shown) === want)
    );
  });

  if (named >= 0 || !isString(want)) return named;

  return panes.findIndex((pane) => {
    const { path, anchor, requestedRef } = paneState(pane);

    return (path ? joinNoteTarget({ path, fragment: anchor }) : requestedRef) === want;
  });
}

// Whether reading `target` refreshes the node shown, so the pane keeps it meanwhile.
function refreshes(target: Target, shown: NodeRef): boolean {
  if (!isString(target)) return canonicalNodeRefKey(target) === canonicalNodeRefKey(shown);

  const { path, anchor } = targetLocation(target);

  if (path !== shown.notePath) return false;

  if (anchor) return anchor === shown.fragment;

  return (
    !shown.fragment &&
    !shown.nodeId &&
    !shown.structuralFingerprint &&
    shown.kind !== "SECTION" &&
    shown.kind !== "EMBEDDED"
  );
}

export function liveRead(view: View): Read | null {
  if (view.status === "loading") return view.read;

  return view.status === "deleted" ? null : view.reread;
}

/** The last read of the node failed, and none has succeeded since. */
export function isUnconfirmed(view: View): boolean {
  return view.status === "failed" || (view.status === "loading" && Boolean(view.afterFailure));
}

function withRead(view: View, read: Read): View {
  switch (view.status) {
    case "loading":
      return { ...view, read };
    case "shown":
      return { ...view, reread: read };
    case "failed":
      return { ...view, reread: read, stale: false };
    case "deleted":
      return view;
  }
}

function targetKey(target: Target | null): string {
  if (target === null) return "";

  return isString(target) ? `target:${target}` : `ref:${canonicalNodeRefKey(target)}`;
}

function committedWorkspaces(workspaces: readonly NodeWorkspace[]) {
  const byKey = new Map<string, NodeWorkspace>();
  const noteByPath = new Map<string, NodeWorkspace>();

  for (const workspace of workspaces) {
    const ref = workspace.node?.ref;

    if (!ref) continue;
    byKey.set(canonicalNodeRefKey(ref), workspace);

    if (ref.kind === "NOTE" && workspace.node.notePath) {
      noteByPath.set(workspace.node.notePath, workspace);
    }
  }

  return (pane: Pane): NodeWorkspace | undefined => {
    const ref = workspaceOf(pane.view)?.node?.ref;

    if (!ref) return undefined;

    const exact = byKey.get(canonicalNodeRefKey(ref));

    if (exact || ref.kind !== "NOTE") return exact;

    return noteByPath.get(ref.notePath || paneState(pane).path || "");
  };
}

export function step(state: State, event: Event): readonly [State, readonly Command[]] {
  const commands: Command[] = [];
  let { panes, opened, followed, session, fingerprint, nextPane, nextRead } = state;

  const cancel = (pane: Pane) => {
    const read = liveRead(pane.view);

    if (read) commands.push({ type: "cancel", read: read.id });
  };

  const startRead = (target: Target, readSession: Session = session): Read => {
    const read = { id: nextRead, stale: false, target };
    nextRead += 1;
    commands.push({ type: "read", read: read.id, target, session: readSession });

    return read;
  };

  // A target that names no note fails without a read.
  const reading = (target: Target, workspace: NodeWorkspace | null): View =>
    targetLocation(target).path
      ? { status: "loading", read: startRead(target), workspace }
      : {
          status: "failed",
          error: "Failed to load note",
          workspace: null,
          reread: null,
          stale: false,
        };

  const open = (target: Target): Pane => {
    const id = `pane-${nextPane}`;
    nextPane += 1;

    return { id, target, view: reading(target, null) };
  };

  // A direct read: the pane asks for `target` from now on. A read of the node
  // on screen keeps its content; any other starts empty.
  const load = (pane: Pane, target: Target = ownTarget(pane)): Pane => {
    const shown = workspaceOf(pane.view);
    const view = reading(target, shown && refreshes(target, shown.node.ref) ? shown : null);
    cancel(pane);

    return {
      ...pane,
      target,
      view:
        view.status === "loading" && isUnconfirmed(pane.view)
          ? { ...view, afterFailure: true }
          : view,
    };
  };

  const show = (pane: Pane, workspace: NodeWorkspace): Pane => ({
    ...pane,
    view: { status: "shown", workspace, reread: null },
  });

  const drop = (from: number) => {
    if (from >= panes.length) return;
    panes.slice(from).forEach(cancel);
    panes = panes.slice(0, from);
  };

  const update = (change: (pane: Pane) => Pane) => {
    const next = panes.map(change);

    if (next.some((pane, index) => pane !== panes[index])) panes = next;
  };

  switch (event.type) {
    case "opened":
      // Reactivating a tab must not reopen it.
      if (panes[0] && opened === targetKey(event.target)) break;
      drop(0);
      panes = [open(event.target)];
      opened = targetKey(event.target);
      followed = null;
      break;

    case "closed":
      drop(Math.max(0, event.from));
      break;

    case "retryPressed":
      update((pane) =>
        pane.id === event.pane && (pane.view.status === "failed" || pane.view.status === "deleted")
          ? load(pane)
          : pane,
      );
      break;

    case "urlChanged": {
      // NoteTab names the URL after every render that changes it or the stack,
      // as 128679924 followed it in an effect, so the stack follows only the
      // URL it is told now, and by the stack that render showed: the pane it
      // names there, and the root's content there. It goes back to that pane
      // at once, or pushes a pane above the panes shown once the root has
      // content to drill from; an HTML root takes none.
      const { want, shown } = event;
      const key = targetKey(want);
      const root = shown[0];

      if (!root || !panes[0] || key === followed) break;
      const rootWorkspace = workspaceOf(root.view);

      const index =
        want === null || rootWorkspace?.content.format === "html" ? 0 : namedPane(shown, want);

      const at = index < 0 ? -1 : panes.findIndex((pane) => pane.id === shown[index].id);

      if (at >= 0) {
        drop(at + 1);
        followed = key;
      } else if (rootWorkspace && want !== null) {
        drop(shown.length);
        panes = [...panes, open(want)];
        followed = key;
      }

      break;
    }

    case "readSucceeded":
      update((pane) => {
        const read = liveRead(pane.view);

        return read?.id === event.read ? show(pane, event.workspace) : pane;
      });
      break;

    case "readFailed":
      update((pane) => {
        const read = liveRead(pane.view);

        if (read?.id !== event.read) return pane;

        return {
          ...pane,
          view: {
            status: "failed",
            error: event.error,
            workspace: workspaceOf(pane.view),
            reread: null,
            stale: read.stale,
          },
        };
      });
      break;

    case "nodeChanged":
      // A canonical ref says where the node went; the pane reads it there.
      update((pane) =>
        nodeRefMatches(workspaceOf(pane.view)?.node?.ref, event.ref)
          ? load(pane, event.canonicalRef ?? event.ref)
          : pane,
      );
      break;

    case "nodeDeleted":
      // Reading now can return the index's stale copy of the file, so the pane
      // stops following the node until you retry.
      update((pane) => {
        const node = workspaceOf(pane.view)?.node?.ref;

        if (!node || !nodeRefMatches(node, event.ref)) return pane;
        cancel(pane);

        return { ...pane, view: { status: "deleted", shown: node } };
      });
      break;

    case "noteFilesChanged": {
      // Raw node watch events can precede catalog publication; a read in that
      // window still needs the committed type and metadata once ready.
      const paths = new Set(event.paths);
      update((pane) => {
        if (pane.view.status === "deleted") return pane;

        const path = workspaceOf(pane.view)?.node?.ref.notePath || paneState(pane).path;

        return path && paths.has(path) ? load(pane) : pane;
      });
      break;
    }

    case "schemaPublished":
      update((pane) => (pane.view.status === "deleted" ? pane : load(pane)));
      break;

    case "indexAdvanced":
      update((pane) => {
        const { view } = pane;
        const read = liveRead(view);

        if (view.status === "failed") {
          return {
            ...pane,
            view: { ...view, stale: true, reread: read && { ...read, stale: true } },
          };
        }

        return read ? { ...pane, view: withRead(view, { ...read, stale: true }) } : pane;
      });
      break;

    case "rendered": {
      const outdated = (pane: Pane | undefined) =>
        pane?.view.status === "failed" && pane.view.stale;

      const due = new Set(event.shown.filter(outdated).map((pane) => pane.id));
      update((pane) => (due.has(pane.id) && outdated(pane) ? load(pane) : pane));
      break;
    }

    case "resumed":
      update((pane) => {
        const read = liveRead(pane.view);

        if (!read) return pane;
        cancel(pane);

        return { ...pane, view: withRead(pane.view, startRead(read.target)) };
      });
      break;

    case "sessionChanged": {
      // Panes are staged reads (see src/staging): when the server acknowledges a
      // different session state, every pane either session touches reloads, and
      // takes a workspace the session or save returned instead of re-reading.
      const previous = session;
      session = event.session;

      if (event.fingerprint === fingerprint) break;
      fingerprint = event.fingerprint;

      const committed = committedWorkspaces(
        session ? (session.workspaces ?? []) : event.savedWorkspaces,
      );

      update((pane) => {
        if (pane.view.status === "deleted") return pane;

        const target = stagedTarget(pane);

        if (!isTouched(previous, target) && !isTouched(session, target)) return pane;
        cancel(pane);
        const workspace = committed(pane);

        if (workspace) return show(pane, workspace);

        return { ...pane, view: withRead(pane.view, startRead(ownTarget(pane), session)) };
      });
      break;
    }
  }

  const unchanged =
    panes === state.panes &&
    opened === state.opened &&
    followed === state.followed &&
    session === state.session &&
    fingerprint === state.fingerprint &&
    nextPane === state.nextPane &&
    nextRead === state.nextRead;

  return [
    unchanged ? state : { panes, opened, followed, session, fingerprint, nextPane, nextRead },
    commands,
  ];
}

/** A pane as its readers see it. */
export type PaneState = {
  id: string;
  /** The spelling of the pane's last direct read; the URL names the pane by it. */
  requestedRef: string;
  path: string | null;
  anchor: string | null;
  resolvedRef?: NodeRef;
  rendered: RenderedFile | null;
  workspace: NodeWorkspace | null;
  loading: boolean;
  error: string | null;
};

function targetLocation(target: Target): Pick<PaneState, "path" | "anchor"> {
  if (!isString(target)) return { path: target.notePath || null, anchor: target.fragment || null };

  const { path, query, fragment } = splitNoteTarget(target);
  // Pane identity retains even an empty authored query until the server resolves it.
  const emptyQuery = query === null && target[path.length] === "?" ? "?" : "";

  return {
    path: target ? joinNoteTarget({ path, query }) + emptyQuery : null,
    anchor: fragment,
  };
}

export function paneState(pane: Pane): PaneState {
  const { view } = pane;
  const workspace = workspaceOf(view);
  const shown = shownRef(pane);
  const asked = targetLocation(pane.target);

  const path =
    workspace?.node?.notePath || workspace?.content?.path || shown?.notePath || asked.path;

  return {
    id: pane.id,
    requestedRef: publicWorkspaceRef(pane.target),
    path,
    anchor: shown?.fragment || asked.anchor,
    resolvedRef: workspace?.node?.ref,
    rendered: workspace?.content?.rendered || null,
    workspace,
    loading: view.status === "loading",
    error:
      view.status === "failed"
        ? view.error
        : view.status === "deleted"
          ? `${path || "This note"} was deleted or moved on disk.`
          : null,
  };
}

function stagedTarget(pane: Pane): StagedTarget {
  const { requestedRef, path, resolvedRef } = paneState(pane);

  return { ref: resolvedRef, paths: [requestedRef, editPathForRef(resolvedRef, path || ""), path] };
}
