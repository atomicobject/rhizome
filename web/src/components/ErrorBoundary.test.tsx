import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { QueryClient } from "@tanstack/react-query";
import { recordError } from "../diagnostics/clientMetrics";
import { startClientDiagnostics } from "../diagnostics/startClientDiagnostics";
import { ErrorBoundary } from "./ErrorBoundary";

function BrokenView({ shouldThrow }: { shouldThrow: boolean }) {
  if (shouldThrow) throw new Error("render exploded");

  return <div>Recovered view</div>;
}

describe("ErrorBoundary", () => {
  let consoleError: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
  });

  afterEach(() => {
    consoleError.mockRestore();
  });

  it("offers a report immediately and batches repeated failures even after error name overflow", () => {
    window.history.replaceState({}, "", "/notes");
    const send = vi.fn<typeof fetch>(async () => new Response());
    vi.stubGlobal("fetch", send);
    const stop = startClientDiagnostics(new QueryClient());

    try {
      for (let i = 0; i < 20; i++) recordError("errors", `Example${i}`);

      render(
        <ErrorBoundary>
          <BrokenView shouldThrow />
        </ErrorBoundary>,
      );
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      expect(screen.getByRole("textbox", { name: "Error report" })).toHaveTextContent("Session");
      expect(send).not.toHaveBeenCalled();
      window.dispatchEvent(new Event("pagehide"));
      expect(send).toHaveBeenCalledOnce();
      const body = String(send.mock.calls[0]?.[1]?.body);
      expect(JSON.parse(body).stability.errors.RenderError).toBe(3);
      expect(body).not.toContain("render exploded");
      const report = screen.getByRole("textbox", { name: "Error report" });
      expect(report).toHaveTextContent(JSON.parse(body).session);
      expect(report).not.toHaveTextContent("render exploded");
      expect(screen.getByRole("link", { name: "Open Explorer" })).toHaveAttribute(
        "href",
        "/explorer",
      );
    } finally {
      stop();
      vi.unstubAllGlobals();
    }
  });

  it("keeps a render failure from blanking the app and exposes details", () => {
    const { rerender } = render(
      <ErrorBoundary label="Rhizome could not render this view">
        <BrokenView shouldThrow={true} />
      </ErrorBoundary>,
    );

    expect(screen.getByRole("alert")).toHaveTextContent("Rhizome could not render this view");
    expect(screen.getByRole("alert")).toHaveTextContent("render exploded");
    expect(screen.getByText("Error details")).toBeVisible();

    rerender(
      <ErrorBoundary label="Rhizome could not render this view">
        <BrokenView shouldThrow={false} />
      </ErrorBoundary>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));

    expect(screen.getByText("Recovered view")).toBeVisible();
  });
});
