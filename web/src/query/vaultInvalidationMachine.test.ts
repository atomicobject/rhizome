// @vitest-environment node

import { describe, expect, it } from "vitest";

import { initialState, step, type Event, type State, type Timer } from "./vaultInvalidationMachine";

// Explores every reachable state of the machine together with the timers its
// commands armed and what the client has not refetched yet, and checks the
// rules from the TLA+ model on each step. No DOM, no clock.
type World = {
  state: State;
  armed: ReadonlySet<Timer>;
  indexBehind: boolean; // an index event arrived that no index refetch covered
  graphBehind: boolean; // an index event arrived that no graph refresh covered
};

const key = (w: World) =>
  JSON.stringify([w.state, [...w.armed].sort(), w.indexBehind, w.graphBehind]);

function apply(world: World, event: Event): World {
  const [state, commands] = step(world.state, event);
  const armed = new Set(world.armed);
  let { indexBehind, graphBehind } = world;

  if (event.type === "timerFired") armed.delete(event.timer);

  if (event.type === "indexEvent") {
    indexBehind = true;
    graphBehind = true;
  }

  for (const command of commands) {
    switch (command.type) {
      case "startTimer":
        expect(armed.has(command.timer), `${command.timer} started twice`).toBe(false);
        armed.add(command.timer);
        break;
      case "cancelTimer":
        expect(armed.delete(command.timer), `${command.timer} cancelled while idle`).toBe(true);
        break;
      case "refetchIndex":
        expect(indexBehind, "index refetch with nothing new").toBe(true);
        indexBehind = false;
        break;
      case "refreshGraph":
        expect(graphBehind, "graph refresh with nothing new").toBe(true);
        graphBehind = false;
        break;
      case "refreshAll":
        indexBehind = false;
        graphBehind = false;
        break;
      case "advanceIndexRevision":
      case "refetchValidation":
        break;
    }
  }

  return { state, armed, indexBehind, graphBehind };
}

function enabled(world: World): Event[] {
  const events: Event[] = [
    { type: "streamOpened" },
    { type: "streamFailed" },
    { type: "indexEvent" },
    { type: "validationEvent" },
  ];

  for (const timer of world.armed) events.push({ type: "timerFired", timer });

  return events;
}

function checkRules({ state, armed, indexBehind, graphBehind }: World) {
  expect(armed.has("indexWindow")).toBe(state.index !== "idle");

  expect(armed.has("graphRefresh")).toBe(state.graph === "scheduled");

  // Coalescing never drops the last event: a pending window refetch holds it.
  if (indexBehind) expect(state.index).toBe("pending");

  // An index event the graph has not seen keeps the graph timer armed. Elapsed
  // time is the bridge tests' job; any armed timer may fire next here.
  if (graphBehind) expect(state.graph).toBe("scheduled");
}

describe("vault invalidation machine", () => {
  it("keeps every rule in every reachable state", () => {
    const start: World = {
      state: initialState,
      armed: new Set(),
      indexBehind: false,
      graphBehind: false,
    };

    const seen = new Map([[key(start), start]]);
    const queue = [start];

    for (let world = queue.shift(); world; world = queue.shift()) {
      checkRules(world);

      for (const event of enabled(world)) {
        const next = apply(world, event);

        if (!seen.has(key(next))) {
          seen.set(key(next), next);
          queue.push(next);
        }
      }
    }

    expect(seen.size).toBeGreaterThan(10);
  });

  it("refreshes everything on the first open after a failure, and not on page load", () => {
    const [opened, pageLoad] = step(initialState, { type: "streamOpened" });
    expect(pageLoad).toEqual([{ type: "advanceIndexRevision" }]);

    const [down] = step(initialState, { type: "streamFailed" });
    const [, afterOutage] = step(down, { type: "streamOpened" });
    expect(afterOutage).toContainEqual({ type: "refreshAll" });

    const [, reopened] = step(opened, { type: "streamOpened" });
    expect(reopened).toContainEqual({ type: "refreshAll" });
  });
});
