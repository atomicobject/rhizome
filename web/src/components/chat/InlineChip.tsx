import { Box, FileText, MousePointer2, Quote } from "lucide-react";

export type InlineChipKind = "skill" | "file" | "quote" | "element";

export const INLINE_CHIP_ICONS = {
  skill: Box,
  file: FileText,
  quote: Quote,
  element: MousePointer2,
} as const;

/**
 * A skill, file, or citation inside running text: its icon and short name in
 * the kind's color, on the text's own baseline. Composer and transcripts share
 * it, so a message looks the same before and after it is sent.
 */
export function InlineChip({
  kind,
  label,
  title,
}: {
  kind: InlineChipKind;
  label: string;
  title?: string;
}) {
  const Icon = INLINE_CHIP_ICONS[kind];

  return (
    <span className={`inline-chip inline-chip--${kind}`} title={title}>
      <Icon aria-hidden="true" />
      <span className="inline-chip__label">{label}</span>
    </span>
  );
}
