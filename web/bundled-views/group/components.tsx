// React pieces the group views share. Styling lives in group.css.
import { openIssues } from "@rhizome/kit";
import type { ReactNode } from "react";

import "./group.css";
import type { GroupModelState } from "./load.ts";
import type { GroupModel, Member } from "./model.ts";

export function openMemberIssues(member: Member) {
  openIssues({ kind: member.kind, key: member.name });
}

const STATE_TEXT = {
  group: {
    loading: "Loading the group…",
    outside: "Open this view from a display group.",
    missing: (name: string) => `No display group named ${name}.`,
    failed: "Could not load the group",
  },
  collection: {
    loading: "Loading the collection…",
    outside: "Open this view from a type or interface.",
    missing: (name: string) => `No type or interface named ${name} in navigation.`,
    failed: "Could not load the collection",
  },
} as const;

/**
 * Renders `children` once the model is ready, and a plain state line otherwise,
 * worded for a display group or a type or interface `collection`.
 */
export function GroupPage({
  state,
  subject = "group",
  children,
}: {
  state: GroupModelState;
  subject?: keyof typeof STATE_TEXT;
  children: (model: GroupModel) => ReactNode;
}) {
  if (state.status === "ready") {
    return (
      <main className="gv-page" aria-busy={state.refreshing || undefined}>
        {children(state.model)}
      </main>
    );
  }

  const text = STATE_TEXT[subject];

  const message =
    state.status === "loading"
      ? text.loading
      : state.status === "missing"
        ? state.name === null
          ? text.outside
          : text.missing(state.name)
        : `${text.failed}: ${state.error.message}`;

  return (
    <main className="gv-page">
      <p className="gv-state" role={state.status === "error" ? "alert" : "status"}>
        {message}
      </p>
    </main>
  );
}
