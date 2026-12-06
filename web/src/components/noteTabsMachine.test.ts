import { describe, expect, it } from "vitest";

import { parseStoredTabs, serializeTabs } from "./noteTabStorage";
import { isNoteTab, isPageTab, isViewTab, sameTabs } from "./noteTabList";
import { buildNotesLocation, parseNotesLocation, type NotesLocation } from "./notesRoute";
import { activeIdOf, initialState, step, urlKey, type Event, type State } from "./noteTabsMachine";
import type { Tab } from "./useNoteTabs";

// Explores every state of the machine reachable in a small world, the way the
// TLA+ model (NoteTabs.tla) does, and checks the model's rules on each step.
// The world: Home, notes a and b, views p and q, one vault whose storage
// starts empty or holding tabs (a with a saved presentation), a vault name
// that arrives at any point, and a name that can drop and return. Commands run as the hook runs them: an
// address write is followed by the address change it causes. No DOM, no clock.
const VAULT = "vault-a";

// Where the address can go by Back/Forward or a link.
const ADDRESSES = [
  "/notes",
  "/notes?note=a.md",
  "/notes?note=b.md",
  "/notes?view=plan.p",
  "/notes?view=plan.q",
];

// Where only the tabs take it: showing the stored a with its presentation.
const WRITTEN = ["/notes?presentation=saved&note=a.md"];

type World = {
  state: State;
  /** The address bar. */
  address: string;
  /** What session storage holds for the vault, as the hook writes it. */
  stored: string | null;
  storedHome: string | null;
  /** Ghost: tabs that left the strip while the vault name was unknown and have not come back. */
  gone: ReadonlySet<string>;
  /** Ghost: tabs the strip added or changed while the vault name was unknown. */
  edited: ReadonlySet<string>;
};

type Step = { label: string; event: Event | { type: "addressChanged"; address: string } };

type Outcome = {
  world: World;
  /** Tabs on screen that the vault name's arrival removed. */
  lost: string[];
  /** Tabs from `gone` that the vault name's arrival brought back. */
  revived: string[];
  /** Tabs from `edited` whose screen copy the vault name's arrival replaced. */
  overwritten: string[];
};

const url = (address: string) => {
  const parsed = new URL(address, "http://localhost");

  return { pathname: parsed.pathname, search: parsed.search, hash: parsed.hash };
};

const ids = (state: State) => new Set(state.tabs.map((tab) => tab.id));

const isNote = (id: string) => id.startsWith("note:");

// Most steps hand back the same tabs array, so each array is serialized once.
const serialized = new WeakMap<State["tabs"], string>();

function serialize(tabs: State["tabs"]): string {
  const known = serialized.get(tabs);

  if (known !== undefined) return known;
  const text = serializeTabs(tabs);
  serialized.set(tabs, text);

  return text;
}

// Long texts in a state key become short numbers.
const interned = new Map<string, number>();

function intern(text: string | null): number {
  if (text === null) return -1;
  const known = interned.get(text);

  if (known !== undefined) return known;
  interned.set(text, interned.size);

  return interned.size - 1;
}

const objectIds = new WeakMap<object, number>();

function idOf(value: State["tabs"] | State["home"]): number {
  const known = objectIds.get(value);

  if (known !== undefined) return known;
  const id = intern(JSON.stringify(value));
  objectIds.set(value, id);

  return id;
}

const key = (world: World) =>
  [
    idOf(world.state.tabs),
    world.state.url,
    idOf(world.state.home),
    world.state.vault.phase === "waiting"
      ? [...world.state.vault.closed].sort().join(" ") +
        "/" +
        [...world.state.vault.changed].sort().join(" ")
      : world.state.vault.name,
    world.address,
    intern(world.stored),
    world.storedHome,
    [...world.gone].sort().join(" "),
    [...world.edited].sort().join(" "),
  ].join("|");

/** Dispatches an event, then runs its commands as the hook does, until the address settles. */
function dispatch(world: World, event: Event): World {
  const [state, commands] = step(world.state, event);
  let { address, stored, storedHome } = world;

  for (const command of commands) {
    switch (command.type) {
      case "writeUrl":
        address = command.url;
        break;
      case "persist":
        stored = serialize(command.tabs);
        storedHome = buildNotesLocation(command.home);
        break;
      case "startScrollTimer":
      case "cancelScrollTimer":
      case "saveSearchSequence":
        break;
    }
  }

  const next: World = { ...world, state, stored, storedHome };

  if (address === world.address) return next;

  return changeAddress({ ...next, address }, address);
}

function changeAddress(world: World, address: string): World {
  return dispatch({ ...world, address }, { type: "routeChanged", ...routeOf(address) });
}

// A title only says what the catalog called the tab.
const untitled = (tab: Tab): Tab =>
  isNoteTab(tab) || isViewTab(tab) ? { ...tab, title: "" } : tab;

/** Whether two copies of a tab show the same. */
const sameShown = (left: Tab, right: Tab) => sameTabs([untitled(left)], [untitled(right)]);

function apply(world: World, { event }: Step): Outcome {
  const before = ids(world.state);
  const waiting = world.state.vault.phase === "waiting";

  const next =
    event.type === "addressChanged" ? changeAddress(world, event.address) : dispatch(world, event);

  const after = ids(next.state);
  const loads = event.type === "vaultNamed" && waiting;
  const resets = next.state.vault.phase === "loaded" || event.type === "vaultNameLost";
  const copyIn = (state: State, id: string) => state.tabs.find((tab) => tab.id === id);

  const gone = resets
    ? new Set<string>()
    : new Set([...world.gone, ...before].filter((id) => !after.has(id)));

  const edited = resets
    ? new Set<string>()
    : new Set([
        ...world.edited,
        ...next.state.tabs.flatMap((tab) => {
          const old = copyIn(world.state, tab.id);

          return old && sameShown(old, tab) ? [] : [tab.id];
        }),
      ]);

  return {
    world: { ...next, gone, edited },
    lost: loads ? [...before].filter((id) => !after.has(id)) : [],
    revived: loads ? [...after].filter((id) => !before.has(id) && world.gone.has(id)) : [],
    overwritten: loads
      ? [...world.edited].filter((id) => {
          const screen = copyIn(world.state, id);
          const restored = copyIn(next.state, id);

          return screen && restored && !sameShown(screen, restored);
        })
      : [],
  };
}

const routeOf = (address: string) => ({ url: url(address), changesAvailable: false });

function enabled({ state, address }: World): Step[] {
  const steps: Step[] = ADDRESSES.flatMap((candidate) =>
    candidate === address
      ? []
      : [
          {
            label: `the address changes to ${candidate}`,
            event: { type: "addressChanged", address: candidate },
          },
        ],
  );

  for (const path of ["a.md", "b.md"]) {
    const target = { path, query: null, fragment: null };
    steps.push({ label: `open ${path}`, event: { type: "open", target } });
    steps.push({
      label: `open ${path} beside`,
      event: { type: "open", target, options: { mode: "beside" } },
    });
  }

  for (const id of ["plan.p", "plan.q"]) {
    steps.push({ label: `open view ${id}`, event: { type: "openView", view: { id } } });
  }

  for (const tab of state.tabs) {
    if (tab.id !== activeIdOf(state)) {
      steps.push({ label: `activate ${tab.id}`, event: { type: "activate", id: tab.id } });
    }

    if (tab.id !== "home") {
      steps.push({ label: `close ${tab.id}`, event: { type: "close", id: tab.id } });
    }
  }

  if (state.vault.phase === "loaded") {
    steps.push({
      label: "the vault name drops",
      event: { type: "vaultNameLost", ...routeOf(address) },
    });
  }

  return steps;
}

function vaultNamed(world: World): Step {
  const home = world.storedHome ? url(world.storedHome) : null;

  return {
    label: "the vault name arrives",
    event: {
      type: "vaultNamed",
      vault: VAULT,
      stored: parseStoredTabs(world.stored),
      storedHome: home ? parseNotesLocation(home.pathname, home.search, home.hash) : null,
      ...routeOf(world.address),
    },
  };
}

const addresses = new Map(
  [...ADDRESSES, ...WRITTEN].map((address) => {
    const { pathname, search, hash } = url(address);

    return [
      address,
      {
        key: urlKey({ pathname, search, hash }),
        location: parseNotesLocation(pathname, search, hash),
      },
    ];
  }),
);

/** The tab the address shows carries the address's own presentation and view params. */
function carriesAddress(tab: Tab, location: NotesLocation): boolean {
  if (tab.kind !== "note" && tab.kind !== "view") return true;

  if ((tab.viewParams ?? null) !== (location.viewParams ?? null)) return false;

  return tab.kind === "view" || (tab.presentation ?? null) === (location.presentation ?? null);
}

function checkRules({ world, lost, revived, overwritten }: Outcome): string[] {
  const { state } = world;
  const address = addresses.get(world.address);
  const broken: string[] = [];

  if (!address) return [`the address ${world.address} is outside the world`];
  const { location } = address;
  const open = ids(state);

  if (state.url !== address.key) broken.push("TabsFollowTheAddress");

  const shown = location.note
    ? `note:${location.note}`
    : location.view
      ? `view:${location.view}`
      : null;

  if (shown && !open.has(shown)) broken.push("ShownTabIsOpen");

  const shownTab = state.tabs.find((tab) => tab.id === shown);

  if (shownTab && !carriesAddress(shownTab, location)) broken.push("ShownTabCarriesAddress");

  if (!shown && state.tabs.some(isPageTab)) broken.push("HomeHasNoPage");

  if (state.vault.phase === "loaded" && world.stored !== serialize(state.tabs)) {
    broken.push("StorageMatchesTabs");
  }

  if (lost.some(isNote)) broken.push("LoadKeepsOpenNote");

  if (lost.some((id) => !isNote(id))) broken.push("LoadKeepsOpenPage");

  if (revived.some(isNote)) broken.push("LoadKeepsClosedNoteClosed");

  if (revived.some((id) => !isNote(id))) broken.push("LoadKeepsClosedPageClosed");

  if (overwritten.length > 0) broken.push("LoadKeepsChangedTab");

  return broken;
}

type Visit = { world: World; parent: string | null; label: string };

function trace(seen: Map<string, Visit>, last: string, label: string): string {
  const labels = [label];

  for (let at = seen.get(last); at; at = at.parent === null ? undefined : seen.get(at.parent)) {
    labels.unshift(at.label);
  }

  return labels.map((line, index) => `${index}. ${line}`).join("\n");
}

function explore(starts: World[]) {
  const seen = new Map<string, Visit>();
  const queue: string[] = [];
  let steps = 0;

  for (const world of starts) {
    const id = key(world);

    if (seen.has(id)) continue;
    const storage = world.stored ? "tabs in storage" : "empty storage";
    seen.set(id, { world, parent: null, label: `start at ${world.address} with ${storage}` });
    queue.push(id);
  }

  for (const id of queue) {
    const { world } = seen.get(id) ?? { world: null };

    if (!world) continue;
    const moves = enabled(world);

    if (world.state.vault.phase === "waiting") moves.push(vaultNamed(world));

    for (const move of moves) {
      const outcome = apply(world, move);
      steps += 1;
      const broken = checkRules(outcome);

      if (broken.length > 0) {
        expect.fail(`${broken.join(", ")} breaks after:\n${trace(seen, id, move.label)}`);
      }

      const nextId = key(outcome.world);

      if (!seen.has(nextId)) {
        seen.set(nextId, { world: outcome.world, parent: id, label: move.label });
        queue.push(nextId);
      }
    }
  }

  return { states: seen.size, steps };
}

const STORED_PAGE_Q_AND_NOTE_A = serializeTabs([
  { id: "home", kind: "home" },
  { id: "view:plan.q", kind: "view", viewId: "plan.q", title: "Q" },
  { id: "note:a.md", kind: "note", path: "a.md", dirty: false, presentation: "saved" },
]);

function start(address: string, stored: string | null): World {
  const world: World = {
    state: initialState(url(address), false, false, 1),
    address,
    stored,
    storedHome: null,
    gone: new Set(),
    edited: new Set(),
  };

  // The hook's first layout effect applies the address.
  return changeAddress(world, address);
}

describe("note tabs machine", () => {
  it("keeps every rule on every step of the bounded world", () => {
    const starts = ["/notes", "/notes?note=a.md", "/notes?view=plan.p"].flatMap((address) => [
      start(address, null),
      start(address, STORED_PAGE_Q_AND_NOTE_A),
    ]);

    const { states, steps } = explore(starts);

    expect(states).toBeGreaterThan(10_000);
    expect(steps).toBeGreaterThan(states);
  }, 60_000);
});
