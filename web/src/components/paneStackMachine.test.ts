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

// With one pane per node the stack never exceeds three panes, so the walk is
// exhaustive for a correct machine. This guard only stops a broken one, whose
// duplicate panes could otherwise grow the stack forever.
const MAX_PANES = 4;

type World = {
  // The path the tab opened with.
  readonly tab: string;
  readonly state: State;
  // The workspace each live read answers with. The runner aborts a cancelled
  // read and never reports it, so it leaves this map at once.
  readonly reads: ReadonlyMap<ReadId, NodeWorkspace>;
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
};

// The server gives T a block id. Not a machine event: only later reads see it.
type Step = Event | { readonly type: "blockIdGiven" };

/**
 * What the server answers for `target`. Once S moved away, another section
 * holds its old locator; once T has a block id, any spelling of T reads it.
 */
function answer(world: World, target: Target): NodeWorkspace {
  if (world.moved === "S" && place(target) === place(locator(NOTE, "S"))) return REUSED;

  if (world.respelled && place(target) === place(locator(NOTE, "T"))) return BLOCK_T;

  return WORKSPACES[pathOf(target)][nodeNamed(target)];
}

/** Where a pane's node is now, as the checker followed it: what it last showed, or its target. */
function current(shown: ReadonlyMap<string, NodeRef>, pane: Pane): string {
  return place(shown.get(pane.id) ?? pane.target);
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
): string | null {
  const top = state.panes.at(-1);
  const want = state.url?.followed && state.url.want;

  if (!top || !want || place(want) === current(shown, top)) return null;

  return `FollowsCurrentNode: ${spelling(want)} in tab ${tab} shows ${top.id}, now at ${current(shown, top)}`;
}

class RuleBroken extends Error {}

function rule(name: string, holds: boolean, detail = "") {
  if (!holds) throw new RuleBroken(`${name}${detail ? `: ${detail}` : ""}`);
}

function spelling(target: Target): string {
  return JSON.stringify(target);
}

function apply(world: World, event: Step): World {
  if (event.type === "blockIdGiven") return { ...world, respelled: true };

  const [state, commands] = step(world.state, event);
  const reads = new Map(world.reads);
  const shown = new Map(world.shown);
  let { cancelled } = world;

  if (event.type === "readSucceeded" || event.type === "readFailed") reads.delete(event.read);

  for (const command of commands) {
    if (command.type === "read") {
      rule("FreshReadIds", command.read >= world.state.nextRead, `read ${command.read} reused`);
      reads.set(command.read, answer(world, command.target));
    } else {
      rule("CancelOnlyLiveReads", reads.delete(command.read), `cancel ${command.read}`);
      cancelled = command.read;
    }
  }

  // A pane that re-reads its node, for Retry, a resumed read or a refresh, asks
  // for the content it last showed, wherever that moved, or for its target
  // until it shows any. Only a node event's own read asks for the event's ref.
  if (event.type !== "nodeChanged") {
    for (const command of commands) {
      if (command.type !== "read") continue;

      const pane = state.panes.find((candidate) => liveRead(candidate.view)?.id === command.read);
      const before = pane && world.state.panes.find((candidate) => candidate.id === pane.id);

      if (!pane || !before) continue;

      const want = world.shown.get(pane.id) ?? before.target;

      rule(
        "ReadsShownNode",
        spelling(command.target) === spelling(want),
        `${pane.id} read ${spelling(command.target)}, last showed ${spelling(want)}`,
      );
    }
  }

  // A node event that names where the node went moves every pane showing it.
  if (event.type === "nodeChanged" && event.canonicalRef) {
    for (const pane of world.state.panes) {
      const ref = workspaceOf(pane.view)?.node.ref;

      if (ref && spelling(eventRef(ref)) === spelling(event.ref)) {
        shown.set(pane.id, event.canonicalRef);
      }
    }
  }

  for (const pane of state.panes) {
    const workspace = workspaceOf(pane.view);
    const before = world.state.panes.find((candidate) => candidate.id === pane.id);

    if (workspace && (!before || workspaceOf(before.view) !== workspace)) {
      shown.set(pane.id, workspace.node.ref);
    }
  }

  for (const id of shown.keys()) {
    if (!state.panes.some((pane) => pane.id === id)) shown.delete(id);
  }

  // Coming back to a tab sends its path again; that must not reopen it.
  if (event.type === "opened" && world.state.panes.length > 0) {
    rule("ReactivationKeepsStack", state.panes === world.state.panes, "the tab reopened");
  }

  const before = world.state.url;

  if (state.url?.followed && !(before?.followed && before.key === state.url.key)) {
    const broken = followsCurrentNode(state, shown, world.tab);
    rule("FollowsCurrentNode", broken === null, broken ?? "");
  }

  const session = event.type === "sessionChanged" ? event.fingerprint : world.session;

  const moved =
    world.moved ??
    (event.type === "nodeChanged" && event.canonicalRef ? nodeNamed(event.ref) : null);

  return { ...world, state, reads, session, cancelled, shown, moved };
}

// One edit happens per walk, in the tab opened by the note's own path: the
// note or section S moves, or T gets a block id. T moves the way S does and a
// respelled tab matches the way the note's own path does, so leaving them out
// keeps the walk small.
function editable(world: World): boolean {
  return world.moved === null && !world.respelled && world.tab === NOTE;
}

function enabled(world: World): Step[] {
  const { panes, url } = world.state;

  const events: Step[] = [
    { type: "opened", target: world.tab },
    { type: "indexAdvanced" },
    { type: "noteFilesChanged", paths: [NOTE] },
  ];

  // React tore the runner's effects down and set them up again.
  if (world.reads.size > 0) events.push({ type: "resumed" });

  const wants = [null, locator(world.tab, "S"), locator(world.tab, "T")];

  // The address follows T to its block id while a pane shows it there. A link
  // to #^t could also push a pane while a stale copy of T is on the stack,
  // which no reader of the URL alone can tell apart.
  if (panes.some((pane) => workspaceOf(pane.view) === BLOCK_T)) wants.push(`${world.tab}#^t`);

  for (const want of wants) {
    if (url?.want !== want) events.push({ type: "urlChanged", want });
  }

  for (const [read, workspace] of world.reads) {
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
function brokenRules({ tab, state, reads, cancelled, shown }: World): string[] {
  const { panes, url } = state;
  const broken: string[] = [];
  // Where each pane's node is now; a moved pane no longer sits at its target.
  const places = panes.map((pane) => current(shown, pane));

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

  if (url && panes[0]) {
    const top = panes[panes.length - 1];
    const want = url.want === null ? "N" : nodeNamed(url.want);

    // The tab follows the URL as soon as the root has content to drill from.
    if (workspaceOf(panes[0].view)) {
      check("TopMatchesUrl", url.followed, "the URL change is never applied");
    }

    // Once it follows the URL, or while a pane on the stack already serves it,
    // the top pane is the one the URL names. A pane on the stack needs no
    // root content to return to.
    // NoteTab writes the top pane's node's own spelling over the URL that
    // names the pane, so the address follows an edit that respells the node.
    const view = paneState(top);

    if (
      url.followed &&
      url.want !== null &&
      view.resolvedRef &&
      !view.loading &&
      !view.error &&
      place(url.want) === places.at(-1)
    ) {
      const want = publicWorkspaceRef(url.want);

      check(
        "AddressFollowsNode",
        view.requestedRef === want || publicWorkspaceRef(view.resolvedRef) === want,
        `${want} in tab ${tab} names ${top.id}, which is ${view.requestedRef}`,
      );
    }

    if (url.followed || url.want === null || places.includes(place(url.want))) {
      check(
        "TopMatchesUrl",
        url.want === null ? panes.length === 1 : nodeNamed(top.target) === want,
        `URL names ${want}, top is ${JSON.stringify(top.target)}`,
      );
    }

    // Following the URL it already follows again, as Back and Forward or a
    // returning tab do, changes nothing while the top pane's node is still
    // where the URL points. Once it moved away, the URL names whatever is
    // there now, and following it again reads that.
    if (url.followed) {
      const [again, commands] = step(
        { ...state, url: null },
        { type: "urlChanged", want: url.want },
      );

      if (url.want === null || place(url.want) === places.at(-1)) {
        check(
          "RefollowKeepsStack",
          again.panes === panes && commands.length === 0,
          `${url.want ?? "(bare note)"} in tab ${tab}`,
        );
      } else {
        const moved = followsCurrentNode(again, shown, tab);
        check("FollowsCurrentNode", moved === null, `again: ${moved}`);
      }
    }
  }

  check("NoDuplicatePanes", new Set(places).size === places.length, places.join(" › "));

  return [...new Set(broken)];
}

// Pane and read ids only need to be distinct, so states that differ only in
// their numbering behave the same and share a key.
function key({ tab, state, reads, session, shown, moved, respelled }: World): string {
  const order = [...reads.keys()].sort((left, right) => left - right);

  // Titles tell the reused locator's section from S, whose ref it shares.
  const panes = state.panes.map(({ id, target, node, moved: relocated, view }) => {
    const read = liveRead(view);

    return [
      target,
      node,
      relocated,
      shown.get(id) ?? null,
      view.status,
      workspaceOf(view)?.content.title ?? null,
      read && order.indexOf(read.id),
      read?.stale,
      read && spelling(read.target),
    ];
  });

  const answers = order.map((id) => reads.get(id)?.content.title);

  return JSON.stringify([tab, moved, respelled, panes, state.url, session, answers]);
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
      return `urlChanged ${event.want ?? "(bare note)"}`;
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

    if (read && pane.view.status !== "loading") seen.push("quiet reread");

    if (pane.view.status === "loading" && pane.view.workspace) seen.push("refresh keeps content");

    if (pathOf(pane.node) === MOVED) seen.push("moved");

    if (workspaceOf(pane.view) === REUSED) seen.push("reused locator shown");

    if (workspaceOf(pane.view) === BLOCK_T) {
      seen.push(pane === state.panes.at(-1) ? "block id on top" : "block id under top");
    }
  }

  if (cancelled !== null) seen.push("read cancelled");

  if (state.panes.length === 3) seen.push("three panes");

  return seen;
}

type Explored = { states: number; broken: string | null; seen: Set<string> };

function explore(): Explored {
  const parents = new Map<string, { from: string; event: Step } | null>();
  const seen = new Set<string>();
  const queue: World[] = [];

  for (const tab of TAB_PATHS) {
    const empty: World = {
      tab,
      state: initialState,
      reads: new Map(),
      session: "",
      cancelled: null,
      shown: new Map(),
      moved: null,
      respelled: false,
    };

    const open: Event = { type: "opened", target: tab };
    parents.set(key(empty), null);

    // The tab may learn its URL before or after it first opens.
    for (const start of [
      [open],
      ...(["S", "T"] as const).map((node) => [
        { type: "urlChanged", want: locator(tab, node) } satisfies Event,
        open,
      ]),
    ]) {
      let world = empty;

      for (const event of start) {
        const next = apply(world, event);
        parents.set(key(next), { from: key(world), event });
        world = next;
      }

      queue.push(world);
    }
  }

  const broken = (rules: string, at: string, last?: Step): Explored => {
    const steps = last ? [label(last)] : [];

    for (let link = parents.get(at); link; link = parents.get(link.from)) {
      steps.unshift(label(link.event));
    }

    return { states: parents.size, broken: [rules, ...steps].join("\n  "), seen };
  };

  for (const world of queue) {
    const at = key(world);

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

      if (!parents.has(nextKey)) {
        parents.set(nextKey, { from: at, event });
        queue.push(next);
      }
    }
  }

  return { states: parents.size, broken: null, seen };
}

describe("pane stack machine", () => {
  // About 130,000 states: about ten seconds on a laptop.
  it("keeps every rule in every reachable state", () => {
    const { states, broken, seen } = explore();

    expect(broken).toBeNull();
    expect(states).toBeGreaterThan(120_000);
    expect([...seen].sort()).toEqual([
      "block id on top",
      "block id under top",
      "deleted",
      "failed",
      "loading",
      "moved",
      "old locator reopened",
      "quiet reread",
      "read cancelled",
      "refresh keeps content",
      "respelled tab",
      "reused locator shown",
      "shown",
      "stale read",
      "three panes",
    ]);
  }, 30_000);
});
