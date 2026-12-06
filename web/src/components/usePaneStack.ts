import { useEffect, useMemo, useState } from "react";

import * as ontologyApi from "../api/client";
import { decodeJson, isJsonObject, isStringArray } from "../api/parse";
import type {
  NodeRef,
  NodeWorkspace,
  OntologyEditSessionResponse,
  StructuralNode,
} from "../api/types";
import { subscribeVaultIndexRevision } from "../query/vaultIndexRevision";
import { subscribeVaultEvents } from "../query/vaultEvents";
import { editSessionFingerprint } from "../staging/stagedQuery";
import { canonicalNodeRefKey } from "./nodeRef";
import { subscribeNodeEvents } from "./nodeEventHub";
import {
  initialState,
  paneState,
  step,
  workspaceOf,
  type Command,
  type Event,
  type Pane,
  type PaneState,
  type ReadId,
  type State,
  type Target,
} from "./paneStackMachine";

export type { PaneState } from "./paneStackMachine";

export function targetRefForNode(node: StructuralNode): string | NodeRef {
  if (node.locator === "FILE") return node.notePath;

  return {
    notePath: node.notePath,
    fragment: node.fragment || undefined,
    nodeId: node.nodeId || undefined,
    structuralFingerprint: node.structuralFingerprint || undefined,
    kind: node.locator === "EMBEDDED" ? "EMBEDDED" : "SECTION",
  };
}

type PaneStackHandle = {
  paneStack: PaneState[];
  /** Open the root pane; reopening the target it already shows does nothing. */
  openRootPane: (target: Target) => Promise<void>;
  /** Read a failed or deleted pane's own node again. */
  retryPane: (paneID: string) => void;
  /**
   * Follow the browser URL: show the pane for `want`, closing the panes above
   * it or pushing it on top. `null` names the bare note. A push waits for the
   * root's content, so call it again after every render that changes the stack.
   */
  followUrl: (want: Target | null) => void;
  closePaneAt: (index: number) => void;
};

type Runner = Omit<PaneStackHandle, "paneStack"> & {
  dispatch: (event: Event) => Promise<void>;
  getState: () => State;
  subscribe: (listener: () => void) => () => void;
  /** Abort every read; `resume` starts them again. */
  suspend: () => void;
  resume: () => void;
};

// Holds the one current state, executes the machine's commands, and turns
// read completions into events.
function createRunner(): Runner {
  let state = initialState;
  let suspended = false;
  const listeners = new Set<() => void>();
  const reads = new Map<ReadId, AbortController>();

  const read = async ({ read: id, target, session }: Extract<Command, { type: "read" }>) => {
    const controller = new AbortController();
    reads.set(id, controller);
    let settled: Event;

    try {
      const workspace = await ontologyApi.getNodeWorkspace(target, {
        editSession: session,
        signal: controller.signal,
      });

      settled = { type: "readSucceeded", read: id, workspace };
    } catch (error) {
      const message = error instanceof Error ? error.message : "Failed to load note";
      settled = { type: "readFailed", read: id, error: message };
    }

    if (controller.signal.aborted) return;
    reads.delete(id);
    void dispatch(settled);
  };

  const dispatch = (event: Event): Promise<void> => {
    const [next, commands] = step(state, event);
    const settled: Promise<void>[] = [];
    const changed = next !== state;
    state = next;

    for (const command of commands) {
      if (command.type === "read") {
        settled.push(read(command));
      } else {
        reads.get(command.read)?.abort();
        reads.delete(command.read);
      }
    }

    if (changed) listeners.forEach((listener) => listener());

    return Promise.all(settled).then(() => {});
  };

  return {
    dispatch,
    getState: () => state,
    subscribe: (listener) => {
      listeners.add(listener);

      return () => listeners.delete(listener);
    },
    suspend: () => {
      suspended = true;
      reads.forEach((controller) => controller.abort());
      reads.clear();
    },
    resume: () => {
      if (!suspended) return;
      suspended = false;
      void dispatch({ type: "resumed" });
    },
    openRootPane: (target) => dispatch({ type: "opened", target }),
    retryPane: (pane) => void dispatch({ type: "retryPressed", pane }),
    followUrl: (want) => void dispatch({ type: "urlChanged", want }),
    closePaneAt: (from) => void dispatch({ type: "closed", from }),
  };
}

// Readers compare panes by identity, so an unchanged pane keeps its PaneState.
const PANE_STATES = new WeakMap<Pane, PaneState>();

function describe(pane: Pane): PaneState {
  let described = PANE_STATES.get(pane);

  if (!described) {
    described = paneState(pane);
    PANE_STATES.set(pane, described);
  }

  return described;
}

function subscribedRefs(panes: readonly Pane[]): NodeRef[] {
  const refs = new Map<string, NodeRef>();

  for (const pane of panes) {
    const ref = workspaceOf(pane.view)?.node?.ref;

    if (ref) refs.set(canonicalNodeRefKey(ref), ref);
  }

  return [...refs.values()];
}

/**
 * `savedWorkspaces` are the workspaces the last save returned; after a save the
 * session clears and touched panes take these instead of re-reading an index
 * that has not caught up with the written files. The stack follows `url`, the
 * target the browser URL names (null for the bare note), after every render;
 * leave it undefined to call `followUrl` instead.
 */
export function usePaneStack(
  editSession?: OntologyEditSessionResponse | null,
  savedWorkspaces: NodeWorkspace[] = NO_WORKSPACES,
  url?: Target | null,
): PaneStackHandle {
  const [runner] = useState(createRunner);
  // React state rather than useSyncExternalStore, so a read that settles asks
  // for the same render priority 128679924's setState did and batches with
  // what else lands before React renders.
  const [state, setState] = useState(runner.getState);

  useEffect(() => {
    const sync = () => setState(runner.getState());

    sync();

    return runner.subscribe(sync);
  }, [runner]);

  const paneStack = useMemo(() => state.panes.map(describe), [state.panes]);

  const subscriptionKey = useMemo(
    () => JSON.stringify(subscribedRefs(state.panes).map(canonicalNodeRefKey).sort()),
    [state.panes],
  );

  const fingerprint = editSessionFingerprint(editSession ?? null);

  useEffect(() => {
    void runner.dispatch({
      type: "sessionChanged",
      fingerprint,
      session: editSession ?? null,
      savedWorkspaces,
    });
  }, [editSession, fingerprint, runner, savedWorkspaces]);

  // 128679924 ran the edit session's effect, then its index retry, then
  // NoteTab's URL follow, which matched the stack as rendered: a pane the
  // retry re-spelled kept its old name for that follow. So the URL goes after
  // the session and before the retry.
  useEffect(() => {
    if (url !== undefined) runner.followUrl(url);
  }, [runner, url, state.panes]);

  useEffect(() => {
    void runner.dispatch({ type: "rendered" });
  }, [runner, state]);

  useEffect(
    () =>
      subscribeVaultIndexRevision(() => {
        void runner.dispatch({ type: "indexAdvanced" });
      }),
    [runner],
  );

  useEffect(
    () =>
      subscribeVaultEvents((event) => {
        if (event.event !== "node.changed") return;
        const data = decodeJson(event.data, isJsonObject)?.data;

        if (!isJsonObject(data) || !isStringArray(data.paths)) return;
        void runner.dispatch({ type: "noteFilesChanged", paths: data.paths });
      }),
    [runner],
  );

  useEffect(() => {
    const refs = subscribedRefs(runner.getState().panes);

    if (refs.length === 0) return;

    return subscribeNodeEvents(refs, (event) => {
      void runner.dispatch(
        event.kind === "node.deleted"
          ? { type: "nodeDeleted", ref: event.ref }
          : { type: "nodeChanged", ref: event.ref, canonicalRef: event.canonicalRef },
      );
    });
  }, [runner, subscriptionKey]);

  // StrictMode and Activity tear effects down and set them up again; the
  // teardown aborts every read and the setup starts them over.
  useEffect(() => {
    runner.resume();

    return runner.suspend;
  }, [runner]);

  return {
    paneStack,
    openRootPane: runner.openRootPane,
    retryPane: runner.retryPane,
    followUrl: runner.followUrl,
    closePaneAt: runner.closePaneAt,
  };
}

const NO_WORKSPACES: NodeWorkspace[] = [];
