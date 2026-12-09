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

type Outcome = {
  world: World;
  /** Tabs on screen that the vault name's arrival removed. */
  lost: string[];
  /** Tabs from `left` that the vault name's arrival brought back. */
  revived: string[];
  /** After the user worked in the strip: tabs whose screen copy the vault name's arrival replaced. */
  unkept: string[];
  /** Otherwise: stored tabs the screen also had that did not come back as storage has them. */
  unrestored: string[];
  /** Tabs whose placeholder title the load kept over the stored one. */
  unfilled: string[];
  /** Searches the load gave another scroll than the old hook did. */
  misscrolled: string[];
  /** The most address writes one machine step asked for. */
  writes: number;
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

function apply(world: World, { event }: Step): Outcome {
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

  const before = ids(screen);
  const after = ids(next.state);

  // What left the strip before the load, counting what the load's own address closed.
  const leftBefore = new Set([
    ...world.left,
    ...[...ids(world.state)].filter((id) => !before.has(id)),
  ]);

  const resets = next.state.vault.phase === "loaded" || event.type === "vaultNameLost";
  const copyIn = (state: State, id: string) => state.tabs.find((tab) => tab.id === id);
  const stored = loads ? event.stored : [];
  const shown = shownId(next.address);

  // Tabs the screen showed at the load that are still on the strip, with the copy kept.
  const kept = [...before].flatMap((id) => {
    const restored = copyIn(next.state, id);

    return restored ? [{ id, restored }] : [];
  });

  // Kept tabs with the copy the screen showed and the stored copy that was not closed.
  const placeheld = loads
    ? kept.flatMap(({ id, restored }) => {
        const copy = copyIn(screen, id);
        const saved = leftBefore.has(id) ? undefined : stored.find((tab) => tab.id === id);

        return copy ? [{ id, copy, saved, restored }] : [];
      })
    : [];

  return {
    world: {
      ...next,
      left: resets
        ? new Set()
        : new Set([...leftBefore, ...[...before].filter((id) => !after.has(id))]),
      acted: !resets && (world.acted || USER_COMMANDS.has(event.type)),
      named: world.named || next.state.vault.phase === "loaded",
    },
    lost: loads ? [...before].filter((id) => !after.has(id)) : [],
    revived: loads ? [...after].filter((id) => !before.has(id) && leftBefore.has(id)) : [],
    unkept:
      loads && world.acted
        ? kept.flatMap(({ id, restored }) => {
            const copy = copyIn(screen, id);

            return copy && !sameShown(copy, restored) ? [id] : [];
          })
        : [],
    unrestored:
      loads && !world.acted
        ? kept.flatMap(({ id, restored }) => {
            const saved = stored.find((tab) => tab.id === id);

            return saved && id !== shown && !leftBefore.has(id) && !sameShown(saved, restored)
              ? [id]
              : [];
          })
        : [],
    unfilled: placeheld.flatMap(({ id, copy, saved, restored }) =>
      saved && placeholderTitle(copy) && titleOf(restored) !== titleOf(saved) ? [id] : [],
    ),
    // The old hook's rule for a search on screen that stays the same search:
    // before the first load a user command let the screen's copy win, scroll
    // included. Otherwise, and after any drop, the search took storage's
    // scroll for the same search under the same id, the screen's when storage
    // lacked it (or had it closed while waiting). A search the load's own address opens or
    // renames starts where the address puts it.
    misscrolled: placeheld.flatMap(({ id, restored }) => {
      const shown = copyIn(world.state, id);

      if (!shown || identityOf(shown) === null || identityOf(shown) !== identityOf(restored)) {
        return [];
      }

      const saved = stored.find(
        (tab) => tab.id === id && !leftBefore.has(id) && identityOf(tab) === identityOf(restored),
      );

      const source = world.acted && !world.named ? shown : (saved ?? shown);

      return scrollOf(restored) === scrollOf(source) ? [] : [id];
    }),
    writes,
  };
}

const routeOf = (address: string) => ({ url: url(address), changesAvailable: false });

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

  const shown = state.tabs.find((tab) => tab.id === activeIdOf(state));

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

function vaultNamed(world: World, address = world.address): Step {
  const home = world.storedHome ? url(world.storedHome) : null;

  return {
    label:
      address === world.address
        ? "the vault name arrives"
        : `the vault name arrives with the address ${address}`,
    event: {
      type: "vaultNamed",
      vault: VAULT,
      stored: parseStoredTabs(world.stored),
      storedHome: home ? parseNotesLocation(home.pathname, home.search, home.hash) : null,
      ...routeOf(address),
    },
  };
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

function checkRules(outcome: Outcome): string[] {
  const { world, lost, revived, unkept, unrestored, unfilled, misscrolled, writes } = outcome;
  const { state } = world;
  const address = addresses.get(world.address);
  const broken: string[] = [];

  if (!address) return [`the address ${world.address} is outside the world`];
  const { location } = address;
  const open = ids(state);

  if (state.url !== address.key) broken.push("TabsFollowTheAddress");

  const shown = shownId(world.address);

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

  if (unkept.length > 0) broken.push("LoadKeepsWorkedStrip");

  if (unrestored.length > 0) broken.push("LoadRestoresUntouchedTab");

  if (unfilled.length > 0) broken.push("LoadFillsPlaceholdersFromStorage");

  if (misscrolled.length > 0) broken.push("LoadScrollsAsTheOldHook");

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
  const queue: string[] = [];
  let steps = 0;

  for (const visit of starts) {
    const id = key(visit.world);

    if (seen.has(id)) continue;
    seen.set(id, visit);
    queue.push(id);
  }

  for (const id of queue) {
    const { world } = seen.get(id) ?? { world: null };

    if (!world) continue;
    const moves = enabled(world, scope);

    if (world.state.vault.phase === "waiting") {
      moves.push(
        ...[world.address, ...scope.addresses].map((address) => vaultNamed(world, address)),
      );
    }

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
    left: new Set(),
    acted: false,
    named: false,
  };

  const label = `start at ${address} with ${stored ? "tabs in storage" : "empty storage"}`;

  if (!named) return { world: changeAddress(mounted, address).world, parent: null, label };
  const outcome = apply(mounted, vaultNamed(mounted));
  const broken = checkRules(outcome);

  if (broken.length > 0) {
    expect.fail(`${broken.join(", ")} breaks after:\n0. ${label} and the vault name known`);
  }

  return { world: outcome.world, parent: null, label: `${label} and the vault name known` };
}

describe("note tabs machine", () => {
  // About half a minute on a laptop; a GitHub runner has taken a minute and a half.
  it("keeps every rule on every step of the bounded tabs world", () => {
    const { states, steps } = explore(TABS);

    expect(states).toBeGreaterThan(10_000);
    expect(steps).toBeGreaterThan(states);
  }, 180_000);

  it("keeps every rule on every step of the bounded searches world", () => {
    const { states, steps } = explore(SEARCHES);

    expect(states).toBeGreaterThan(1_000);
    expect(steps).toBeGreaterThan(states);
  }, 60_000);
});
