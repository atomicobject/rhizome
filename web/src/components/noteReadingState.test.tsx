import { render, screen } from "@testing-library/react";
import { useRef } from "react";
import { expect, it } from "vitest";
import { useNoteReadingState } from "./noteReadingState";

function Body({ mounted, resident }: { mounted: boolean; resident: boolean }) {
  const containerRef = useRef<HTMLDivElement | null>(null);

  useNoteReadingState({
    identity: "notes/a.md|read",
    navigation: "/notes?note=notes%2Fa.md",
    active: true,
    resident,
    mounted,
    containerRef,
  });

  return mounted ? <div ref={containerRef} data-testid="body" /> : null;
}

function scrollable(element: HTMLElement) {
  let top = 0;
  Object.defineProperty(element, "scrollTop", {
    configurable: true,
    get: () => top,
    set: (value: number) => (top = value),
  });

  return element;
}

it("restores the reading position when the body mounts after the note identity settles", () => {
  // A lightweight identity names the note before its body renders.
  const { rerender } = render(<Body mounted={false} resident />);

  rerender(<Body mounted resident />);
  const body = scrollable(screen.getByTestId("body"));
  body.scrollTop = 300;

  rerender(<Body mounted resident={false} />);
  body.scrollTop = 0;
  rerender(<Body mounted resident />);

  expect(body.scrollTop).toBe(300);
});
