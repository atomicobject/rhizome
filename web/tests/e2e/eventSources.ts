import type { Page } from "./fixtures";

declare global {
  interface Window {
    recordedSources: EventSource[];
  }
}

export function recordEventSources(page: Page, path: string) {
  return page.addInitScript((path) => {
    const NativeEventSource = window.EventSource;
    window.recordedSources = [];
    window.EventSource = class extends NativeEventSource {
      constructor(url: string | URL, options?: EventSourceInit) {
        super(url, options);

        if (String(url).includes(path)) window.recordedSources.push(this);
      }
    };
  }, path);
}
