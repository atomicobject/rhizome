import { isString } from "../api/parse";
import { IndexingNote } from "./IndexingCover";
import { recordTarget } from "./nativeCitation";
import { targetRefForNode } from "./usePaneStack";
import { useViewHeaderSlotRefs, ViewHeaderSlotsProvider } from "./ConfiguredViewHeader";
import { publicTypeName } from "../lib/typeNames";
import type { MutableRefObject, ReactNode } from "react";
import {
  createElement,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import type { ExtraProps, Components as MarkdownComponents } from "react-markdown";
import type {
  NodeLocator,
  NodeRef,
  NodeStatus,
  NodeWorkspace,
  OntologyEditOp,
  OntologyEditSessionResponse,
  RenderedFile,
  RenderedSection,
  StructuralNode,
  ValidationHealth,
  WorkspaceFieldNode,
} from "../api/types";
import { isContentNode } from "../api/types";
import {
  buildNoteWebHref,
  convertWikilinks,
  resolveKnownRenderedLinkTarget,
  resolveRenderedLinkTarget,
} from "../lib/content";
import { publicWorkspaceRef } from "../api/client";
import { displayTitle, enumLabel } from "../lib/labels";
import { nodeReadOnlyReason } from "../lib/readOnly";
import { BodyWalker } from "./body/BodyWalker";
import { CollectionView } from "./body/CollectionView";
import { NativeRecordValue } from "./NativeRecordValue";
import { MiddleTruncate } from "./MiddleTruncate";
import { clearPersistedEditorDraft } from "./editing/draftStorage";
import { operationKey } from "./editing/editSessionState";
import { EmptyNarrativeEditor, SourceEditor } from "./editing/SourceEditor";
import type { BodyRenderContext } from "./body/registry";
import type { NoteTabContext, NoteViewMode } from "./noteTabContext";
import { canonicalNodeRefKey } from "./nodeRef";
import {
  changedCollections,
  changedFields,
  isTouched,
  sessionStateLabel,
  stagedFieldOp,
  stagedOpValue,
} from "../staging/stagedState";
import { HTMLNoteViewer } from "./HTMLNoteViewer";
import { NoteMarkdown } from "./markdown/NoteMarkdown";
import { NoteLinkPreview } from "./notePreview/NoteLinkPreview";
import { failureWords, NoteFailure } from "./NoteFailure";
import { NodePath, type Crumb } from "./NodePath";
import { NoteHeaderSlot } from "./noteHeaderSlot";
import { NotesSidebarInfo } from "./NotesSidebarInfo";
import { itemText, fieldNames, repeatedIn, splitHeadline, withoutIdPrefix } from "./noteText";
import { NoteRecordPage, recordContext, type OpenRecord, type RecordNote } from "./NoteRecordPage";
import { Ask, Leaf, LeafAction, Mark } from "./ledger";
import { sendToChatPane } from "./ChatDrawer";
import { titleText } from "./TitleText";
import { TypeChip } from "./TypeChip";
import { useShellPanes } from "./shellPanes";
import { MarkdownEditor } from "./markdownEditor/MarkdownEditor";
import type { MarkdownEditorHandle } from "./markdownEditor/types";
import { useRhizomeMarkdownLinks } from "./markdownEditor/useRhizomeMarkdownLinks";
import { HTMLRootMetadataPanel } from "./HTMLRootMetadataPanel";
import { OntologyIdentityStrip } from "./OntologyIdentityStrip";
import { OntologyPropertyPanel } from "./OntologyPropertyPanel";
import {
  buildFieldEditOp,
  effectiveFieldCapability,
  hasValue,
  isEnumField,
  pickIdentityFields,
} from "./ontologyFieldPicking";
import { TypedSectionCard } from "./TypedSectionCard";
import { selectWorkspaceRenderedSections, selectWorkspaceStructuralView } from "./workspaceGraph";
import {
  issueTargetToTextRange,
  serializeIssueTarget,
  type IssueTarget,
  utf8ByteRangeToLineRange,
} from "./validation/issueNavigation";
import { useTypeLabel } from "./typeLabels";
import { Check, Link2, Pencil, RotateCcw } from "lucide-react";
import { ValidationIssueBadge } from "./validation/ValidationIssueBadge";
import { NoteDisclosure, NoteReadingStateContext, useNoteReadingState } from "./noteReadingState";

const NO_CRUMBS: Crumb[] = [];

type Props = {
  active?: boolean;
  bodyResident?: boolean;
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  rendered?: RenderedFile | null;
  workspace: NodeWorkspace | null;
  initialAnchor?: string | null;
  documentQuery?: string | null;
  applicationHref?: string;
  onOpen: (path: string, target?: "current" | "stack" | "beside") => void;
  /** Open a structural node inside the current note tab. */
  onOpenNode?: (node: StructuralNode) => void;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
  /** Vault owner for raw editor draft persistence. */
  vaultKey?: string | null;
  onContextChange?: (context: NoteTabContext | null) => void;
  viewMode?: NoteViewMode | "custom";
  presentationControls?: ReactNode;
  renderPresentation?: (body: ReactNode) => ReactNode;
  onViewModeChange?: (mode: NoteViewMode) => void;
  /** The notes and sections this one is inside, outermost first. */
  crumbs?: Crumb[];
  /** The note this record is part of, which its page lists beside it. */
  recordNote?: RecordNote | null;
  /** Opens the whole note, from a record or a place in it that could not be read. */
  onOpenNote?: () => void;
  /** Where the note was looked for, which a failed read names. */
  failedTarget?: string;
  /** Turns editing on; absent while it is on. */
  onStartEditing?: () => void;
  editing?: boolean;
  editSession?: OntologyEditSessionResponse | null;
  issueTarget?: IssueTarget | null;
  issueFallback?: boolean;
  validationIssueCount?: number;
  validationHealth?: ValidationHealth;
  onOpenIssues?: () => void;
};

type OpenTarget = "current" | "stack" | "beside";

function scrollBehavior(): ScrollBehavior {
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
}

function openFromClick(
  event: React.MouseEvent<HTMLElement>,
  path: string,
  onOpen: (path: string, target?: OpenTarget) => void,
  fallback: Exclude<OpenTarget, "beside">,
): void {
  if (event.button !== 0 || event.shiftKey || event.altKey) return;
  event.preventDefault();
  onOpen(path, event.metaKey || event.ctrlKey ? "beside" : fallback);
}

function focusedNodeLocator(workspace: NodeWorkspace | null): NodeLocator | null {
  if (workspace?.nodeLocator) return workspace.nodeLocator;

  if (workspace?.node?.nodeLocator) return workspace.node.nodeLocator;

  if (!workspace?.linkTarget) return null;
  const ref = workspace.linkTarget.ref || workspace.node.ref;

  return {
    ref,
    kind: ref.kind,
    sourceLocator: workspace.node?.ref
      ? canonicalNodeRefKey(workspace.node.ref)
      : workspace.requestedRef || "",
    status: workspace.linkTarget.requiresFix ? "requires_fix" : "linkable",
    linkTarget: workspace.linkTarget,
  };
}

function locatorDiagnostic(locator: NodeLocator | null): string {
  if (!locator) return "No node locator available.";
  const diagnostic = locator.diagnostics?.find((item) => item.message);

  if (diagnostic?.message) return diagnostic.message;

  switch (locator.status) {
    case "requires_fix":
      return "This node needs a block ID before its link is durable.";
    case "unsupported":
      return "This node type does not have a durable link target yet.";
    case "unresolved":
      return "This node could not be resolved to a link target.";
    default:
      return "No link target available.";
  }
}

function flattenSections(
  sections: RenderedSection[],
  trail: number[] = [],
): Array<{ section: RenderedSection; key: string }> {
  return sections.flatMap((section, index) => {
    const key = [...trail, index].join("-");

    return [{ section, key }, ...flattenSections(section.children || [], [...trail, index])];
  });
}

/**
 * True if any section in the tree carries an ontology-assigned typeName.
 * When false, the body falls back to a single Markdown render so
 * plain notes don't pay the walker's heading-reconstruction cost and don't
 * lose any pre-heading preface text.
 */
function anySectionTyped(sections: RenderedSection[]): boolean {
  for (const section of sections) {
    if (section.typeName) return true;

    if (anySectionTyped(section.children || [])) return true;
  }

  return false;
}

function nodeRefLikeForWorkspace(workspace: NodeWorkspace | null, rendered: RenderedFile | null) {
  if (workspace?.node?.ref) return workspace.node.ref;

  if (!rendered?.path) return null;
  const hashIndex = rendered.path.indexOf("#");
  const notePath = hashIndex === -1 ? rendered.path : rendered.path.slice(0, hashIndex);
  const fragment = hashIndex === -1 ? undefined : rendered.path.slice(hashIndex + 1) || undefined;
  const kind: "NOTE" | "SECTION" = fragment ? "SECTION" : "NOTE";

  return {
    notePath,
    fragment,
    kind,
  };
}

function notePathFromLocator(path?: string | null): string | null {
  if (!path) return null;
  const hashIndex = path.indexOf("#");

  return hashIndex === -1 ? path : path.slice(0, hashIndex);
}

function mergeStatus(base: NodeStatus, patch: Partial<NodeStatus>): NodeStatus {
  return {
    ...base,
    ...patch,
    validation: {
      ...base.validation,
      ...patch.validation,
    },
    freshness: {
      ...base.freshness,
      ...patch.freshness,
    },
    session: {
      ...base.session,
      ...patch.session,
    },
  };
}

function isCheckbox(node: WorkspaceFieldNode): boolean {
  return effectiveFieldCapability(node).sourceKind === "CHECKBOX";
}

/**
 * Whether an edit that matches this node changes it. An item without a block ID
 * is named by its offset, which another item can take once the note changes, so
 * only its fingerprint tells. The server's answer has the fingerprint of the item
 * it will change; until then the edit's path has the one that was clicked.
 */
function isOwnEdit(op: OntologyEditOp, ref: NodeRef | undefined): boolean {
  if (!ref?.fragment?.startsWith("item-")) return true;

  return op.structuralFingerprint
    ? op.structuralFingerprint === ref.structuralFingerprint
    : op.path === publicWorkspaceRef(ref);
}

function applyDirtyToFieldNodes(
  fields: WorkspaceFieldNode[],
  changedFieldNames: Set<string>,
): WorkspaceFieldNode[] {
  return fields.map((node) => {
    return {
      ...node,
      status: mergeStatus(node.status, {
        dirty: changedFieldNames.has(node.field.name),
      }),
    };
  });
}

function normalizeHeadingText(raw: string): string {
  let title = raw.trim();

  if (title === "") return "";
  let end = title.length;

  while (end > 0 && title[end - 1] === "#") {
    end--;
  }

  if (end < title.length) {
    const trimmed = title.slice(0, end).replace(/[ \t]+$/, "");

    if (trimmed === "" || trimmed.length !== title.slice(0, end).length) {
      title = trimmed;
    }
  }

  return title.trim();
}

// extractPrefaceMarkdown mirrors the backend section parser closely enough to
// keep any text before the first parsed heading visible when the typed-section
// walker takes over rendering for mixed notes.
function extractPrefaceMarkdown(markdown: string): string {
  if (!markdown) return "";
  const lines = markdown.split("\n");
  let offset = 0;
  let inCode = false;

  for (const line of lines) {
    const trimmed = line.trim();

    if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
      inCode = !inCode;
      offset += line.length + 1;
      continue;
    }

    if (!inCode) {
      const leading = line.length - line.replace(/^ */, "").length;

      if (leading <= 3) {
        const left = line.slice(leading);

        if (left.startsWith("#")) {
          let hashes = 0;

          while (hashes < left.length && left[hashes] === "#") {
            hashes += 1;
          }

          if (hashes > 0 && hashes <= 6) {
            const title = normalizeHeadingText(left.slice(hashes));

            if (title) {
              return markdown.slice(0, offset).trim();
            }
          }
        }
      }
    }

    offset += line.length + 1;
  }

  return markdown.trim();
}

function sourceHeading(line: string): { level: string; title: string } | null {
  const match = line.match(/^ {0,3}(#{1,6})(?:[ \t]+|$)(.*)$/);

  if (!match) return null;
  const title = normalizeHeadingText(match[2]);

  return title ? { level: `H${match[1].length}`, title } : null;
}

function sourceSectionIDs(source: string, sections: RenderedSection[]): Map<number, string> {
  const flat = flattenSections(sections).map(({ section }) => section);
  const result = new Map<number, string>();

  if (flat.length === 0) return result;

  let next = 0;
  let inFence = false;
  source.split("\n").forEach((line, lineIndex) => {
    const trimmed = line.trim();

    if (trimmed.startsWith("```") || trimmed.startsWith("~~~")) {
      inFence = !inFence;

      return;
    }

    if (inFence) return;
    const heading = sourceHeading(line);

    if (!heading || next >= flat.length) return;
    const candidate = flat[next];

    const candidateMatches =
      candidate &&
      candidate.level.toUpperCase() === heading.level &&
      outlineTitleKey(candidate.title) === outlineTitleKey(heading.title);

    if (candidateMatches) {
      result.set(lineIndex, candidate.id);
      next += 1;

      return;
    }

    const later = flat.findIndex(
      (section, index) =>
        index >= next &&
        section.level.toUpperCase() === heading.level &&
        outlineTitleKey(section.title) === outlineTitleKey(heading.title),
    );

    if (later >= next) {
      result.set(lineIndex, flat[later].id);
      next = later + 1;
    }
  });

  return result;
}

function ReadonlySource({
  source,
  sections,
  sectionRefs,
  targetLine,
}: {
  source: string;
  sections: RenderedSection[];
  sectionRefs: MutableRefObject<Map<string, HTMLElement>>;
  targetLine?: number;
}) {
  const sectionIDs = useMemo(() => sourceSectionIDs(source, sections), [sections, source]);
  const lines = source.split("\n");
  const targetRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (!targetRef.current) return;
    targetRef.current.scrollIntoView({ block: "center" });
    targetRef.current.focus({ preventScroll: true });
  }, [targetLine]);

  return (
    <pre className="ontology-source" aria-label="Note source">
      {lines.map((line, index) => (
        <span
          className={`ontology-source__line${targetLine === index + 1 ? " is-issue-target" : ""}`}
          data-source-line={index + 1}
          tabIndex={targetLine === index + 1 ? -1 : undefined}
          key={`${index}-${line}`}
          ref={(element) => {
            if (targetLine === index + 1) targetRef.current = element;
            const id = sectionIDs.get(index);

            if (!id) return;

            if (element) sectionRefs.current.set(id, element);
            else sectionRefs.current.delete(id);
          }}
        >
          <span className="ontology-source__number" aria-hidden="true">
            {index + 1}
          </span>
          <code>{line || " "}</code>
        </span>
      ))}
    </pre>
  );
}

type HeadingTag = "h1" | "h2" | "h3" | "h4" | "h5" | "h6";

type RegisterHeading = (sectionId: string) => (element: HTMLElement | null) => void;

/**
 * Heading components for a whole-document Markdown body. Each heading
 * registers by its source offset, so the component types stay stable across
 * renders (the memoized body does not re-parse) and the outline still finds
 * the nth heading in document order.
 */
function documentHeadingComponents(
  refs: MutableRefObject<Map<number, HTMLElement>>,
): MarkdownComponents {
  const heading = (tag: HeadingTag) =>
    function Heading({ node, children }: { children?: ReactNode } & ExtraProps) {
      const offset = node?.position?.start.offset;

      return createElement(
        tag,
        {
          ref: (element: HTMLElement | null) => {
            if (offset === undefined) return;

            if (element) {
              element.dataset.readingAnchor = `heading:${tag}:${element.textContent ?? ""}`;
              refs.current.set(offset, element);
            } else refs.current.delete(offset);
          },
        },
        children,
      );
    };

  return {
    h1: heading("h1"),
    h2: heading("h2"),
    h3: heading("h3"),
    h4: heading("h4"),
    h5: heading("h5"),
    h6: heading("h6"),
  };
}

function headingTag(level: string | undefined): HeadingTag {
  switch (level?.toUpperCase()) {
    case "H1":
      return "h1";
    case "H3":
      return "h3";
    case "H4":
      return "h4";
    case "H5":
      return "h5";
    case "H6":
      return "h6";
    default:
      return "h2";
  }
}

type SectionWalkerProps = {
  sections: RenderedSection[];
  registerHeading: RegisterHeading;
  markdownComponents: MarkdownComponents;
  keyPrefix?: string;
};

/**
 * SectionWalker renders the note body as a depth-first preorder traversal of
 * the parsed section tree, using each section's own-content. Each section
 * heading registers its DOM element by section id for outline navigation.
 *
 * Typed sections (those carrying `typeName` + `previewTemplate`) render
 * inside a collapsible `TypedSectionCard`; their children recurse *inside*
 * the card body so expanding/collapsing a parent hides every descendant.
 */
function SectionWalker({
  sections,
  registerHeading,
  markdownComponents,
  keyPrefix = "",
}: SectionWalkerProps) {
  return (
    <>
      {sections.map((section, index) => {
        const key = `${keyPrefix}${section.id || index}`;
        const level = headingTag(section.level);
        const ownContent = convertWikilinks(section.content || "");

        const bodyMarkdown = ownContent ? (
          <NoteMarkdown components={markdownComponents}>{ownContent}</NoteMarkdown>
        ) : null;

        const childWalker =
          section.children && section.children.length > 0 ? (
            <SectionWalker
              sections={section.children}
              registerHeading={registerHeading}
              markdownComponents={markdownComponents}
              keyPrefix={`${key}-`}
            />
          ) : null;

        const isTyped = Boolean(section.typeName && section.previewTemplate);

        return (
          <section key={key} className="ontology-section">
            {createElement(
              level,
              {
                ref: section.id ? registerHeading(section.id) : undefined,
                "data-reading-anchor": section.id,
              },
              displayTitle(section.title),
            )}
            {isTyped ? (
              <TypedSectionCard section={section} markdownComponents={markdownComponents}>
                {bodyMarkdown}
                {childWalker}
              </TypedSectionCard>
            ) : (
              <>
                {bodyMarkdown}
                {childWalker}
              </>
            )}
          </section>
        );
      })}
    </>
  );
}

// Headings keep their Markdown; note titles arrive as plain text. Compare the
// text a reader sees so an H1 like `[[Sync]] 2022` still matches its title.
function outlineTitleKey(value: string | undefined): string {
  return displayTitle(normalizeHeadingText(value || "")).toLocaleLowerCase();
}

function outlineSectionNotePath(section: RenderedSection): string {
  if (section.notePath) return section.notePath;

  return section.id.split("#", 1)[0] || "";
}

function isCurrentFileWrapper(section: RenderedSection): boolean {
  return section.locator?.toUpperCase() === "FILE";
}

function isCurrentNoteIdentityRoot(
  section: RenderedSection,
  currentNotePath: string,
  currentNoteTitle: string,
): boolean {
  return (
    section.locator?.toUpperCase() === "NOTE" &&
    (!currentNotePath || outlineSectionNotePath(section) === currentNotePath) &&
    outlineTitleKey(section.title) !== "" &&
    outlineTitleKey(section.title) === outlineTitleKey(currentNoteTitle)
  );
}

function isIdentityH1(
  section: RenderedSection,
  currentNotePath: string,
  currentNoteTitle: string,
): boolean {
  return (
    section.level.toUpperCase() === "H1" &&
    (!currentNotePath || outlineSectionNotePath(section) === currentNotePath) &&
    outlineTitleKey(section.title) !== "" &&
    outlineTitleKey(section.title) === outlineTitleKey(currentNoteTitle)
  );
}

/**
 * Project the outline for display without changing any node identity. A note
 * FILE node is a transport/container wrapper, and a direct H1 that repeats the
 * note title is its Markdown counterpart. Only those two presentation layers
 * are promoted; nested and duplicate-titled nodes remain in their authored
 * order with their canonical ids.
 */
function projectOutlineRoots(
  sections: RenderedSection[],
  currentNotePath?: string | null,
  currentNoteTitle?: string | null,
): RenderedSection[] {
  if (sections.length === 0) return sections;

  let roots = sections;

  const fileIndex = roots.findIndex(
    (section) =>
      isCurrentFileWrapper(section) ||
      isCurrentNoteIdentityRoot(section, currentNotePath || "", currentNoteTitle || ""),
  );

  if (fileIndex >= 0) {
    const file = roots[fileIndex];
    roots = [...roots.slice(0, fileIndex), ...(file.children || []), ...roots.slice(fileIndex + 1)];
  }

  if (!currentNoteTitle) return roots;

  // Remove only the first direct identity H1. A second H1 with the same title
  // is a separate canonical target and must remain visible.
  const identityIndex = roots.findIndex((section) =>
    isIdentityH1(section, currentNotePath || "", currentNoteTitle),
  );

  if (identityIndex < 0) {
    return roots;
  }

  const identity = roots[identityIndex];

  return [
    ...roots.slice(0, identityIndex),
    ...(identity.children || []),
    ...roots.slice(identityIndex + 1),
  ];
}

function structuralNodeLabel(node: StructuralNode): string {
  return node.label || node.title || publicTypeName(node.typeName) || "Untitled";
}

function parseAnchorFromPath(path: string | null | undefined): string | null {
  if (!path) return null;
  const idx = path.indexOf("#");

  if (idx === -1 || idx === path.length - 1) return null;

  return path.slice(idx + 1);
}

// Collapsed sections keep their bodies mounted; open the target (when it is a
// disclosure itself) and every disclosure around it so it can scroll into view.
function openEnclosingDisclosures(target: HTMLElement) {
  for (
    let details = target.closest("details");
    details;
    details = details.parentElement?.closest("details") ?? null
  ) {
    details.open = true;
  }
}

function structuralNodeDirectListChildren(node: StructuralNode): StructuralNode[] {
  const children = node.children || [];

  return node.list ? children : children.filter((child) => child.list || child.fieldList);
}

function findStructuralMatch(
  roots: StructuralNode[],
  predicate: (node: StructuralNode) => boolean,
): { root: StructuralNode; node: StructuralNode } | null {
  for (const root of roots) {
    const queue = [root];

    while (queue.length > 0) {
      const current = queue.shift();

      if (!current) continue;

      if (predicate(current)) return { root, node: current };
      queue.push(...(current.children || []));
    }
  }

  return null;
}

function structuralNodeToOutlineSection(node: StructuralNode): RenderedSection {
  return {
    id: node.nodeId,
    title: structuralNodeLabel(node),
    level: node.level || "H2",
    content: node.content || "",
    notePath: node.notePath,
    parentId: node.parentNodeId,
    locator: node.locator,
    children: (node.children || []).map(structuralNodeToOutlineSection),
  };
}

function structuralCite(node: StructuralNode) {
  const target = targetRefForNode(node);
  const ref = isString(target) ? { kind: "NOTE", notePath: target } : target;

  return JSON.stringify(
    recordTarget(structuralNodeLabel(node), ref, node.properties, [], node.fieldName),
  );
}

function StructuralNodeView({
  rootNodes,
  initialAnchor,
  sectionRefs,
  onOpenNode,
  markdownComponents,
}: {
  rootNodes: StructuralNode[];
  initialAnchor?: string | null;
  sectionRefs: MutableRefObject<Map<string, HTMLElement>>;
  onOpenNode?: (node: StructuralNode) => void;
  markdownComponents: MarkdownComponents;
}) {
  // Handle initialAnchor: scroll to matching section. Latch by anchor so we
  // only scroll once per anchor change because `rootNodes` gets a fresh array
  // reference on every parent re-render. Repeating this effect mid-scroll
  // would pull the reading surface back to the anchor.
  const lastScrolledAnchor = useRef<string | null>(null);
  useEffect(() => {
    if (!initialAnchor) {
      lastScrolledAnchor.current = null;

      return;
    }

    if (lastScrolledAnchor.current === initialAnchor) return;

    const needle = initialAnchor.startsWith("^")
      ? initialAnchor
      : initialAnchor.startsWith("#^")
        ? initialAnchor.slice(1)
        : initialAnchor;

    const match = findStructuralMatch(rootNodes, (current) => {
      const currentID = current.nodeId || "";

      return (
        currentID === needle ||
        currentID.endsWith(`#${needle}`) ||
        currentID.endsWith(`#${initialAnchor}`)
      );
    });

    if (match) {
      lastScrolledAnchor.current = initialAnchor;
      requestAnimationFrame(() => {
        sectionRefs.current
          .get(match.root.nodeId)
          ?.scrollIntoView({ behavior: scrollBehavior(), block: "start" });
      });
    }
  }, [initialAnchor, rootNodes, sectionRefs]);

  if (rootNodes.length === 0) return null;

  function renderChild(node: StructuralNode): ReactNode {
    const listNodes = structuralNodeDirectListChildren(node);
    const opensPane = (node.fieldName || node.fieldPath) && node.sectionDisplay !== "INLINE";
    const citation = structuralCite(node);

    const heading = (
      <>
        <span>{structuralNodeLabel(node)}</span>
        {listNodes.length > 0 && (
          <span className="ontology-struct__section-badge">{listNodes.length}</span>
        )}
      </>
    );

    return (
      <section
        key={node.nodeId}
        className="ontology-struct__child-section"
        data-rhizome-cite={opensPane ? citation : undefined}
        data-reading-anchor={node.nodeId}
        ref={(el) => {
          if (el) sectionRefs.current.set(node.nodeId, el);
          else sectionRefs.current.delete(node.nodeId);
        }}
      >
        <h3
          className="ontology-struct__section-title"
          data-rhizome-cite={opensPane ? undefined : citation}
        >
          {opensPane ? (
            <button
              type="button"
              className="ontology-struct__section-heading-link"
              onClick={() => onOpenNode?.(node)}
            >
              {heading}
            </button>
          ) : (
            heading
          )}
        </h3>
        {!opensPane && renderBody(node, listNodes, true)}
      </section>
    );
  }

  function renderBody(
    node: StructuralNode,
    listNodes: StructuralNode[],
    showSections: boolean,
  ): ReactNode {
    const markdown = convertWikilinks(node.content || "");

    const sections = showSections
      ? (node.children || []).filter(
          (child) => !listNodes.some((item) => item.nodeId === child.nodeId),
        )
      : [];

    return (
      <>
        {markdown && (
          <div className="ontology-struct__section-body">
            <NoteMarkdown components={markdownComponents}>{markdown}</NoteMarkdown>
          </div>
        )}
        {listNodes.length > 0 && (
          <div className="ontology-struct__section-collection">
            <div className="ontology-struct__section-collection-label">Included nodes</div>
            <ul className="ontology-struct__section-list">
              {listNodes.map((child) => {
                const type = publicTypeName(child.typeName);

                return (
                  <li key={child.nodeId} data-rhizome-cite={structuralCite(child)}>
                    <button
                      type="button"
                      className="ontology-struct__section-list-item"
                      onClick={() => onOpenNode?.(child)}
                    >
                      <span className="ontology-struct__section-list-title">
                        {structuralNodeLabel(child)}
                      </span>
                      {type && <span className="ontology-struct__section-list-meta">{type}</span>}
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        )}
        {sections.length > 0 && (
          <div className="ontology-struct__children">{sections.map(renderChild)}</div>
        )}
      </>
    );
  }

  return (
    <div className="ontology-struct ontology-struct--vertical">
      <div className="ontology-struct__sections">
        {rootNodes.map((root) => (
          <section
            key={root.nodeId}
            className="ontology-struct__section"
            data-reading-anchor={root.nodeId}
            ref={(el) => {
              if (el) sectionRefs.current.set(root.nodeId, el);
              else sectionRefs.current.delete(root.nodeId);
            }}
          >
            {renderBody(
              root,
              structuralNodeDirectListChildren(root),
              root.locator === "FILE" || root.locator === "SECTION",
            )}
          </section>
        ))}
      </div>
    </div>
  );
}

/** The page's shape while its note loads: a kind, a title, and a few lines. */
function NoteLoading() {
  return (
    <div className="note-loading">
      <p role="status" className="sr-only">
        Loading note…
      </p>
      {[18, 62, 94, 88, 71].map((width) => (
        <i key={width} aria-hidden="true" style={{ inlineSize: `${width}%` }} />
      ))}
    </div>
  );
}

export function OntologyNotePane({
  active = true,
  bodyResident = true,
  loading,
  error,
  onRetry,
  rendered: renderedProp = null,
  workspace: canonicalWorkspace,
  initialAnchor: initialAnchorProp,
  documentQuery,
  applicationHref,
  onOpen,
  onOpenNode,
  onStageOps,
  vaultKey = null,
  onContextChange,
  viewMode = "read",
  onViewModeChange,
  presentationControls,
  renderPresentation,
  crumbs = NO_CRUMBS,
  recordNote = null,
  onOpenNote,
  failedTarget = "",
  onStartEditing,
  editing: requestedEditing = false,
  editSession,
  issueTarget,
  issueFallback = false,
  validationIssueCount,
  validationHealth,
  onOpenIssues,
}: Props) {
  const readOnlyReason = nodeReadOnlyReason(canonicalWorkspace);

  const editing = requestedEditing && !readOnlyReason;
  const paneRef = useRef<HTMLElement | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const revealedIssueNavigation = useRef<string | null>(null);
  const [focusUnavailable, setFocusUnavailable] = useState(false);
  const locator = useMemo(() => focusedNodeLocator(canonicalWorkspace), [canonicalWorkspace]);
  const [copyLinkMessage, setCopyLinkMessage] = useState<string | null>(null);

  useEffect(() => {
    if (!copyLinkMessage) return;
    const timer = window.setTimeout(() => setCopyLinkMessage(null), 4000);

    return () => window.clearTimeout(timer);
  }, [copyLinkMessage]);

  const headerSlot = useContext(NoteHeaderSlot);
  const { paneCollapsed } = useShellPanes();
  // A view presenting the note adds its subtitle and actions to this header.
  const viewHeader = useViewHeaderSlotRefs();
  const framedView = viewMode === "custom";
  // An HTML preview's Refresh and Open sit in the header line.
  const [htmlActions, setHTMLActions] = useState<HTMLElement | null>(null);
  const content = canonicalWorkspace?.content || null;
  const renderedBase = content?.rendered || renderedProp || null;

  const hasReadableContent = Boolean(
    renderedBase || content?.source || (framedView && renderPresentation),
  );

  const renderedSections = useMemo(
    () => selectWorkspaceRenderedSections(canonicalWorkspace, renderedBase),
    [canonicalWorkspace, renderedBase],
  );

  const rendered = useMemo(() => {
    if (!renderedBase) return null;

    return {
      ...renderedBase,
      sections: renderedSections,
    };
  }, [renderedBase, renderedSections]);

  const assessment = content?.assessment || null;

  const workspaceNodeRef = useMemo(
    () => nodeRefLikeForWorkspace(canonicalWorkspace, rendered),
    [canonicalWorkspace, rendered],
  );

  const workspacePath =
    rendered?.path || canonicalWorkspace?.node.notePath || canonicalWorkspace?.content.path;

  const stagedTarget = useMemo(
    () => ({ ref: workspaceNodeRef, paths: [workspacePath] }),
    [workspacePath, workspaceNodeRef],
  );

  const changedFieldNames = useMemo(
    () => changedFields(editSession, stagedTarget),
    [editSession, stagedTarget],
  );

  const dirtyCollectionNames = useMemo(
    () => changedCollections(editSession, stagedTarget),
    [editSession, stagedTarget],
  );

  const needsFix = locator?.status === "requires_fix";

  const missingItemSource =
    needsFix &&
    !(canonicalWorkspace?.linkFixOps && canonicalWorkspace.linkFixOps.length > 0) &&
    !canonicalWorkspace?.sourceRevision &&
    Boolean(locator?.fixActions?.some((action) => /#item-\d+$/.test(action.ref.nodeId ?? "")));

  const handleCopyLocatorLink = async () => {
    setCopyLinkMessage(null);

    if (!locator) {
      setCopyLinkMessage(locatorDiagnostic(null));

      return;
    }

    const link = locator.linkTarget?.wikilink || locator.linkTarget?.markdown;

    if (locator.status === "linkable" && link) {
      try {
        await navigator.clipboard.writeText(link);
        setCopyLinkMessage("Copied link.");
      } catch {
        setCopyLinkMessage("Clipboard unavailable.");
      }

      return;
    }

    if (locator.status === "requires_fix") {
      if (readOnlyReason || missingItemSource) return;

      const revision = canonicalWorkspace?.sourceRevision;

      const ops =
        canonicalWorkspace?.linkFixOps && canonicalWorkspace.linkFixOps.length > 0
          ? canonicalWorkspace.linkFixOps
          : locator.fixActions?.map(({ ref, blockId }): OntologyEditOp => {
              // A pending item click carries its fingerprint in the path until stage verifies it.
              const item = /#item-\d+$/.test(ref.nodeId ?? "");

              const op: OntologyEditOp = {
                kind: "ensureBlockID",
                path: item ? publicWorkspaceRef(ref) : ref.notePath,
                nodeId: ref.nodeId,
                structuralFingerprint: item ? undefined : ref.structuralFingerprint,
                blockId,
              };

              if (item && revision) {
                op.expected = {
                  sourceHash: revision.contentFingerprint,
                  sourceContent: revision.content,
                };
              }

              return op;
            });

      if (ops && ops.length > 0 && onStageOps) {
        try {
          await onStageOps(ops);
          setCopyLinkMessage("Block ID fix staged.");
        } catch {
          setCopyLinkMessage("Could not stage the Block ID fix.");
        }
      } else {
        setCopyLinkMessage(locatorDiagnostic(locator));
      }

      return;
    }

    setCopyLinkMessage(locatorDiagnostic(locator));
  };

  const readFieldNodes = useMemo(() => {
    const focusedID = canonicalWorkspace?.focusedNodeId || "";

    return (canonicalWorkspace?.nodes || []).filter(
      (node): node is WorkspaceFieldNode =>
        node.kind === "field" && (!focusedID || node.parentId === focusedID),
    );
  }, [canonicalWorkspace]);

  const checkboxName = readFieldNodes.find(isCheckbox)?.field.name;

  const matchingEdit = checkboxName ? stagedFieldOp(editSession, stagedTarget, checkboxName) : null;

  const doneEdit =
    matchingEdit && isOwnEdit(matchingEdit, canonicalWorkspace?.node.ref) ? matchingEdit : null;

  // Only the server knows what clearing the checkbox or another spelling reads as.
  const stagedDone = ["true", "false"].find(
    (value) => doneEdit && value === stagedOpValue(doneEdit),
  );

  // An edit back to the file's value ends with nothing staged, while this
  // workspace can still have the value staged before it. The file's value holds
  // until the next read. Any other edit can end saved or discarded, so once it
  // is gone only a read can tell.
  const [lastStaged, setLastStaged] = useState<{
    workspace: NodeWorkspace | null;
    fileValue: string | undefined;
  } | null>(null);

  if (doneEdit) {
    const expected = doneEdit.expected?.field;
    const inFile = expected?.kind === "scalar" ? expected.scalar : undefined;
    const fileValue = stagedDone === inFile ? inFile : undefined;

    if (lastStaged?.workspace !== canonicalWorkspace || lastStaged.fileValue !== fileValue) {
      setLastStaged({ workspace: canonicalWorkspace, fileValue });
    }
  }

  // A record shows as done when it is clicked, not when the server has staged
  // the edit and answered a read that includes it.
  const shownDone =
    stagedDone ??
    (lastStaged?.workspace === canonicalWorkspace ? lastStaged?.fileValue : undefined);

  // Canonical field-node graph (with schema typeName + enumValues) feeds the
  // identity strip and property panel directly.
  const workspaceFieldNodes = useMemo<WorkspaceFieldNode[]>(
    () =>
      applyDirtyToFieldNodes(readFieldNodes, changedFieldNames).map((node) =>
        shownDone === undefined || node.field.name !== checkboxName || !isCheckbox(node)
          ? node
          : { ...node, field: { ...node.field, values: [shownDone] } },
      ),
    [changedFieldNames, checkboxName, readFieldNodes, shownDone],
  );

  const identityPartition = useMemo(
    () => pickIdentityFields(workspaceFieldNodes),
    [workspaceFieldNodes],
  );

  // Focused workspace node — where BodyWalker roots its render. The server
  // publishes `focusedNodeId` + canonical `nodes[]` in every response; this
  // just wires them together for the client walker.
  const focusedWorkspaceNode = useMemo(() => {
    const nodes = canonicalWorkspace?.nodes;
    const id = canonicalWorkspace?.focusedNodeId;

    if (!nodes || !id) return null;

    return nodes.find((node) => node.id === id) || null;
  }, [canonicalWorkspace]);

  const effectiveStatus = useMemo(() => {
    const base = canonicalWorkspace?.status || {
      dirty: false,
      validation: { issueCount: 0 },
      freshness: {},
      session: {},
      hasWarnings: false,
    };

    const touched = isTouched(editSession, stagedTarget);

    const fieldDirty = Array.from(changedFieldNames).length > 0;
    const collectionDirty = Array.from(dirtyCollectionNames).length > 0;

    const hasDirtySession =
      Boolean(editSession?.hasUncommittedChanges) ||
      editSession?.status === "dirty" ||
      editSession?.status === "rebased" ||
      editSession?.status === "conflicted";

    const hasSessionIndicator = hasDirtySession || editSession?.status === "stale";

    const sessionState =
      touched && hasSessionIndicator && editSession?.status ? { state: editSession.status } : {};

    const freshnessState =
      workspacePath && (editSession?.stalePaths || []).includes(workspacePath)
        ? {
            state:
              editSession?.status === "rebased" ||
              editSession?.status === "conflicted" ||
              editSession?.status === "stale"
                ? editSession.status
                : "stale",
          }
        : {};

    return mergeStatus(base, {
      dirty: base.dirty || fieldDirty || collectionDirty || (hasDirtySession && touched),
      session: sessionState,
      freshness: freshnessState,
      hasWarnings: base.hasWarnings || (base.validation?.issueCount || 0) > 0,
    });
  }, [
    canonicalWorkspace?.status,
    changedFieldNames,
    dirtyCollectionNames,
    editSession,
    stagedTarget,
    workspacePath,
  ]);

  const initialAnchor = initialAnchorProp ?? parseAnchorFromPath(rendered?.path);
  const readingRef = canonicalWorkspace?.node.ref;

  // A fingerprint tracks content revisions, not the lifetime of the reading state or editor.
  const readingIdentity = `${canonicalNodeRefKey(
    readingRef ? { ...readingRef, structuralFingerprint: "" } : readingRef,
  )}|${viewMode}`;

  const navigation = `${applicationHref ?? ""}|${initialAnchor ?? ""}|${issueTarget ? serializeIssueTarget(issueTarget) : ""}`;
  const issueNavigation = `${readingIdentity}|${navigation}`;

  const readingState = useNoteReadingState({
    identity: readingIdentity,
    navigation,
    active,
    resident: bodyResident,
    mounted: hasReadableContent,
    containerRef: scrollRef,
  });

  const structural = selectWorkspaceStructuralView(canonicalWorkspace);
  const structuralTabs = useMemo(() => structural?.tabs || [], [structural?.tabs]);
  const structuralRoot = structural?.root || null;

  const structuralNodes = useMemo(
    () => (structuralRoot ? [structuralRoot] : structuralTabs.flatMap((tab) => tab.nodes || [])),
    [structuralRoot, structuralTabs],
  );

  const useStructuralMode = viewMode === "read" && structuralNodes.length > 0;
  const headingRefs = useRef<Map<number, HTMLElement>>(new Map());
  const sectionHeadingRefs = useRef<Map<string, HTMLElement>>(new Map());
  const structuralSectionRefs = useRef<Map<string, HTMLElement>>(new Map());
  const sourceSectionRefs = useRef<Map<string, HTMLElement>>(new Map());
  const sourceEditorRef = useRef<MarkdownEditorHandle | null>(null);

  const currentWorkspaceIsNote = canonicalWorkspace?.node.ref.kind?.toUpperCase() === "NOTE";

  const currentNotePath = rendered?.path
    ? notePathFromLocator(rendered.path)
    : currentWorkspaceIsNote
      ? canonicalWorkspace.node.notePath || canonicalWorkspace.content.path
      : null;

  const currentNoteTitle = rendered?.title
    ? rendered.title
    : currentWorkspaceIsNote
      ? canonicalWorkspace.content.title || canonicalWorkspace.node.title
      : null;

  const outlineRoots = useMemo(
    () =>
      projectOutlineRoots(
        useStructuralMode
          ? structuralNodes.map(structuralNodeToOutlineSection)
          : rendered?.sections || [],
        currentNotePath,
        currentNoteTitle,
      ),
    [currentNotePath, currentNoteTitle, rendered?.sections, structuralNodes, useStructuralMode],
  );

  const resolvedType = publicTypeName(canonicalWorkspace?.content.resolvedType);
  const typeLabel = useTypeLabel();

  const toolbarPath =
    canonicalWorkspace?.node.notePath || canonicalWorkspace?.content.path || rendered?.path || "";

  const isActiveHTML =
    content?.format === "html" &&
    content.sourceCapabilities?.includes("active_content_viewing") === true &&
    Boolean(toolbarPath);

  const isMarkdownSource = !content?.source && (!content?.format || content.format === "markdown");

  const sourceText = content?.source
    ? canonicalWorkspace?.sourceRevision?.content || content.source.text
    : content?.markdown || rendered?.rendered || "";

  const sourceSections = useMemo(
    () => (rendered?.sections?.length ? rendered.sections : outlineRoots),
    [outlineRoots, rendered?.sections],
  );

  const sourceSectionLines = useMemo(() => {
    const lines = new Map<string, number>();
    sourceSectionIDs(sourceText, sourceSections).forEach((id, line) => lines.set(id, line));

    return lines;
  }, [sourceSections, sourceText]);

  const sourceLinks = useRhizomeMarkdownLinks({
    currentPath: toolbarPath,
    rendered,
    onOpen,
  });

  // Map each rendered section by id to its document-order index so the outline
  // can resolve a promoted section against the unchanged markdown DOM.
  const sectionIndexMap = useMemo(() => {
    const map = new Map<string, number>();
    const bodySections = useStructuralMode ? [] : flattenSections(rendered?.sections || []);
    bodySections.forEach(({ section }, index) => {
      if (section.id) map.set(section.id, index);
    });

    return map;
  }, [rendered?.sections, useStructuralMode]);

  const markdown = useMemo(() => {
    if (!rendered) return "";

    return convertWikilinks(rendered.rendered || "");
  }, [rendered]);

  const prefaceMarkdown = useMemo(() => extractPrefaceMarkdown(markdown), [markdown]);

  // Use the section walker only when at least one section is typed; plain
  // notes stay on the single-markdown path so pre-heading content (anything
  // before the first H*) still renders.
  const useSectionWalker = useMemo(
    () => anySectionTyped(rendered?.sections || []),
    [rendered?.sections],
  );

  // issueCount must SUM across top-level, field, and relation issues,
  // not short-circuit on the first truthy source.
  const issueCount = useMemo(() => {
    if (canonicalWorkspace) {
      return effectiveStatus.validation.issueCount || 0;
    }

    if (!assessment) return 0;
    const top = assessment.issues?.length ?? 0;

    const fields = (assessment.fields ?? []).reduce(
      (sum, field) => sum + (field.issues?.length ?? 0),
      0,
    );

    const relations = (assessment.relations ?? []).reduce(
      (sum, relation) => sum + (relation.issues?.length ?? 0),
      0,
    );

    return top + fields + relations;
  }, [assessment, canonicalWorkspace, effectiveStatus.validation.issueCount]);

  // Group issues by origin so the expandable block can render them with a
  // readable hierarchy: top-level note issues, then per-field and
  // per-relation issues labeled by the field/relation name.
  const issueSections = useMemo(() => {
    const sections: Array<{
      key: string;
      label: string;
      issues: Array<{ code?: string; message?: string }>;
    }> = [];

    if (!assessment) return sections;

    if (assessment.issues && assessment.issues.length > 0) {
      sections.push({
        key: "top",
        label: "Note",
        issues: assessment.issues,
      });
    }

    (assessment.fields ?? []).forEach((field) => {
      if (field.issues && field.issues.length > 0) {
        sections.push({
          key: `field-${field.name ?? ""}`,
          label: field.name ? `Field · ${field.name}` : "Field",
          issues: field.issues,
        });
      }
    });
    (assessment.relations ?? []).forEach((relation) => {
      if (relation.issues && relation.issues.length > 0) {
        sections.push({
          key: `relation-${relation.name ?? ""}`,
          label: relation.name ? `Relation · ${relation.name}` : "Relation",
          issues: relation.issues,
        });
      }
    });

    return sections;
  }, [assessment]);

  const markdownComponents = useMemo<MarkdownComponents>(
    () => ({
      a: ({ href, children }) => {
        const target = resolveRenderedLinkTarget(href, rendered);

        if (target) {
          return (
            <NoteLinkPreview target={target} from={toolbarPath} open={onOpen}>
              {children}
            </NoteLinkPreview>
          );
        }

        return (
          <a href={href} target="_blank" rel="noreferrer">
            {children}
          </a>
        );
      },
    }),
    [onOpen, rendered, toolbarPath],
  );

  const documentMarkdownComponents = useMemo<MarkdownComponents>(
    () => ({ ...documentHeadingComponents(headingRefs), ...markdownComponents }),
    [markdownComponents],
  );

  const registerHeading = useCallback<RegisterHeading>(
    (sectionId) => (element) => {
      if (element) sectionHeadingRefs.current.set(sectionId, element);
      else sectionHeadingRefs.current.delete(sectionId);
    },
    [],
  );

  // The element that renders an outline section in the current view, if any.
  const outlineTarget = useCallback(
    (section: RenderedSection): HTMLElement | null => {
      const index = sectionIndexMap.get(section.id);

      const documentHeading = () =>
        index === undefined
          ? undefined
          : [...headingRefs.current].sort(([left], [right]) => left - right)[index]?.[1];

      return (
        structuralSectionRefs.current.get(section.id) ??
        sourceSectionRefs.current.get(section.id) ??
        sectionHeadingRefs.current.get(section.id) ??
        documentHeading() ??
        null
      );
    },
    [sectionIndexMap],
  );

  const outlineParents = useMemo(() => {
    const parents = new Map<string, RenderedSection>();

    const visit = (section: RenderedSection) =>
      section.children?.forEach((child) => {
        parents.set(child.id, section);
        visit(child);
      });

    outlineRoots.forEach(visit);

    return parents;
  }, [outlineRoots]);

  // The outline moves within this note, expanding collapsed sections on the
  // way. A section that does not render here scrolls to its nearest ancestor.
  const navigateOutline = useCallback(
    (section: RenderedSection) => {
      const sourceLine = sourceSectionLines.get(section.id);

      if (!structuralSectionRefs.current.has(section.id) && sourceEditorRef.current) {
        if (sourceLine !== undefined) sourceEditorRef.current.revealLine(sourceLine + 1);

        return;
      }

      for (
        let current: RenderedSection | undefined = section;
        current;
        current = outlineParents.get(current.id)
      ) {
        const target = outlineTarget(current);

        if (target) {
          openEnclosingDisclosures(target);
          target.scrollIntoView({ behavior: scrollBehavior(), block: "start" });

          return;
        }
      }
    },
    [outlineParents, outlineTarget, sourceSectionLines],
  );

  const factsShown = viewMode === "read" && !isActiveHTML;

  const tabContext = useMemo<NoteTabContext | null>(
    () =>
      canonicalWorkspace
        ? {
            workspace: canonicalWorkspace,
            outline: { sections: outlineRoots, navigate: navigateOutline, target: outlineTarget },
            factsShown,
            openNode: onOpenNode,
          }
        : null,
    [canonicalWorkspace, factsShown, navigateOutline, onOpenNode, outlineRoots, outlineTarget],
  );

  useEffect(() => {
    onContextChange?.(tabContext);
  }, [onContextChange, tabContext]);
  useEffect(() => () => onContextChange?.(null), [onContextChange]);

  const sourceTargetRange = issueTarget ? issueTargetToTextRange(sourceText, issueTarget) : null;

  const sourceTargetLine = readingState.restoring
    ? undefined
    : issueTarget?.unit === "line" && issueTarget.start !== undefined
      ? Math.max(1, issueTarget.start)
      : issueTarget?.unit === "utf8_bytes" && issueTarget.start !== undefined
        ? utf8ByteRangeToLineRange(
            sourceText,
            issueTarget.start,
            issueTarget.end ?? issueTarget.start,
          ).startLine
        : sourceTargetRange
          ? sourceText.slice(0, sourceTargetRange.from).split(/\r\n|\n/).length
          : undefined;

  useEffect(() => {
    const pane = paneRef.current;

    if (revealedIssueNavigation.current !== issueNavigation) revealedIssueNavigation.current = null;

    if (
      !pane ||
      !rendered ||
      !issueTarget ||
      viewMode === "source" ||
      !bodyResident ||
      readingState.restoring
    )
      return;
    let selector = "";

    if (issueTarget.field) selector = `[data-field="${CSS.escape(issueTarget.field)}"]`;
    else if (issueTarget.relation) {
      selector = `[data-relation="${CSS.escape(issueTarget.relation)}"]`;
    }

    if (!selector) return;
    const target = pane.querySelector<HTMLElement>(selector);
    setFocusUnavailable(!target);

    if (!target) return;
    target.classList.add("is-issue-target");
    target.tabIndex = -1;

    if (revealedIssueNavigation.current === null) {
      revealedIssueNavigation.current = issueNavigation;
      openEnclosingDisclosures(target);
      target.scrollIntoView({ block: "center" });
      target.focus({ preventScroll: true });
    }

    return () => target.classList.remove("is-issue-target");
  }, [
    bodyResident,
    canonicalWorkspace,
    issueNavigation,
    issueTarget,
    readingState.restoring,
    rendered,
    viewMode,
  ]);

  const nodeRef = canonicalWorkspace?.node.ref;
  const wholeNote = !nodeRef || nodeRef.kind === "NOTE";

  const focusedData =
    focusedWorkspaceNode && isContentNode(focusedWorkspaceNode) ? focusedWorkspaceNode.data : null;

  // A record written as a list item has no heading level; its text is a sentence.
  const item = nodeRef?.kind === "EMBEDDED" && isMarkdownSource && !focusedData?.level;
  const identifier = identityPartition.identifier?.field.values?.[0];

  const knownFields = useMemo(
    () =>
      fieldNames(
        workspaceFieldNodes.filter((node) => node.field.present).map((node) => node.field.name),
      ),
    [workspaceFieldNodes],
  );

  const itemParts = useMemo(() => {
    if (!item) return null;
    const { headline, rest } = itemText(content?.markdown ?? "", knownFields);

    return { ...splitHeadline(headline), nested: rest };
  }, [content?.markdown, item, knownFields]);

  // The served title of a record is cut short, so its own text names it.
  const fullTitle =
    itemParts?.title ||
    withoutIdPrefix(
      (wholeNote ? null : focusedData?.title) ||
        content?.title ||
        canonicalWorkspace?.node.title ||
        rendered?.title ||
        "",
      wholeNote ? undefined : identifier,
    );

  const title = displayTitle(fullTitle);

  // What the page prints under its facts, which they need not print again.
  const repeated = useMemo(
    () => repeatedIn([content?.markdown || rendered?.rendered || "", fullTitle].join("\n\n")),
    [content?.markdown, fullTitle, rendered?.rendered],
  );

  const summary = workspaceFieldNodes.find(
    (node) => node.field.name === "summary" && hasValue(node),
  );

  const summaryText = summary?.field.values?.[0] ?? "";

  const leadText =
    itemParts?.rest ||
    (summary && !item && !editing && viewMode === "read" && !repeated(summaryText)
      ? summaryText
      : "");

  const checkbox = workspaceFieldNodes.find(isCheckbox);

  // What sort of its type it is, such as a reference doc's `referenceKind`,
  // reads on the line that names the type.
  const kindField = editing
    ? undefined
    : workspaceFieldNodes.find(
        (node) => /kind$/i.test(node.field.name) && isEnumField(node) && hasValue(node),
      );

  // Reading, a fact is left out where the page's text already says it in full.
  // Editing shows every field, because each is a place to type.
  const factFields = useMemo(() => {
    const { identifier: id, status, version, lastUpdated, others } = identityPartition;

    // A note's own line has these, so its facts name the empty ones. A record's
    // line has only its id, which it cannot edit.
    const fields = recordNote
      ? [
          status,
          ...(checkbox ? [checkbox] : []),
          ...others.filter((node) => node !== checkbox),
          version,
          lastUpdated,
          ...(id && (!hasValue(id) || (editing && !effectiveFieldCapability(id).readOnlyReason))
            ? [id]
            : []),
        ]
      : [
          ...others,
          ...[id, status, version, lastUpdated].filter((node) => node && !hasValue(node)),
        ];

    return fields.filter((node): node is WorkspaceFieldNode => {
      if (!node) return false;

      const { sourceKind, valueKind, readOnlyReason } = effectiveFieldCapability(node);
      const ownText = sourceKind === "ITEM_SUMMARY" || sourceKind === "ITEM_DETAIL";

      if (editing) return !ownText || !readOnlyReason;

      // An item's own sentence and its nested lines are its title and its body.
      if (ownText) return false;

      if (node === summary || node === kindField) return false;

      // The page has a name, wherever the note writes it.
      if (node.field.name === "title" && !hasValue(node)) return false;

      return (
        valueKind !== "text" ||
        !(node.field.values || []).some(
          (value) => repeated(value) || displayTitle(value) === displayTitle(fullTitle),
        )
      );
    });
  }, [checkbox, editing, fullTitle, identityPartition, kindField, recordNote, repeated, summary]);

  const proseLine = (text: string) => (
    <NoteMarkdown components={markdownComponents}>{convertWikilinks(text)}</NoteMarkdown>
  );

  const context =
    recordNote && canonicalWorkspace && viewMode === "read"
      ? recordContext({
          note: recordNote,
          workspace: canonicalWorkspace,
          item,
          links: paneCollapsed,
          typeLabel,
          prose: proseLine,
        })
      : [];

  const propertyPanel = viewMode === "read" && canonicalWorkspace && (
    <OntologyPropertyPanel
      workspace={canonicalWorkspace}
      fields={factFields}
      editing={editing}
      changedFieldNames={changedFieldNames}
      onStageOps={onStageOps}
      vaultKey={vaultKey}
      onOpen={onOpen}
      rendered={rendered}
      linkFrom={toolbarPath}
      onStartEditing={readOnlyReason ? undefined : onStartEditing}
    >
      {context.length > 0 && context}
    </OntologyPropertyPanel>
  );

  const copyLink = locator && (
    <>
      <button
        type="button"
        className={`ontology-link-button${needsFix ? "" : " ontology-link-button--icon"}`}
        aria-label={needsFix ? undefined : "Copy link"}
        onClick={(event) => {
          event.stopPropagation();
          void handleCopyLocatorLink();
        }}
        disabled={Boolean((readOnlyReason || missingItemSource) && needsFix)}
        title={
          needsFix
            ? (readOnlyReason ?? locatorDiagnostic(locator))
            : locator.status === "linkable"
              ? "Copy link"
              : locatorDiagnostic(locator)
        }
      >
        <Link2 size={15} aria-hidden="true" />
        {needsFix && "Make linkable"}
      </button>
      {copyLinkMessage && (
        <span className="ontology-identity__said" role="status">
          {copyLinkMessage}
        </span>
      )}
    </>
  );

  const parentRef = canonicalWorkspace?.node.parentRef;
  const folder = toolbarPath.slice(0, Math.max(0, toolbarPath.lastIndexOf("/")));

  const place = (
    <>
      {parentRef ? (
        <span className="ontology-identity__parent">
          in{" "}
          <NoteLinkPreview
            target={publicWorkspaceRef(parentRef)}
            from={toolbarPath}
            open={(target, mode) => onOpen(target, mode)}
          >
            {displayTitle(canonicalWorkspace.node.parentTitle) || parentRef.notePath}
          </NoteLinkPreview>
        </span>
      ) : crumbs.length > 0 ? (
        <NodePath crumbs={crumbs} />
      ) : (
        folder && (
          <MiddleTruncate
            className="ontology-pane__toolbar-path"
            text={folder}
            title={toolbarPath}
            tail={folder.length - folder.lastIndexOf("/")}
          />
        )
      )}
      {copyLink}
    </>
  );

  const kind = resolvedType ? typeLabel(resolvedType) : wholeNote ? "Note" : "Section";
  const kindValue = kindField?.field.values?.[0];

  const kindLine = kindValue
    ? `${kind}, ${enumLabel(
        kindValue,
        kindField.field.capability?.enumOptions?.find((option) => option.value === kindValue)
          ?.label,
      ).toLowerCase()}`
    : kind;

  const leadNode = leadText ? proseLine(leadText) : null;

  const masthead = (heading: "full" | "line" | "named") =>
    canonicalWorkspace && (
      <OntologyIdentityStrip
        workspace={canonicalWorkspace}
        kind={kindLine}
        title={fullTitle}
        sentence={item}
        place={place}
        heading={heading}
        lead={heading === "full" ? leadNode : undefined}
        identity={identityPartition}
        // The source below is the editor there.
        editing={editing && viewMode === "read"}
        changedFieldNames={changedFieldNames}
        issueCount={validationIssueCount}
        validationHealth={validationHealth}
        onOpenIssues={onOpenIssues}
        dirty={effectiveStatus.dirty}
        onStageOps={onStageOps}
        vaultKey={vaultKey}
      />
    );

  const identityStrip = masthead("full") || (
    <div className="ontology-identity ontology-identity--placeholder">
      <h2 className="ontology-identity__title">
        {displayTitle(rendered?.title || "") || "Untitled"}
      </h2>
    </div>
  );

  // An HTML note carries its own heading, so its line leaves the title to it
  // and offers its fields behind Metadata.
  const showsHTML = isActiveHTML && viewMode === "read" && Boolean(rendered);

  const htmlHead = showsHTML && rendered && (
    <div className="ontology-pane__html-head">
      {masthead("named")}
      <HTMLRootMetadataPanel
        path={toolbarPath}
        fallbackTitle={content?.title || rendered.title || ""}
        frontmatter={rendered.frontmatter}
        existingFields={new Set(workspaceFieldNodes.map((node) => node.field.name))}
        editing={editing}
        dirtyFields={changedFieldNames}
        vaultKey={vaultKey}
        sourceRevision={canonicalWorkspace?.sourceRevision}
        onStageOps={onStageOps}
      >
        {propertyPanel}
      </HTMLRootMetadataPanel>
    </div>
  );

  const bodyContext = useMemo<BodyRenderContext | null>(
    () =>
      canonicalWorkspace
        ? {
            workspace: canonicalWorkspace,
            mode: editing ? "edit" : "view",
            vaultKey,
            rendered,
            onStageOps,
            onOpen,
            onOpenNode,
            registerSectionTarget: (nodeId, element) => {
              if (element) structuralSectionRefs.current.set(nodeId, element);
              else structuralSectionRefs.current.delete(nodeId);
            },
            lookupNode: (id) => canonicalWorkspace.nodes?.find((entry) => entry.id === id),
          }
        : null,
    [canonicalWorkspace, editing, onOpen, onOpenNode, onStageOps, rendered, vaultKey],
  );

  const controls = (
    <div className="ontology-pane__controls" hidden={headerSlot ? !active : undefined}>
      {framedView && <span className="ontology-pane__subtitle" ref={viewHeader.subtitleRef} />}
      {structuralTabs.length > 0 && onOpenNode ? (
        <div className="ontology-pane__section-tabs segmented" role="toolbar" aria-label="Sections">
          {structuralTabs.map((tab) => {
            const target = tab.nodes?.[0];

            const current = Boolean(
              target?.nodeId && target.nodeId === canonicalWorkspace?.node.ref.nodeId,
            );

            return (
              <button
                key={tab.key}
                type="button"
                aria-pressed={current}
                disabled={!target}
                onClick={() => target && onOpenNode(target)}
              >
                {tab.label}
                {tab.count > 0 ? ` ${tab.count}` : ""}
              </button>
            );
          })}
        </div>
      ) : null}
      <div className="ontology-pane__controls-spacer" />
      {showsHTML && <div className="ontology-pane__html-actions" ref={setHTMLActions} />}
      {presentationControls ?? (
        <div className="view-tabs" role="group" aria-label="View mode">
          <button
            type="button"
            aria-pressed={viewMode === "read"}
            onClick={() => onViewModeChange?.("read")}
          >
            {isMarkdownSource ? "Structure" : "Preview"}
          </button>
          <button
            type="button"
            aria-pressed={viewMode === "source"}
            onClick={() => onViewModeChange?.("source")}
          >
            {isMarkdownSource ? "Markdown" : "Source"}
          </button>
        </div>
      )}
      {framedView && (
        <>
          <div className="ontology-pane__view-tools" ref={viewHeader.tabToolsRef} />
          <div className="ontology-pane__view-tools" ref={viewHeader.toolsRef} />
        </>
      )}
      {sessionStateLabel(effectiveStatus.session.state) && (
        <span
          className={`ontology-chip${effectiveStatus.session.state === "conflicted" ? "" : " ontology-chip--warning"}`}
        >
          {sessionStateLabel(effectiveStatus.session.state)}
        </span>
      )}
      {/* A view draws the note's page itself, so the link waits here. */}
      {framedView && copyLink}
    </div>
  );

  const issuesNode = viewMode === "read" && issueCount > 0 && issueSections.length > 0 && (
    <NoteDisclosure disclosureId="issues" className="ontology-issues">
      <summary className="ontology-issues__summary">
        <span className="ontology-issues__count">{issueCount}</span>
        <span className="ontology-issues__label">issue{issueCount === 1 ? "" : "s"}</span>
      </summary>
      <div className="ontology-issues__body">
        {issueSections.map((section) => (
          <div
            key={section.key}
            className="ontology-issues__group"
            data-field={section.key.startsWith("field-") ? section.key.slice(6) : undefined}
            data-relation={section.key.startsWith("relation-") ? section.key.slice(9) : undefined}
          >
            <div className="ontology-issues__group-label">{section.label}</div>
            <ul className="ontology-issues__list">
              {section.issues.map((issue) => (
                <li
                  key={`${section.key}-${issue.code ?? ""}-${issue.message ?? ""}`}
                  className="ontology-issues__item"
                >
                  {issue.code && <span className="ontology-issues__code">{issue.code}</span>}
                  <span className="ontology-issues__message">
                    {issue.message || issue.code || "Unknown issue"}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
    </NoteDisclosure>
  );

  // The facts above say it all.
  const onlyFields =
    viewMode === "read" &&
    Boolean(focusedWorkspaceNode?.body?.length) &&
    focusedWorkspaceNode?.body?.every((block) => block.kind === "inline_field");

  const bodyNode = (
    <div className={`ontology-markdown${isActiveHTML ? " ontology-markdown--html" : ""}`}>
      {viewMode !== "source" && content?.source ? (
        <div>
          {focusedWorkspaceNode &&
            bodyContext &&
            canonicalWorkspace?.collections?.map((collection, index) => (
              <CollectionView
                key={collection.name}
                block={{
                  fieldName: collection.name,
                  childRefs: (collection.items || []).map((item) => item.ref),
                }}
                context={bodyContext}
                node={focusedWorkspaceNode}
                kindOrdinal={index}
              />
            ))}
          {canonicalWorkspace && (
            <NativeRecordValue source={content.source} workspace={canonicalWorkspace} />
          )}
        </div>
      ) : null}
      {viewMode === "source" ? (
        editing &&
        canonicalWorkspace?.sourceRevision &&
        content?.sourceCapabilities?.includes("structural_content_mutation") &&
        onStageOps ? (
          <SourceEditor
            revision={canonicalWorkspace.sourceRevision}
            vaultKey={vaultKey}
            targetLine={sourceTargetLine}
            rendered={rendered ?? canonicalWorkspace.content.rendered}
            onOpen={onOpen}
            onStageOps={onStageOps}
          />
        ) : isMarkdownSource ? (
          <div className="ontology-source-view">
            <MarkdownEditor
              value={sourceText}
              readOnly
              ariaLabel="Note source"
              documentId={`source:${encodeURIComponent(toolbarPath)}`}
              revealLine={sourceTargetLine}
              links={sourceLinks}
              onChange={() => undefined}
              editorRef={sourceEditorRef}
            />
          </div>
        ) : (
          <ReadonlySource
            source={sourceText}
            sections={sourceSections}
            sectionRefs={sourceSectionRefs}
            targetLine={sourceTargetLine}
          />
        )
      ) : isActiveHTML ? null : viewMode === "read" &&
        focusedWorkspaceNode &&
        bodyContext &&
        focusedWorkspaceNode.body?.some((block) => block.kind !== "inline_field") ? (
        <BodyWalker node={focusedWorkspaceNode} context={bodyContext} />
      ) : content?.source || onlyFields ? null : useStructuralMode ? (
        <StructuralNodeView
          rootNodes={structuralNodes}
          initialAnchor={readingState.restoring ? null : initialAnchor}
          sectionRefs={structuralSectionRefs}
          onOpenNode={onOpenNode}
          markdownComponents={markdownComponents}
        />
      ) : useSectionWalker ? (
        <>
          {prefaceMarkdown && (
            <NoteMarkdown components={markdownComponents}>{prefaceMarkdown}</NoteMarkdown>
          )}
          <SectionWalker
            sections={rendered?.sections || []}
            registerHeading={registerHeading}
            markdownComponents={markdownComponents}
          />
        </>
      ) : viewMode === "read" && editing && canonicalWorkspace?.sourceRevision && onStageOps ? (
        <EmptyNarrativeEditor
          revision={canonicalWorkspace.sourceRevision}
          nodeRef={canonicalWorkspace.node.ref}
          vaultKey={vaultKey}
          onStageOps={onStageOps}
        />
      ) : (
        <NoteMarkdown components={documentMarkdownComponents}>{markdown}</NoteMarkdown>
      )}
      {isActiveHTML && (
        <HTMLNoteViewer
          path={toolbarPath}
          query={documentQuery}
          fragment={initialAnchor}
          generation={canonicalWorkspace?.version}
          visible={viewMode === "read"}
          applicationHref={applicationHref || buildNoteWebHref(toolbarPath)}
          actionsSlot={viewMode === "read" ? htmlActions : null}
          onNavigate={(target, beside, authored) =>
            onOpen(
              resolveKnownRenderedLinkTarget(authored, rendered) || target,
              beside ? "beside" : "current",
            )
          }
        />
      )}
    </div>
  );

  const embedsNode = viewMode === "read" && rendered?.embeds && rendered.embeds.length > 0 && (
    <section className="ontology-inline-previews">
      <div className="ontology-inline-previews__header">
        <h3>Inline previews</h3>
        <p className="ontology-muted">Open embedded notes in this note tab or another tab.</p>
      </div>
      <div className="ontology-preview-list">
        {rendered.embeds.map((embed) => (
          <div key={embed.target} className="ontology-preview-card">
            <div>
              <div className="ontology-preview-card__title">{embed.title || embed.target}</div>
              {embed.preview && <p className="ontology-preview-card__body">{embed.preview}</p>}
            </div>
            <div className="ontology-preview-card__actions">
              {embed.kind === "note" && (
                <>
                  <button
                    type="button"
                    className="ontology-link-button ontology-link-button--primary"
                    onClick={(event) => openFromClick(event, embed.target, onOpen, "stack")}
                  >
                    Open
                  </button>
                  <button
                    type="button"
                    className="ontology-link-button"
                    onClick={(event) => openFromClick(event, embed.target, onOpen, "current")}
                  >
                    Open here
                  </button>
                </>
              )}
            </div>
          </div>
        ))}
      </div>
    </section>
  );

  const showsRecord = recordNote !== null && viewMode === "read";

  const failure = (
    <NoteFailure
      error={error ?? ""}
      target={failedTarget}
      onRetry={onRetry}
      onOpenNote={onOpenNote}
    />
  );

  // The first read of a record names it, and the second has its fields.
  const openRecord: OpenRecord | null =
    recordNote && canonicalWorkspace?.fields && nodeRef && nodeRef.kind !== "NOTE"
      ? {
          source: {
            ref: nodeRef,
            title: focusedData?.title || content?.title || "",
            content: content?.markdown ?? "",
            item,
            identifier,
            status: identityPartition.status?.field.values?.[0],
            done: checkbox ? checkbox.field.values?.[0] === "true" : undefined,
          },
          typeName: resolvedType,
          fields: { checkbox: checkbox?.field.name, status: identityPartition.status?.field.name },
          known: knownFields,
          statuses: identityPartition.status?.field.capability?.enumOptions,
        }
      : null;

  const done = openRecord?.source.done;

  const setDone = (next: boolean) => {
    if (!checkbox || !nodeRef) return;

    const op = buildFieldEditOp(
      publicWorkspaceRef(nodeRef),
      nodeRef.nodeId,
      checkbox,
      { kind: "scalar", scalar: String(next) },
      canonicalWorkspace?.sourceRevision?.contentFingerprint,
      canonicalWorkspace?.sourceRevision?.content,
    );

    // An editor still sending its own value must show this one instead.
    clearPersistedEditorDraft(vaultKey, operationKey(op));
    void onStageOps?.([op]);
  };

  // The rest of a list item, below its sentence. Its fields and marks are in
  // the facts, so only editing shows the lines as the note has them.
  const itemBody = item && canonicalWorkspace && (
    <>
      {editing ? (
        <section className="record-page__source">
          <h3>In the note</h3>
          <pre>{content?.markdown}</pre>
          {onViewModeChange && (
            <button
              type="button"
              className="rz-text-button"
              onClick={() => onViewModeChange("source")}
            >
              Edit as Markdown
            </button>
          )}
        </section>
      ) : (
        itemParts?.nested && <div className="ontology-markdown">{proseLine(itemParts.nested)}</div>
      )}
    </>
  );

  // The index names a list item by its first 80 characters, which can end inside a word.
  const pendingTitle = displayTitle(recordNote?.title) || "Untitled";
  const pendingCut = (recordNote?.title.length ?? 0) >= 80;

  const pendingItem = Boolean(
    recordNote?.requested && publicWorkspaceRef(recordNote.requested).includes("#item-"),
  );

  const recordLeaf = !hasReadableContent ? (
    loading || !error ? (
      <Leaf
        title={pendingCut ? `${pendingTitle.replace(/\s+\S*$/, "")}…` : pendingTitle}
        sentence={pendingCut || pendingItem}
        status={{ status: "loading" }}
      />
    ) : (
      <div className="record-page__failure">{failure}</div>
    )
  ) : (
    <Leaf
      kind={
        <>
          {done === undefined ? (
            <TypeChip name={content?.resolvedType ?? ""}>{kindLine}</TypeChip>
          ) : (
            <Mark
              kind="commitment"
              fill={done ? "done" : "ring"}
              label={kind}
              showLabel
              color="var(--text-muted)"
            />
          )}
          {identifier && <code>{identifier}</code>}
        </>
      }
      aside={
        <>
          <ValidationIssueBadge
            count={validationIssueCount}
            health={validationHealth}
            showUnit
            label={`Open ${validationIssueCount} issues for this record`}
            onClick={onOpenIssues}
          />
          {effectiveStatus.dirty && (
            <span className="ontology-identity__chip ontology-identity__chip--dirty">Staged</span>
          )}
        </>
      }
      title={titleText(fullTitle) || "Untitled"}
      sentence={item}
      lead={leadNode}
      partial={
        error
          ? `This is the last copy Rhizome read. ${failureWords(error, failedTarget).title}.`
          : ""
      }
      onRetry={onRetry}
      actions={
        <>
          {done !== undefined && !readOnlyReason && onStageOps && (
            <LeafAction
              icon={done ? <RotateCcw /> : <Check />}
              shortcut="E"
              onClick={() => setDone(!done)}
            >
              {done ? "Reopen" : "Mark done"}
            </LeafAction>
          )}
          {/* It stays while editing, or a second click would meet the next action. */}
          {!readOnlyReason && (onStartEditing || editing) && (
            <LeafAction icon={<Pencil />} shortcut="F" disabled={editing} onClick={onStartEditing}>
              <span>
                Edit<span className="record-page__wide"> fields</span>
              </span>
            </LeafAction>
          )}
          {locator && (
            <LeafAction
              icon={<Link2 />}
              shortcut="L"
              disabled={Boolean((readOnlyReason || missingItemSource) && needsFix)}
              onClick={() => void handleCopyLocatorLink()}
            >
              <span role="status">
                {copyLinkMessage ?? (needsFix ? "Make linkable" : "Copy link")}
              </span>
            </LeafAction>
          )}
          <Ask
            text={`About the ${kind.toLowerCase()} "${title}" in ${toolbarPath}: `}
            send={sendToChatPane}
          />
        </>
      }
    >
      {/* The leaf scrolls, so its place is what the note remembers. */}
      <div
        className="record-page__body"
        ref={(element) => {
          scrollRef.current = element?.closest<HTMLDivElement>(".rz-leaf-scroll") ?? null;
        }}
      >
        {propertyPanel}
        {issuesNode}
        {item ? itemBody : bodyNode}
        {embedsNode}
      </div>
    </Leaf>
  );

  const article = (
    <article
      data-cite-note-path={canonicalWorkspace?.node.ref.notePath || rendered?.path}
      data-cite-editor={editing || undefined}
      className={`ontology-pane${content?.source ? " ontology-pane--record" : ""}${editing ? " is-editing" : ""}`}
      ref={paneRef}
    >
      {(readOnlyReason || !headerSlot) && (
        <header className="ontology-pane__header">
          {readOnlyReason ? <p className="ontology-pane__reason">{readOnlyReason}</p> : null}
          {!headerSlot && controls}
        </header>
      )}
      {headerSlot && createPortal(controls, headerSlot)}

      {(issueFallback || focusUnavailable) && (
        <div className="ontology-pane__target-fallback" role="status">
          The exact issue location is no longer available. Showing the nearest note context.
        </div>
      )}

      {showsRecord && (
        <div className="ontology-pane__body" data-note-body={bodyResident ? "resident" : undefined}>
          {bodyResident && (
            // Only the leaf and its editors are the record's; the list outlives it.
            <NoteRecordPage note={recordNote} record={openRecord} session={editSession ?? null}>
              <NoteReadingStateContext.Provider value={readingState.reading} key={readingIdentity}>
                {recordLeaf}
              </NoteReadingStateContext.Provider>
            </NoteRecordPage>
          )}
        </div>
      )}
      {!showsRecord && loading && !hasReadableContent && (
        <IndexingNote>
          <NoteLoading />
        </IndexingNote>
      )}
      {!showsRecord && !loading && error && !hasReadableContent && failure}
      {!showsRecord && !loading && !error && !hasReadableContent && (
        <div className="ontology-empty ontology-empty--pane">
          <span className="ontology-empty__icon" aria-hidden="true" />
          <div>Pick a note to open the ontology workspace.</div>
          <div className="ontology-empty__hint">Search, filter, or click a type to find one.</div>
        </div>
      )}

      {!showsRecord && hasReadableContent && (
        <div className="ontology-pane__body">
          <div
            ref={scrollRef}
            data-note-body={bodyResident ? "resident" : undefined}
            className={`ontology-pane__main${isActiveHTML && viewMode === "read" ? " ontology-pane__main--html" : ""}`}
            role="presentation"
          >
            {/* The way to the parent, unless the view's page has one of its own. */}
            {framedView && !viewHeader.ownParent && <NodePath crumbs={crumbs} />}
            {loading && (
              <div className="ontology-pane__refresh-status" role="status">
                Refreshing note…
              </div>
            )}
            {error && (
              <div className="ontology-pane__refresh-status is-error" role="alert">
                <span title={error}>
                  This is the last copy Rhizome read. {failureWords(error, failedTarget).title}.
                </span>
                {onRetry && (
                  <button type="button" className="rz-text-button" onClick={onRetry}>
                    Retry
                  </button>
                )}
              </div>
            )}
            {bodyResident && (
              <NoteReadingStateContext.Provider
                value={readingState.reading}
                key={isActiveHTML ? undefined : readingIdentity}
              >
                {(renderPresentation ?? ((body) => body))(
                  viewMode === "read" && !isActiveHTML ? (
                    <div className="note-page">
                      {identityStrip}
                      {/* Beside the text where there is room, and above it where there is not. */}
                      <div className="note-page__aside">
                        {propertyPanel}
                        {paneCollapsed && canonicalWorkspace && (
                          <NotesSidebarInfo
                            workspace={canonicalWorkspace}
                            onOpen={onOpen}
                            factsShown
                            quiet
                          />
                        )}
                      </div>
                      <div className="note-page__text">
                        {issuesNode}
                        {bodyNode}
                        {embedsNode}
                      </div>
                    </div>
                  ) : (
                    <>
                      {viewMode === "source" && masthead("line")}
                      {htmlHead}
                      {issuesNode}
                      {bodyNode}
                      {embedsNode}
                    </>
                  ),
                )}
              </NoteReadingStateContext.Provider>
            )}
          </div>
        </div>
      )}
    </article>
  );

  return (
    <ViewHeaderSlotsProvider value={framedView ? viewHeader.slots : null}>
      {article}
    </ViewHeaderSlotsProvider>
  );
}
