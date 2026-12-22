import { renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it } from "vitest";

import { withFakeFetch } from "../test/fakeFetch";
import { recordsNamed, TypeLabelsProvider, useTypeLabel } from "./typeLabels";

const http = withFakeFetch();

function wrapper({ children }: PropsWithChildren) {
  return (
    <QueryClientProvider client={new QueryClient()}>
      <TypeLabelsProvider>{children}</TypeLabelsProvider>
    </QueryClientProvider>
  );
}

it("reads a type's own labels, and writes out the name of one without any", async () => {
  http.json("GET", "/api/v1/ontology/summary", {
    types: [
      { name: "Effort", label: "Effort", pluralLabel: "Efforts" },
      // The server sends the raw name where the schema has no label.
      { name: "SalesCall", label: "SalesCall" },
      { name: "ActionItem", label: "ActionItem", pluralLabel: "Open actions" },
    ],
    interfaces: [{ name: "SpecLike", label: "Spec", pluralLabel: "Specs" }],
  });

  const { result } = renderHook(useTypeLabel, { wrapper });
  await waitFor(() => expect(result.current("SpecLike")).toBe("Spec"));

  expect(result.current("SpecLike", true)).toBe("Specs");
  expect(result.current("SalesCall")).toBe("Sales call");
  expect(result.current("ActionItem")).toBe("Action item");
  expect(result.current("ActionItem", true)).toBe("Open actions");
  expect(result.current("EffortNote")).toBe("Effort note");
  expect(recordsNamed("Effort", result.current)).toBe("efforts");
  expect(recordsNamed("SalesCall", result.current)).toBe("sales call records");
});
