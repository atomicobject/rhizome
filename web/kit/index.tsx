// @rhizome/kit: what a custom view needs from Rhizome. Everything here works
// the same whether the view is framed by the Notes workspace or opened at its
// own URL as a standalone tool.
import {
  useMutation,
  useQueryClient,
  type UseQueryOptions,
  type MutateOptions,
} from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { createRoot } from "react-dom/client";

import { executePublicViewWithGeneration, queryPublicGraphQLOperation } from "../src/api/client";
import type { JsonObject } from "../src/api/parse";
import type { PublicGraphQLError, PublicGraphQLExtensions } from "../src/api/publicGraphQLTypes";
import { recordResponse, shareResponse } from "./coverage";
import { frameGeneration } from "./generation";
import type { OntologyEditOp, ViewExecuteRequest, ViewExecuteResponse } from "../src/api/types";
import { remapCommittedEditOps } from "../src/components/editing/editSessionState";
import { DIRECT_READ, holdIndexRead } from "../src/query/indexHold";
import { postPhase, reportPhasesToHost } from "./experienceFrame";
import { startView, type ViewConfig, type ViewModule } from "./startView";
import { postToHost } from "./navigation";
import { useViewActive, useViewContext } from "./viewContext";

export { resolveRenderedLinkTarget } from "../src/lib/content";

export { getNodePreview } from "../src/api/client";

export { Diagram } from "./Diagram";

export { mermaid } from "./mermaid";

export * from "./viewContext";

export * from "./preferences";

export * from "./actions";

export { markReady, RETAINED_PAGES, useMarkReady } from "./experienceFrame";

export { RecordPage, type RecordPageProps } from "./record-page";

export { NODES_BATCH_MAX, readNodes, type ReadNodesResult, type UnresolvedRef } from "./read-nodes";

export {
  NodeLink,
  NoteLink,
  noteHref,
  openCollection,
  openIssues,
  openNode,
  openNote,
  openSearch,
  openView,
  sendToChat,
  usePageNavigation,
  type PageNavigation,
  type SendToChatOptions,
} from "./navigation";

export {
  getViewParams,
  setViewParams,
  subscribeViewParams,
  useViewLocation,
  useViewParams,
  type ViewLocation,
  type ViewParamDeclaration,
  type ViewParamKind,
  type ViewParams,
  type ViewParamsPatch,
  type ViewParamValue,
} from "./viewParams";

import {
  EXPERIENCE_FRAME_PARAM,
  EXPERIENCE_FRAME_VALUE,
  OPEN_NOTE_MESSAGE,
  VIEW_RENDERED_MESSAGE,
  type IssueGroupTarget,
  type IssueScope,
  type IssueTarget,
} from "../src/lib/customViewMessages";
import { useStagedQuery, type StagedSession } from "../src/staging/stagedQuery";
import {
  commitOps,
  embedded,
  setFieldOp,
  useEditWriter,
  type EditWriter,
  type FieldValue,
  type NodeTarget,
} from "./editSession";

export {
  EditSession,
  embedded,
  type EditMode,
  type FieldValue,
  type NodeTarget,
} from "./editSession";

export * from "./types";

export {
  useDisplayGroup,
  useDisplayGroups,
  useTypeColors,
  useTypeDocs,
  useValidationSummaries,
  validationScopeKey,
} from "./schemaData";

export type { IssueGroupTarget, IssueScope, IssueTarget };

export { ValidationCheck } from "../src/components/StatusMark";

export {
  StatusMark,
  isTerminalValue,
  orderedEnumValues,
  statusPosition,
  type StatusPosition,
} from "./statusMark";

export { HighlightProvider, RecordChip } from "./recordChip";

export {
  BarList,
  Count,
  Dash,
  DisclosureIcon,
  Fact,
  Facts,
  MoreToggle,
  Section,
  SectionBody,
  Segmented,
  sectionStatus,
  type BarListItem,
  type SectionStatus,
  type SegmentedOption,
} from "./layout";

export {
  Answer,
  Ask,
  Band,
  DayTile,
  Empty,
  Flag,
  Initials,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  Masthead,
  Names,
  Panel,
  PanelFind,
  PanelFooter,
  PanelGroup,
  PanelMessage,
  PanelRow,
  PanelSection,
  RecordLedger,
  Row,
  RowAction,
  useLedgerSelection,
  type LeafActionProps,
  type LeafFact,
  type LeafProps,
  type LedgerColumn,
  type LedgerProps,
  type LedgerSelection,
  type MarkFill,
  type MarkKind,
  type MastheadProps,
  type PanelRowProps,
  type RowProps,
} from "./ledger";

export { RelativeTime, sharedLabelPrefix, typeLabel } from "./format";

export { SendToChatButton, type SendToChatButtonProps } from "./sendToChatButton";

export { useFullWindow, type FullWindow } from "./fullWindow";

/** `openView` params that open a type's Table at only these note paths for one visit. */
export { recordsParams } from "../src/views/recordsFilter";

export {
  useViewHeader,
  type HeaderIcon,
  type ViewHeaderActionInput,
  type ViewHeaderInput,
  type ViewHeaderState,
  type ViewHeaderSwitchInput,
} from "./header";

export {
  citeTarget,
  type CiteTarget,
  type ElementInspection,
} from "../src/components/citations/citeDescriptor";

export type { ViewConfig, ViewModule } from "./startView";

export { OPEN_NOTE_MESSAGE };

export {
  responseGeneration,
  responseValidationGeneration,
  stampGeneration,
  truncation,
  typedRootCoverage,
  type Truncation,
  type TypedRootCoverage,
} from "./coverage";

/**
 * Run a read-only GraphQL query against the vault. Throws on GraphQL errors.
 * Waits while the index cannot answer it yet.
 */
export function graphql<TData>(query: string, variables?: JsonObject): Promise<TData> {
  return holdIndexRead(
    () => readGraphQL<TData>(query, variables, null),
    DIRECT_READ,
    () => undefined,
  );
}

/** A GraphQL error, as `useGraphQL` reports in `partialErrors`. */
export type GraphQLError = PublicGraphQLError;

const NO_ERRORS: readonly GraphQLError[] = [];

// GraphQL data is always an object.
function isWeakKey<T>(value: T): value is T & WeakKey {
  return typeof value === "object" && value !== null;
}

// The errors a partial read tolerated, by the data object they arrived with.
const toleratedErrors = new WeakMap<WeakKey, readonly GraphQLError[]>();

const partialErrorsOf = <TData,>(data: TData) =>
  (isWeakKey(data) && toleratedErrors.get(data)) || NO_ERRORS;

/**
 * Every error names a field inside a root field that still returned data,
 * such as a required field missing from one record. GraphQL nulls the failing
 * field, or its nearest nullable parent when the field is non-null, which can
 * be a whole record or list inside the root. A failed root or an error without
 * a path is not partial data.
 */
function insideRoots<TData>(
  data: TData | null | undefined,
  errors: readonly { path?: string[] }[],
) {
  if (data === undefined || data === null) return false;
  const roots = new Map(Object.entries(data));

  return errors.every(
    ({ path }) => path !== undefined && path.length >= 2 && roots.get(path[0]) != null,
  );
}

async function readGraphQL<TData>(
  query: string,
  variables: JsonObject | undefined,
  editSession: StagedSession,
  signal?: AbortSignal,
  partial = false,
): Promise<TData> {
  // An edit-session read is never cached by the server, but it still names
  // its generation, so it follows the same rule.
  const result = await frameGeneration.read(async () => {
    const response = await queryPublicGraphQLOperation<TData>(query, variables, undefined, {
      editSession,
      signal,
    });

    return {
      data: response,
      generation: response.extensions?.generation,
      validationGeneration: response.extensions?.validationGeneration,
    };
  }, signal);

  if (result.errors?.length && !(partial && insideRoots(result.data, result.errors))) {
    throw new Error(result.errors.map((error) => error.message).join("\n"));
  }

  if (result.data === undefined) throw new Error("GraphQL response had no data");

  if (result.errors?.length && isWeakKey(result.data))
    toleratedErrors.set(result.data, result.errors);

  recordResponse(result.data, result.extensions);

  return result.data;
}

/**
 * `useQuery` over `graphql`, reading through the edit session writes stage in,
 * so staged edits show before they are saved. The previous result stays on
 * screen while the session changes. Every query shares the "graphql" key prefix.
 */
export function useGraphQL<TData>(
  query: string,
  variables?: JsonObject,
  options?: Omit<UseQueryOptions<TData>, "queryKey" | "queryFn"> & {
    /** Display-only updater; Rhizome never guesses the shape of your query. */
    optimistic?: (data: TData, session: StagedSession) => TData;
    /**
     * Keep the data when every error lies inside a root field that returned
     * data, such as a record missing a required field. GraphQL nulls that
     * field, or its nearest nullable parent when the field is non-null, and
     * the tolerated errors are in `partialErrors`. A failed root field or an
     * error without a path still fails.
     */
    partial?: boolean;
  },
) {
  const { session, readLifecycle } = useEditWriter();
  const active = useViewActive();
  const { optimistic, partial = false, ...queryOptions } = options ?? {};

  const result = useStagedQuery<TData>({
    subject: ["graphql", query, variables ?? {}, ...(partial ? ["partial"] : [])],
    session,
    lifecycle: readLifecycle,
    options: {
      // An equal response keeps the previous data object; carry the newer
      // response's errors, coverage, and generation over to it.
      structuralSharing: (previous, next) => {
        const shared = shareResponse(previous, next);

        if (partial && shared !== next && isWeakKey(shared))
          toleratedErrors.set(shared, partialErrorsOf(next));

        return shared;
      },
      ...queryOptions,
      // A hidden page's reads stop listening, so nothing refetches them.
      subscribed: active && queryOptions.subscribed !== false,
    },
    queryFn: ({ signal, editSession }) =>
      readGraphQL<TData>(query, variables, editSession, signal, partial),
  });

  return {
    ...result,
    data:
      result.displayData !== undefined && optimistic && result.displaySession
        ? optimistic(result.displayData, result.displaySession)
        : result.displayData,
    /** Errors a `partial` read tolerated for the data on screen; empty otherwise. */
    partialErrors: partialErrorsOf(result.displayData),
    editOutcome: readLifecycle.outcome,
  };
}

/**
 * Commit one field on a note or embedded node. For a GraphQL ref, map
 * `structural` to `target.structuralFingerprint`. `null` unsets the field; an array writes
 * a list. Checkbox-backed fields take "true" or "false". Throws when Rhizome
 * does not commit the edit. This always commits; `useSetField` follows the
 * surrounding `EditSession`.
 */
export function setField(target: NodeTarget, field: string, value: FieldValue) {
  return commitOps([setFieldOp(target, field, value)]);
}

export type SetFieldInput = { target: NodeTarget; field: string; value: FieldValue };

/**
 * Write one field through the surrounding `EditSession`: staged in the
 * workspace session when framed there, otherwise committed. Pass a query's
 * `displaySession` when its displayed rows supply the edit targets.
 */
export function useSetField(readSession?: StagedSession) {
  return useFieldEditMutation(
    ({ target, field, value }: SetFieldInput) => [setFieldOp(target, field, value)],
    readSession,
  );
}

/** Write related fields together through the surrounding `EditSession`. */
export function useSetFields(readSession?: StagedSession) {
  return useFieldEditMutation(
    (fields: readonly SetFieldInput[]) =>
      fields.map(({ target, field, value }) => setFieldOp(target, field, value)),
    readSession,
  );
}

function useFieldEditMutation<Input>(
  fieldOps: (input: Input) => OntologyEditOp[],
  readSession?: StagedSession,
) {
  type Options = MutateOptions<void, Error, Input>;

  const queryClient = useQueryClient();
  const writer = useEditWriter();

  const mutation = useMutation<
    void,
    Error,
    { input: Input; ops: OntologyEditOp[]; writer: EditWriter }
  >({
    mutationFn: ({ ops, writer }) => {
      if (ops.length === 0) throw new Error("At least one field edit is required.");

      return writer.write(ops);
    },
    onSettled: (_data, _error, { writer }) => {
      if (writer.target === "immediate") void queryClient.invalidateQueries();
    },
  });

  // Capture the reader's lineage and the page's writer when invoked, before an
  // async mutation or a workspace queue can outlive that reader's retained
  // display result, or the page's panel moves to another subject.
  const capture = (input: Input) => ({
    input,
    ops: remapCommittedEditOps(fieldOps(input), readSession?.refLineage ?? []),
    writer,
  });

  const callbacks = (options?: Options): Parameters<typeof mutation.mutate>[1] =>
    options && {
      onSuccess: (data, { input }, result, context) =>
        options.onSuccess?.(data, input, result, context),
      onError: (error, { input }, result, context) =>
        options.onError?.(error, input, result, context),
      onSettled: (data, error, { input }, result, context) =>
        options.onSettled?.(data, error, input, result, context),
    };

  return {
    ...mutation,
    variables: mutation.variables?.input,
    mutate: (input: Input, options?: Options) =>
      mutation.mutate(capture(input), callbacks(options)),
    mutateAsync: (input: Input, options?: Options) =>
      mutation.mutateAsync(capture(input), callbacks(options)),
  };
}

/**
 * Execute an existing native view definition through Rhizome's shared row
 * executor. Waits while the index cannot answer it yet.
 */
export function executeView(id: string, request: ViewExecuteRequest = {}) {
  return holdIndexRead(
    () => readViewRows(id, request, null),
    DIRECT_READ,
    () => undefined,
  );
}

// View rows name their generation in a header and follow the same rule as GraphQL reads.
async function readViewRows(
  id: string,
  request: ViewExecuteRequest,
  editSession: StagedSession,
  signal?: AbortSignal,
) {
  const { data, generation, validationGeneration } = await frameGeneration.read(async () => {
    const response = await executePublicViewWithGeneration(id, request, { signal, editSession });

    return {
      data: response,
      generation: response.generation,
      validationGeneration: response.validationGeneration,
    };
  }, signal);

  if (generation !== undefined || validationGeneration !== undefined) {
    const extensions: PublicGraphQLExtensions = {};

    if (generation !== undefined) extensions.generation = generation;

    if (validationGeneration !== undefined) extensions.validationGeneration = validationGeneration;
    recordResponse(data, extensions);
  } else {
    recordResponse(data, undefined);
  }

  return data;
}

/** Native rows with the same staged edit-session and query-cache behavior as GraphQL reads. */
export function useViewRows(
  id: string,
  request: ViewExecuteRequest = {},
  options?: Omit<UseQueryOptions<ViewExecuteResponse>, "queryKey" | "queryFn"> & {
    optimistic?: (data: ViewExecuteResponse, session: StagedSession) => ViewExecuteResponse;
  },
) {
  const { session, readLifecycle } = useEditWriter();
  const active = useViewActive();
  const { optimistic, ...queryOptions } = options ?? {};
  const context = useViewContext();
  const subject = ["view-rows", id, context, request];

  const result = useStagedQuery<ViewExecuteResponse>({
    subject,
    session,
    lifecycle: readLifecycle,
    options: {
      structuralSharing: shareResponse,
      ...queryOptions,
      subscribed: active && queryOptions.subscribed !== false,
    },
    queryFn: ({ signal, editSession }) => readViewRows(id, request, editSession, signal),
  });

  return {
    ...result,
    data:
      result.displayData !== undefined && optimistic && result.displaySession
        ? optimistic(result.displayData, result.displaySession)
        : result.displayData,
    editOutcome: readLifecycle.outcome,
  };
}

/**
 * Called by the shell that rzm serves at /views/<id>. Renders the entry module's
 * default export inside the kit's providers. A module without a default export
 * is left to mount itself into #root.
 */
export async function mountView(load: () => Promise<ViewModule>, view: ViewConfig) {
  const container = document.getElementById("root");

  if (!container) throw new Error("mountView needs an element with id root");

  const experience =
    embedded &&
    new URLSearchParams(window.location.search).get(EXPERIENCE_FRAME_PARAM) ===
      EXPERIENCE_FRAME_VALUE;

  // A framing workspace keeps the view it shows until this one has drawn:
  // "starting" tells it to wait for the rendered message, not the page load.
  // An experience frame announces readiness and each page's paint instead.
  if (!experience) document.documentElement.dataset.rhizomeView = "starting";

  if (embedded) {
    reportPhasesToHost();
    postPhase("shell-start");
  }

  await startView(load, view, {
    hosted: embedded,
    experience,
    render: (element) =>
      createRoot(container).render(experience ? element : <FirstRender>{element}</FirstRender>),
    reload: () => window.location.reload(),
  });

  // A module that mounts itself has done so by now.
  if (!experience) announceRendered();
}

function announceRendered() {
  if (document.documentElement.dataset.rhizomeView === "rendered") return;
  document.documentElement.dataset.rhizomeView = "rendered";

  if (embedded) postToHost({ type: VIEW_RENDERED_MESSAGE });
}

/** Announces the view's first committed render to the framing workspace. */
function FirstRender({ children }: { children: ReactNode }) {
  useEffect(announceRendered, []);

  return children;
}
