import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useLedgerSelection } from "./useLedgerSelection";

type Input = Parameters<typeof useLedgerSelection>[0];

const render = (initialProps: Input) =>
  renderHook((props: Input) => useLedgerSelection(props), { initialProps });

describe("useLedgerSelection", () => {
  it("opens the first record, or the one the page names", () => {
    expect(render({ ids: ["a", "b"] }).result.current).toMatchObject({
      selected: "a",
      reading: false,
    });
    expect(render({ ids: ["a", "b"], first: "b" }).result.current.selected).toBe("b");
    expect(render({ ids: ["a", "b"], first: "gone" }).result.current.selected).toBe("a");
    expect(render({ ids: [] }).result.current.selected).toBeUndefined();
  });

  it("keeps the open record while the list changes around it", () => {
    const { result, rerender } = render({ ids: ["a", "b"] });

    rerender({ ids: ["new", "a", "b"] });
    expect(result.current.selected).toBe("a");

    // A list that empties while it is read again comes back to the same record.
    rerender({ ids: [] });
    expect(result.current.selected).toBeUndefined();
    rerender({ ids: ["newer", "new", "a", "b"] });
    expect(result.current.selected).toBe("a");
  });

  it("moves to the next record when the chosen one leaves, then the one before at the end", () => {
    const { result, rerender } = render({ ids: ["a", "b", "c", "d"] });

    act(() => result.current.select("b"));
    rerender({ ids: ["a", "c", "d"] });
    expect(result.current).toMatchObject({ selected: "c", reading: true });

    act(() => result.current.select("d"));
    rerender({ ids: ["a", "c"] });
    expect(result.current).toMatchObject({ selected: "c", reading: true });
  });

  it("starts at the top of a list that shares nothing with the last one", () => {
    const { result, rerender } = render({ ids: ["a", "b", "c"] });

    act(() => result.current.select("c"));
    rerender({ ids: ["x", "y"] });
    expect(result.current.selected).toBe("x");
  });

  it("closes back to the list with its place kept", () => {
    const { result } = render({ ids: ["a", "b"] });

    act(() => result.current.select("b"));
    act(() => result.current.close());
    expect(result.current).toMatchObject({ selected: "b", reading: false });
  });
});

describe("useLedgerSelection with a stored value", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("waits for a stored record that has not loaded yet", () => {
    const onChange = vi.fn();
    const { result, rerender } = render({ ids: ["a"], value: "z", onChange });

    // A record this list never had is not one the reader opened.
    expect(result.current).toMatchObject({ selected: "a", reading: false });
    rerender({ ids: ["a", "z"], value: "z", onChange });
    expect(result.current).toMatchObject({ selected: "z", reading: true });
    expect(onChange).not.toHaveBeenCalled();
  });

  it("moves at once, reports the first move, and then only the last of a run", () => {
    const onChange = vi.fn();
    const ids = ["a", "b", "c", "d"];
    const { result } = render({ ids, onChange });

    for (const id of ["b", "c", "d"]) act(() => result.current.select(id));
    expect(result.current.selected).toBe("d");
    expect(onChange.mock.calls).toEqual([["b", { replace: true }]]);

    act(() => void vi.runAllTimers());
    expect(onChange.mock.calls.at(-1)).toEqual(["d", { replace: true }]);
    expect(onChange).toHaveBeenCalledTimes(2);
  });

  it("reports a held key at most every 250 ms, and the record it stopped on", () => {
    const at: number[] = [];
    const onChange = vi.fn(() => void at.push(Date.now()));
    const ids = Array.from({ length: 40 }, (_, index) => `record ${index}`);
    const { result } = render({ ids, onChange });

    for (const id of ids) {
      act(() => result.current.select(id));
      act(() => void vi.advanceTimersByTime(30));
    }

    act(() => void vi.runAllTimers());
    expect(onChange).toHaveBeenLastCalledWith("record 39", { replace: true });
    expect(at.length).toBeGreaterThan(3);

    for (const [index, time] of at.slice(1).entries())
      expect(time - at[index]!).toBeGreaterThanOrEqual(250);
  });

  it("reports a move that waited to the page as it is by then", () => {
    const before = vi.fn();
    const after = vi.fn();
    const ids = ["a", "b", "c"];
    const { result, rerender } = render({ ids, onChange: before });

    act(() => result.current.select("b"));
    act(() => result.current.select("c"));
    rerender({ ids, onChange: after });
    act(() => void vi.runAllTimers());
    expect(before).toHaveBeenCalledTimes(1);
    expect(after.mock.calls).toEqual([["c", { replace: true }]]);
  });

  it("drops a move that waited when the page goes to another list", () => {
    const onChange = vi.fn();
    const { result, rerender } = render({ ids: ["a", "b", "c"], onChange });

    act(() => result.current.select("b"));
    act(() => result.current.select("c"));
    rerender({ ids: ["x", "y"], onChange });
    act(() => void vi.runAllTimers());
    expect(onChange.mock.calls).toEqual([["b", { replace: true }]]);

    // Back to the first list opens the record its address names.
    rerender({ ids: ["a", "b", "c"], value: "b", onChange });
    expect(result.current.selected).toBe("b");
  });

  it("reports a move that waited when only part of its own list is loaded by then", () => {
    const onChange = vi.fn();
    const { result, rerender } = render({ list: "one", ids: ["a", "b", "c"], onChange });

    act(() => result.current.select("b"));
    act(() => result.current.select("c"));
    rerender({ list: "one", ids: ["b"], onChange });
    act(() => void vi.runAllTimers());
    expect(onChange).toHaveBeenLastCalledWith("c", { replace: true });

    rerender({ list: "one", ids: ["a", "b", "c"], onChange });
    act(() => result.current.select("a"));
    rerender({ list: "two", ids: ["x", "y"], onChange });
    act(() => void vi.runAllTimers());
    expect(onChange).toHaveBeenLastCalledWith("c", { replace: true });
  });

  it("pushes at once when a page opens over the list", () => {
    const onChange = vi.fn();
    const { result } = render({ ids: ["a", "b"], onChange });

    act(() => result.current.select("a"));
    act(() => result.current.select("b", { push: true }));
    expect(onChange.mock.calls.at(-1)).toEqual(["b", { replace: false }]);
  });

  it("ignores the echo of its own report and follows Back and Forward", () => {
    const onChange = vi.fn();
    const ids = ["a", "b", "c"];
    const { result, rerender } = render({ ids, value: null, onChange });

    act(() => result.current.select("b"));
    act(() => result.current.select("c"));
    // The address catches up with the first move after the reader made the second.
    rerender({ ids, value: "b", onChange });
    expect(result.current.selected).toBe("c");

    act(() => void vi.runAllTimers());
    rerender({ ids, value: "c", onChange });
    expect(result.current.selected).toBe("c");

    rerender({ ids, value: "a", onChange });
    expect(result.current.selected).toBe("a");
    rerender({ ids, value: "c", onChange });
    expect(result.current.selected).toBe("c");
  });

  it("keeps the last move when a view in a frame hears of the first one late", () => {
    const onChange = vi.fn();
    const ids = ["a", "b", "c"];
    const { result, rerender } = render({ ids, value: null, onChange });

    act(() => result.current.select("b"));
    act(() => result.current.select("c"));
    act(() => void vi.runAllTimers());
    expect(onChange).toHaveBeenCalledTimes(2);

    // Both reports are out before either comes back.
    rerender({ ids, value: "b", onChange });
    expect(result.current.selected).toBe("c");
    rerender({ ids, value: "c", onChange });
    expect(result.current.selected).toBe("c");
  });
});
