import { useEffect, useMemo, useState, useSyncExternalStore } from "react";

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
  findPane,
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
  /** Load `target` into a pane in place. */
  loadPane: (paneID: string, target: Target) => Promise<void>;
  /** Read a failed or deleted pane's own node again. */
  retryPane: (paneID: string) => void;
  /**
   * Follow the browser URL: show the pane for `want`, closing the panes above
   * it or pushing it on top. `null` names the bare note. Waits for the root.
   */
  followUrl: (want: Target | null) => void;
  /**
   * Return the index of a pane through `sourceIndex + 1` that serves `target`,
   * or truncate after `sourceIndex` and push a new pane. Fragments count, so
   * drilling into a section of the source note opens a distinct pane.
   */
  focusOrPushNodeFromIndex: (
    sourceIndex: number,
    target: Target,
  ) => { index: number; pushed: boolean };
  closePaneAt: (index: number) => void;
};

type Runner = Omit<PaneStackHandle, "paneStack"> & {
  dispatch: (event: Event) => Promise<void>;
  getState: () => State;
  subscribe: (listener: () => void) => () => void;
  abortAll: () => void;
};

// Holds the one current state, executes the machine's commands, and turns
// read completions into events.
function createRunner(): Runner {
  let state = initialState;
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
    abortAll: () => {
      reads.forEach((controller) => controller.abort());
      reads.clear();
    },
    openRootPane: (target) => dispatch({ type: "opened", target }),
    loadPane: (pane, target) => dispatch({ type: "loadRequested", pane, target }),
    retryPane: (pane) => void dispatch({ type: "retryPressed", pane }),
    followUrl: (want) => void dispatch({ type: "urlChanged", want }),
    focusOrPushNodeFromIndex: (from, target) => {
      const existing = findPane(state.panes, target, from + 2);

      if (existing >= 0) return { index: existing, pushed: false };
      void dispatch({ type: "drilled", from, target });

      return { index: from + 1, pushed: true };
    },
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
 * that has not caught up with the written files.
 */
export function usePaneStack(
  editSession?: OntologyEditSessionResponse | null,
  savedWorkspaces: NodeWorkspace[] = NO_WORKSPACES,
): PaneStackHandle {
  const [runner] = useState(createRunner);
  const state = useSyncExternalStore(runner.subscribe, runner.getState);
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

  useEffect(() => () => runner.abortAll(), [runner]);

  return {
    paneStack,
    openRootPane: runner.openRootPane,
    loadPane: runner.loadPane,
    retryPane: runner.retryPane,
    followUrl: runner.followUrl,
    focusOrPushNodeFromIndex: runner.focusOrPushNodeFromIndex,
    closePaneAt: runner.closePaneAt,
  };
}

const NO_WORKSPACES: NodeWorkspace[] = [];
