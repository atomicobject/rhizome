import { cleanup } from "@testing-library/react";
import { afterEach, beforeEach } from "vitest";

/**
 * Installs `showModal` and `close` for each test. jsdom has no modal dialogs, so
 * these prove our handlers, not native focus trapping.
 */
export function withFakeDialog() {
  const proto = HTMLDialogElement.prototype;

  const original = {
    showModal: Object.getOwnPropertyDescriptor(proto, "showModal"),
    close: Object.getOwnPropertyDescriptor(proto, "close"),
  };

  beforeEach(() => {
    for (const [name, open] of [
      ["showModal", true],
      ["close", false],
    ] as const) {
      Object.defineProperty(proto, name, {
        configurable: true,
        value(this: HTMLDialogElement) {
          this.open = open;
        },
      });
    }
  });

  afterEach(() => {
    // Unmount while the dialog stand-ins are still installed.
    cleanup();

    for (const [name, descriptor] of Object.entries(original)) {
      if (descriptor) Object.defineProperty(proto, name, descriptor);
      else Reflect.deleteProperty(proto, name);
    }
  });
}
