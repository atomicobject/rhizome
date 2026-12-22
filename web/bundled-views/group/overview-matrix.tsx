// The Overview's Matrix (SPEC-0117 US1): the map's links as a table, one row
// and column per node, with links among a type's own notes on the diagonal
// and, on a group, those that leave it at the end.
import { plural } from "./briefing-parts.tsx";
import { edgeKey, type LinkModel, type OutsideType, type ScopeNode } from "./scope.ts";
import { TypeDot, fmt } from "./overview-parts.tsx";

export function ScopeMatrix({
  nodes,
  links,
  outside,
  selected,
  onSelect,
}: {
  nodes: readonly ScopeNode[];
  links: LinkModel;
  /** The types outside a group; null at All notes. */
  outside: readonly OutsideType[] | null;
  selected: string | null;
  onSelect: (id: string) => void;
}) {
  const leaving = (node: ScopeNode) =>
    (outside ?? [])
      .flatMap((other) => other.byMember)
      .reduce((sum, member) => sum + (node.types.includes(member.type) ? member.links : 0), 0);

  return (
    <div className="ov-matrix">
      <table>
        <thead>
          <tr>
            <td />
            {nodes.map((node) => (
              <th key={node.id} scope="col" title={node.label}>
                <TypeDot node={node} />
                <span className="sr-only">{node.label}</span>
              </th>
            ))}
            {outside && <th scope="col">Outside</th>}
          </tr>
        </thead>
        <tbody>
          {nodes.map((row) => (
            <tr key={row.id} data-selected={row.id === selected || undefined}>
              <th scope="row">
                <button type="button" onClick={() => onSelect(row.id)}>
                  <TypeDot node={row} />
                  <span>{row.label}</span>
                </button>
              </th>
              {nodes.map((column) => {
                if (row.id === column.id) {
                  const own = links.self.get(row.id) ?? 0;

                  return (
                    <td key={column.id} data-kind="own" title={`${fmt(own)} among themselves`}>
                      {own > 0 && fmt(own)}
                      <span className="sr-only"> among themselves</span>
                    </td>
                  );
                }

                const edge = links.edgeIndex.get(edgeKey(row.id, column.id));

                if (!edge) return <td key={column.id} />;

                const said = `${fmt(edge.relationLinks)} ${plural(edge.relationLinks, "relation", "relations")}, ${fmt(edge.plainLinks)} in the text`;

                return (
                  <td
                    key={column.id}
                    data-kind={edge.relation ? "relation" : "plain"}
                    title={`${row.label} and ${column.label}: ${said}`}
                  >
                    {fmt(edge.links)}
                    <span className="sr-only"> ({said})</span>
                  </td>
                );
              })}
              {outside && <td data-kind="plain">{leaving(row) > 0 && fmt(leaving(row))}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
