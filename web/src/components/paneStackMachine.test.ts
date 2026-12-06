import { describe, expect, it } from "vitest";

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
  type ReadId,
  type Session,
  type State,
  type Target,
} from "./paneStackMachine";

// Walks every state the pane stack reaches in one note tab on note N with
// sections S and T, as PaneStack.tla does, and checks the model's rules on each
// step. Reads settle in any order. No DOM, no network. The tab opens N by its
// own path or by a spelling the server answers with that path.

const NOTE = "notes/a.md";

const TAB_PATHS = [NOTE, "notes/A.md"];

type Node = "N" | "S" | "T";

const NODES: readonly Node[] = ["N", "S", "T"];

/** How a tab opened as `tab` names `node`. */
function locator(tab: string, node: Node): string {
  return node === "N" ? tab : `${tab}#${node.toLowerCase()}`;
}

function workspaceFor(node: Node): NodeWorkspace {
  const ref = locator(NOTE, node);
  const fragment = node === "N" ? null : node.toLowerCase();
  const kind = fragment ? "SECTION" : "NOTE";

  return nodeWorkspaceFromPublicGraphQL(
    {
      node: {
        ref: { ref, kind, notePath: NOTE, path: NOTE, fragment, nodeId: null },
        nodeId: ref,
        nodeKind: kind,
        path: NOTE,
        title: ref,
        content: "",
        locator: { sourceLocator: ref, status: "linkable", exists: true, requiresFix: false },
      },
    },
    ref,
  );
}

const WORKSPACES: Record<Node, NodeWorkspace> = {
  N: workspaceFor("N"),
  S: workspaceFor("S"),
  T: workspaceFor("T"),
};

/** The ref a node event carries, built apart from the workspace the pane holds. */
function eventRef(node: Node): NodeRef {
  return node === "N"
    ? { notePath: NOTE, kind: "NOTE" }
    : { notePath: NOTE, fragment: node.toLowerCase(), kind: "SECTION" };
}

/** The checker's own reading of which node a target names, apart from the machine's matcher. */
function nodeNamed(target: Target): Node {
  const [path, fragment] = isString(target)
    ? target.split("#")
    : [target.notePath, target.fragment];

  if (!TAB_PATHS.includes(path)) {
    throw new Error(`target outside the note: ${JSON.stringify(target)}`);
  }

  if (!fragment) return "N";

  const node = NODES.find((candidate) => candidate.toLowerCase() === fragment);

  if (!node) throw new Error(`unknown target ${JSON.stringify(target)}`);

  return node;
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
  committed: { session: null, saved: [WORKSPACES.S] },
  staged: { session: editSession("staged", [NOTE], [WORKSPACES.N]), saved: [] },
} satisfies Record<string, { session: Session; saved: NodeWorkspace[] }>;

// With one pane per node the stack never exceeds three panes, so the walk is
// exhaustive for a correct machine. This guard only stops a broken one, whose
// duplicate panes could otherwise grow the stack forever.
const MAX_PANES = 4;

type World = {
  // The path the tab opened with.
  readonly tab: string;
  readonly state: State;
  // The node each live read asks for. The runner aborts a cancelled read and
  // never reports it, so it leaves this map at once.
  readonly reads: ReadonlyMap<ReadId, Node>;
  readonly session: string;
  // The last read cancelled on the way here, which must stay ignored.
  readonly cancelled: ReadId | null;
};

class RuleBroken extends Error {}

function rule(name: string, holds: boolean, detail = "") {
  if (!holds) throw new RuleBroken(`${name}${detail ? `: ${detail}` : ""}`);
}

function apply(world: World, event: Event): World {
  const [state, commands] = step(world.state, event);
  const reads = new Map(world.reads);
  let { cancelled } = world;

  if (event.type === "readSucceeded" || event.type === "readFailed") reads.delete(event.read);

  for (const command of commands) {
    if (command.type === "read") {
      rule("FreshReadIds", command.read >= world.state.nextRead, `read ${command.read} reused`);
      reads.set(command.read, nodeNamed(command.target));
    } else {
      rule("CancelOnlyLiveReads", reads.delete(command.read), `cancel ${command.read}`);
      cancelled = command.read;
    }
  }

  // Coming back to a tab sends its path again; that must not reopen it.
  if (event.type === "opened" && world.state.panes.length > 0) {
    rule("ReactivationKeepsStack", state.panes === world.state.panes, "the tab reopened");
  }

  const session = event.type === "sessionChanged" ? event.fingerprint : world.session;

  return { tab: world.tab, state, reads, session, cancelled };
}

function enabled(world: World): Event[] {
  const { panes, url } = world.state;

  const events: Event[] = [
    { type: "opened", target: world.tab },
    { type: "indexAdvanced" },
    { type: "noteFilesChanged", paths: [NOTE] },
  ];

  // React tore the runner's effects down and set them up again.
  if (world.reads.size > 0) events.push({ type: "resumed" });

  for (const want of [null, locator(world.tab, "S"), locator(world.tab, "T")]) {
    if (url?.want !== want) events.push({ type: "urlChanged", want });
  }

  for (const [read, node] of world.reads) {
    events.push(
      { type: "readSucceeded", read, workspace: WORKSPACES[node] },
      { type: "readFailed", read, error: "read failed" },
    );
  }

  const shown = new Set(
    panes.flatMap((pane) => {
      const ref = workspaceOf(pane.view)?.node.ref;

      return ref ? [nodeNamed(ref)] : [];
    }),
  );

  for (const node of shown) {
    events.push(
      { type: "nodeChanged", ref: eventRef(node) },
      { type: "nodeDeleted", ref: eventRef(node) },
    );
  }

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
function brokenRules({ state, reads, cancelled }: World): string[] {
  const { panes, url } = state;
  const broken: string[] = [];
  const nodes = panes.map((pane) => nodeNamed(pane.target));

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
      { type: "readSucceeded", read, workspace: WORKSPACES.S },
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
    if (url.followed || nodes.includes(want)) {
      check(
        "TopMatchesUrl",
        url.want === null ? panes.length === 1 : nodeNamed(top.target) === want,
        `URL names ${want}, top is ${JSON.stringify(top.target)}`,
      );
    }
  }

  check("NoDuplicatePanes", new Set(nodes).size === nodes.length, nodes.join(" › "));

  return [...new Set(broken)];
}

// Pane and read ids only need to be distinct, so states that differ only in
// their numbering behave the same and share a key.
function key({ tab, state, reads, session }: World): string {
  const order = [...reads.keys()].sort((left, right) => left - right);

  const panes = state.panes.map(({ target, view }) => {
    const read = liveRead(view);
    const workspace = workspaceOf(view);

    return [
      target,
      view.status,
      workspace && nodeNamed(workspace.node.ref),
      read && order.indexOf(read.id),
      read?.stale,
    ];
  });

  return JSON.stringify([tab, panes, state.url, session, order.map((id) => reads.get(id))]);
}

function label(event: Event): string {
  switch (event.type) {
    case "readSucceeded":
    case "readFailed":
      return `${event.type} read ${event.read}`;
    case "nodeChanged":
    case "nodeDeleted":
      return `${event.type} ${nodeNamed(event.ref)}`;
    case "urlChanged":
      return `urlChanged ${event.want ?? "(bare note)"}`;
    case "sessionChanged":
      return `sessionChanged ${event.fingerprint}`;
    default:
      return event.type;
  }
}

/** What the walk reached, so a bound that cuts off a whole area fails the test. */
function features({ tab, state, cancelled }: World): string[] {
  const seen: string[] = state.panes.map((pane) => pane.view.status);

  if (tab !== NOTE) seen.push("respelled tab");

  for (const pane of state.panes) {
    const read = liveRead(pane.view);

    if (read?.stale) seen.push("stale read");

    if (read && pane.view.status !== "loading") seen.push("quiet reread");

    if (pane.view.status === "loading" && pane.view.workspace) seen.push("refresh keeps content");
  }

  if (cancelled !== null) seen.push("read cancelled");

  if (state.panes.length === 3) seen.push("three panes");

  return seen;
}

type Explored = { states: number; broken: string | null; seen: Set<string> };

function explore(): Explored {
  const parents = new Map<string, { from: string; event: Event } | null>();
  const seen = new Set<string>();
  const queue: World[] = [];

  for (const tab of TAB_PATHS) {
    const empty: World = {
      tab,
      state: initialState,
      reads: new Map(),
      session: "",
      cancelled: null,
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

  const broken = (rules: string, at: string, last?: Event): Explored => {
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
  it("keeps every rule in every reachable state", () => {
    const { states, broken, seen } = explore();

    expect(broken).toBeNull();
    expect(states).toBeGreaterThan(9_000);
    expect([...seen].sort()).toEqual([
      "deleted",
      "failed",
      "loading",
      "quiet reread",
      "read cancelled",
      "refresh keeps content",
      "respelled tab",
      "shown",
      "stale read",
      "three panes",
    ]);
  });
});
