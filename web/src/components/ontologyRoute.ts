export const ONTOLOGY_ROOT_PATH = "/ontology";

const ONTOLOGY_TYPES_PATH = `${ONTOLOGY_ROOT_PATH}/types`;

const ONTOLOGY_TYPE_PREFIX = `${ONTOLOGY_ROOT_PATH}/type/`;

/** The map, the list with the type open beside it, or one type's page. */
export type OntologyRouteSelection =
  | { kind: "atlas" }
  | { kind: "types"; open?: string }
  | { kind: "type"; name: string };

export function parseOntologyRoute(pathname: string, search = ""): OntologyRouteSelection {
  const path = pathname.replace(/\/+$/g, "");

  if (path === ONTOLOGY_TYPES_PATH)
    return { kind: "types", open: new URLSearchParams(search).get("open") ?? undefined };

  if (path.startsWith(ONTOLOGY_TYPE_PREFIX))
    return { kind: "type", name: decodeURIComponent(path.slice(ONTOLOGY_TYPE_PREFIX.length)) };

  return { kind: "atlas" };
}

export function buildOntologyPath(selection: OntologyRouteSelection): string {
  if (selection.kind === "atlas") return ONTOLOGY_ROOT_PATH;

  if (selection.kind === "types")
    return selection.open
      ? `${ONTOLOGY_TYPES_PATH}?open=${encodeURIComponent(selection.open)}`
      : ONTOLOGY_TYPES_PATH;

  return `${ONTOLOGY_TYPE_PREFIX}${encodeURIComponent(selection.name)}`;
}

export function isOntologyPath(pathname: string): boolean {
  return pathname === ONTOLOGY_ROOT_PATH || pathname.startsWith(`${ONTOLOGY_ROOT_PATH}/`);
}
