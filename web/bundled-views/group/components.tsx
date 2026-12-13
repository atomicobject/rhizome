// React pieces the group views share. Styling lives in group.css.
//
// - GroupPage: loading, missing, and error states around a ready model.
// - GroupFrame: the facts strip or the group's state line, with blocks that
//   load on their own.
// - GroupFacts: the strip under the host's title (records, members, issues,
//   last change, guide, truncation, a failed refresh), with view-specific
//   text on the left.
// - RecordMark, RecordTitle, LifecycleLabel, LifecycleCounts, IssueCount,
//   LinkedTitles, Dash: record- and member-level atoms.
// - openRecord(record), openMemberIssues(member): navigation helpers.
import {
  Dash,
  StatusMark,
  openCollection,
  openIssues,
  openNode,
  openNote,
  orderedEnumValues,
} from "@rhizome/kit";
import { createContext, useContext, type ReactNode } from "react";

import "./group.css";
import "./briefing.css";
import "./briefing-guide.css";
import { LastChanged, NoIssues, ValidationFreshness } from "./validation-freshness.tsx";
import { RECORD_CAP } from "./api.ts";
import type { GroupModelState } from "./load.ts";
import {
  lifecycleValue,
  memberLabel,
  type GroupModel,
  type GroupRecord,
  type LinkedNote,
  type Member,
} from "./model.ts";

export function openRecord(record: GroupRecord) {
  openNode(record.ref);
}

/**
 * Open two records as two tabs. Activating a tab hides this frame, so the
 * first opens beside and the second, sent last, takes focus.
 */
export function openPair([first, second]: readonly [GroupRecord, GroupRecord]) {
  openNode(first.ref, { beside: true });
  openNode(second.ref);
}

export function openMemberIssues(member: Member) {
  openIssues({ kind: member.kind, key: member.name });
}

/** Why the last refresh failed while an earlier model stays on screen; read by GroupFacts. */
const RefreshError = createContext<Error | null>(null);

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
        <RefreshError.Provider value={state.refreshError}>
          {children(state.model)}
        </RefreshError.Provider>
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

/** The state line for a group that is not ready: loading, missing, or failed with a retry. */
function GroupStateLine({ state }: { state: Exclude<GroupModelState, { status: "ready" }> }) {
  const text = STATE_TEXT.group;

  if (state.status === "error")
    return (
      <p className="gv-state" role="alert">
        {text.failed}: {state.error.message}{" "}
        <button type="button" className="gv-link" onClick={state.retry}>
          Retry
        </button>
      </p>
    );

  // Loading takes the facts strip's place and size, so the facts replace it
  // without moving the blocks below.
  if (state.status === "loading")
    return (
      <div className="gv-facts">
        <span className="gv-facts-note gv-facts-loading" role="status">
          {text.loading}
        </span>
      </div>
    );

  return (
    <p className="gv-state" role="status">
      {state.name === null ? text.outside : text.missing(state.name)}
    </p>
  );
}

/**
 * The frame of a group page whose blocks load on their own: the facts strip
 * once the group loads, its loading or failure line until then, and the
 * blocks at once. A missing group shows only its line.
 */
export function GroupFrame({
  state,
  warningsOnly = false,
  children,
}: {
  state: GroupModelState;
  /** Show the strip only for a failed refresh or truncated records, as the guide Briefings do. */
  warningsOnly?: boolean;
  children: ReactNode;
}) {
  const ready = state.status === "ready";

  // The blocks keep one place in the tree, so they stay mounted, with their
  // own reads, when the facts arrive.
  return (
    <main className="gv-page" aria-busy={(ready && state.refreshing) || undefined}>
      <RefreshError.Provider value={ready ? state.refreshError : null}>
        {ready ? (
          <GroupFacts model={state.model} warningsOnly={warningsOnly} />
        ) : warningsOnly && state.status === "loading" ? null : (
          <GroupStateLine state={state} />
        )}
        {state.status !== "missing" && children}
      </RefreshError.Provider>
    </main>
  );
}

export { Dash };

/**
 * The record's lifecycle mark, a plain square for a member without a
 * lifecycle, or an empty slot when the record has no lifecycle value.
 */
export function RecordMark({ member, record }: { member: Member; record: GroupRecord }) {
  if (!member.lifecycle) return <span className="gv-square" aria-hidden="true" />;
  const value = lifecycleValue(member, record);

  if (value === null) return <span className="gv-mark-slot" aria-hidden="true" />;

  return (
    <StatusMark value={value} values={member.lifecycle.values} hideLabel className="gv-mark" />
  );
}

/** The record's lifecycle value with its label, or a dash. */
export function LifecycleLabel({ member, record }: { member: Member; record: GroupRecord }) {
  const value = lifecycleValue(member, record);

  if (!member.lifecycle || value === null) return <Dash />;

  return <StatusMark value={value} values={member.lifecycle.values} />;
}

/** A record title that opens the record. */
export function RecordTitle({ record }: { record: GroupRecord }) {
  return (
    <button
      type="button"
      className="gv-record link-quiet link-title"
      onClick={() => openRecord(record)}
    >
      {record.title}
    </button>
  );
}

/** A record's issue count that opens its issues; nothing when it has none. */
export function IssueCount({ record }: { record: GroupRecord }) {
  if (record.issueCount === 0) return null;

  return (
    <button
      type="button"
      className="gv-issues"
      onClick={() => openIssues({ kind: "note", key: record.ref.notePath })}
    >
      {record.issueCount} {record.issueCount === 1 ? "issue" : "issues"}
    </button>
  );
}

/** Link targets as titles that open them. */
export function LinkedTitles({ notes }: { notes: readonly LinkedNote[] }) {
  if (!notes.length) return <Dash />;

  return (
    <span className="gv-clamp">
      {notes.map((note, index) => (
        <span key={note.path}>
          {index > 0 && ", "}
          <button
            type="button"
            className="gv-link link-secondary"
            onClick={() => openNote(note.path)}
          >
            {note.title}
          </button>
        </span>
      ))}
    </span>
  );
}

/** How many of a member's records hold each lifecycle value, in lifecycle order. */
export function LifecycleCounts({ member }: { member: Member }) {
  if (!member.lifecycle) return null;
  const { values } = member.lifecycle;
  const counts = new Map<string, number>();

  for (const record of member.records) {
    const value = lifecycleValue(member, record);

    if (value !== null && value !== undefined)
      counts.set(String(value), (counts.get(String(value)) ?? 0) + 1);
  }

  const present = orderedEnumValues(values).filter((value) => counts.has(value.name));

  if (!present.length) return null;

  return (
    <span className="gv-counts">
      {present.map((value) => (
        <span key={value.name}>
          <StatusMark value={value.name} values={values} />
          <span className="gv-num">{counts.get(value.name)}</span>
        </span>
      ))}
    </span>
  );
}

/**
 * The strip under the host's title: what the view shows, then the group's
 * facts. A `collection` strip leaves out counts and the guide, which
 * the type Briefing's Guide block shows.
 */
export function GroupFacts({
  model,
  collection = false,
  warningsOnly = false,
}: {
  model: GroupModel;
  collection?: boolean;
  /** Only a failed refresh or truncated records, or nothing. */
  warningsOnly?: boolean;
}) {
  const records = [...model.records.values()];
  const withIssues = records.filter((record) => record.issueCount > 0).length;
  const latest = Math.max(0, ...records.map((record) => record.updatedAt ?? 0));
  const truncated = model.members.filter((member) => member.truncated);
  const refreshError = useContext(RefreshError);

  if (warningsOnly) {
    if (!refreshError && !truncated.length) return null;

    return (
      <div className="gv-facts">
        {refreshError && (
          <span className="gv-facts-warn" role="status">
            Could not refresh: {refreshError.message}. Showing what loaded last.
          </span>
        )}
        {truncated.length > 0 && (
          <span className="gv-facts-warn" role="note">
            Showing the {RECORD_CAP} most recently changed records of each type;{" "}
            {truncated.map((member) => memberLabel(model, member, { plural: true })).join(", ")}{" "}
            {truncated.length === 1 ? "has" : "have"} more.
          </span>
        )}
      </div>
    );
  }

  return (
    <div className="gv-facts">
      <span className="gv-facts-list">
        {/* A group counts every note its member types hold, ambiguous notes
            included; Overview counts only typed records, so each names its scope. */}
        {!collection && (
          <span title="Every note of the group's types, notes with an ambiguous type included">
            <b>{records.length}</b> note
            {records.length === 1 ? "" : "s"}
          </span>
        )}
        {!collection && (
          <span>
            <b>{model.members.length}</b> {model.members.length === 1 ? "type" : "types"}
          </span>
        )}
        {withIssues ? (
          <span className="gv-bad">
            <b>{withIssues}</b> {withIssues === 1 ? "record" : "records"} with issues
          </span>
        ) : (
          <>
            <NoIssues />
            <ValidationFreshness />
          </>
        )}
        {latest > 0 && <LastChanged value={latest} />}
      </span>
      <span className="gv-facts-note">
        {model.guide && !collection && (
          <>
            Guide:{" "}
            <button
              type="button"
              className="gv-link"
              title={
                model.members.length > 1
                  ? `Shared by ${model.guide.sharedBy} of ${model.members.length} types`
                  : undefined
              }
              aria-description={
                model.members.length > 1
                  ? `Shared by ${model.guide.sharedBy} of ${model.members.length} types`
                  : undefined
              }
              onClick={() => openNote(model.guide?.path ?? "")}
            >
              {model.guide.title}
            </button>
          </>
        )}
      </span>
      {refreshError && (
        <span className="gv-facts-warn" role="status">
          Could not refresh: {refreshError.message}. Showing what loaded last.
        </span>
      )}
      {truncated.length > 0 && (
        <span className="gv-facts-warn" role="note">
          Showing the {RECORD_CAP} most recently changed records of each type;{" "}
          {truncated.map((member) => memberLabel(model, member, { plural: true })).join(", ")}{" "}
          {truncated.length === 1 ? "has" : "have"} more.
        </span>
      )}
    </div>
  );
}

/** A member's label as a button opening its collection. */
export function MemberHeading({ model, member }: { model: GroupModel; member: Member }) {
  return (
    <button type="button" className="gv-member" onClick={() => openCollection(member.name)}>
      {memberLabel(model, member, { plural: true })}
    </button>
  );
}
