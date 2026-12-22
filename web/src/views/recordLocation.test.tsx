import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";

import { recordFromViewParams, recordHref, useRecordLocation, withRecord } from "./recordLocation";

afterEach(() => window.history.replaceState({}, "", "/"));

it("keeps the open record on the URL beside the page's other params", () => {
  const href = withRecord("/notes?type=Effort&view=table#top", "docs/a b.md#^US1");

  expect(href).toBe("/notes?type=Effort&view=table&record=docs%2Fa+b.md%23%5EUS1#top");
  expect(recordFromViewParams(href.slice("/notes?".length).replace("#top", ""))).toBe(
    "docs/a b.md#^US1",
  );
  expect(withRecord(href, null)).toBe("/notes?type=Effort&view=table#top");
});

it("adds a history entry only when asked, and never writes for a hidden tab", () => {
  window.history.replaceState({}, "", "/notes?type=Effort");
  const before = window.history.length;

  const { result, rerender } = renderHook(
    ({ active }) => useRecordLocation("record=a.md", active),
    {
      initialProps: { active: true },
    },
  );

  expect(result.current.record).toBe("a.md");
  act(() => result.current.onRecordChange("b.md", { replace: true }));
  expect(window.location.search).toBe("?type=Effort&record=b.md");
  expect(window.history.length).toBe(before);
  act(() => result.current.onRecordChange("c.md", { replace: false }));
  expect(window.history.length).toBe(before + 1);
  rerender({ active: false });
  act(() => result.current.onRecordChange("d.md", { replace: true }));
  expect(window.location.search).toBe("?type=Effort&record=c.md");
});

it("links to a record without the one the list has open", () => {
  window.history.replaceState({}, "", "/notes/effort?view=table&record=a.md");

  expect(recordHref({ ref: { notePath: "b.md", kind: "NOTE" }, path: "b.md", title: "B" })).toBe(
    "/notes/effort?view=table&note=b.md",
  );
});
