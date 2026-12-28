import type {
  NodeWorkspace,
  NoteWorkspaceGroup,
  RenderedFile,
  RenderedSection,
  WorkspaceNode,
  WorkspaceRelationGroupsView,
} from "../api/types";
import { isContentNode } from "../api/types";

function nodeMap(workspace: NodeWorkspace | null): Map<string, WorkspaceNode> {
  return new Map((workspace?.nodes || []).map((node) => [node.id, node]));
}

function canonicalScopeNodeID(
  workspace: NodeWorkspace | null,
  scopeNodeId?: string | null,
): string | null {
  if (!scopeNodeId) return null;

  if ((workspace?.nodes || []).some((node) => node.id === scopeNodeId)) {
    return scopeNodeId;
  }

  const match = (workspace?.nodes || []).find((node) => {
    if (node.kind === "field" || node.kind === "collection") return false;

    if (node.ref.nodeId && node.ref.nodeId === scopeNodeId) return true;

    if (!node.ref.nodeId && node.kind === "note" && node.ref.notePath === scopeNodeId) {
      return true;
    }

    return false;
  });

  return match?.id || null;
}

function renderedSectionFromNode(
  id: string,
  nodes: Map<string, WorkspaceNode>,
): RenderedSection | null {
  const node = nodes.get(id);

  if (!node || !isContentNode(node)) return null;

  if (node.kind === "note") return null;
  const data = node.data;
  const binding = data.binding;

  return {
    id: node.ref.nodeId || node.ref.fragment || node.id,
    title: data.title || "",
    level: data.level || "H2",
    content: data.markdown || "",
    notePath: node.notePath,
    parentId: node.parentId,
    locator: data.locator,
    blockId: data.blockId,
    typeName: binding?.typeName,
    fieldName: binding?.fieldName,
    fieldPath: binding?.fieldPath,
    fieldList: binding?.fieldList,
    sectionDisplay: binding?.sectionDisplay,
    properties: binding?.properties,
    identifierField: binding?.identifierField,
    previewTemplate: binding?.previewTemplate,
    collapsed: binding?.collapsed,
    children: (node.childIds || []).flatMap((childID: string) => {
      const child = renderedSectionFromNode(childID, nodes);

      return child ? [child] : [];
    }),
  };
}

export function selectWorkspaceRenderedSections(
  workspace: NodeWorkspace | null,
  rendered: RenderedFile | null,
): RenderedSection[] {
  const rootIDs = workspace?.views?.renderedOutline?.rootIds || [];

  if (!workspace?.nodes?.length || rootIDs.length === 0) {
    return rendered?.sections || [];
  }

  const nodes = nodeMap(workspace);

  return rootIDs.flatMap((id: string) => {
    const section = renderedSectionFromNode(id, nodes);

    return section ? [section] : [];
  });
}

export function selectWorkspaceRelationGroups(
  workspace: NodeWorkspace | null,
  scopeNodeId?: string | null,
): NoteWorkspaceGroup[] {
  const groupsByScope = workspace?.views?.relationGroups || [];
  const canonicalScopeID = canonicalScopeNodeID(workspace, scopeNodeId);

  if (groupsByScope.length === 0) {
    if (scopeNodeId) {
      return workspace?.sectionRelationGroups?.[scopeNodeId] || workspace?.relations || [];
    }

    return workspace?.relations || [];
  }

  const scoped = groupsByScope.find(
    (entry: WorkspaceRelationGroupsView) => entry.scopeNodeId === (canonicalScopeID || ""),
  );

  if (scoped) return scoped.groups || [];

  const root = groupsByScope.find(
    (entry: WorkspaceRelationGroupsView) =>
      !entry.scopeNodeId || entry.scopeNodeId === workspace?.focusedNodeId,
  );

  return root?.groups || workspace?.relations || [];
}
