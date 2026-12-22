import type { ReactNode } from "react";
import type {
  NodeWorkspace,
  OntologyEditFieldValue,
  OntologyEditOp,
  ValidationHealth,
  WorkspaceFieldNode,
} from "../api/types";
import { FieldEditor, fieldExpectedFromNode, fieldOperationTarget } from "./editing/FieldEditor";
import { buildFieldEditOp, hasValue, type IdentityFields } from "./ontologyFieldPicking";
import { ValidationIssueBadge } from "./validation/ValidationIssueBadge";
import { titleText } from "./TitleText";
import { TypeChip } from "./TypeChip";
import { shortDate } from "./workspaceHomeModel";
import { displayTitle } from "../lib/labels";

type Props = {
  workspace: NodeWorkspace;
  /** The kind of note or record, as readers name it. */
  kind: string;
  /** Its name in full, as authored. */
  title: string;
  /** The title is a sentence, such as an action item's, and not a name. */
  sentence?: boolean;
  /** Where it is: its folder, or the note it is part of. Then its link. */
  place?: ReactNode;
  /**
   * `line` leaves out the title, where the page below shows it itself.
   * `named` keeps it for assistive technology.
   */
  heading?: "full" | "line" | "named";
  /** One or two sentences that say what it is, when its body does not. */
  lead?: ReactNode;
  /** Result of pickIdentityFields applied to the same workspace. */
  identity: IdentityFields;
  editing: boolean;
  /** Field names that have unsaved changes in the active session. */
  changedFieldNames: Set<string>;
  /** Render the issue chip when positive. */
  issueCount?: number;
  validationHealth?: ValidationHealth;
  /** Render the dirty chip when true. */
  dirty: boolean;
  /** Stage one or more ops against the active session; the result is not read here. */
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | void;
  vaultKey?: string | null;
  onOpenIssues?: () => void;
};

/**
 * The first lines of a note's page: its kind, id, version, and place in one
 * quiet line, with its status and date at the end, then its title and its
 * lead. In edit mode the values in the line become editors that stage through
 * the same builder as the facts below.
 */
export function OntologyIdentityStrip({
  workspace,
  kind,
  title,
  sentence = false,
  place,
  heading = "full",
  lead,
  identity,
  editing,
  changedFieldNames,
  issueCount,
  validationHealth,
  dirty,
  onStageOps,
  vaultKey = null,
  onOpenIssues,
}: Props) {
  const path = workspace.node.ref.fragment
    ? `${workspace.node.ref.notePath}#${workspace.node.ref.fragment}`
    : workspace.node.notePath || workspace.content.path;

  const nodeId = workspace.node.ref.nodeId;

  const stageFieldOp = (
    node: WorkspaceFieldNode,
    value: OntologyEditFieldValue,
    expected?: OntologyEditOp["expected"],
  ) => {
    if (!onStageOps) return;

    return onStageOps([
      buildFieldEditOp(
        path,
        nodeId,
        node,
        value,
        workspace.sourceRevision?.contentFingerprint,
        workspace.sourceRevision?.content,
        expected,
      ),
    ]);
  };

  const slot = (
    node: WorkspaceFieldNode | null,
    options: Pick<SlotProps, "prefix" | "labelPrefix" | "enumVariant"> = {},
  ) =>
    // An empty value is among the facts not recorded, which say so once.
    node && (hasValue(node) || changedFieldNames.has(node.field.name)) ? (
      <FieldSlot
        node={node}
        editing={editing}
        changedFieldNames={changedFieldNames}
        vaultKey={vaultKey}
        operationTarget={fieldOperationTarget(path, nodeId, node.field.name)}
        sourceHash={workspace.sourceRevision?.contentFingerprint}
        sourceContent={workspace.sourceRevision?.content}
        onStage={(values, expected) => stageFieldOp(node, values, expected)}
        {...options}
      />
    ) : null;

  const name = displayTitle(title) || "Untitled";
  const changed = workspace.updatedAt ? Date.parse(workspace.updatedAt) : 0;
  const dated = identity.lastUpdated && hasValue(identity.lastUpdated);

  return (
    <header className="ontology-identity">
      <div className="ontology-identity__row">
        <TypeChip name={workspace.content.resolvedType ?? ""} className="ontology-pane__type">
          {kind}
        </TypeChip>
        {slot(identity.identifier)}
        {slot(identity.version, { prefix: "v" })}
        {place}
        <span className="ontology-identity__flex" />
        <ValidationIssueBadge
          count={issueCount}
          health={validationHealth}
          showUnit
          label={
            issueCount == null
              ? `Validation status for ${displayTitle(title) || "this note"}`
              : `Open ${issueCount} ${issueCount === 1 ? "issue" : "issues"} for this note`
          }
          onClick={onOpenIssues}
        />
        {dirty && (
          <span className="ontology-identity__chip ontology-identity__chip--dirty">Staged</span>
        )}
        {slot(identity.status, { enumVariant: "menu" })}
        {slot(identity.lastUpdated, { labelPrefix: "Updated" })}
        {changed > 0 && !dated && (
          <span className="ontology-identity__changed">
            Changed {shortDate(changed, Date.now())}
          </span>
        )}
      </div>
      {heading !== "line" && (
        <h2
          className={`ontology-identity__title${heading === "named" ? " sr-only" : ""}`}
          data-sentence={sentence || undefined}
        >
          {titleText(title) || name}
        </h2>
      )}
      {lead && <div className="ontology-identity__lead">{lead}</div>}
    </header>
  );
}

type SlotProps = {
  node: WorkspaceFieldNode;
  editing: boolean;
  changedFieldNames: Set<string>;
  vaultKey: string | null;
  operationTarget: string;
  sourceHash?: string;
  sourceContent?: string;
  onStage: (
    value: OntologyEditFieldValue,
    expected?: OntologyEditOp["expected"],
  ) => Promise<void> | void;
  /** Static prefix rendered inline with the value ("v1.2"). */
  prefix?: string;
  /** Label shown as a faint prefix tag ("Updated · 2026-04-12"). */
  labelPrefix?: string;
  enumVariant?: "segmented" | "menu";
};

/**
 * Render one identity-slot field with the right widget. A "slot" is just a
 * container that picks between enum / date / text based on the node's schema
 * metadata; the surrounding layout stays uniform so slots can be reordered
 * cheaply.
 */
function FieldSlot({
  node,
  editing,
  changedFieldNames,
  vaultKey,
  operationTarget,
  sourceHash,
  sourceContent,
  onStage,
  prefix = "",
  labelPrefix,
  enumVariant,
}: SlotProps) {
  const { name } = node.field;
  const values = node.field.values || [];
  const value = values[0] || "";
  const dirty = changedFieldNames.has(name);

  return (
    <span
      className={`ontology-identity__slot ontology-identity__slot--${name}${node.field.capability?.preferredIdentifier ? " note-identity-id" : ""}`}
      data-field={name}
    >
      {labelPrefix && <span className="ontology-identity__slot-label">{labelPrefix}</span>}
      {prefix && !editing && value && (
        <span className="ontology-identity__slot-prefix">{prefix}</span>
      )}
      <FieldEditor
        node={node}
        editing={editing}
        dirty={dirty}
        vaultKey={vaultKey}
        operationTarget={operationTarget}
        expected={fieldExpectedFromNode(node, sourceHash, sourceContent)}
        onStage={onStage}
        enumVariant={enumVariant}
      />
    </span>
  );
}
