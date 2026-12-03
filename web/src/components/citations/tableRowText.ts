// Freeze the displayed columns with their names so a count or date keeps its meaning.
export function selectedRowText(row: HTMLTableRowElement) {
  const headers = row.closest("table")?.tHead?.rows[0]?.cells;

  return Array.from(row.cells)
    .map((cell) => {
      const column = headers?.[cell.cellIndex]?.getAttribute("aria-label");
      const content = cell.querySelector<HTMLElement>(".configured-view__relation-display") ?? cell;
      const value = content.innerText.trim().replace(/\s+/g, " ");

      return column && value ? `${column}: ${value}` : "";
    })
    .filter(Boolean)
    .join("\n");
}
