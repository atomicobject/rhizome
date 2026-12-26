// @vitest-environment node

import { describe, expect, it } from "vitest";

import { publicWorkspaceRef } from "../api/client";
import { nodeWorkspaceFromPublicGraphQL } from "../api/nodeWorkspaceAdapter";
import { isString } from "../api/parse";
import type { NodeRef, NodeWorkspace, OntologyEditSessionResponse } from "../api/types";
import {
  initialState,
  liveRead,
  paneState,
  step,
  workspaceOf,
  type Event,
  type Pane,
  type ReadId,
  type Session,
  type State,
  type Target,
} from "./paneStackMachine";

// Walks every state the pane stack reaches in one note tab on note N with
// sections S and T, as PaneStack.tla does, and checks the model's rules on each
// step. Reads settle in any order. No DOM, no network. The tab opens N by its
// own path or by a spelling the server answers with that path, and a node it
// shows can move to another file while the tab keeps its path. When S moves,
// another section takes its old locator, so a URL naming that locator names
// the new section, not S. An edit can instead give T a block id: T then reads
// as #^t while #t still names it, so T is respelled, not moved.
//
// Panes follow 128679924's rule: a pane's requestedRef is the spelling of its
// last direct read, and the URL names the first pane whose requestedRef or
// shown ref it spells, else the first whose path#anchor it is. The TLA+ fixes
// add that a deleted pane keeps that identity and the ref it last showed, and
// that going back to a pane on the stack does not wait for the root.
//
// NoteTab tells the machine the URL after every render, as PaneStack.tla's
// SyncToUrl reads `url`, so the walk tells it any URL at any step, the one it
// told last included. A link and a read can settle in one React batch, so the
// machine follows only on being told, never on another event. The URL and the
// index retry decide by the stack React committed, which a read can outrun
// before React runs that render's effects, so the walk also tells them the
// stack it last told them about.

const NOTE = "notes/a.md";

// Where a node moves to; the server answers what is asked for at either path.
const MOVED = "notes/b.md";

const TAB_PATHS = [NOTE, "notes/A.md"];

type Node = "N" | "S" | "T";

const NODES: readonly Node[] = ["N", "S", "T"];

/** How a tab opened as `tab` names `node`. */
function locator(tab: string, node: Node): string {
  return node === "N" ? tab : `${tab}#${node.toLowerCase()}`;
}

type Path = typeof NOTE | typeof MOVED;

function workspaceFor(
  node: Node,
  path: Path,
  title = locator(path, node),
  fragment = node === "N" ? null : node.toLowerCase(),
): NodeWorkspace {
  const ref = fragment ? `${path}#${fragment}` : path;
  const kind = fragment ? "SECTION" : "NOTE";

  return nodeWorkspaceFromPublicGraphQL(
    {
      node: {
        ref: { ref, kind, notePath: path, path, fragment, nodeId: null },
        nodeId: title,
        nodeKind: kind,
        path,
        title,
        content: "",
        locator: { sourceLocator: ref, status: "linkable", exists: true, requiresFix: false },
      },
    },
    ref,
  );
}

const workspacesAt = (path: Path): Record<Node, NodeWorkspace> => ({
  N: workspaceFor("N", path),
  S: workspaceFor("S", path),
  T: workspaceFor("T", path),
});

const WORKSPACES: Record<Path, Record<Node, NodeWorkspace>> = {
  [NOTE]: workspacesAt(NOTE),
  [MOVED]: workspacesAt(MOVED),
};

// The section at S's old locator once S moved away: the same ref, another node.
// Refs carry no node id, so only the panes' own record tells the two apart.
const REUSED = workspaceFor("S", NOTE, "another section");

// T once an edit gave it the block id ^t: the same node, read as #^t.
const BLOCK_T = workspaceFor("T", NOTE, `${NOTE}#^t`, "^t");

/** The ref a node event carries, built apart from the workspace the pane holds. */
function eventRef({ notePath, fragment }: NodeRef): NodeRef {
  return fragment ? { notePath, fragment, kind: "SECTION" } : { notePath, kind: "NOTE" };
}

/** The path the server answers a target with: the note's own spelling of it. */
function pathOf(target: Target): Path {
  return (isString(target) ? target.split("#")[0] : target.notePath) === MOVED ? MOVED : NOTE;
}

/** The checker's own reading of which node a target names, apart from the machine's matcher. */
function nodeNamed(target: Target): Node {
  const [path, fragment] = isString(target)
    ? target.split("#")
    : [target.notePath, target.fragment];

  if (!TAB_PATHS.includes(path) && path !== MOVED) {
    throw new Error(`target outside the note: ${JSON.stringify(target)}`);
  }

  if (!fragment) return "N";

  if (fragment === "^t") return "T";

  const node = NODES.find((candidate) => candidate.toLowerCase() === fragment);

  if (!node) throw new Error(`unknown target ${JSON.stringify(target)}`);

  return node;
}

/** Where a target points: its file and the node's place in it. */
function place(target: Target): string {
  return `${pathOf(target)}#${nodeNamed(target)}`;
}

function editSession(sessionId: string, touchedPaths: string[], workspaces: NodeWorkspace[]) {
  return {
    sessionId,
    status: "dirty",
    revision: 1,
    hasUncommittedChanges: true,
    createdAt: "2026-12-06T00:00:00Z",
    updatedAt: "2026-12-06T00:00:01Z",
    touchedPaths,
    workspaces,
  } satisfies OntologyEditSessionResponse;
}

// Staging the note touches every pane in it: the root takes the workspace the
// session returned and the sections re-read quietly. A save then returns S, so
// S takes that and the others re-read.
const SESSIONS = {
  committed: { session: null, saved: [WORKSPACES[NOTE].S] },
  staged: { session: editSession("staged", [NOTE], [WORKSPACES[NOTE].N]), saved: [] },
} satisfies Record<string, { session: Session; saved: NodeWorkspace[] }>;

// A URL can spell a node no pane on the stack spells (after a refresh read the
// node by a new spelling, or after it moved), so the stack can hold two panes
// for one node and grows with each such round trip. The walk checks stacks of
// four panes but expands only stacks of three or fewer.
const MAX_PANES = 3;

const noOutdatedReads: ReadonlySet<string> = new Set();

type PendingRead = { readonly target: Target; readonly answer: NodeWorkspace };

type World = {
  // The path the tab opened with.
  readonly tab: string;
  readonly state: State;
  // The URL the machine last followed, apart from its own record; undefined
  // before it follows one.
  readonly followed: Target | null | undefined;
  // What each live read asked for and the workspace it answers with. The
  // runner aborts a cancelled read and never reports it, so it leaves this
  // map at once.
  readonly reads: ReadonlyMap<ReadId, PendingRead>;
  readonly session: string;
  // The last read cancelled on the way here, which must stay ignored.
  readonly cancelled: ReadId | null;
  // By pane id, the ref of the last content the pane showed, moved wherever a
  // node event said it went. The checker keeps it apart from the machine.
  readonly shown: ReadonlyMap<string, NodeRef>;
  // The node that moved to MOVED, if one has.
  readonly moved: Node | null;
  // T has the block id ^t.
  readonly respelled: boolean;
  // By pane id, the spelling of its last direct read: anything but an edit
  // session's reread or a read React restarted.
  readonly asked: ReadonlyMap<string, string>;
  // By pane id, the ref a deleted pane showed when it was deleted.
  readonly kept: ReadonlyMap<string, NodeRef>;
  // Panes reading or failed whose last read began before the vault index last
  // advanced, as 128679924 compared index revisions.
  readonly behind: ReadonlySet<string>;
  // The stack React last committed: the last one the walk told the machine
  // it showed. Not in the key; the walk explores its lag from one parent.
  readonly rendered: readonly Pane[];
};

// The server gives T a block id. Not a machine event: only later reads see it.
type Step = Event | { readonly type: "blockIdGiven" };

/**
 * What the server answers for `target`. Once S moved away, another section
 * holds its old locator; once T has a block id, any spelling of T reads it.
 */
function answer(world: World, target: Target): NodeWorkspace {
  const path = pathOf(target);
  const node = nodeNamed(target);

  if (path === NOTE && world.moved === "S" && node === "S") return REUSED;

  if (path === NOTE && world.respelled && node === "T") return BLOCK_T;

  return WORKSPACES[path][node];
}

/** Where a pane's node is now, as the checker followed it: what it last showed, or its target. */
function current(shown: ReadonlyMap<string, NodeRef>, pane: Pane): string {
  return place(shown.get(pane.id) ?? pane.target);
}

/** The ref a pane shows, or showed before a delete: base's resolvedRef, kept through a delete. */
function shownOf(world: Pick<World, "kept">, pane: Pane): NodeRef | undefined {
  return workspaceOf(pane.view)?.node.ref ?? world.kept.get(pane.id);
}

/**
 * The pane the URL names under 128679924's rule, restated from NoteTab and
 * focusOrPushNodeFromIndex: the first whose requestedRef or shown ref is
 * spelled as the URL, else the first whose path#anchor is the URL.
 */
function namedPane(world: Pick<World, "kept">, panes: readonly Pane[], want: string): number {
  const named = panes.findIndex((pane) => {
    const shown = shownOf(world, pane);

    return paneState(pane).requestedRef === want || (!!shown && publicWorkspaceRef(shown) === want);
  });

  if (named >= 0) return named;

  return panes.findIndex((pane) => {
    const { path, anchor } = paneState(pane);

    return (anchor ? `${path}#${anchor}` : path) === want;
  });
}

/**
 * Following the URL shows the pane whose node is at the locator it names now,
 * or a new pane that reads it; never one whose target merely used to name it.
 * A URL it cannot follow yet waits for the root's content.
 */
function followsCurrentNode(
  state: State,
  shown: ReadonlyMap<string, NodeRef>,
  tab: string,
  want: Target | null,
): string | null {
  const top = state.panes.at(-1);

  if (!top || !want || place(want) === current(shown, top)) return null;

  return `FollowsCurrentNode: ${spelling(want)} in tab ${tab} shows ${top.id}, now at ${current(shown, top)}`;
}

class RuleBroken extends Error {}

// The detail is a function so a rule that holds builds no message.
function rule(name: string, holds: boolean, detail?: () => string) {
  if (holds) return;
  const text = detail?.();
  throw new RuleBroken(`${name}${text ? `: ${text}` : ""}`);
}

function spelling(target: Target | null): string {
  return JSON.stringify(target);
}

function withEntry<T>(
  entries: ReadonlyMap<string, T>,
  id: string,
  value: T | undefined,
): ReadonlyMap<string, T> {
  if (entries.get(id) === value) return entries;
  const next = new Map(entries);

  if (value === undefined) next.delete(id);
  else next.set(id, value);

  return next;
}

function apply(world: World, event: Step): World {
  if (event.type === "blockIdGiven") return { ...world, respelled: true };

  const [state, commands] = step(world.state, event);
  let { cancelled, asked, kept, shown } = world;
  const reading: string[] = [];

  for (const command of commands) {
    if (command.type !== "read") continue;
    const pane = state.panes.find((candidate) => liveRead(candidate.view)?.id === command.read);

    if (pane) reading.push(pane.id);
  }

  // 128679924 retried an outdated failure in an effect after the render, so
  // an edit session's reread in the same batch began first and stood in for it.
  rule(
    "RetriesAfterRender",
    (event.type !== "indexAdvanced" && event.type !== "readFailed") || reading.length === 0,
    () => `${label(event)} read ${reading.join()}`,
  );

  if (event.type === "rendered") {
    // An outdated failure retries once React shows it outdated.
    const shownOutdated = (pane: Pane) => {
      const view = event.shown.find((candidate) => candidate.id === pane.id)?.view;

      return view?.status === "failed" && view.stale;
    };

    const due = world.state.panes
      .filter(
        (pane) => pane.view.status === "failed" && world.behind.has(pane.id) && shownOutdated(pane),
      )
      .map((pane) => pane.id);

    rule(
      "RetriesOutdatedFailures",
      reading.join() === due.join(),
      () => `read ${reading}, due ${due}`,
    );

    // NoteTab renders again after a retry; that render must not retry again.
    const [again, more] = step(state, event);
    rule("RenderSettles", again === state && more.length === 0, () => "a second render read again");
  }

  let reads: Map<ReadId, PendingRead> | undefined;

  if (event.type === "readSucceeded" || event.type === "readFailed") {
    reads = new Map(world.reads);
    reads.delete(event.read);
  }

  for (const command of commands) {
    reads ??= new Map(world.reads);

    if (command.type === "read") {
      rule(
        "FreshReadIds",
        command.read >= world.state.nextRead,
        () => `read ${command.read} reused`,
      );
      reads.set(command.read, { target: command.target, answer: answer(world, command.target) });
    } else {
      rule("CancelOnlyLiveReads", reads.delete(command.read), () => `cancel ${command.read}`);
      cancelled = command.read;
    }
  }

  // A pane re-reads, for Retry, a refresh or an edit session, the ref it
  // shows or showed before a delete, else its requestedRef. Only a node
  // event's own read asks for the event's ref, and only a new pane for the
  // URL's. A read React restarted asks for exactly what the aborted one did.
  for (const command of commands) {
    if (command.type !== "read") continue;

    const pane = state.panes.find((candidate) => liveRead(candidate.view)?.id === command.read);
    const before = pane && world.state.panes.find((candidate) => candidate.id === pane.id);

    if (!pane) continue;

    if (before && event.type === "resumed") {
      const aborted = liveRead(before.view);
      const asked = aborted && world.reads.get(aborted.id)?.target;

      rule(
        "ResumeRepeatsRead",
        asked !== undefined && spelling(command.target) === spelling(asked),
        () => `${pane.id} read ${spelling(command.target)}, not ${asked && spelling(asked)}`,
      );
    } else if (before && event.type !== "nodeChanged") {
      const shown = shownOf(world, before);
      const want = shown ? spelling(shown) : spelling(paneState(before).requestedRef);

      rule(
        "RereadsShownElseRequested",
        spelling(command.target) === want,
        () => `${pane.id} read ${spelling(command.target)}, not ${want}`,
      );
    }

    // An edit session's reread keeps the requestedRef; so does a read React restarted.
    if (event.type !== "sessionChanged" && event.type !== "resumed") {
      asked = withEntry(asked, pane.id, publicWorkspaceRef(command.target));
    }
  }

  // A node event that names where the node went moves every pane showing it.
  if (event.type === "nodeChanged" && event.canonicalRef) {
    for (const pane of world.state.panes) {
      const ref = workspaceOf(pane.view)?.node.ref;

      if (ref && spelling(eventRef(ref)) === spelling(event.ref)) {
        shown = withEntry(shown, pane.id, event.canonicalRef);
      }
    }
  }

  let behind: Set<string> | undefined;

  for (const pane of state.panes) {
    const before = world.state.panes.find((candidate) => candidate.id === pane.id);

    // File, index and session events leave a deleted pane alone; only Retry reads it.
    if (before?.view.status === "deleted" && pane.view.status !== "deleted") {
      rule(
        "DeletedStaysCleared",
        event.type === "retryPressed",
        () => `${label(event)} woke ${pane.id}`,
      );
    }

    if (pane.view.status !== "deleted") {
      kept = withEntry(kept, pane.id, undefined);
    } else if (before && before.view.status !== "deleted") {
      const ref = workspaceOf(before.view)?.node.ref;

      if (ref) kept = withEntry(kept, pane.id, ref);
    }

    const workspace = workspaceOf(pane.view);

    if (workspace && (!before || workspaceOf(before.view) !== workspace)) {
      shown = withEntry(shown, pane.id, workspace.node.ref);
    }

    // Only a read or failure that predates the index can be retried.
    if (
      (event.type === "indexAdvanced" || world.behind.has(pane.id)) &&
      !reading.includes(pane.id) &&
      (liveRead(pane.view) || pane.view.status === "failed")
    ) {
      (behind ??= new Set()).add(pane.id);
    }

    // The requestedRef is the spelling of the pane's last direct read.
    const want = asked.get(pane.id);

    if (want !== undefined) {
      rule(
        "RequestedRefIsLastDirectRead",
        paneState(pane).requestedRef === want,
        () => `${pane.id} requestedRef ${paneState(pane).requestedRef}, last asked ${want}`,
      );
    }
  }

  if (state.panes !== world.state.panes) {
    for (const { id } of world.state.panes) {
      if (state.panes.some((pane) => pane.id === id)) continue;
      asked = withEntry(asked, id, undefined);
      kept = withEntry(kept, id, undefined);
      shown = withEntry(shown, id, undefined);
    }
  }

  // Coming back to a tab sends its path again; that must not reopen it.
  if (event.type === "opened" && world.state.panes.length > 0) {
    rule("ReactivationKeepsStack", state.panes === world.state.panes, () => "the tab reopened");
  }

  // Opening the tab forgets the URL it followed; otherwise it follows only
  // the URL NoteTab tells it now, never one it was told before a read settled.
  const follows = state.followed !== world.state.followed;
  let { followed } = world;

  if (follows) {
    rule(
      "FollowsToldUrl",
      event.type === "opened" ? state.followed === null : event.type === "urlChanged",
      () => `${label(event)} followed ${state.followed}`,
    );
    followed = event.type === "urlChanged" ? event.want : undefined;
  }

  // Only following a URL pushes or drops panes, besides opening the tab or
  // closing panes; so it follows each URL once.
  if (!follows && event.type !== "opened" && event.type !== "closed") {
    rule(
      "OnlyFollowingMovesStack",
      state.panes.length === world.state.panes.length &&
        state.panes.every((pane, index) => pane.id === world.state.panes[index].id),
      () => `${label(event)} moved the stack`,
    );
  }

  if (event.type === "urlChanged" && state.panes[0]) {
    const { want, shown: rendered } = event;

    if (follows) {
      // A URL followed by a stack the runner has moved past can show a pane
      // whose node moved since; 128679924 followed the rendered stack too.
      if (rendered === world.state.panes) {
        const broken = followsCurrentNode(state, shown, world.tab, want);
        rule("FollowsCurrentNode", broken === null, () => broken ?? "");
      }

      followsBaseRule(world, state, want, rendered);
    } else if (followed === undefined || spelling(followed) !== spelling(want)) {
      // Only a new pane waits for the root's content: a URL that names a pane
      // on the stack goes back to it at once, even under a deleted note.
      const named = want === null ? 0 : namedPane(world, rendered, publicWorkspaceRef(want));
      const kept = named >= 0 && hasPane(world.state.panes, rendered[named]);

      rule("FollowsUrlOnStack", !kept, () => `${want ?? "(bare note)"} in tab ${world.tab} waits`);
      rule(
        "WaitsOnlyForRoot",
        !rendered[0] || !workspaceOf(rendered[0].view),
        () => `${want} not followed`,
      );
    }
  }

  const session = event.type === "sessionChanged" ? event.fingerprint : world.session;

  const moved =
    world.moved ??
    (event.type === "nodeChanged" && event.canonicalRef ? nodeNamed(event.ref) : null);

  // The step's own render: the stack the URL or retry effect saw.
  const rendered =
    event.type === "rendered" || event.type === "urlChanged" ? event.shown : world.rendered;

  return {
    ...world,
    rendered,
    state,
    followed,
    reads: reads ?? world.reads,
    session,
    cancelled,
    shown,
    moved,
    asked,
    kept,
    behind: behind ?? noOutdatedReads,
  };
}

function hasPane(panes: readonly Pane[], pane: Pane | undefined): boolean {
  return !!pane && panes.some((candidate) => candidate.id === pane.id);
}

/**
 * Following a URL lands where 128679924's rule says, by the stack React
 * rendered: the bare note closes to the root, a URL that names a pane goes
 * back to the first it names, and only a URL that names none (or a pane the
 * runner has since closed) pushes a pane, above the panes rendered, which
 * asks for it.
 */
function followsBaseRule(
  world: World,
  state: State,
  want: Target | null,
  rendered: readonly Pane[],
) {
  const top = state.panes.at(-1);

  if (want === null || !top) {
    rule("FollowsBaseRule", state.panes.length === 1, () => "the bare note keeps drilled panes");

    return;
  }

  const spelled = publicWorkspaceRef(want);
  const before = world.state.panes;
  const pushed = !before.some((pane) => pane.id === top.id);
  const named = namedPane(world, rendered, spelled);

  if (pushed) {
    rule(
      "FollowsBaseRule",
      !hasPane(before, rendered[named]) && paneState(top).requestedRef === spelled,
      () => `pushed ${top.id} for ${spelled} with a pane on the stack it names`,
    );
    rule(
      "PushesAboveRendered",
      state.panes
        .slice(0, -1)
        .map((pane) => pane.id)
        .join() ===
        before
          .slice(0, rendered.length)
          .map((pane) => pane.id)
          .join(),
      () =>
        `pushed ${top.id} onto ${before.map((pane) => pane.id).join()}, rendered ${rendered.length}`,
    );
    // A new pane drills from the rendered root's content.
    rule(
      "PushWaitsForRoot",
      !!workspaceOf(rendered[0].view),
      () => `pushed ${top.id} under an empty root`,
    );

    return;
  }

  rule(
    "FollowsBaseRule",
    rendered[named]?.id === top.id,
    () => `${spelled} names pane ${rendered[named]?.id}, the top is ${top.id}`,
  );
}

// One edit happens per walk, in the tab opened by the note's own path: the
// note or section S moves, or T gets a block id. T moves the way S does and a
// respelled tab matches the way the note's own path does, so leaving them out
// keeps the walk small.
function editable(world: World): boolean {
  return world.moved === null && !world.respelled && world.tab === NOTE;
}

function enabled(world: World): Step[] {
  const { panes } = world.state;

  const events: Step[] = [
    { type: "opened", target: world.tab },
    { type: "indexAdvanced" },
    { type: "noteFilesChanged", paths: [NOTE] },
    { type: "rendered", shown: panes },
  ];

  // A read outran the render whose effects run now.
  if (world.rendered !== panes) events.push({ type: "rendered", shown: world.rendered });

  // React tore the runner's effects down and set them up again.
  if (world.reads.size > 0) events.push({ type: "resumed" });

  const wants = [null, locator(world.tab, "S"), locator(world.tab, "T")];

  // The address follows T to its block id while a pane shows it there. A link
  // to #^t could also push a pane while a stale copy of T is on the stack,
  // which no reader of the URL alone can tell apart.
  if (panes.some((pane) => workspaceOf(pane.view) === BLOCK_T)) wants.push(`${world.tab}#^t`);

  for (const want of wants) {
    events.push({ type: "urlChanged", want, shown: panes });

    if (world.rendered !== panes) events.push({ type: "urlChanged", want, shown: world.rendered });
  }

  for (const [read, { answer: workspace }] of world.reads) {
    events.push(
      { type: "readSucceeded", read, workspace },
      { type: "readFailed", read, error: "read failed" },
    );
  }

  const shown = new Map(
    panes.flatMap((pane) => {
      const ref = workspaceOf(pane.view)?.node.ref;

      return ref ? [[spelling(ref), eventRef(ref)] as const] : [];
    }),
  );

  for (const ref of shown.values()) {
    events.push({ type: "nodeChanged", ref }, { type: "nodeDeleted", ref });

    // The node moves to another file.
    if (editable(world) && ref.fragment !== "t") {
      events.push({ type: "nodeChanged", ref, canonicalRef: { ...ref, notePath: MOVED } });
    }
  }

  if (editable(world)) events.push({ type: "blockIdGiven" });

  for (const [name, { session, saved }] of Object.entries(SESSIONS)) {
    if (name !== world.session) {
      events.push({ type: "sessionChanged", fingerprint: name, session, savedWorkspaces: saved });
    }
  }

  // Retry shows on the top pane when it has an error and nothing to read.
  const top = panes.at(-1);
  const view = top && paneState(top);

  if (top && view?.error && !view.loading && !view.workspace) {
    events.push({ type: "retryPressed", pane: top.id });
  }

  return events;
}

/** Every rule the world breaks, as "Rule: detail". */
function brokenRules(world: World): string[] {
  const { state, reads, cancelled, shown, followed } = world;
  const { panes } = state;
  const broken: string[] = [];

  const check = (name: string, holds: boolean, detail = "") => {
    if (!holds) broken.push(`${name}${detail ? `: ${detail}` : ""}`);
  };

  check("RootIsTheNote", panes.length >= 1 && nodeNamed(panes[0].target) === "N");

  const owned = new Set<ReadId>();

  for (const pane of panes) {
    const view = paneState(pane);
    const workspace = workspaceOf(pane.view);
    const read = liveRead(pane.view);
    const where = `${pane.id} (${pane.view.status} ${JSON.stringify(pane.target)})`;

    // A pane shows content only for the node it asks for.
    if (workspace) {
      check("ShowsOwnTarget", nodeNamed(workspace.node.ref) === nodeNamed(pane.target), where);
    }

    // Its breadcrumb (NoteTab: resolvedRef, else requestedRef) opens where its
    // node is now, even while a move's read there is pending or failed.
    check(
      "CrumbOpensNode",
      place(view.resolvedRef ?? view.requestedRef) === current(shown, pane),
      `${where} opens ${spelling(view.resolvedRef ?? view.requestedRef)}`,
    );

    if (pane.view.status === "deleted") {
      check(
        "DeletedStaysCleared",
        !view.workspace && !view.loading && Boolean(view.error) && !read,
        where,
      );
    }

    if (view.loading) check("SpinnerHasOwner", read !== null && reads.has(read.id), where);

    check("SpinnerXorError", !(view.loading && view.error), where);

    if (read) {
      check("NoOrphanReads", reads.has(read.id) && !owned.has(read.id), `${where} read ${read.id}`);
      owned.add(read.id);
    }
  }

  // Every read the runner holds belongs to a pane on the stack.
  for (const read of reads.keys()) check("NoOrphanReads", owned.has(read), `read ${read}`);

  // A read no pane owns, cancelled or never started, changes nothing when it settles.
  for (const read of [cancelled ?? 0, 0]) {
    for (const settled of [
      { type: "readSucceeded", read, workspace: WORKSPACES[NOTE].S },
      { type: "readFailed", read, error: "late" },
    ] satisfies Event[]) {
      const [next, commands] = step(state, settled);
      check("NoOrphanReads", next === state && commands.length === 0, `late ${label(settled)}`);
    }
  }

  // Once it follows a URL, the top pane asks for the node that URL names.
  if (followed !== undefined && panes[0]) {
    const top = panes[panes.length - 1];
    const want = followed === null ? "N" : nodeNamed(followed);

    check(
      "TopMatchesUrl",
      followed === null ? panes.length === 1 : nodeNamed(top.target) === want,
      `URL names ${want}, top is ${JSON.stringify(top.target)}`,
    );
  }

  return [...new Set(broken)];
}

// Long texts in a state key become short numbers.
const interned = new Map<string, number>();

function intern(text: string): number {
  const known = interned.get(text);

  if (known !== undefined) return known;
  interned.set(text, interned.size);

  return interned.size - 1;
}

// A string's number is that of its own text, apart from the JSON text of a ref.
const strings = new Map<string, number>();

function stringId(text: string | null | undefined): number {
  if (text === null || text === undefined) return -1;
  const known = strings.get(text);

  if (known !== undefined) return known;
  const id = intern(`"${text}`);
  strings.set(text, id);

  return id;
}

// The machine never mutates what it hands back, so each ref is serialized once.
const refIds = new WeakMap<NodeRef, number>();

function refId(ref: NodeRef | null | undefined): number {
  if (ref === null || ref === undefined) return -1;
  const known = refIds.get(ref);

  if (known !== undefined) return known;
  const id = intern(JSON.stringify(ref));
  refIds.set(ref, id);

  return id;
}

function targetId(target: Target | null | undefined): number {
  return isString(target) ? stringId(target) : refId(target);
}

// Pane and read ids only need to be distinct, so states that differ only in
// their numbering behave the same and share a key.
function key(world: World): string {
  const { tab, state, reads, session, shown, moved, respelled, asked, kept, behind } = world;
  const order = [...reads.keys()].sort((left, right) => left - right);
  const followed = world.followed === undefined ? -2 : targetId(world.followed);

  const fields = [
    stringId(tab),
    stringId(moved),
    respelled ? 1 : 0,
    followed,
    ...machineKey(state),
    stringId(session),
    state.panes.length,
  ];

  for (const pane of state.panes) {
    const { view, id } = pane;
    const read = liveRead(view);

    // Titles distinguish the reused locator's section from S, whose ref it shares.
    fields.push(
      targetId(pane.target),
      stringId(view.status),
      stringId(workspaceOf(view)?.content.title),
      read ? (read.stale ? 1 : 0) : -1,
      view.status === "failed" && view.stale ? 1 : 0,
      read ? order.indexOf(read.id) : -1,
      stringId(asked.get(id)),
      refId(kept.get(id)),
      refId(shown.get(id)),
      behind.has(id) ? 1 : 0,
    );
  }

  for (const id of order) {
    const read = reads.get(id);

    fields.push(stringId(read?.answer.content.title), targetId(read?.target));
  }

  // One code unit per field. Keep -2 and -1 distinct from every id, count and index.
  if (fields.some((field) => field >= 0xfffe)) {
    throw new Error("Pane model outgrew its key encoding");
  }

  return String.fromCharCode(...fields);
}

// Every other field the machine keeps, so one the walk does not name still
// splits states: a new State field fails to typecheck until it is keyed here.
function machineKey(state: State): number[] {
  const fields = {
    opened: stringId(state.opened),
    followed: stringId(state.followed),
    fingerprint: stringId(state.fingerprint),
  } satisfies Record<Exclude<keyof State, "panes" | "nextPane" | "nextRead" | "session">, number>;

  return [fields.opened, fields.followed, fields.fingerprint];
}

function stackOf(panes: readonly Pane[]): string {
  return panes.map((pane) => `${pane.id} ${pane.view.status}`).join(", ") || "nothing";
}

function label(event: Step): string {
  switch (event.type) {
    case "readSucceeded":
    case "readFailed":
      return `${event.type} read ${event.read}`;
    case "nodeChanged":
      return event.canonicalRef
        ? `nodeChanged ${nodeNamed(event.ref)} moved to ${event.canonicalRef.notePath}`
        : `nodeChanged ${nodeNamed(event.ref)}`;
    case "nodeDeleted":
      return `${event.type} ${nodeNamed(event.ref)}`;
    case "urlChanged":
      return `urlChanged ${event.want ?? "(bare note)"} over ${stackOf(event.shown)}`;
    case "rendered":
      return `rendered ${stackOf(event.shown)}`;
    case "sessionChanged":
      return `sessionChanged ${event.fingerprint}`;
    case "blockIdGiven":
      return "T gets block id ^t";
    default:
      return event.type;
  }
}

/** What the walk reached, so a bound that cuts off a whole area fails the test. */
function features({ tab, state, cancelled, shown }: World): string[] {
  const seen: string[] = state.panes.map((pane) => pane.view.status);
  const places = state.panes.map((pane) => current(shown, pane));

  // A pane reads S's old locator while the pane S moved from it is on the stack.
  if (places.includes(place(locator(MOVED, "S"))) && places.includes(place(locator(NOTE, "S")))) {
    seen.push("old locator reopened");
  }

  if (tab !== NOTE) seen.push("respelled tab");

  for (const pane of state.panes) {
    const read = liveRead(pane.view);

    if (read?.stale) seen.push("stale read");

    if (pane.view.status === "failed" && pane.view.stale) seen.push("outdated failure");

    if (read && pane.view.status !== "loading") seen.push("quiet reread");

    if (pane.view.status === "loading" && pane.view.workspace) seen.push("refresh keeps content");

    if (pathOf(pane.target) === MOVED) seen.push("moved");

    if (workspaceOf(pane.view) === REUSED) seen.push("reused locator shown");

    if (workspaceOf(pane.view) === BLOCK_T) {
      seen.push(pane === state.panes.at(-1) ? "block id on top" : "block id under top");
    }
  }

  if (cancelled !== null) seen.push("read cancelled");

  if (state.panes.length === 3) seen.push("three panes");

  if (state.panes.length > MAX_PANES) seen.push("four panes");

  return seen;
}

type Explored = { states: number; broken: string | null; seen: Set<string> };

function explore(): Explored {
  const ids = new Set<string>();
  const parents: ({ from: number; event: Step } | null)[] = [];
  const seen = new Set<string>();
  const queue = new Map<number, World>();

  const visit = (at: string, parent: { from: number; event: Step } | null) => {
    const id = ids.size;
    ids.add(at);
    parents.push(parent);

    return id;
  };

  for (const tab of TAB_PATHS) {
    const empty: World = {
      tab,
      state: initialState,
      followed: undefined,
      reads: new Map(),
      session: "",
      cancelled: null,
      shown: new Map(),
      moved: null,
      respelled: false,
      asked: new Map(),
      kept: new Map(),
      behind: noOutdatedReads,
      rendered: initialState.panes,
    };

    const open: Event = { type: "opened", target: tab };
    const world = apply(empty, open);
    const from = visit(key(empty), null);
    queue.set(visit(key(world), { from, event: open }), world);
  }

  const broken = (rules: string, at: number, last?: Step): Explored => {
    const steps = last ? [label(last)] : [];

    for (let link = parents[at]; link; link = parents[link.from]) {
      steps.unshift(label(link.event));
    }

    return { states: ids.size, broken: [rules, ...steps].join("\n  "), seen };
  };

  // A Map visits newly added entries in order, so we can release each world after use.
  for (const [at, world] of queue) {
    queue.delete(at);
    const rules = brokenRules(world);

    if (rules.length > 0) return broken(rules.join("; "), at);

    features(world).forEach((feature) => seen.add(feature));

    if (world.state.panes.length > MAX_PANES) continue;

    for (const event of enabled(world)) {
      let next: World;

      try {
        next = apply(world, event);
      } catch (error) {
        if (error instanceof RuleBroken) return broken(error.message, at, event);
        throw error;
      }

      const nextKey = key(next);

      if (!ids.has(nextKey)) queue.set(visit(nextKey, { from: at, event }), next);
    }
  }

  return { states: ids.size, broken: null, seen };
}

describe("pane stack machine", () => {
  it("keeps every rule in every reachable state", () => {
    const { states, broken, seen } = explore();

    expect(broken).toBeNull();
    expect(states).toBeGreaterThan(650_000);
    expect([...seen].sort()).toEqual([
      "block id on top",
      "block id under top",
      "deleted",
      "failed",
      "four panes",
      "loading",
      "moved",
      "old locator reopened",
      "outdated failure",
      "quiet reread",
      "read cancelled",
      "refresh keeps content",
      "respelled tab",
      "reused locator shown",
      "shown",
      "stale read",
      "three panes",
    ]);
  }, 480_000);
});
