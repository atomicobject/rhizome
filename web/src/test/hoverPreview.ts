import { act } from "@testing-library/react";
import { vi } from "vitest";

/** Answers every media query, such as whether the device hovers, with `enabled`. */
export function setHover(enabled: boolean) {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: vi.fn().mockReturnValue({ matches: enabled }),
  });
}

/** Moves fake timers forward and lets React settle. */
export async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}
