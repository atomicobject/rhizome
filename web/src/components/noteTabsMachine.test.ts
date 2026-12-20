// @vitest-environment node

import { describe, expect, it } from "vitest";

import { parseStoredTabs, serializeTabs } from "./noteTabStorage";
import { isNoteTab, isPageTab, isSearchTab, isViewTab, sameTabs } from "./noteTabList";
import { buildNotesLocation, parseNotesLocation, type NotesLocation } from "./notesRoute";
import { activeIdOf, initialState, step, urlKey, type Event, type State } from "./noteTabsMachine";
import { DEFAULT_SEARCH_FILTERS, searchTabIdentity } from "./searchState";
import type { Tab } from "./useNoteTabs";

// Explores every state of the machine reachable in a small world, the way the
// TLA+ model (NoteTabs.tla) does, and checks the model's rules on each step.
// Two worlds. Tabs: Home, notes a and b, views p and q, storage starting empty
// or holding a with a saved presentation and q with saved params. Searches:
// Home, note a, view q, a search x the user can submit, switch between All
// and Notes, and scroll (or the page clamps) to 0 or 123, storage starting
// empty or holding x in All at 123. Back and Forward reach x in either filter.
// Each has one vault whose name is known at the start or arrives at any point,
// alone or with a new address, and can drop and return. Commands run as the
// hook runs them: an address write is followed by the address change it
// causes. No DOM, no clock.
const VAULT = "vault-a";

const SELECTION = parseNotesLocation("/notes", "", "").selection;

// The search's address names its tab, so the world holds one search tab.
const SEARCH = buildNotesLocation({
  selection: SELECTION,
  search: "x",
  searchTabID: "search-tab:1",
});

// Search x switched to Notes, as the filter writes it.
const SEARCH_NOTES = buildNotesLocation({
  selection: SELECTION,
  search: "x",
  ...DEFAULT_SEARCH_FILTERS,
  scope: "notes",
  searchTabID: "search-tab:1",
});

type Scope = {
  /** Where the address can go by Back/Forward or a link. */
  addresses: string[];
  /** Where the hook can start. */
  starts: string[];
  notes: string[];
  views: string[];
  /** What storage can hold at the start, besides nothing. */
  stored: string;
};

// Where only the tabs take it: showing the stored a and q as storage has them,
// and the search as its tab and the search box write it.
const WRITTEN = [
  "/notes?presentation=saved&note=a.md",
  "/notes?view=plan.q&sort=saved",
  buildNotesLocation({
    selection: SELECTION,
    search: "x",
    ...DEFAULT_SEARCH_FILTERS,
    searchTabID: "search-tab:1",
  }),
];

// What the old hook counted as working in the strip; activating only navigates.
const USER_COMMANDS: ReadonlySet<string> = new Set([
  "open",
  "openView",
  "openSearch",
  "refineSearch",
  "close",
]);

type World = {
  state: State;
  /** The address bar. */
  address: string;
  /** What session storage holds for the vault, as the hook writes it. */
  stored: string | null;
  storedHome: string | null;
  /** Ghost: tabs that left the strip while the vault name was unknown. */
  left: ReadonlySet<string>;
  /** Ghost: whether the user opened, refined, or closed a tab while the vault name was unknown. */
  acted: boolean;
  /** Ghost: whether the vault name was ever known, so a later load follows a drop. */
  named: boolean;
};

type Step = {
  label: string;
  event:
    | Event
    | { type: "addressChanged"; address: string }
    // The shown search scrolls, by the user or a layout clamp, and settles.
    | { type: "scrolledTo"; id: string; scrollTop: number };
};

const url = (address: string) => {
  const parsed = new URL(address, "http://localhost");

  return { pathname: parsed.pathname, search: parsed.search, hash: parsed.hash };
};

const noClosedTabs: ReadonlySet<string> = new Set();

const tabById = (state: State, id: string) => state.tabs.find((tab) => tab.id === id);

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

function idOf(value: Tab | State["home"]): number {
  const known = objectIds.get(value);

  if (known !== undefined) return known;
  const id = intern(JSON.stringify(value));
  objectIds.set(value, id);

  return id;
}

const key = (world: World) =>
  [
    world.state.tabs.map(idOf).join(","),
    world.state.url,
    idOf(world.state.home),
    world.state.vault.phase === "waiting"
      ? `${[...world.state.vault.closed].sort().join(" ")}/${world.state.vault.acted}/${world.state.vault.afterDrop}`
      : world.state.vault.name,
    world.address,
    intern(world.stored),
    world.storedHome,
    [...world.left].sort().join(" "),
    world.acted,
    world.named,
  ].join("|");

type Settled = { world: World; writes: number };

/** Dispatches an event, then runs its commands as the hook does, until the address settles. */
function dispatch(world: World, event: Event): Settled {
  const [state, commands] = step(world.state, event);
  let { address, stored, storedHome } = world;
  let writes = 0;

  for (const command of commands) {
    switch (command.type) {
      case "writeUrl":
        address = command.url;
        writes += 1;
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

  if (address === world.address) return { world: next, writes };
  const settled = changeAddress({ ...next, address }, address);

  return { world: settled.world, writes: Math.max(writes, settled.writes) };
}

function changeAddress(world: World, address: string): Settled {
  return dispatch({ ...world, address }, { type: "routeChanged", ...routeOf(address) });
}

// Titles and search scrolls have rules of their own.
const unplaced = (tab: Tab): Tab => {
  if (isNoteTab(tab) || isViewTab(tab)) return { ...tab, title: "" };

  return isSearchTab(tab) ? { ...tab, scrollTop: 0 } : tab;
};

/** Whether two copies of a tab show the same, apart from titles and search scrolls. */
const sameShown = (left: Tab, right: Tab) => sameTabs([unplaced(left)], [unplaced(right)]);

const titleOf = (tab: Tab) => (isNoteTab(tab) || isViewTab(tab) ? tab.title : undefined);

const scrollOf = (tab: Tab) => (isSearchTab(tab) ? tab.scrollTop : null);

const identityOf = (tab: Tab) =>
  isSearchTab(tab) ? searchTabIdentity(tab.query, tab.filters) : null;

/** A title the screen has not learned: none for a note, the id for a view. */
const placeholderTitle = (tab: Tab) =>
  (isNoteTab(tab) && tab.title === undefined) || (isViewTab(tab) && tab.title === tab.viewId);

function settleScroll(world: World, id: string, scrollTop: number): Settled {
  const scrolled = dispatch(world, { type: "searchScrolled", id, scrollTop });
  const settled = dispatch(scrolled.world, { type: "scrollSettled" });

  return { world: settled.world, writes: Math.max(scrolled.writes, settled.writes) };
}

function apply(world: World, { event }: Step) {
  const waiting = world.state.vault.phase === "waiting";
  const loads = event.type === "vaultNamed" && waiting;

  // A vault name that arrives with a new address is judged as if the address came first.
  const screen =
    loads && urlKey(event.url) !== world.state.url
      ? changeAddress(world, urlKey(event.url)).world.state
      : world.state;

  const { world: next, writes } =
    event.type === "addressChanged"
      ? changeAddress(world, event.address)
      : event.type === "scrolledTo"
        ? settleScroll(world, event.id, event.scrollTop)
        : dispatch(
            event.type === "vaultNamed" ? { ...world, address: urlKey(event.url) } : world,
            event,
          );

  const resets = next.state.vault.phase === "loaded" || event.type === "vaultNameLost";
  const left = resets ? noClosedTabs : closedSince(world, next.state);

  const result: World = {
    ...next,
    left,
    acted: !resets && (world.acted || USER_COMMANDS.has(event.type)),
    named: world.named || next.state.vault.phase === "loaded",
  };

  const broken = checkRules(result, writes);

  if (loads) checkLoad(world, screen, next, event.stored, broken);

  return { world: result, broken };
}

function closedSince(world: World, screen: State): ReadonlySet<string> {
  if (world.state.tabs === screen.tabs) return world.left;
  const left = new Set(world.left);

  for (const { id } of world.state.tabs) {
    if (!tabById(screen, id)) left.add(id);
  }

  return left;
}

function checkLoad(
  world: World,
  screen: State,
  next: World,
  stored: readonly Tab[],
  broken: string[],
) {
  const left = closedSince(world, screen);
  const shown = shownId(next.address);

  for (const copy of screen.tabs) {
    const { id } = copy;
    const restored = tabById(next.state, id);

    if (!restored) {
      broken.push(isNote(id) ? "LoadKeepsOpenNote" : "LoadKeepsOpenPage");
      continue;
    }

    const saved = left.has(id) ? undefined : stored.find((tab) => tab.id === id);

    if (world.acted) {
      if (!sameShown(copy, restored)) broken.push("LoadKeepsWorkedStrip");
    } else if (saved && id !== shown && !sameShown(saved, restored)) {
      broken.push("LoadRestoresUntouchedTab");
    }

    if (saved && placeholderTitle(copy) && titleOf(restored) !== titleOf(saved)) {
      broken.push("LoadFillsPlaceholdersFromStorage");
    }

    if (!isSearchTab(restored)) continue;
    const prior = tabById(world.state, id);

    if (!prior || identityOf(prior) !== identityOf(restored)) continue;

    const savedSearch = saved && identityOf(saved) === identityOf(restored) ? saved : undefined;
    const source = world.acted && !world.named ? prior : (savedSearch ?? prior);

    if (scrollOf(restored) !== scrollOf(source)) broken.push("LoadScrollsAsTheOldHook");
  }

  for (const { id } of next.state.tabs) {
    if (!tabById(screen, id) && left.has(id)) {
      broken.push(isNote(id) ? "LoadKeepsClosedNoteClosed" : "LoadKeepsClosedPageClosed");
    }
  }
}

const routeOf = (address: string) => ({
  url: addresses.get(address)?.url ?? url(address),
  changesAvailable: false,
});

function enabled({ state, address }: World, scope: Scope): Step[] {
  const steps: Step[] = scope.addresses.flatMap((candidate) =>
    candidate === address
      ? []
      : [
          {
            label: `the address changes to ${candidate}`,
            event: { type: "addressChanged", address: candidate },
          },
        ],
  );

  for (const path of scope.notes) {
    const target = { path, query: null, fragment: null };
    steps.push({ label: `open ${path}`, event: { type: "open", target } });
    steps.push({
      label: `open ${path} beside`,
      event: { type: "open", target, options: { mode: "beside" } },
    });
  }

  for (const id of scope.views) {
    steps.push({ label: `open view ${id}`, event: { type: "openView", view: { id } } });
  }

  // Submitting x again, with its filters, while its tab is open; a new x tab would take a new id.
  const search = state.tabs.find(isSearchTab);

  if (search) {
    steps.push({
      label: `submit search x in ${search.filters.scope}`,
      event: { type: "openSearch", query: "x", filters: search.filters },
    });
  }

  const active = activeIdOf(state);
  const shown = tabById(state, active);

  if (shown && isSearchTab(shown)) {
    for (const scrollTop of [0, 123]) {
      steps.push({
        label: `scroll the search to ${scrollTop}`,
        event: { type: "scrolledTo", id: shown.id, scrollTop },
      });
    }

    const scope = shown.filters.scope === "all" ? "notes" : "all";

    steps.push({
      label: `switch the search to ${scope}`,
      event: { type: "refineSearch", id: shown.id, filters: { scope } },
    });
  }

  for (const tab of state.tabs) {
    if (tab.id !== active) {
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

function vaultLoads(world: World, routes: string[]): Step[] {
  const home = world.storedHome ? url(world.storedHome) : null;

  const stored = parseStoredTabs(world.stored);
  const storedHome = home ? parseNotesLocation(home.pathname, home.search, home.hash) : null;

  return routes.map((address) => ({
    label:
      address === world.address
        ? "the vault name arrives"
        : `the vault name arrives with the address ${address}`,
    event: {
      type: "vaultNamed",
      vault: VAULT,
      stored,
      storedHome,
      ...routeOf(address),
    },
  }));
}

const STORED_PAGE_Q_AND_NOTE_A = serializeTabs([
  { id: "home", kind: "home" },
  { id: "view:plan.q", kind: "view", viewId: "plan.q", title: "Q", viewParams: "sort=saved" },
  { id: "note:a.md", kind: "note", path: "a.md", dirty: false, presentation: "saved" },
]);

const TABS: Scope = {
  addresses: [
    "/notes",
    "/notes?note=a.md",
    "/notes?note=b.md",
    "/notes?view=plan.p",
    "/notes?view=plan.q",
  ],
  // Changes is unavailable here, so starting there sends the address Home.
  starts: [
    "/notes",
    "/notes?note=a.md",
    "/notes?view=plan.p",
    "/notes?view=plan.q",
    "/notes/modified",
  ],
  notes: ["a.md", "b.md"],
  views: ["plan.p", "plan.q"],
  stored: STORED_PAGE_Q_AND_NOTE_A,
};

const SEARCHES: Scope = {
  addresses: ["/notes", "/notes?note=a.md", "/notes?view=plan.q", SEARCH, SEARCH_NOTES],
  starts: ["/notes", SEARCH],
  notes: ["a.md"],
  views: ["plan.q"],
  stored: serializeTabs([
    { id: "home", kind: "home" },
    {
      id: "search-tab:1",
      kind: "search",
      query: "x",
      filters: DEFAULT_SEARCH_FILTERS,
      scrollTop: 123,
    },
  ]),
};

const addresses = new Map(
  [...TABS.addresses, ...SEARCHES.addresses, ...WRITTEN].map((address) => {
    const parsed = url(address);

    return [
      address,
      {
        url: parsed,
        key: urlKey(parsed),
        location: parseNotesLocation(parsed.pathname, parsed.search, parsed.hash),
      },
    ];
  }),
);

/** The note, view, or search tab an address shows, if any. */
function shownId(address: string): string | null {
  const location = addresses.get(address)?.location;

  if (location?.note) return `note:${location.note}`;

  if (location?.view) return `view:${location.view}`;

  return location?.searchTabID ?? null;
}

/** The tab the address shows carries the address's own presentation and view params. */
function carriesAddress(tab: Tab, location: NotesLocation): boolean {
  if (tab.kind !== "note" && tab.kind !== "view") return true;

  if ((tab.viewParams ?? null) !== (location.viewParams ?? null)) return false;

  return tab.kind === "view" || (tab.presentation ?? null) === (location.presentation ?? null);
}

function checkRules(world: World, writes: number): string[] {
  const { state } = world;
  const address = addresses.get(world.address);
  const broken: string[] = [];

  if (!address) return [`the address ${world.address} is outside the world`];
  const { location } = address;

  if (state.url !== address.key) broken.push("TabsFollowTheAddress");

  const shown = shownId(world.address);
  const shownTab = shown ? tabById(state, shown) : undefined;

  if (shown && !shownTab) broken.push("ShownTabIsOpen");

  if (shownTab && !carriesAddress(shownTab, location)) broken.push("ShownTabCarriesAddress");

  if (!shown && state.tabs.some(isPageTab)) broken.push("HomeHasNoPage");

  if (state.vault.phase === "loaded" && world.stored !== serialize(state.tabs)) {
    broken.push("StorageMatchesTabs");
  }

  if (writes > 1) broken.push("OneAddressWritePerStep");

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

function explore(scope: Scope) {
  const starts = scope.starts.flatMap((address) =>
    [null, scope.stored].flatMap((stored) => [
      start(address, stored, false),
      start(address, stored, true),
    ]),
  );

  const seen = new Map<string, Visit>();
  let steps = 0;

  for (const visit of starts) {
    const id = key(visit.world);

    if (seen.has(id)) continue;
    seen.set(id, visit);
  }

  for (const [id, { world }] of seen) {
    const moves = enabled(world, scope);

    if (world.state.vault.phase === "waiting") {
      moves.push(...vaultLoads(world, [world.address, ...scope.addresses]));
    }

    for (const move of moves) {
      const { world: next, broken } = apply(world, move);
      steps += 1;

      if (broken.length > 0) {
        expect.fail(`${broken.join(", ")} breaks after:\n${trace(seen, id, move.label)}`);
      }

      const nextId = key(next);

      if (!seen.has(nextId)) {
        seen.set(nextId, { world: next, parent: id, label: move.label });
      }
    }
  }

  return { states: seen.size, steps };
}

/**
 * The hook's first layout effect: it applies the address, or with the vault
 * name already known, names the vault with that address.
 */
function start(address: string, stored: string | null, named: boolean): Visit {
  const mounted: World = {
    state: initialState(url(address), false, false, 1),
    address,
    stored,
    storedHome: null,
    left: noClosedTabs,
    acted: false,
    named: false,
  };

  const label = `start at ${address} with ${stored ? "tabs in storage" : "empty storage"}`;

  if (!named) return { world: changeAddress(mounted, address).world, parent: null, label };
  const [load] = vaultLoads(mounted, [address]);
  const { world, broken } = apply(mounted, load);

  if (broken.length > 0) {
    expect.fail(`${broken.join(", ")} breaks after:\n0. ${label} and the vault name known`);
  }

  return { world, parent: null, label: `${label} and the vault name known` };
}

describe("note tabs machine", () => {
  it("keeps every rule on every step of the bounded tabs world", () => {
    const { states, steps } = explore(TABS);

    expect(states).toBeGreaterThan(10_000);
    expect(steps).toBeGreaterThan(states);
  }, 120_000);

  it("keeps every rule on every step of the bounded searches world", () => {
    const { states, steps } = explore(SEARCHES);

    expect(states).toBeGreaterThan(1_000);
    expect(steps).toBeGreaterThan(states);
  }, 60_000);
});
