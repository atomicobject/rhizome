import type { ProblemsTarget } from "../components/notesRoute";
import type { ComponentType } from "react";
import type {
  NodeRef,
  OntologyEditOp,
  OntologyEditSessionResponse,
  ViewCatalogEntry,
  ViewChoice,
} from "../api/types";
import type { OpenMode } from "../components/useNoteTabs";
import type { EditReadLifecycle } from "../staging/stagedQuery";
import { CustomViewFrame } from "../components/CustomViewFrame";
import { ExperiencePlaceholder, useExperienceLayer } from "../components/ExperienceFrameLayer";
import { ViewPreferencesStatus } from "../components/ViewPreferencesStatus";
import type { ViewPreferenceScope } from "../viewPreferences/types";
import { NativeCollectionView } from "./NativeCollectionView";
import type { OpenNodeOptions, ViewContext, ViewModuleProps } from "./context";
import type { ViewParamValue } from "./params";
import type { OpenSearchRequest } from "./viewBridge";

export type ViewServices = {
  session: OntologyEditSessionResponse | null;
  readLifecycle?: EditReadLifecycle;
  vaultKey?: string | null;
  busy?: boolean;
  unacknowledged?: boolean;
  onSelectCollection?: (typeName: string) => void;
  /** Opens a display group as the rail does, at its default view. */
  onSelectGroup?: (group: string) => void;
  onOpenNote: (path: string, mode?: OpenMode) => void;
  onOpenNode?: (ref: NodeRef, options: OpenNodeOptions) => void;
  onOpenView?: (id: string, context: ViewContext, params?: Record<string, ViewParamValue>) => void;
  onStageOps: (ops: OntologyEditOp[]) => Promise<void>;
  onOpenIssues?: (scope?: ProblemsTarget) => void;
  onOpenSearch?: (search: OpenSearchRequest) => void;
};

export type ViewRuntimeProps = ViewModuleProps & {
  choice: ViewChoice;
  definition?: ViewCatalogEntry | null;
  active: boolean;
  services: ViewServices;
  embedded?: boolean;
  /** The location's view params, for a native view's one-visit records limit (recordsFilter.ts). */
  viewParams?: string | null;
};

/**
 * The preference instance of a custom view or built-in presentation: the
 * definition for a custom view, else the choice, such as `builtin:overview`.
 */
export function hostPreferenceScope({
  choice,
  definition,
  context,
  preferenceSlot,
}: Pick<
  ViewRuntimeProps,
  "choice" | "definition" | "context" | "preferenceSlot"
>): ViewPreferenceScope {
  const scope: ViewPreferenceScope = {
    viewId: definition?.id ?? choice.viewId ?? choice.id,
    context,
  };

  if (preferenceSlot) scope.slot = preferenceSlot;

  return scope;
}

/**
 * "Reset to shared" for a custom view or built-in presentation, shown only
 * while it has personal overrides. Hosts with a view selector render it in the
 * selector's row; a bare host draws it above the view.
 */
export function ViewPreferenceReset({
  vaultKey,
  ...props
}: Pick<ViewRuntimeProps, "choice" | "definition" | "context" | "preferenceSlot"> & {
  vaultKey?: string | null;
}) {
  if (props.choice.renderer !== "custom" && props.choice.renderer !== "overview") return null;

  return (
    <ViewPreferencesStatus
      scope={hostPreferenceScope(props)}
      vaultKey={vaultKey}
      includeWidgets={props.choice.renderer === "custom"}
    />
  );
}

function PreferencesBar(props: ViewRuntimeProps) {
  if (props.embedded) return null;

  return (
    <div className="view-preferences-bar">
      <ViewPreferenceReset {...props} vaultKey={props.services.vaultKey} />
    </div>
  );
}

export function ViewHost(
  props: ViewRuntimeProps & {
    renderers?: Partial<
      Record<"home" | "overview" | "read" | "source", ComponentType<ViewRuntimeProps>>
    >;
  },
) {
  const { choice, definition, context, active, services, renderers } = props;
  const layer = useExperienceLayer();

  if (choice.renderer === "custom") {
    if (!definition)
      return <p role="alert">This view is unavailable. Choose another view to continue.</p>;
    const experienceKey = choice.experienceKey ?? definition.experienceKey;

    if (!active) return null;

    // An experience's page renders in its experience's long-lived frame.
    if (experienceKey && layer)
      return (
        <>
          <PreferencesBar {...props} />
          <ExperiencePlaceholder
            layer={layer}
            experienceKey={experienceKey}
            view={definition}
            context={context}
            preferenceSlot={props.preferenceSlot}
            services={services}
          />
        </>
      );

    return (
      <>
        <PreferencesBar {...props} />
        <CustomViewFrame
          view={definition}
          context={context}
          preferenceSlot={props.preferenceSlot}
          session={services.session}
          readLifecycle={services.readLifecycle}
          onOpenNote={services.onOpenNote}
          onOpenNode={services.onOpenNode}
          onOpenView={services.onOpenView}
          onStageOps={services.onStageOps}
          onOpenIssues={services.onOpenIssues}
          onSelectCollection={services.onSelectCollection}
          onOpenSearch={services.onOpenSearch}
        />
      </>
    );
  }

  if (choice.renderer === "table" || choice.renderer === "card" || choice.renderer === "kanban") {
    return definition ? (
      <NativeCollectionView {...props} definition={definition} />
    ) : (
      <p role="alert">This view is unavailable. Choose another view to continue.</p>
    );
  }

  const Renderer = renderers?.[choice.renderer];

  return Renderer ? (
    <>
      {choice.renderer === "overview" && <PreferencesBar {...props} />}
      <Renderer {...props} />
    </>
  ) : (
    <p role="alert">This presentation is unavailable. Choose another view to continue.</p>
  );
}
