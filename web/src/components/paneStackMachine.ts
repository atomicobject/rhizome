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
 * A read in flight and the target it asks for. `stale` once the vault index
 * advanced after it began, so a failure retries.
 */
export type Read = { readonly id: ReadId; readonly stale: boolean; readonly target: Target };

/**
 * What a pane shows. A spinner always has its read; a deleted node has no
 * read and no content. `reread` is a quiet read an edit session started,
 * which replaces the content without a spinner.
 */
export type View =
  | {
      readonly status: "loading";
      readonly read: Read;
      // The content of the node already shown, kept while it refreshes.
      readonly workspace: NodeWorkspace | null;
    }
  | { readonly status: "shown"; readonly workspace: NodeWorkspace; readonly reread: Read | null }
  | {
      readonly status: "failed";
      readonly error: string;
      readonly workspace: NodeWorkspace | null;
      readonly reread: Read | null;
    }
  | { readonly status: "deleted" };

/**
 * A pane has two identities. `target` is what it was asked for, spelled as it
 * was asked, and never changes: a reactivated tab matches it. `node` is what
 * it reads: the node it last showed, wherever a move took it, or the target
 * until it shows one. Refreshes, Retry and resumed reads ask for `node`, so a
 * renumbered or moved node keeps its identity. `moved` once the node left the
 * place its target resolved to: the target may name another node from then
 * on, so the URL finds the pane only by its node. A read of the target itself
 * says what the target names now, so an edit that respells the node, such as
 * giving it a block id, leaves it found by its target.
 */
export type Pane = {
  readonly id: string;
  readonly target: Target;
  readonly node: Target;
  readonly moved: boolean;
  readonly view: View;
};

/** The target the browser URL names; null names the bare note. */
export type Url = {
  readonly want: Target | null;
  readonly key: string;
  readonly followed: boolean;
};

export type State = {
  readonly panes: readonly Pane[]; // bottom first; the root is the note
  readonly url: Url | null;
  readonly session: Session;
  readonly fingerprint: string;
  readonly nextPane: number;
  readonly nextRead: number;
};

export type Event =
  | { readonly type: "opened"; readonly target: Target }
  | { readonly type: "closed"; readonly from: number }
  | { readonly type: "retryPressed"; readonly pane: string }
  | { readonly type: "urlChanged"; readonly want: Target | null }
  | { readonly type: "readSucceeded"; readonly read: ReadId; readonly workspace: NodeWorkspace }
  | { readonly type: "readFailed"; readonly read: ReadId; readonly error: string }
  | { readonly type: "nodeChanged"; readonly ref: NodeRef; readonly canonicalRef?: NodeRef }
  | { readonly type: "nodeDeleted"; readonly ref: NodeRef }
  | { readonly type: "noteFilesChanged"; readonly paths: readonly string[] }
  | { readonly type: "indexAdvanced" }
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
  url: null,
  session: null,
  fingerprint: "",
  nextPane: 1,
  nextRead: 1,
};

/**
 * Whether two targets name the same node. This is the one matcher: the URL,
 * refreshes and reactivation all decide "is this the pane's node" with it.
 */
export function sameNode(left: Target, right: Target): boolean {
  if (isString(left)) return isString(right) ? left === right : locatorNames(left, right);

  return isString(right) ? locatorNames(right, left) : nodeRefMatches(left, right);
}

// A locator names a node by its public ref, or by `path#fragment` when it has one.
function locatorNames(locator: string, ref: NodeRef): boolean {
  return (
    publicWorkspaceRef(ref) === locator ||
    (Boolean(ref.fragment) &&
      joinNoteTarget({ path: ref.notePath, fragment: ref.fragment }) === locator)
  );
}

export function workspaceOf(view: View): NodeWorkspace | null {
  return view.status === "deleted" ? null : view.workspace;
}

export function liveRead(view: View): Read | null {
  if (view.status === "loading") return view.read;

  return view.status === "deleted" ? null : view.reread;
}

/**
 * The pane the URL names: one that reads that node, else one asked for it
 * whose node has not moved since. A target match never takes a node another
 * pane reads, and a moved pane's target may name another node now.
 */
function servingPane(panes: readonly Pane[], want: Target): number {
  const reading = panes.findIndex((pane) => sameNode(want, pane.node));

  return reading >= 0
    ? reading
    : panes.findIndex((pane) => !pane.moved && sameNode(want, pane.target));
}

// The pane reads `node` from now on. An answer to the target's own spelling
// is what the target names now. Any other answer, or a move event, that names
// another node means the node moved away from its target.
function relocate(pane: Pane, node: NodeRef, asked?: Target): Pane {
  const answersTarget =
    asked !== undefined && publicWorkspaceRef(asked) === publicWorkspaceRef(pane.target);

  return { ...pane, node, moved: !answersTarget && (pane.moved || !sameNode(node, pane.node)) };
}

function withRead(view: View, read: Read): View {
  switch (view.status) {
    case "loading":
      return { ...view, read };
    case "shown":
    case "failed":
      return { ...view, reread: read };
    case "deleted":
      return view;
  }
}

function urlKey(want: Target | null): string {
  if (want === null) return "";

  return isString(want) ? `target:${want}` : `ref:${canonicalNodeRefKey(want)}`;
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
  let { panes, url, session, fingerprint, nextPane, nextRead } = state;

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
      : { status: "failed", error: "Failed to load note", workspace: null, reread: null };

  const open = (target: Target): Pane => {
    const id = `pane-${nextPane}`;
    nextPane += 1;

    return { id, target, node: target, moved: false, view: reading(target, null) };
  };

  // Reads `read`, by default the pane's node, into the pane. A read of the node
  // on screen keeps its content; any other starts empty.
  const load = (pane: Pane, read: Target = pane.node): Pane => {
    const shown = workspaceOf(pane.view);
    cancel(pane);

    return {
      ...pane,
      view: reading(read, shown && sameNode(read, shown.node.ref) ? shown : null),
    };
  };

  const show = (pane: Pane, workspace: NodeWorkspace, asked?: Target): Pane => ({
    ...relocate(pane, workspace.node.ref, asked),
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
      if (panes[0] && sameNode(event.target, panes[0].target)) break;
      drop(0);
      panes = [open(event.target)];

      if (url) url = { ...url, followed: false };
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
      const key = urlKey(event.want);

      if (url?.key !== key) url = { want: event.want, key, followed: false };
      break;
    }

    case "readSucceeded":
      update((pane) => {
        const read = liveRead(pane.view);

        return read?.id === event.read ? show(pane, event.workspace, read.target) : pane;
      });
      break;

    case "readFailed":
      update((pane) => {
        const read = liveRead(pane.view);

        if (read?.id !== event.read) return pane;

        const failed: Pane = {
          ...pane,
          view: {
            status: "failed",
            error: event.error,
            workspace: workspaceOf(pane.view),
            reread: null,
          },
        };

        return read.stale ? load(failed) : failed;
      });
      break;

    case "nodeChanged":
      // A canonical ref says where the node went; the pane reads it there from now on.
      update((pane) =>
        nodeRefMatches(workspaceOf(pane.view)?.node?.ref, event.ref)
          ? load(
              event.canonicalRef ? relocate(pane, event.canonicalRef) : pane,
              event.canonicalRef ?? event.ref,
            )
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

        return { ...pane, view: { status: "deleted" } };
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

    case "indexAdvanced":
      update((pane) => {
        if (pane.view.status === "failed") return load(pane);

        const read = liveRead(pane.view);

        return read ? { ...pane, view: withRead(pane.view, { ...read, stale: true }) } : pane;
      });
      break;

    case "resumed":
      update((pane) => {
        if (!liveRead(pane.view)) return pane;
        cancel(pane);

        return { ...pane, view: withRead(pane.view, startRead(pane.node)) };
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

        return { ...pane, view: withRead(pane.view, startRead(pane.node, session)) };
      });
      break;
    }
  }

  // The stack follows the URL back to a pane it has at once. A new pane waits
  // for the root's content to drill from, and an HTML root takes none.
  const root = panes[0];
  const rootWorkspace = root && workspaceOf(root.view);

  if (url && !url.followed && root) {
    const { want } = url;

    const index =
      want === null || rootWorkspace?.content.format === "html" ? 0 : servingPane(panes, want);

    if (index >= 0) {
      drop(index + 1);
      url = { ...url, followed: true };
    } else if (rootWorkspace && want !== null) {
      panes = [...panes, open(want)];
      url = { ...url, followed: true };
    }
  }

  const unchanged =
    panes === state.panes &&
    url === state.url &&
    session === state.session &&
    fingerprint === state.fingerprint &&
    nextPane === state.nextPane &&
    nextRead === state.nextRead;

  return [unchanged ? state : { panes, url, session, fingerprint, nextPane, nextRead }, commands];
}

/** A pane as its readers see it. */
export type PaneState = {
  id: string;
  /** What the URL names the pane by: its target, or its node once that moved. */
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
  const node = targetLocation(pane.node);
  const asked = targetLocation(pane.target);
  const path = workspace?.node?.notePath || workspace?.content?.path || node.path || asked.path;

  return {
    id: pane.id,
    requestedRef: publicWorkspaceRef(pane.moved ? pane.node : pane.target),
    path,
    anchor: node.anchor || asked.anchor,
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

// An edit session touches a pane through the node it reads, not the URL's spelling.
function stagedTarget(pane: Pane): StagedTarget {
  const { path, resolvedRef } = paneState(pane);

  return {
    ref: resolvedRef,
    paths: [publicWorkspaceRef(pane.node), editPathForRef(resolvedRef, path || ""), path],
  };
}
