import { createContext } from "react";

export const OntologyAtlasFocusContext = createContext<{
  selectedId: string;
  connectedIds: ReadonlySet<string>;
} | null>(null);
