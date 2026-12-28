import { useEffect, useRef, useState } from "react";
import { Pencil } from "lucide-react";
import type {
  OntologyEditFieldValue,
  OntologyEditOp,
  ViewFieldCapability,
  ViewTableRow,
  WorkspaceFieldNode,
} from "../api/types";
import type { OpenMode } from "./useNoteTabs";
import { type JsonValue } from "../api/parse";
import { enumLabel } from "../lib/labels";
import type { CellEditValue } from "./ConfiguredTableCellHelpers";
import {
  capabilityLabel,
  cellValues,
  editPathForRow,
  firstScalar,
  stringifyCell,
  workspaceFieldNodeForTableCell,
} from "./ConfiguredTableCellHelpers";
import { relationTargetRow, renderReadOnlyCell } from "./ConfiguredTableCellReadOnly";
import { StatusMark } from "./StatusMark";
import { ListValueEditor } from "./ConfiguredTableNodeEditor";
import { FieldEditor, fieldExpectedFromNode, fieldOperationTarget } from "./editing/FieldEditor";
import { useReturnFocusOnClose } from "./focusManagement";
import { ConfiguredCellText, hasCellLinks } from "./ConfiguredCellText";

export function EnumEditableCell({
  capability,
  options,
  value,
  list,
  dirty,
  onStage,
}: {
  capability: ViewFieldCapability | undefined;
  options: string[];
  value: JsonValue | undefined;
  list: boolean;
  dirty: boolean;
  onStage: (value: CellEditValue, list?: boolean) => Promise<void> | undefined;
}) {
  const [editing, setEditing] = useState(false);
  const editorRef = useRef<HTMLSelectElement>(null);
  const triggerRef = useReturnFocusOnClose<HTMLButtonElement>(editing);
  const values = cellValues(value);
  const unknown = values.filter((item) => item && !options.includes(item));
  const primary = values[0] ?? "Unset";
  const enumValue = capability?.enumValues?.find((item) => item.value === primary);

  const optionLabel = (item: string) =>
    enumLabel(item, capability?.enumValues?.find((option) => option.value === item)?.label);

  useEffect(() => {
    if (editing) editorRef.current?.focus();
  }, [editing]);

  if (!editing) {
    return (
      <button
        ref={triggerRef}
        type="button"
        className={`configured-view__enum-trigger${dirty ? " is-dirty" : ""}`}
        aria-label={`Edit ${capabilityLabel(capability)}`}
        aria-description={values.map(optionLabel).join(", ") || "Unset"}
        onClick={() => setEditing(true)}
        onKeyDown={(event) => {
          if (event.key !== "F2") return;
          event.preventDefault();
          setEditing(true);
        }}
      >
        <StatusMark
          tone={enumValue?.tone}
          label={
            list && values.length > 1
              ? `${optionLabel(primary)} +${values.length - 1}`
              : optionLabel(primary)
          }
        />
      </button>
    );
  }

  if (list) {
    return (
      <ListValueEditor
        label={capabilityLabel(capability)}
        values={values}
        options={options.map((option) => ({
          value: option,
          label: optionLabel(option),
        }))}
        labelFor={optionLabel}
        dirty={dirty}
        onChange={(next) => void onStage(next, true)}
        onClose={() => setEditing(false)}
      />
    );
  }

  return (
    <span className="configured-view__enum-editor">
      <select
        ref={editorRef}
        className={`configured-view__cell-editor configured-view__cell-editor--enum${
          dirty ? " is-dirty" : ""
        }`}
        aria-label={`Edit ${capabilityLabel(capability)}`}
        value={values[0] ?? ""}
        onChange={(event) => {
          void onStage(event.currentTarget.value);
          setEditing(false);
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape") setEditing(false);
        }}
      >
        <option value="">Unset</option>
        {unknown.map((option) => (
          <option key={option} value={option}>
            {option}
          </option>
        ))}
        {options.map((option) => (
          <option key={option} value={option}>
            {optionLabel(option)}
          </option>
        ))}
      </select>
      {values.length > 0 ? (
        <button
          type="button"
          className="configured-view__cell-clear"
          aria-label={`Clear ${capabilityLabel(capability)}`}
          onClick={() => void onStage("")}
        >
          ×
        </button>
      ) : null}
    </span>
  );
}

export function BooleanEditableCell({
  capability,
  checked,
  value,
  dirty,
  onStage,
}: {
  capability: ViewFieldCapability | undefined;
  checked: boolean;
  value: JsonValue | undefined;
  dirty: boolean;
  onStage: (value: CellEditValue) => Promise<void> | undefined;
}) {
  const [localChecked, setLocalChecked] = useState(checked);
  const [pendingChecked, setPendingChecked] = useState<boolean | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const present = value !== undefined && value !== null && value !== "";

  useEffect(() => {
    if (pendingChecked === null || checked === pendingChecked) {
      setLocalChecked(checked);
      setPendingChecked(null);
    }
  }, [checked, pendingChecked]);

  useEffect(() => {
    if (inputRef.current) inputRef.current.indeterminate = !present;
  }, [present]);

  return (
    <span className={`configured-view__boolean-editor${dirty ? " is-dirty" : ""}`}>
      <input
        ref={inputRef}
        className={`configured-view__checkbox-editor${dirty ? " is-dirty" : ""}`}
        type="checkbox"
        aria-label={`Edit ${capabilityLabel(capability)}`}
        checked={localChecked}
        onChange={(event) => {
          const next = event.target.checked;
          setLocalChecked(next);
          setPendingChecked(next);
          void Promise.resolve(onStage(next ? "true" : "false")).catch(() => {
            setPendingChecked(null);
            setLocalChecked(checked);
          });
        }}
      />
      {present ? (
        <button
          type="button"
          className="configured-view__cell-clear"
          aria-label={`Clear ${capabilityLabel(capability)}`}
          onClick={() => {
            setLocalChecked(false);
            setPendingChecked(false);
            void Promise.resolve(onStage("")).catch(() => {
              setPendingChecked(null);
              setLocalChecked(checked);
            });
          }}
        >
          ×
        </button>
      ) : null}
    </span>
  );
}

export function ScalarEditableCell({
  row,
  field,
  columnIndex,
  capability,
  edit,
  value,
  list,
  dirty,
  vaultKey,
  onStage,
  onOpenRelation,
}: {
  row: ViewTableRow;
  field: string;
  columnIndex: number;
  capability: ViewFieldCapability;
  edit: NonNullable<ViewFieldCapability["edit"]>;
  value: JsonValue | undefined;
  list: boolean;
  dirty: boolean;
  vaultKey?: string | null;
  onStage: (
    value: string | string[],
    list?: boolean,
    expected?: OntologyEditOp["expected"],
  ) => Promise<void> | undefined;
  onOpenRelation?: (row: ViewTableRow, mode?: OpenMode) => void;
}) {
  const displayValue = stringifyCell(list ? value : firstScalar(value));

  const [editor, setEditor] = useState<{ node: WorkspaceFieldNode; rowRevision?: string } | null>(
    null,
  );

  const editing = editor !== null;
  const editorRef = useRef<HTMLSpanElement>(null);
  const triggerRef = useReturnFocusOnClose<HTMLButtonElement>(editing);

  const operationTarget = fieldOperationTarget(editPathForRow(row), row.ref.nodeId, edit.field);

  const open = () =>
    setEditor({
      node: workspaceFieldNodeForTableCell(row, capability, edit, value, list),
      rowRevision: row.rowRevision,
    });

  useEffect(() => {
    if (!editing) return;
    editorRef.current?.querySelector<HTMLElement>("input, textarea, select, button")?.focus();
  }, [editing]);

  const stageSharedValue = (
    next: OntologyEditFieldValue,
    expected?: OntologyEditOp["expected"],
  ) => {
    const nextValue = next.kind === "list" ? next.items : next.kind === "scalar" ? next.scalar : "";
    const nextList = next.kind === "list" || list;
    const result = onStage(nextValue, nextList, expected);
    setEditor(null);

    return result;
  };

  if (editor) {
    const values = editor.node.field.values ?? [];
    const initialValue = list ? values.join("\n") : (values[0] ?? "");

    return (
      <span
        ref={editorRef}
        onKeyDown={(event) => {
          if (event.key === "Escape") setEditor(null);
        }}
        // A changed value stages on blur (which closes the editor) or stays
        // open with its error; an unchanged one would otherwise stay open.
        onBlur={(event) => {
          const next = event.relatedTarget;
          const input = event.target;

          if (next instanceof Node && event.currentTarget.contains(next)) return;

          if (
            (input instanceof HTMLInputElement || input instanceof HTMLTextAreaElement) &&
            input.value === initialValue
          ) {
            setEditor(null);
          }
        }}
      >
        <FieldEditor
          node={editor.node}
          editing
          dirty={dirty}
          vaultKey={vaultKey}
          operationTarget={operationTarget}
          expected={{ ...fieldExpectedFromNode(editor.node), rowRevision: editor.rowRevision }}
          onStage={stageSharedValue}
        />
      </span>
    );
  }

  if (onOpenRelation && hasCellLinks(displayValue)) {
    return (
      <span
        className={`configured-view__scalar-cell configured-view__linked-cell${dirty ? " is-dirty" : ""}`}
      >
        <span className="configured-view__linked-cell-value">
          <ConfiguredCellText
            value={displayValue}
            from={row.ref.notePath || row.path}
            onOpen={(target, mode) =>
              onOpenRelation(relationTargetRow(target), mode === "beside" ? "beside" : "activate")
            }
          />
        </span>
        <button
          ref={triggerRef}
          type="button"
          className="configured-view__cell-clear"
          aria-label={`Edit ${capabilityLabel(capability)}`}
          onClick={open}
        >
          <Pencil size={12} aria-hidden="true" />
        </button>
      </span>
    );
  }

  return (
    <button
      ref={triggerRef}
      type="button"
      className={`configured-view__scalar-cell${dirty ? " is-dirty" : ""}`}
      aria-label={`Edit ${capabilityLabel(capability)}`}
      // The label names the action; the value is read after it.
      aria-description={displayValue || "Empty"}
      onClick={open}
      onKeyDown={(event) => {
        if (event.key !== "F2" && event.key !== "Enter") return;
        event.preventDefault();
        open();
      }}
    >
      {renderReadOnlyCell(row, field, columnIndex, displayValue, capability)}
    </button>
  );
}
