import { waitFor } from "@testing-library/react";
import { expect, it } from "vitest";

import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { TypeLabelsProvider, useTypeLabel } from "./typeLabels";

const http = withFakeFetch();

function Labels() {
  const typeLabel = useTypeLabel();

  return [
    typeLabel("ActionItem"),
    typeLabel("ActionItem", true),
    typeLabel("KbArea"),
    typeLabel("EffortNote"),
  ].join(", ");
}

it("names a type in words when its served label is only its raw name", async () => {
  http.json("GET", "/api/v1/ontology/summary", {
    schemaPresent: true,
    types: [
      { name: "ActionItem", label: "ActionItem", pluralLabel: "Open actions" },
      { name: "KbArea", label: "Area" },
    ],
  });

  const { container } = renderWithQueryClient(
    <TypeLabelsProvider>
      <Labels />
    </TypeLabelsProvider>,
  );

  await waitFor(() => expect(container).toHaveTextContent("Area"));
  expect(container).toHaveTextContent("Action item, Open actions, Area, Effort note");
});
