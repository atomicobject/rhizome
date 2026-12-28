import { isString } from "../api/parse";
import type { PublicNode } from "../api/publicGraphQLTypes";
import { type FakeFetchRequest, graphQLRequestBody } from "./fakeFetch";

/**
 * Build the public GraphQL node the server would answer with for `ref`,
 * which is the workspace locator the client sends: `path`, `path#fragment`,
 * or `path#node:<nodeId>`.
 */
export function publicNode(ref: string): PublicNode {
  const hash = ref.indexOf("#");
  const notePath = hash >= 0 ? ref.slice(0, hash) : ref;
  const suffix = hash >= 0 ? ref.slice(hash + 1) : "";
  const nodeId = suffix.startsWith("node:") ? suffix.slice("node:".length) : "";
  const fragment = nodeId ? "" : suffix;
  const kind = nodeId ? "EMBEDDED" : fragment ? "SECTION" : "NOTE";

  return {
    ref: {
      ref,
      kind,
      notePath,
      path: notePath,
      fragment: fragment || null,
      nodeId: nodeId || null,
    },
    nodeId: nodeId || `note:${notePath}`,
    nodeKind: kind,
    path: notePath,
    title: notePath,
    content: "",
    locator: {
      sourceLocator: ref,
      status: "linkable",
      exists: true,
      requiresFix: false,
    },
  };
}

export function requestedRef(request: FakeFetchRequest): string {
  const ref = graphQLRequestBody(request).variables?.ref;

  return isString(ref) ? ref : "";
}
