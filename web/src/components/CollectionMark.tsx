import { useMemo } from "react";

import type { TypeProfile, ViewFieldCapability, ViewTableRow } from "../api/types";
import { useTypePalette } from "../lib/typeAccent";
import { typeColor as typeColorIn } from "../lib/typePalette";
import { MarkGlyph } from "./ledger/marks";
import { booleanCellValue, capabilityLabel, rawFieldValue } from "./ConfiguredTableCellHelpers";
import { fieldCapability } from "./ConfiguredViewModel";
import { StatusIcon, statusWordTone } from "./StatusMark";
import { useTypeLabel } from "./typeLabels";
import { viewFieldControl } from "./viewFieldControls";
import { lifecycleTag } from "./viewProfile";

/** A type's colour, from the palette the list or the record reads once. */
export type TypeColor = (typeName: string) => string;

/** A dot in the type's colour, named for assistive technology. */
export function TypeDot({
  typeName,
  typeColor,
}: {
  typeName: string | undefined;
  typeColor: TypeColor;
}) {
  const label = useTypeLabel()(typeName);

  return (
    <span className="rz-mark" title={label}>
      <MarkGlyph kind="type" fill="solid" color={typeColor(typeName ?? "")} />
      <span className="sr-only">{label}</span>
    </span>
  );
}

/**
 * What a list draws before a record: the mark of its status, a box for one
 * that is only done or not, or a dot in its type's colour when it records
 * neither.
 */
export function CollectionMark({
  row,
  profile,
  capabilities,
  typeColor,
}: {
  row: ViewTableRow;
  profile: TypeProfile | undefined;
  capabilities: ViewFieldCapability[];
  typeColor: TypeColor;
}) {
  const lifecycle = fieldCapability(capabilities, profile?.lifecycleField ?? "done");

  if (lifecycle && viewFieldControl(lifecycle).kind === "boolean") {
    const done = booleanCellValue(rawFieldValue(row, lifecycle.key));
    const label = done ? capabilityLabel(lifecycle) : "Open";

    return (
      <span className="rz-mark" title={label}>
        <MarkGlyph
          kind="commitment"
          fill={done ? "done" : "ring"}
          color={done ? "var(--text-faint)" : "var(--text-muted)"}
        />
        <span className="sr-only">{label}</span>
      </span>
    );
  }

  const tag = lifecycleTag(row, profile, capabilities);

  if (!tag)
    return <TypeDot typeName={row.resolvedType || row.ref.typeName} typeColor={typeColor} />;

  return (
    <span className="rz-mark" title={tag.label}>
      <StatusIcon tone={statusWordTone(tag.label, tag.tone)} />
      <span className="sr-only">{tag.label}</span>
    </span>
  );
}

/** The colour of every type, from one subscription to the palette. */
export function useTypeColor(): TypeColor {
  const palette = useTypePalette();

  return useMemo(() => (typeName) => typeColorIn(palette, typeName), [palette]);
}
