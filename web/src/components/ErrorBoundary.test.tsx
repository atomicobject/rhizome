import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { QueryClient } from "@tanstack/react-query";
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

  it("logs a caught failure immediately and offers a matching shareable report", () => {
    window.history.replaceState({}, "", "/notes");
    const send = vi.fn<typeof fetch>(async () => new Response());
    vi.stubGlobal("fetch", send);
    const stop = startClientDiagnostics(new QueryClient());

    try {
      render(
        <ErrorBoundary>
          <BrokenView shouldThrow />
        </ErrorBoundary>,
      );
      expect(send).toHaveBeenCalledOnce();
      const body = String(send.mock.calls[0]?.[1]?.body);
      expect(body).toContain("RenderError");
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
