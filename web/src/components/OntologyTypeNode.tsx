import { Handle, type NodeProps, Position } from "@xyflow/react";
import { Repeat2 } from "lucide-react";
import "./ontology-refinements.css";
import { Fragment, useContext } from "react";
import {
  IMPL_SOURCE_LEFT_HANDLE,
  IMPL_SOURCE_RIGHT_HANDLE,
  type OntologyNodeData,
  relationSourceHandle,
  TYPE_TARGET_LEFT_HANDLE,
  TYPE_TARGET_RIGHT_HANDLE,
} from "../lib/ontologyGraph";
import { typeAccentColor } from "../lib/typeAccent";
import { OntologyAtlasFocusContext } from "./ontologyAtlasFocus";
import { buildOntologyPath } from "./ontologyRoute";
import { useTypeLabel } from "./typeLabels";

type Props = NodeProps & { data: OntologyNodeData };

/** The accent is consumed by the stylesheet via `var(--type-accent)`. */
type AccentStyle = React.CSSProperties & { [key: `--${string}`]: string };

/** The card's tooltip: its description and schema survey, which the compact card leaves out. */
function cardTitle(data: OntologyNodeData) {
  const survey = [
    `${data.scalarFieldCount} ${data.scalarFieldCount === 1 ? "field" : "fields"}`,
    `${data.relationCount} ${data.relationCount === 1 ? "relation" : "relations"}`,
    data.sectionCount > 0
      ? `${data.sectionCount} ${data.sectionCount === 1 ? "section" : "sections"}`
      : "",
    data.implements.length > 0 ? `implements ${data.implements.join(", ")}` : "",
  ].filter(Boolean);

  return [data.name, data.description, survey.join(" · ")].filter(Boolean).join("\n");
}

export function OntologyTypeNode({ data, id }: Props) {
  const typeLabel = useTypeLabel();
  const focus = useContext(OntologyAtlasFocusContext);

  const focusClass =
    focus?.selectedId === id
      ? " atlas-node--focused"
      : focus && !focus.connectedIds.has(id)
        ? " atlas-node--dimmed"
        : "";

  const self = data.selfRelations ?? [];

  const accentStyle: AccentStyle = {
    "--type-accent": typeAccentColor(data.name),
  };

  const href = buildOntologyPath({ kind: "type", name: data.name });
  const schemaEdges = data.fields.filter((f) => f.isSchemaEdge);

  const roleLabel =
    data.role === "interface"
      ? "Interface"
      : data.role === "section"
        ? "Section"
        : data.role === "embedded"
          ? "Embedded"
          : null;

  const handleTypeLinkClick = (event: React.MouseEvent<HTMLAnchorElement>) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();

    if (window.location.pathname !== href) {
      window.history.pushState({}, "", href);
      window.dispatchEvent(new PopStateEvent("popstate"));
    }
  };

  return (
    <div
      className={`ontology-node${data.role === "interface" ? " ontology-node--interface" : ""}${focusClass}`}
      style={accentStyle}
    >
      <Handle
        type="target"
        position={Position.Left}
        id={TYPE_TARGET_LEFT_HANDLE}
        className="ontology-node__handle ontology-node__handle--target"
      />
      <Handle
        type="target"
        position={Position.Right}
        id={TYPE_TARGET_RIGHT_HANDLE}
        className="ontology-node__handle ontology-node__handle--target"
      />
      <Handle
        type="source"
        position={Position.Left}
        id={IMPL_SOURCE_LEFT_HANDLE}
        className="ontology-node__handle ontology-node__handle--impl"
      />
      <Handle
        type="source"
        position={Position.Right}
        id={IMPL_SOURCE_RIGHT_HANDLE}
        className="ontology-node__handle ontology-node__handle--impl"
      />
      <a
        href={href}
        className="ontology-node__card"
        onClick={handleTypeLinkClick}
        title={cardTitle(data)}
      >
        <span className="ontology-node__name">{typeLabel(data.name)}</span>
        {self.length > 0 ? (
          <span
            className="ontology-node__self"
            title={`${self.length} self-link${self.length === 1 ? "" : "s"}`}
          >
            <Repeat2 size={16} strokeWidth={2} aria-hidden="true" />
            {self.length}
            <span className="ontology-node__self-label">
              {" "}
              self-link{self.length === 1 ? "" : "s"}
            </span>
          </span>
        ) : null}
        <span className="ontology-node__meta">
          {data.role === "interface"
            ? "Interface"
            : `${(data.count ?? 0).toLocaleString("en-US")} ${
                data.role === "embedded" || data.role === "section"
                  ? (roleLabel ?? "").toLowerCase()
                  : data.count === 1
                    ? "record"
                    : "records"
              }`}
          {data.issueCount > 0 ? (
            <span className="ontology-node__issues">
              {" · "}
              {data.issueCount} issue{data.issueCount === 1 ? "" : "s"}
            </span>
          ) : null}
        </span>
      </a>
      {schemaEdges.map((f) => (
        <Fragment key={`handle-${f.name}`}>
          <Handle
            type="source"
            position={Position.Left}
            id={relationSourceHandle(f.name, "left")}
            className="ontology-node__handle ontology-node__handle--source"
          />
          <Handle
            type="source"
            position={Position.Right}
            id={relationSourceHandle(f.name, "right")}
            className="ontology-node__handle ontology-node__handle--source"
          />
        </Fragment>
      ))}
    </div>
  );
}
