import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { StatusResponse } from "../api/types";
import { recordIndexProgress, resetIndexProgress } from "../query/indexProgress";
import { clearAllBackgroundActivities, getBackgroundActivities } from "./backgroundActivity";
import { INDEXING_DELAY_MS } from "./IndexingCover";
import { IndexReadyBanner } from "./IndexReadyBanner";

function makeStatus(state: StatusResponse["indexState"], indexError?: string): StatusResponse {
  return {
    generation: "e.1.s.v.g.c",
    vaultName: "test",
    vaultPath: "/tmp/test",
    embeddings: false,
    codeIndex: false,
    validation: {
      status: "never_ran",
      health: "never_checked",
      generation: 0,
      publishedGeneration: 0,
    },
    updatedAt: new Date().toISOString(),
    ready: true,
    indexState: state,
    indexError,
  };
}

describe("IndexReadyBanner", () => {
  afterEach(clearAllBackgroundActivities);

  it("reports nothing before status arrives or once the index is ready", () => {
    const { container, rerender } = render(<IndexReadyBanner status={null} />);
    expect(container).toBeEmptyDOMElement();
    expect(getBackgroundActivities()).toHaveLength(0);

    rerender(<IndexReadyBanner status={makeStatus("ready")} />);
    expect(container).toBeEmptyDOMElement();
    expect(getBackgroundActivities()).toHaveLength(0);
  });

  it("reports activity without a banner while the index is prepared", () => {
    const { container, rerender, unmount } = render(
      <IndexReadyBanner status={makeStatus("initializing")} />,
    );

    expect(getBackgroundActivities()).toMatchObject([
      { id: "index", title: "Indexing", detail: expect.stringContaining("Preparing index…") },
    ]);
    expect(container).toBeEmptyDOMElement();

    rerender(<IndexReadyBanner status={makeStatus("ready")} />);
    expect(getBackgroundActivities()).toHaveLength(0);

    rerender(<IndexReadyBanner status={makeStatus("initializing")} />);
    unmount();
    expect(getBackgroundActivities()).toHaveLength(0);
  });

  it("reports a run that lasts, and not one that ends at once", () => {
    vi.useFakeTimers();

    try {
      render(
        <IndexReadyBanner
          status={{
            ...makeStatus("ready"),
            indexProgress: { revision: 1, state: "running", step: "notes", label: "Reading notes" },
          }}
        />,
      );
      act(() => vi.advanceTimersByTime(INDEXING_DELAY_MS - 1));
      expect(getBackgroundActivities()).toHaveLength(0);
      act(() => vi.advanceTimersByTime(1));
      expect(getBackgroundActivities()).toMatchObject([
        { title: "Indexing", detail: "Reading notes" },
      ]);

      act(() => recordIndexProgress({ revision: 2, state: "idle" }));
      expect(getBackgroundActivities()).toHaveLength(0);
    } finally {
      act(resetIndexProgress);
      vi.useRealTimers();
    }
  });

  it("leaves a failed run's raw error to the page that waits on it", () => {
    render(
      <IndexReadyBanner
        status={{
          ...makeStatus("initializing", "write: disk full"),
          indexProgress: { revision: 9, state: "failed", error: "write: disk full" },
        }}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Your notes could not be indexed");
    expect(screen.getByRole("alert")).not.toHaveTextContent("disk full");
    act(resetIndexProgress);
  });

  it("shows a startup index failure instead of endless preparation", () => {
    render(
      <IndexReadyBanner
        status={makeStatus("initializing", "database newer than this rhizome build")}
      />,
    );

    const banner = screen.getByRole("alert");
    expect(banner).toHaveTextContent("Index unavailable");
    expect(banner).toHaveTextContent("database newer than this rhizome build");
    expect(getBackgroundActivities()).toHaveLength(0);
  });
});
