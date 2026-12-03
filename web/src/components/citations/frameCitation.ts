import { customViewHref, workspaceViewHref, type ViewContext } from "../../views/context";
import type { ViewParams } from "../../views/params";
import type { CiteSource } from "./citeTargets";

type Invocation = {
  viewId: string;
  viewName: string;
  context: ViewContext;
  params: ViewParams;
  panel?: boolean;
};

export type FrameCitation = { stamp: string; source: CiteSource };

/** The host's invocation, independent of the URL that first loaded the frame. */
export function frameCitation(invocation: Invocation, stamp: string): FrameCitation {
  const { viewId, viewName, context, params, panel } = invocation;
  const state = customViewHref(viewId, context, { params });

  return {
    stamp,
    source: {
      kind: "view",
      title: viewName,
      viewId,
      route: workspaceViewHref(panel ? undefined : viewId, context, params),
      path: context.kind === "node" ? context.ref.notePath : undefined,
      state,
    },
  };
}
