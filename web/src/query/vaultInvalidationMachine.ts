// Pure state machine behind VaultInvalidationBridge. The bridge runs the
// commands; this module decides them. Checked against the TLA+ model in
// docs/efforts/2026-12-06-09-32-web-controller-state-machines/materials/vault-invalidation.

export type Timer = "indexWindow" | "graphRefresh";

export type State = {
  // "connecting": no open and no failure yet, so the first open is page load.
  // "down": a failure was seen, so the next open must refresh everything.
  readonly stream: "connecting" | "open" | "down";
  // "quiet": the window timer is armed with nothing waiting.
  // "pending": the window timer is armed and an index event arrived inside it.
  readonly index: "idle" | "quiet" | "pending";
  // "scheduled": the graph timer is armed for index events the graph has not seen.
  readonly graph: "current" | "scheduled";
};

export type Event =
  | { readonly type: "streamOpened" }
  | { readonly type: "streamFailed" }
  | { readonly type: "indexEvent" }
  | { readonly type: "validationEvent" }
  | { readonly type: "timerFired"; readonly timer: Timer };

export type Command =
  | { readonly type: "advanceIndexRevision" }
  | { readonly type: "refetchIndex" }
  | { readonly type: "refetchValidation" }
  | { readonly type: "refreshGraph" }
  | { readonly type: "refreshAll" }
  | { readonly type: "startTimer"; readonly timer: Timer }
  | { readonly type: "cancelTimer"; readonly timer: Timer };

export const initialState: State = { stream: "connecting", index: "idle", graph: "current" };

const start = (timer: Timer): Command => ({ type: "startTimer", timer });

export function step(state: State, event: Event): readonly [State, readonly Command[]] {
  switch (event.type) {
    case "streamOpened": {
      const advance: Command = { type: "advanceIndexRevision" };

      if (state.stream === "connecting") return [{ ...state, stream: "open" }, [advance]];

      // The full refresh covers every index event so far, so the window keeps
      // running empty and the graph has nothing left to catch up on.
      const commands: Command[] = [advance, { type: "refreshAll" }];

      if (state.graph === "scheduled")
        commands.push({ type: "cancelTimer", timer: "graphRefresh" });

      return [
        {
          stream: "open",
          index: state.index === "pending" ? "quiet" : state.index,
          graph: "current",
        },
        commands,
      ];
    }

    case "streamFailed":
      return [{ ...state, stream: "down" }, []];

    case "indexEvent": {
      const commands: Command[] = [{ type: "advanceIndexRevision" }];
      let { index } = state;

      if (index === "idle") {
        commands.push({ type: "refetchIndex" }, start("indexWindow"));
        index = "quiet";
      } else {
        index = "pending";
      }

      if (state.graph === "current") commands.push(start("graphRefresh"));

      return [{ ...state, index, graph: "scheduled" }, commands];
    }

    case "validationEvent":
      return [state, [{ type: "refetchValidation" }]];

    case "timerFired":
      if (event.timer === "graphRefresh") {
        return [{ ...state, graph: "current" }, [{ type: "refreshGraph" }]];
      }

      if (state.index === "pending") {
        return [{ ...state, index: "quiet" }, [{ type: "refetchIndex" }, start("indexWindow")]];
      }

      return [{ ...state, index: "idle" }, []];
  }
}
