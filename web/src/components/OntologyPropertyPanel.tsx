import { recordTarget } from "./nativeCitation";
import { DisclosureChevron } from "./DisclosureChevron";
import { Initials } from "./ledger";
import { LocatorWidget } from "./body/PropertyLocatorWidget";
import { EditablePropertyMark } from "./body/EditablePropertyMark";
import { type ReactNode, useEffect, useRef, useState } from "react";
import type {
  NodeRef,
  NodeWorkspace,
  OntologyEditFieldValue,
  OntologyEditOp,
  RenderedFile,
  WorkspaceFieldNode,
} from "../api/types";
import { resolveRenderedLinkTarget } from "../lib/content";
import { FieldEditor, fieldExpectedFromNode, fieldOperationTarget } from "./editing/FieldEditor";
import { FieldLinkValues, fieldLinkLabel, fieldLinksForValues } from "./FieldLinkValues";
import { NoteLinkPreview } from "./notePreview/NoteLinkPreview";
import {
  buildFieldEditOp,
  fieldEditTarget,
  effectiveFieldCapability,
  hasValue,
  isEnumField,
} from "./ontologyFieldPicking";
import { humanizeName } from "../lib/labels";
import { notifyDesktopViewState } from "./desktopHost";

const DETAIL_DISCLOSURE_KEY_PREFIX = "rhizome:ontology-properties:details:v1:";

type Props = {
  workspace: NodeWorkspace;
  /** Fields NOT consumed by the identity strip. */
  fields: WorkspaceFieldNode[];
  editing: boolean;
  /** Field names that have unsaved changes in the active session. */
  changedFieldNames: Set<string>;
  /** Stage one or more ops against the active session; the result is not read here. */
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | void;
  onOpen?: (path: string, target?: "current" | "stack" | "beside") => void;
  vaultKey?: string | null;
  /** Resolves wikilinks in field values the way the note body does. */
  rendered?: RenderedFile | null;
  linkFrom?: string;
  /** Turns editing on, so an empty field can take a value from read mode. */
  onStartEditing?: () => void;
  /** Rows after the fields: what the page knows about the record besides them. */
  children?: ReactNode;
};

/**
 * A note's or a record's facts: one row per schema field with a value, picking
 * a widget from the field's TypeName and EnumValues, then one line that names
 * the fields with nothing in them. Hides entirely when there is nothing to
 * say, so untyped notes, which have no field nodes, look unchanged.
 *
 * Section and collection fields are left out because they are parts of the
 * body, not values.
 */
export function OntologyPropertyPanel({
  workspace,
  fields,
  editing,
  changedFieldNames,
  onStageOps,
  onOpen,
  vaultKey = null,
  rendered = null,
  linkFrom,
  onStartEditing,
  children,
}: Props) {
  const displayable = fields.filter(
    // A block id is part of the note's text, not something it says.
    (node) => isScalarDisplayable(node) && (editing || node.field.name !== "locator"),
  );

  const having = (importance: "KEY" | "NORMAL" | "DETAIL") =>
    displayable.filter((node) => effectiveFieldCapability(node).displayImportance === importance);

  const detailFields = having("DETAIL").filter(
    (node) => editing || hasValue(node) || mustStayVisible(node),
  );

  // A line that offers one more field is no shorter than the field.
  const forceDetailsOpen = detailFields.length === 1 || detailFields.some(mustStayVisible);
  const disclosureKey = disclosureKeyFor(DETAIL_DISCLOSURE_KEY_PREFIX, workspace);
  const [detailsOpen, setDetailsOpen] = useState(() => readDisclosure(disclosureKey));
  // Empty fields the reader chose to fill, which then have rows of their own.
  const [added, setAdded] = useState<ReadonlySet<string>>(new Set());
  const [focus, setFocus] = useState<string | null>(null);
  const rows = useRef<HTMLDListElement>(null);

  useEffect(() => {
    setDetailsOpen(readDisclosure(disclosureKey));
  }, [disclosureKey]);

  useEffect(() => {
    if (!editing || !focus) return;
    rows.current
      ?.querySelector<HTMLElement>(
        `[data-field="${CSS.escape(focus)}"] :is(input, select, textarea, button)`,
      )
      ?.focus();
    setFocus(null);
  }, [editing, focus]);

  const shown = [
    ...having("KEY"),
    ...having("NORMAL"),
    ...(editing || detailsOpen || forceDetailsOpen ? detailFields : []),
  ];

  // An empty field has no row in either mode, so editing keeps the page's
  // geometry. One with an issue, a staged change, or an open editor has one.
  const isMissing = (node: WorkspaceFieldNode) =>
    !hasValue(node) &&
    !mustStayVisible(node) &&
    !changedFieldNames.has(node.field.name) &&
    !(editing && added.has(node.field.name));

  const missing = shown.filter(isMissing);
  const visible = shown.filter((node) => !isMissing(node));
  const statusNamed = fields.some((node) => isEnumField(node) && /status$/i.test(node.field.name));

  if (visible.length === 0 && missing.length === 0 && detailFields.length === 0 && !children) {
    return null;
  }

  const add = (names: string[]) => {
    setAdded(new Set([...added, ...names]));
    setFocus(names[0]);
  };

  const target = fieldEditTarget(workspace.node.ref);

  const stageFieldOp = (
    node: WorkspaceFieldNode,
    value: OntologyEditFieldValue,
    expected?: OntologyEditOp["expected"],
  ) => {
    if (!onStageOps) return;

    if (node.field.name === "locator") {
      return onStageOps([
        {
          kind: "setBlockID",
          ...target,
          blockId: value.kind === "scalar" ? value.scalar : "",
        },
      ]);
    }

    return onStageOps([
      buildFieldEditOp(
        target,
        node,
        value,
        workspace.sourceRevision?.contentFingerprint,
        workspace.sourceRevision?.content,
        expected,
      ),
    ]);
  };

  return (
    <section className="ontology-properties">
      <h3 className="sr-only">Properties</h3>
      <dl ref={rows} className="ontology-properties__grid">
        {visible.map((node) => (
          <PropertyRow
            owner={workspace.node.ref}
            key={node.id}
            node={node}
            editing={editing}
            status={!statusNamed}
            dirty={changedFieldNames.has(node.field.name)}
            vaultKey={vaultKey}
            operationTarget={fieldOperationTarget(target.path, target.nodeId, node.field.name)}
            sourceHash={workspace.sourceRevision?.contentFingerprint}
            sourceContent={workspace.sourceRevision?.content}
            onStage={(values, expected) => stageFieldOp(node, values, expected)}
            links={
              onOpen
                ? {
                    rendered,
                    from: linkFrom || nodeRefPath(workspace.node.ref),
                    open: (target, mode) => onOpen(target, mode),
                  }
                : undefined
            }
          />
        ))}
        {children}
      </dl>
      {missing.length > 0 && (
        <MissingFields
          fields={missing}
          editing={editing}
          onAdd={
            editing
              ? (name) => add([name])
              : onStartEditing &&
                (() => {
                  add(missing.flatMap((node) => (isWritable(node) ? [node.field.name] : [])));
                  onStartEditing();
                })
          }
        />
      )}
      {!editing && !forceDetailsOpen && detailFields.length > 0 && (
        <button
          type="button"
          className="ontology-properties__details-toggle"
          aria-expanded={detailsOpen}
          onClick={() => {
            writeDisclosure(disclosureKey, !detailsOpen);
            setDetailsOpen(!detailsOpen);
          }}
        >
          <DisclosureChevron open={detailsOpen} />
          {detailsOpen
            ? "Hide details"
            : `${detailFields.length} more ${detailFields.length === 1 ? "field" : "fields"}`}
        </button>
      )}
    </section>
  );
}

function isWritable(node: WorkspaceFieldNode): boolean {
  const capability = effectiveFieldCapability(node);

  return Boolean(capability.writeOperation) && !capability.readOnlyReason;
}

/** A field's label inside a sentence: "Due date" is "due date", and "IP owner" stays. */
function inSentence(label: string): string {
  return /^\p{Lu}(?!\p{Lu})/u.test(label) ? label[0].toLowerCase() + label.slice(1) : label;
}

/** Above this many the list says less than its count. */
const MISSING_LIMIT = 8;

/** The fields with nothing in them, once: a sentence to read, and a button each to edit. */
function MissingFields({
  fields,
  editing,
  onAdd,
}: {
  fields: WorkspaceFieldNode[];
  editing: boolean;
  onAdd?: (name: string) => void;
}) {
  const writable = fields.filter(isWritable);

  if (editing) {
    return writable.length > 0 ? (
      <div className="ontology-properties__missing" role="group" aria-label="Empty fields">
        {writable.map(({ field }) => (
          <button
            key={field.name}
            type="button"
            className="ontology-properties__add"
            data-field={field.name}
            onClick={() => onAdd?.(field.name)}
          >
            <span aria-hidden="true">+</span> {humanizeName(field.name)}
          </button>
        ))}
      </div>
    ) : null;
  }

  const named = fields.length > MISSING_LIMIT ? fields.slice(0, MISSING_LIMIT - 2) : fields;

  return (
    <p className="ontology-properties__missing">
      Not recorded:{" "}
      {named.map(({ field }, index) => (
        <span key={field.name} data-field={field.name}>
          {index > 0 && ", "}
          {inSentence(humanizeName(field.name))}
        </span>
      ))}
      {named.length < fields.length && ` and ${fields.length - named.length} more`}.{" "}
      {onAdd && writable.length > 0 && (
        <button
          type="button"
          className="ontology-properties__add"
          onClick={() => onAdd(writable[0].field.name)}
        >
          Add
        </button>
      )}
    </p>
  );
}

/**
 * We surface scalar/enum/date fields; section and link-list fields belong
 * elsewhere in the structural view. valueKind "section-ref" is produced when
 * the field's values are resolved via @contains section bindings.
 */
function isScalarDisplayable(node: WorkspaceFieldNode): boolean {
  return effectiveFieldCapability(node).valueKind !== "section";
}

function mustStayVisible(node: WorkspaceFieldNode): boolean {
  const capability = effectiveFieldCapability(node);

  return (
    node.status.validation.issueCount > 0 ||
    (node.field.issues?.length ?? 0) > 0 ||
    (capability.required && !node.field.present)
  );
}

function disclosureKeyFor(prefix: string, workspace: NodeWorkspace): string {
  const typeName =
    workspace.node.resolvedType || workspace.node.ref.typeName || workspace.content.resolvedType;

  return typeName ? `${prefix}${encodeURIComponent(typeName)}` : "";
}

function readDisclosure(key: string): boolean {
  if (!key || typeof window === "undefined") return false;

  try {
    return window.sessionStorage.getItem(key) === "true";
  } catch {
    return false;
  }
}

function writeDisclosure(key: string, open: boolean): void {
  if (!key || typeof window === "undefined") return;

  try {
    window.sessionStorage.setItem(key, String(open));
    notifyDesktopViewState(key);
  } catch {
    // Session storage is optional in private browsing and embedded contexts.
  }
}

function PropertyRow({
  owner,
  node,
  editing,
  status,
  dirty,
  vaultKey,
  operationTarget,
  sourceHash,
  sourceContent,
  onStage,
  links,
}: {
  node: WorkspaceFieldNode;
  owner: NodeRef;
  editing: boolean;
  /** A checkbox may read as the record's status: nothing else is named that. */
  status: boolean;
  dirty: boolean;
  vaultKey: string | null;
  operationTarget: string;
  sourceHash?: string;
  sourceContent?: string;
  onStage: (
    value: OntologyEditFieldValue,
    expected?: OntologyEditOp["expected"],
  ) => Promise<void> | void;
  links?: PropertyLinks;
}) {
  const { name, values = [], present } = node.field;
  const value = values[0] || "";
  const isLocator = name === "locator";
  const capability = effectiveFieldCapability(node);
  const relation = capability.valueKind === "relation";
  const checkbox = capability.sourceKind === "CHECKBOX" && status && !editing;
  const people = relation && capability.targetType === "Person";
  // Long text runs full width under its label, in read and edit mode alike.
  const long = !relation && values.join(", ").length > LONG_TEXT;
  const [opened, setOpened] = useState(false);
  // Keep the full field editor available while editing.
  const preview = long && !opened && !dirty && !editing;
  const previewRef = useRef<HTMLSpanElement>(null);
  const [overflows, setOverflows] = useState(false);

  useEffect(() => {
    const element = previewRef.current;

    if (!element || !preview) return;

    const measure = () => setOverflows(element.scrollHeight > element.clientHeight);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);

    return () => observer.disconnect();
  }, [preview, values]);

  return (
    <div
      className={`ontology-properties__row${dirty ? " is-dirty" : ""}${present ? "" : " is-missing"}${long ? " is-long" : ""}`}
      data-rhizome-cite={
        editing
          ? undefined
          : JSON.stringify(
              recordTarget(
                humanizeName(name),
                owner,
                { [name]: values },
                (node.field.links || []).flatMap((link) =>
                  link.ref ? [{ role: name, ref: link.ref }] : [],
                ),
                name,
                node.field.links?.some((link) => !link.ref),
              ),
            )
      }
      data-field={name}
    >
      <dt className="ontology-properties__key" title={name}>
        {checkbox ? "Status" : humanizeName(name)}
        {editing &&
          (isLocator ||
            (node.field.capability?.writeOperation && !node.field.capability.readOnlyReason)) && (
            <EditablePropertyMark />
          )}
      </dt>
      <dd className="ontology-properties__value">
        {checkbox && hasValue(node) ? (
          <span className={`widget-text${dirty ? " is-dirty" : ""}`}>
            {value === "true" ? "Done" : "Open"}
          </span>
        ) : preview ? (
          <span ref={previewRef} className="ontology-properties__preview-text">
            {links ? linkedText(values.join(", "), links) : values.join(", ")}
          </span>
        ) : links && !editing && relation && values.length > 0 ? (
          <span
            className={`widget-text${dirty ? " is-dirty" : ""}${people ? " ontology-properties__people" : ""}`}
          >
            {people ? (
              fieldLinksForValues(values, node.field.links).map((link, index) => (
                <span key={`${link.value}:${index}`}>
                  <span aria-hidden="true">
                    <Initials name={fieldLinkLabel(link)} />
                  </span>
                  <FieldLinkValues links={[link]} from={links.from} open={links.open} />
                </span>
              ))
            ) : (
              <FieldLinkValues
                links={fieldLinksForValues(values, node.field.links)}
                from={links.from}
                open={links.open}
              />
            )}
          </span>
        ) : links && !editing && values.some((item) => WIKILINK.test(item)) ? (
          <span className={`widget-text${dirty ? " is-dirty" : ""}`}>
            {linkedText(values.join(", "), links)}
          </span>
        ) : isLocator ? (
          <LocatorWidget
            value={value}
            editing={editing}
            dirty={dirty}
            present={present}
            onStage={(next) => onStage({ kind: "scalar", scalar: next })}
            ariaLabel={name}
          />
        ) : (
          <FieldEditor
            node={node}
            editing={editing}
            dirty={dirty}
            vaultKey={vaultKey}
            operationTarget={operationTarget}
            expected={fieldExpectedFromNode(node, sourceHash, sourceContent)}
            onStage={onStage}
          />
        )}
        {long && (overflows || opened) && !dirty && !editing && (
          <button
            type="button"
            className="list-more ontology-properties__preview-more"
            aria-expanded={opened}
            onClick={() => setOpened((value) => !value)}
          >
            <DisclosureChevron open={opened} />
            {opened ? "Show less" : `Show full ${humanizeName(name).toLowerCase()}`}
          </button>
        )}
      </dd>
    </div>
  );
}

const LONG_TEXT = 60;

type PropertyLinks = {
  rendered: RenderedFile | null;
  from: string;
  open: (target: string, mode: "stack" | "beside") => void;
};

// Non-global so .test() keeps no lastIndex state between calls.
const WIKILINK = /\[\[([^\]|]+)(?:\|([^\]]+))?\]\]/;

/** Renders each wikilink in a read-only field value as a note link. */
function linkedText(text: string, links: PropertyLinks): ReactNode[] {
  const parts: ReactNode[] = [];
  let last = 0;

  for (const match of text.matchAll(new RegExp(WIKILINK, "g"))) {
    const raw = match[1].trim();

    const target =
      resolveRenderedLinkTarget(`rhizome://note/${encodeURIComponent(raw)}`, links.rendered) || raw;

    parts.push(text.slice(last, match.index));
    parts.push(
      <NoteLinkPreview key={match.index} target={target} from={links.from} open={links.open}>
        {(match[2] ?? raw).trim()}
      </NoteLinkPreview>,
    );
    last = match.index + match[0].length;
  }

  parts.push(text.slice(last));

  return parts;
}

function nodeRefPath(ref?: NodeRef): string {
  if (!ref?.notePath) return "";

  if (ref.fragment) return `${ref.notePath}#${ref.fragment}`;

  return ref.notePath;
}
