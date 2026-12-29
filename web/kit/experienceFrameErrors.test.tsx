// An experience frame's error pages: the host reveals a frame only on its
// location-rendered message, so an error page must send one too.
import { act, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";

import { LOCATION_RENDERED_MESSAGE } from "../src/lib/customViewMessages";
import { record, withExperienceFrame } from "./experienceFrameHarness";
import type { ViewModule } from "./startView";
import { useViewContext } from "./viewContext";

const { start, locate, sent } = withExperienceFrame();

beforeEach(() => {
  vi.spyOn(console, "error").mockImplementation(() => undefined);
});

const painted = () => act(() => new Promise((resolve) => requestAnimationFrame(resolve)));

const rendered = () => sent(LOCATION_RENDERED_MESSAGE).map((message) => message.navigationId);

function Fragile() {
  const context = useViewContext();

  if (context.kind === "node" && context.ref.notePath === "broken.md") throw new Error("boom");

  return <p>{context.kind === "node" ? context.ref.notePath : ""}</p>;
}

it("reports a page whose module import fails as rendered", async () => {
  start({}, { missing: () => Promise.reject(new Error("no such module")) });
  await locate("tab-1", "n-1", { view: "missing", context: record("a.md") });
  expect((await screen.findByRole("alert")).textContent).toContain("no such module");
  await painted();

  expect(sent(LOCATION_RENDERED_MESSAGE)).toContainEqual(
    expect.objectContaining({
      type: LOCATION_RENDERED_MESSAGE,
      tabId: "tab-1",
      at: expect.any(Number),
    }),
  );
  expect(rendered()).toEqual(["n-1"]);
});

it("reports a page that throws while rendering as rendered, and its replacement as usual", async () => {
  start({ record: Fragile });
  await locate("tab-1", "n-1", { view: "record", context: record("broken.md") });
  expect((await screen.findByRole("alert")).textContent).toContain("boom");
  await painted();
  expect(rendered()).toEqual(["n-1"]);

  // Another location for the same error page is a new navigation of it.
  await locate("tab-1", "n-2", { view: "record", context: record("broken.md") });
  await painted();
  expect(rendered()).toEqual(["n-1", "n-2"]);

  await locate("tab-1", "n-3", { view: "record", context: record("fine.md") });
  await painted();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByText("fine.md")).toBeTruthy();
  expect(rendered()).toEqual(["n-1", "n-2", "n-3"]);
});

it("never reports a stale navigation's failed import", async () => {
  let fail: (error: Error) => void = () => undefined;
  const slow = new Promise<ViewModule>((_, reject) => (fail = reject));

  start({ record: Fragile }, { slow: () => slow });
  await locate("tab-1", "n-1", { view: "slow", context: record("a.md") });
  await locate("tab-1", "n-2", { view: "record", context: record("fine.md") });
  await act(async () => fail(new Error("too late")));
  await painted();

  expect(screen.queryByRole("alert")).toBeNull();
  expect(rendered()).toEqual(["n-2"]);
});
