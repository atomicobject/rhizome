import type { NativeSourceContent } from "./nativeSource";
import type { components, operations } from "./generated";
import type { JsonObject, JsonValue } from "./parse";

export type TreeEntry = components["schemas"]["TreeEntry"];

export type TreeResponse = components["schemas"]["TreeResponse"];

export type GraphNode = components["schemas"]["GraphNode"];

export type GraphEdge = components["schemas"]["GraphEdge"];

export type GraphResponse = components["schemas"]["GraphResponse"];

export type FolderOverview = components["schemas"]["FolderOverview"];

export type FileView = components["schemas"]["FileView"];

export type RenderedFile = components["schemas"]["RenderedFile"];

export type RenderedSection = components["schemas"]["RenderedSection"];

type NoteAssessment = components["schemas"]["NoteAssessment"];

export type TypeDoc = components["schemas"]["TypeDoc"];

export type StructuralNode = components["schemas"]["StructuralNodeResponse"] & {
  fragment?: string;
  structuralFingerprint?: string;
};

type GeneratedStructuralView = components["schemas"]["StructuralViewResponse"];

type GeneratedStructuralTab = NonNullable<GeneratedStructuralView["tabs"]>[number];

export type StructuralView = Omit<GeneratedStructuralView, "root" | "tabs"> & {
  root: StructuralNode;
  tabs?: Array<Omit<GeneratedStructuralTab, "nodes"> & { nodes?: StructuralNode[] }>;
};

export type NoteWorkspaceGroup = components["schemas"]["NoteWorkspaceGroup"];

export type NoteWorkspaceLink = components["schemas"]["NoteWorkspaceLink"];

export type NoteSearchResponse = components["schemas"]["NoteSearchResponse"];

export type NoteSearchMatch = components["schemas"]["NoteSearchMatch"];

export type NodePreviewField = components["schemas"]["NodePreviewField"];

export type NodePreview = components["schemas"]["NodePreview"];

export type StatusResponse = components["schemas"]["StatusResponse"];

export type ViewTarget = components["schemas"]["ViewTarget"];

export type ViewPanel = components["schemas"]["ViewPanel"];

export type ViewCatalog = components["schemas"]["ViewCatalog"];

export type ViewChoice = components["schemas"]["ViewChoice"];

export type ViewCatalogEntry = components["schemas"]["ViewCatalogEntry"];

export type EditSessionReadRequest = components["schemas"]["EditSessionReadRequest"];

export type ViewExecuteRequest = components["schemas"]["ViewExecuteRequest"];

export type ViewExecuteReadRequest = ViewExecuteRequest;

export type ViewExecuteResponse = components["schemas"]["ViewExecuteResponse"];

export type ViewExecutionStats = components["schemas"]["ViewExecutionStats"];

export type TypeProfile = components["schemas"]["TypeProfile"];

export type ViewBoardLane = components["schemas"]["ViewBoardLane"];

export type ViewSaveRequest = components["schemas"]["ViewSaveRequest"];

export type ViewSaveResponse = components["schemas"]["ViewSaveResponse"];

export type ViewTableRow = components["schemas"]["ViewTableRow"];

export type ViewTableColumn = components["schemas"]["ViewTableColumn"];

export type ViewFieldCapability = components["schemas"]["ViewFieldCapability"];

export type ViewFieldCandidatesResponse = components["schemas"]["ViewFieldCandidatesResponse"];

export type SuggestResponse = components["schemas"]["SuggestResponse"];

export type FindResponse = components["schemas"]["FindResponse"];

export type FindItem = components["schemas"]["FindItem"];

export type SearchResponse = components["schemas"]["SearchResponse"];

export type SearchMatch = components["schemas"]["SearchMatch"];

/** Fields added by the workspace search adapter as the server evolves. */
export type WorkspaceSearchMatch = SearchMatch;

export type WorkspaceSearchResponse = Omit<SearchResponse, "matches"> & {
  matches?: WorkspaceSearchMatch[];
};

export type OntologySummaryResponse = components["schemas"]["OntologySummaryResponse"];

export type OntologyTypeSummary = components["schemas"]["OntologyTypeSummary"];

export type OntologyInterfaceSummary = components["schemas"]["OntologyInterfaceSummary"];

export type OntologyTypeResponse = components["schemas"]["OntologyTypeResponse"];

/** Scope aggregates (`/api/v1/ontology/shape`); Home reads only its folder counts. */
export type ScopeAggregatesResponse = components["schemas"]["OntologyShapeResponse"];

export type ScopeFolderCounts = components["schemas"]["OntologyShapeFolder"];

export type OntologyAtlasResponse = components["schemas"]["OntologyAtlasResponse"] & {
  sections?: TypeDoc[];
};

export type OntologyAtlasTypeEntry = components["schemas"]["OntologyAtlasTypeEntry"];

export type TypeFieldDoc = components["schemas"]["TypeFieldDoc"];

export type EnumDoc = components["schemas"]["EnumDoc"];

export type EnumValueDoc = components["schemas"]["EnumValueDoc"];

export type OntologyNoteListItem = components["schemas"]["OntologyNoteListItem"];

export type OntologyQueryReadRequest = components["schemas"]["OntologyQueryRequest"];

type OntologyEditSessionStatus = "clean" | "dirty" | "stale" | "rebased" | "conflicted";

export type OntologyEditOp = Omit<
  components["schemas"]["OntologyEditOp"],
  "fieldValue" | "expected"
> & {
  fieldValue?: OntologyEditFieldValue;
  expected?: Omit<components["schemas"]["OntologyEditExpected"], "field"> & {
    field?: OntologyEditFieldValue;
  };
};

export type OntologyEditFieldValue =
  | { kind: "unset" }
  | { kind: "scalar"; scalar: string }
  | { kind: "list"; items: string[] };

export type OntologyConflict = {
  kind: string;
  operationId?: string;
  notePath: string;
  nodeRef?: string;
  field?: string;
  message: string;
  /** The values on disk now, and the one the edit would write. */
  currentValue?: string;
  proposedValue?: string;
  currentValues?: string[];
  currentValueKind?: OntologyEditFieldValue["kind"];
};

type OntologyCollectionChange = {
  path: string;
  ref?: NodeRef;
  collection: string;
  orderedFragments?: string[];
};

type OntologyCommitFilePlan = {
  notePath: string;
  baseFingerprint: string;
  currentFingerprint: string;
  updatedFingerprint: string;
  diff?: string;
  rebased?: boolean;
  hasMaterialChange: boolean;
  updatedContentPreview?: string;
};

type OntologyCommitPlan = {
  files: OntologyCommitFilePlan[];
};

export type OntologyEditSessionSnapshot = Omit<
  components["schemas"]["OntologyEditSessionSnapshot"],
  "ops"
> & {
  ops?: OntologyEditOp[];
};

export type OntologyEditSessionResponse = {
  readSnapshot?: OntologyEditSessionSnapshot;
  sessionWitness?: string;
  createRequestId?: string;
  committedWitness?: string;
  sessionId: string;
  revision?: number;
  status: OntologyEditSessionStatus;
  outcome?: "committed" | "unchanged" | "conflicted" | "failed";
  ops?: OntologyEditOp[];
  touchedPaths?: string[];
  touchedNodes?: string[];
  touchedNodeRefs?: NodeRef[];
  refLineage?: Array<{ original: NodeRef; preview: NodeRef }>;
  changedFieldsByNode?: Record<string, string[]>;
  changedFieldsByNodeRef?: Record<string, string[]>;
  collectionChanges?: OntologyCollectionChange[];
  baseFingerprints?: Record<string, string>;
  baseDocuments?: Array<{ notePath: string; fingerprint: string; content: string }>;
  stalePaths?: string[];
  rebased?: boolean;
  conflicts?: OntologyConflict[];
  hasUncommittedChanges: boolean;
  plan?: OntologyCommitPlan;
  warnings?: string[];
  createdAt: string;
  updatedAt: string;
  workspaces?: NodeWorkspace[];
};

export type NodeKind = components["schemas"]["NodeRef"]["kind"];

export type NodeRef = components["schemas"]["NodeRef"];

type NodeRange = {
  start: number;
  end: number;
};

type NodeInlineFieldSpan = {
  key: string;
  value: string;
  lineRange: NodeRange;
  keyRange: NodeRange;
  valueRange: NodeRange;
  wholeRange: NodeRange;
  propertyKey?: string;
};

export type NodeCapabilities = {
  readOnlyReason?: string;
  canEdit: boolean;
  canEditFields: boolean;
  canEditCollections: boolean;
  canNavigateChildren: boolean;
  canSubscribe: boolean;
};

export type NodeStatus = {
  dirty: boolean;
  validation: { issueCount: number };
  freshness: { state?: string };
  session: { state?: string };
  hasWarnings: boolean;
};

export type NodeFieldState = {
  id?: string;
  name: string;
  kind: string;
  sourceKind?: string;
  present: boolean;
  status: NodeStatus;
  range: NodeRange;
  valueRanges?: NodeRange[];
  values?: string[];
  links?: NodeFieldLink[];
  inlineSpans?: NodeInlineFieldSpan[];
  sectionNodes?: NodeRef[];
  capability?: NodeFieldCapability;
  issues?: Array<{ code?: string; message?: string; fieldName?: string; nodeRef?: string }>;
};

/** A relation-field value with its resolved target; unresolved values carry no ref or title. */
export type NodeFieldLink = { value: string; ref?: NodeRef; title?: string };

export type NodeFieldEnumOption = { value: string; label: string; tone?: string };

export type NodeFieldCapability = {
  ownerRef: NodeRef;
  ownerType: string;
  typeName: string;
  valueKind: string;
  list: boolean;
  required: boolean;
  enumValues: string[];
  /** Label and tone per enum value, in `enumValues` order. */
  enumOptions?: NodeFieldEnumOption[];
  targetType?: string;
  sourceKind?: string;
  valueOrigin: string;
  identifier: boolean;
  preferredIdentifier: boolean;
  displayImportance: "KEY" | "NORMAL" | "DETAIL";
  writeOperation?: string;
  readOnlyReason?: string;
};

type NodeCollectionItemState = {
  ref: NodeRef;
  range: NodeRange;
};

export type NodeCollectionState = {
  name: string;
  kind: string;
  status: NodeStatus;
  range: NodeRange;
  items?: NodeCollectionItemState[];
  orderFingerprint?: string;
};

export type NodeLocator = components["schemas"]["NodeLocator"];

export type NodeDescriptor = {
  ref: NodeRef;
  resolvedType?: string;
  notePath: string;
  /** The resolved type of the note at notePath (SPEC-0136 R6). */
  noteType?: string;
  title?: string;
  locator: string;
  nodeLocator?: NodeLocator;
  parentRef?: NodeRef;
  parentTitle?: string;
};

export type NodeContent = {
  source?: NativeSourceContent;
  path: string;
  title: string;
  resolvedType?: string;
  markdown?: string;
  format?: string;
  sourceRepresentation?: string;
  evidenceRepresentation?: string;
  sourceCapabilities?: string[];
  rendered?: RenderedFile | null;
  assessment?: NoteAssessment;
  typeDoc?: TypeDoc;
  structural?: StructuralView | null;
};

type NodeWorkspaceLoaded = {
  rendered: boolean;
  assessment: boolean;
  structure: boolean;
  relations: boolean;
};

type WorkspaceNodeKind = string;

export type NodeBodyBlockKind = "narrative" | "inline_field" | "child_section" | "collection";

export type NodeBodyBlock = {
  kind: NodeBodyBlockKind;
  range: NodeRange;
  markdown?: string;
  fieldName?: string;
  rawKey?: string;
  childRef?: NodeRef;
  childRefs?: NodeRef[];
  sectionDisplay?: string;
};

type WorkspaceNodeBase = {
  id: string;
  kind: WorkspaceNodeKind;
  ref: NodeRef;
  notePath: string;
  parentId?: string;
  childIds?: string[];
  status: NodeStatus;
  capabilities: NodeCapabilities;
  version?: string;
  body?: NodeBodyBlock[];
};

type WorkspaceSectionBinding = {
  typeName?: string;
  fieldName?: string;
  fieldPath?: string;
  fieldList?: boolean;
  sectionDisplay?: string;
  properties?: Record<string, string>;
  identifierField?: string;
  previewTemplate?: string;
  collapsed?: boolean;
};

type WorkspaceNodeData = {
  source?: NativeSourceContent;
  title?: string;
  resolvedType?: string;
  markdown?: string;
  locator?: string;
  level?: string;
  blockId?: string;
  fragment?: string;
  binding?: WorkspaceSectionBinding;
};

type WorkspaceFieldNodeData = {
  name: string;
  valueKind: string;
  typeName?: string;
  enumValues?: string[];
  present: boolean;
  values?: string[];
  links?: NodeFieldLink[];
  range: NodeRange;
  valueRanges?: NodeRange[];
  inlineSpans?: NodeInlineFieldSpan[];
  sectionRefs?: NodeRef[];
  capability?: NodeFieldCapability;
  issues?: NodeFieldState["issues"];
};

type WorkspaceCollectionNodeData = {
  name: string;
  itemRefs?: NodeCollectionItemState[];
  orderFingerprint?: string;
  range: NodeRange;
};

/**
 * Content node — notes, sections, and embedded nodes share one shape. The
 * `kind` label stays for informational purposes (and for routing edit ops
 * that care about block-ID semantics), but rendering should read uniformly
 * from `data` regardless of kind.
 */
export type WorkspaceContentNode = WorkspaceNodeBase & {
  kind: "note" | "section" | "embedded";
  data: WorkspaceNodeData;
  field?: never;
  collection?: never;
};

export type WorkspaceFieldNode = WorkspaceNodeBase & {
  kind: "field";
  field: WorkspaceFieldNodeData;
  data?: never;
  collection?: never;
};

export type WorkspaceCollectionNode = WorkspaceNodeBase & {
  kind: "collection";
  collection: WorkspaceCollectionNodeData;
  data?: never;
  field?: never;
};

export type WorkspaceNode = WorkspaceContentNode | WorkspaceFieldNode | WorkspaceCollectionNode;

/** Narrow helper: true when the node carries the uniform content payload. */
export function isContentNode(node: WorkspaceNode): node is WorkspaceContentNode {
  return node.kind === "note" || node.kind === "section" || node.kind === "embedded";
}

export type WorkspaceEdge = {
  kind: string;
  fromId: string;
  toId: string;
  fieldName?: string;
  collectionName?: string;
  relationKey?: string;
  relationLabel?: string;
  scopeNodeId?: string;
  index?: number;
};

type WorkspaceRenderedOutlineView = {
  rootIds?: string[];
};

export type WorkspaceStructuralTabView = {
  key: string;
  label: string;
  fieldName?: string;
  count: number;
  nodeIds?: string[];
};

type WorkspaceStructuralOutlineView = {
  rootId?: string;
  defaultView?: string;
  tabs?: WorkspaceStructuralTabView[];
};

export type WorkspaceRelationGroupsView = {
  scopeNodeId?: string;
  groups?: NoteWorkspaceGroup[];
};

type WorkspaceLocalGraphView = {
  centerNodeIds?: string[];
  nodeIds?: string[];
  emptyReason?: string;
};

type WorkspaceViews = {
  renderedOutline?: WorkspaceRenderedOutlineView;
  structuralOutline?: WorkspaceStructuralOutlineView;
  relationGroups?: WorkspaceRelationGroupsView[];
  localGraph?: WorkspaceLocalGraphView;
};

export type NodeWorkspace = {
  requestedRef: string;
  focusedNodeId?: string;
  node: NodeDescriptor;
  content: NodeContent;
  nodes?: WorkspaceNode[];
  edges?: WorkspaceEdge[];
  views?: WorkspaceViews;
  fields?: NodeFieldState[];
  collections?: NodeCollectionState[];
  relations?: NoteWorkspaceGroup[];
  sectionRelationGroups?: Record<string, NoteWorkspaceGroup[]>;
  loaded: NodeWorkspaceLoaded;
  capabilities: NodeCapabilities;
  status: NodeStatus;
  version: string;
  /** When a whole note's file last changed. */
  updatedAt?: string;
  sourceRevision?: {
    notePath: string;
    contentFingerprint: string;
    content: string;
  };
  nodeLocator?: NodeLocator;
  linkTarget?: components["schemas"]["NodeLinkTarget"];
  linkFixOps?: OntologyEditOp[];
};

export type NodeWorkspaceGraph = Pick<NodeWorkspace, "focusedNodeId" | "nodes" | "edges" | "views">;

export type NodeEvent = {
  id: string;
  kind: string;
  ref: NodeRef;
  /** Fresh identity when `ref` has gone stale, e.g. a renumbered `#item-N`. */
  canonicalRef?: NodeRef;
  version?: string;
  cause?: string;
  changed?: string[];
};

type ModifiedNotesTotals = {
  notes: number;
  ops: number;
  setField?: number;
  setLinkField?: number;
  setNarrative?: number;
  addEmbedded?: number;
  delete?: number;
  reorder?: number;
};

export type ModifiedNoteOpView = {
  id?: string;
  kind: string;
  nodeRef: NodeRef;
  /** Title of the committed node an op inside a note targets. */
  nodeTitle?: string;
  field?: string;
  previousValue?: string;
  value?: string;
  previousValues?: string[];
  values?: string[];
  previousMarkdown?: string;
  markdown?: string;
  rangeStart?: number;
  rangeEnd?: number;
  heading?: string;
  body?: string;
  blockId?: string;
  collection?: string;
  orderedFragments?: string[];
  previousFragments?: string[];
  oldTarget?: string;
  newTarget?: string;
  property?: string;
  level?: string;
};

export type ModifiedNoteEntry = {
  path: string;
  title?: string;
  resolvedType?: string;
  diff?: string;
  baseFingerprint?: string;
  currentFingerprint?: string;
  updatedFingerprint?: string;
  rebased?: boolean;
  hasMaterialChange: boolean;
  ops?: ModifiedNoteOpView[];
};

export type ModifiedNotesResponse = {
  sessionId: string;
  totals: ModifiedNotesTotals;
  notes: ModifiedNoteEntry[];
  conflicts?: OntologyConflict[];
  rebased?: boolean;
  stalePaths?: string[];
  updatedAt: string;
};

// --- Validation snapshot types ---

export type ValidationHealth = components["schemas"]["ValidationHealth"];

export type ValidationSnapshot = components["schemas"]["ValidationSnapshot"];

export type ValidationCheckSnapshot = components["schemas"]["ValidationCheckSnapshot"];

export type ValidationActionSnapshot = components["schemas"]["ValidationActionSnapshot"];

export type ValidationDiagnosticPage = components["schemas"]["ValidationDiagnosticPage"];

export type ValidationDiagnostic = components["schemas"]["ValidationDiagnostic"];

export type ValidationDiagnosticsParams =
  operations["getPublicValidationDiagnostics"]["parameters"]["query"];

export type ValidationScope = components["schemas"]["ValidationScope"];

export type ValidationScopeSummary = components["schemas"]["ValidationScopeSummary"];

export type ValidationScopeSummaryRequest = components["schemas"]["ValidationScopeSummaryRequest"];

export type ValidationScopeSummaryResponse =
  components["schemas"]["ValidationScopeSummaryResponse"];

export type ValidationDiagnosticFilter = components["schemas"]["ValidationDiagnosticFilter"];

export type ValidationIssueVariant = components["schemas"]["ValidationIssueVariant"];

export type ValidationIssueGroup = components["schemas"]["ValidationIssueGroup"];

export type ValidationIssueGroupRequest = components["schemas"]["ValidationIssueGroupRequest"];

export type ValidationIssueGroupResponse = components["schemas"]["ValidationIssueGroupResponse"];

export type ValidationRepairReviewCreateRequest =
  components["schemas"]["ValidationRepairReviewCreateRequest"];

export type ValidationRepairReviewApplyRequest =
  components["schemas"]["ValidationRepairReviewApplyRequest"];

export type ValidationRepairReview = components["schemas"]["RepairReview"];

export type ValidationRepairApplyResponse = components["schemas"]["ValidationRepairApplyResponse"];

export type ValidateEnvelope = components["schemas"]["ValidateEnvelope"];

export type AgentHarnessKind = "codex" | "claude" | "antigravity";

export type AgentPermissionMode =
  | "auto"
  | "approval-required"
  | "auto-accept-edits"
  | "full-access";

export type AgentHarnessSettings = {
  model?: string;
  effort?: string;
  permissionMode: AgentPermissionMode;
  /** Turned off in Settings → Chat: its models leave the picker and chat never uses it. */
  disabled?: boolean;
};

export type AgentSettings = {
  harness?: AgentHarnessKind;
  harnesses: Record<AgentHarnessKind, AgentHarnessSettings>;
};

export type AgentHarnessStatus = {
  installed: boolean;
  version?: string;
  loggedIn: boolean;
  account?: string;
  models?: AgentModelOption[];
  efforts?: string[];
  capabilities: AgentHarnessCapabilities;
  lastError?: string;
  loginHint?: string;
};

export type AgentModelOption = {
  id: string;
  displayName: string;
  efforts?: string[];
  /** The effort the agent uses when none is chosen; Claude Code reports none. */
  defaultEffort?: string;
  default?: boolean;
  /** The latest of a family the picker lists before "Show all models". */
  featured?: boolean;
};

export type AgentHarnessCapabilities = {
  supportsAllowedTools: boolean;
  supportsAllowForSession: boolean;
  /** The CLI asks structured questions itself; without it chat offers `ask_user` (SPEC-0142). */
  supportsUserInput?: boolean;
  permissionModes: AgentPermissionMode[];
};

export type AgentSettingsResponse = {
  settings: AgentSettings;
  resolved: {
    harness?: AgentHarnessKind;
    /** The configured model when the harness offers it; empty means its default. */
    model?: string;
    reason: "configured" | "first available" | "none available";
  };
  harnesses: { kind: AgentHarnessKind; status: AgentHarnessStatus }[];
};

export type AgentSkill = {
  name: string;
  description?: string;
  scope?: string;
};

export type AgentSkillsResponse = {
  harness?: AgentHarnessKind;
  skills: AgentSkill[];
  error?: string;
};

export type AgentSession = {
  scheduledTaskId?: string;
  id: string;
  title?: string;
  harness?: AgentHarnessKind;
  harnessSessionId?: string;
  model?: string;
  readOnly?: boolean;
  turnRunning?: boolean;
  /** Only from a read of this session: none runs, but one waits or its agent is starting. */
  turnPending?: boolean;
  createdAt: string;
  updatedAt: string;
  archived?: boolean;
  /** Lineage (SPEC-0142): a root's `rootSessionId` is its own id and its depth 0. */
  parentSessionId?: string;
  rootSessionId?: string;
  depth?: number;
  role?: "root" | "subagent";
  permissionMode?: AgentPermissionMode;
  /** A root's subagents, for the session list's badges. */
  subagents?: AgentSubagentRollup;
};

export type AgentSubagentRollup = { total: number; active: number; waiting: number };

export type AgentSubagentStatus =
  | "queued"
  | "running"
  | "waiting"
  | "idle"
  | "completed"
  | "failed"
  | "cancelled";

/** One subagent in a root's tree (SPEC-0142 Contract). */
export type AgentSubagentNode = {
  /** The task id; `native:<sessionId>:<itemId>` for a CLI's own subagent. */
  id: string;
  /** The child session, or the owning session for a native subagent. */
  sessionId: string;
  parentSessionId: string;
  parentTurnId?: string;
  depth: number;
  origin: "delegated" | "native";
  title: string;
  task?: string;
  harness?: AgentHarnessKind;
  model?: string;
  status: AgentSubagentStatus;
  summary?: string;
  activity?: string;
  toolCount?: number;
  pendingCount?: number;
  failure?: string;
  createdAt: string;
  updatedAt?: string;
  completedAt?: string;
};

export type AgentUserInputOption = { label: string; description?: string };

export type AgentUserInputQuestion = {
  id: string;
  header?: string;
  question: string;
  options?: AgentUserInputOption[];
  multiSelect?: boolean;
  /** Free text besides the options. */
  allowOther?: boolean;
  /** Never stored or echoed. */
  secret?: boolean;
};

export type AgentUserInputAnswer = { questionId: string; answers: string[] };

/** An open approval or question from the root or any subagent. */
export type AgentInputRequest = {
  id: string;
  /** The session that asked. */
  sessionId: string;
  rootSessionId: string;
  kind: "approval" | "question";
  source?: "harness" | "mcp";
  status: "pending" | "answered" | "declined" | "cancelled" | "expired";
  /** The subagent's title, empty for the root. */
  title?: string;
  /** The original `approval-requested` or `user-input-requested` event. */
  event: AgentEvent;
  createdAt: string;
};

export type AgentSubagentTree = {
  root: AgentSession;
  nodes?: AgentSubagentNode[];
  pending?: AgentInputRequest[];
  /** The root stream's last event id when the tree was read. */
  cursor: number;
};

/** An answer to an open request: a decision, or a question's answers. */
export type AgentRequestAnswer =
  | { decision: AgentApprovalDecision }
  | { answers: AgentUserInputAnswer[] };

/** What the user was looking at when they sent a chat message (SPEC-0140). */
export type AgentViewContext = {
  kind: "note" | "view" | "type" | "group" | "ontology" | "notes" | "section";
  title: string;
  /** A vault-relative note path. */
  path?: string;
  viewId?: string;
  /** The app URL path and query. */
  route: string;
  detail?: string;
};

/** Where a cited item was shown when the person captured it (docs/design/chat-citations.md). */
export type CitationSource = {
  kind: string;
  title: string;
  /** The app URL path, query, and fragment that reopens it. */
  route?: string;
  /** A vault-relative note path. */
  path?: string;
  viewId?: string;
  /** A chat source: the session and stored message quoted, and its speaker. */
  sessionId?: string;
  messageId?: string;
  role?: string;
  /** The page state that distinguishes this capture, such as a filter. */
  state?: string;
};

/** The data behind a picked element, as its renderer knew it at capture. */
export type ElementInspection = {
  subject?: "record" | "field" | "diagnostic";
  primary?: NodeRef;
  field?: string;
  related?: Array<{ role: string; ref: NodeRef }>;
  values?: JsonObject;
  lookups?: Array<{ tool: string; arguments: JsonObject }>;
  coverage?: "complete" | "partial" | "unknown";
  provenance?: string;
  omitted?: string[];
};

/** A quote, element or file a person attached to a chat message. */
export type ChatCitation = {
  id: string;
  /** Its label in the message, `[number]`; stable when another is removed. */
  number: number;
  kind: "quote" | "element" | "file";
  label: string;
  /** The exact quote, visible element text, or an empty string for a file. */
  text: string;
  source: CitationSource;
  capturedAt: string;
  heading?: string;
  prefix?: string;
  suffix?: string;
  /** The person's own comment on this item. */
  note?: string;
  inspection?: ElementInspection;
};

export type TaskRunRef = { taskId: string } & (
  | { scope: "future" }
  | { scope: "run"; runId: string }
) & {
    outcome?: string;
    at?: string;
    commit?: string;
    landed?: string;
    pushed?: boolean;
    destination?: string;
    branch?: string;
    pr?: string;
    worktree?: string;
    worktreeExists?: boolean;
    changed?: string[];
    left?: string[];
    summary?: string;
    test?: boolean;
    sourceCheckout?: string;
    definitionPath?: string;
    primaryRef?: string;
  };

export type AgentMessage = {
  taskRunRef?: TaskRunRef;
  id: number;
  sessionId: string;
  /** `delegation` is a subagent's brief; `delivery` carries subagent results to a parent. */
  role: "user" | "assistant" | "delegation" | "delivery" | string;
  content: string;
  context?: AgentViewContext;
  citations?: ChatCitation[];
  /** The id the browser gave its send, so a retry of the same send is recognized. */
  clientSubmissionId?: string;
  /** Waits for a turn of its own behind the running turn; a steered message is not queued. */
  queued?: boolean;
  createdAt: string;
};

export type AgentEvent = {
  id: number;
  sessionId: string;
  type: string;
  role?: string;
  content?: string;
  toolName?: string;
  result?: {
    turnId?: string;
    itemId?: string;
    requestId?: string;
    name?: string;
    command?: string;
    cwd?: string;
    paths?: string[];
    status?: string;
    phase?: string;
    reason?: string;
    allowForSession?: boolean;
    input?: JsonValue;
    output?: JsonValue;
    truncated?: boolean;
    exitCode?: number;
    diff?: string;
    usage?: {
      inputTokens?: number;
      cachedInputTokens?: number;
      outputTokens?: number;
      reasoningOutputTokens?: number;
      totalTokens?: number;
    };
    /** The CLI's own subagent this event belongs to; empty for the session's agent. */
    parentItemId?: string;
    questions?: AgentUserInputQuestion[];
  };
  /** `subagent-updated` on an ancestor's stream. */
  subagent?: AgentSubagentNode;
  /** `descendant-request` and `descendant-request-resolved` on an ancestor's stream. */
  request?: AgentInputRequest;
  /** `message-updated`: the stored message as it now is, to upsert by id. */
  message?: AgentMessage;
  error?: string;
  createdAt: string;
};

export type AgentSessionResponse = {
  session: AgentSession;
  messages?: AgentMessage[];
  events?: AgentEvent[];
};

export type AgentSessionsResponse = {
  sessions?: AgentSession[];
};

export type AgentSendMessageResponse = {
  session: AgentSession;
  events?: AgentEvent[];
};

export type AgentApprovalDecision = "allow" | "deny" | "allow-for-session";
