import { afterEach, expect, it, vi } from "vitest";
import { ExperienceFrames } from "./experienceFrames";
import type { ExperienceShowing } from "./experienceFrameRecords";
import type { JsonObject } from "../api/parse";
import { ApiError } from "../api/client";
import {
  FRAME_READY_MESSAGE,
  LOCATION_MESSAGE,
  OPEN_NOTE_MESSAGE,
} from "../lib/customViewMessages";

afterEach(() => {
  vi.useRealTimers();
  document.body.replaceChildren();
});

const showing = (id: string) => ({
  tabId: id,
  experienceKey: id,
  viewId: id,
  viewName: id,
  declarations: [],
  context: { kind: "group" as const, group: id },
  params: {},
  services: { onOpenNote() {}, async onStageOps() {} },
  ownsLocation: true,
});

const invocation = (id: string) => ({
  invocation: { check: `/views/_check/${id}/page`, view: { id } },
  generation: "g1",
});

it("destroys a repository frame whose invocation is in flight when trust is revoked", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  let finish!: (value: ReturnType<typeof invocation>) => void;

  const pending = new Promise<ReturnType<typeof invocation>>((resolve) => {
    finish = resolve;
  });

  const refused = new ApiError("Repository views are not trusted.", {
    status: 403,
    url: "/api/v1/views/a/invocation",
    code: "VIEWS_UNTRUSTED",
  });

  const fetchInvocation = vi
    .fn()
    .mockResolvedValueOnce({
      ...invocation("bundled"),
      invocation: { check: "/views/_bundled/_check/home" },
    })
    .mockResolvedValueOnce(invocation("a"))
    .mockReturnValueOnce(pending)
    .mockRejectedValue(refused);

  const frames = new ExperienceFrames({ fetchInvocation, fetchGeneration: async () => "g1" });
  const windows = new Map<string, { target: Window; sent: unknown[] }>();
  frames.subscribe(() => {
    for (const view of frames.views()) {
      if (windows.has(view.experienceKey)) continue;
      const element = document.createElement("iframe");
      document.body.append(element);
      const target = element.contentWindow!;
      const sent: unknown[] = [];
      vi.spyOn(target, "postMessage").mockImplementation((value) => sent.push(value));
      windows.set(view.experienceKey, { target, sent });
      frames.attach(view.id, target);
    }
  });

  const from = (id: string, data: JsonObject) =>
    frames.receive(
      new MessageEvent("message", {
        origin: window.location.origin,
        source: windows.get(id)!.target,
        data,
      }),
    );

  const onOpenNote = vi.fn();
  frames.show(showing("bundled"), null);
  await vi.advanceTimersByTimeAsync(0);
  frames.show(showing("a"), null);
  await vi.advanceTimersByTimeAsync(0);
  frames.hide("a");
  frames.show(
    {
      ...showing("b"),
      panel: true,
      tabId: "panel",
      services: { onOpenNote, async onStageOps() {} },
    },
    null,
  );
  await vi.advanceTimersByTimeAsync(0);
  from("b", { type: FRAME_READY_MESSAGE });
  frames.show(showing("a"), null);
  await vi.advanceTimersByTimeAsync(0);
  expect(frames.views().map((view) => view.experienceKey)).toEqual(["bundled"]);
  finish(invocation("b"));
  await vi.advanceTimersByTimeAsync(0);
  expect(windows.get("b")!.sent).not.toContainEqual(
    expect.objectContaining({ type: LOCATION_MESSAGE }),
  );
  from("b", { type: OPEN_NOTE_MESSAGE, path: "a.md", tabId: "panel", navigationId: "n3" });
  expect(onOpenNote).not.toHaveBeenCalled();
  expect(frames.views().map((view) => view.experienceKey)).toEqual(["bundled"]);
  const calls = fetchInvocation.mock.calls.length;
  frames.show(showing("b"), null);
  await vi.advanceTimersByTimeAsync(0);
  expect(fetchInvocation).toHaveBeenCalledTimes(calls + 1);
});

it("keeps and retries a bundled experience frame when a repository panel is refused as untrusted", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  let finishBundledFirst!: (value: ReturnType<typeof invocation>) => void;
  let finishBundledSecond!: (value: ReturnType<typeof invocation>) => void;

  const refused = new ApiError("Repository views are not trusted.", {
    status: 403,
    url: "/api/v1/views/kb.panel/invocation",
    code: "VIEWS_UNTRUSTED",
  });

  let bundledCalls = 0;

  const fetchInvocation = vi.fn((req: { viewId: string }) => {
    if (req.viewId === "kb.panel") return Promise.reject(refused);
    bundledCalls += 1;

    if (bundledCalls === 1) {
      return new Promise<ReturnType<typeof invocation>>((resolve) => {
        finishBundledFirst = resolve;
      });
    }

    return new Promise<ReturnType<typeof invocation>>((resolve) => {
      finishBundledSecond = resolve;
    });
  });

  const frames = new ExperienceFrames({ fetchInvocation, fetchGeneration: async () => "g1" });
  const windows = new Map<number, { target: Window; sent: unknown[] }>();
  frames.subscribe(() => {
    for (const view of frames.views()) {
      if (windows.has(view.id)) continue;
      const element = document.createElement("iframe");
      document.body.append(element);
      const target = element.contentWindow!;
      const sent: unknown[] = [];
      vi.spyOn(target, "postMessage").mockImplementation((value) => sent.push(value));
      windows.set(view.id, { target, sent });
      frames.attach(view.id, target);
    }
  });

  const bundledShowing = {
    ...showing("group.briefing"),
    tabId: "home",
    experienceKey: "exp_bundled",
    bundled: true,
  };

  frames.show(bundledShowing, null);
  frames.show(
    {
      ...showing("kb.panel"),
      tabId: "panel",
      experienceKey: "exp_kb",
      panel: true,
    },
    null,
  );

  // Panel 403 arrives before bundled invocation finishes.
  await vi.advanceTimersByTimeAsync(0);
  expect(frames.error("panel")).toContain("not trusted");
  expect(frames.error("home")).toBeNull();

  // Stale first bundled response arrives; the retried bundled frame resolves and receives its location.
  finishBundledFirst({
    ...invocation("group.briefing"),
    invocation: { check: "/views/_bundled/_check/group", view: { id: "group.briefing" } },
  });
  finishBundledSecond({
    ...invocation("group.briefing"),
    invocation: { check: "/views/_bundled/_check/group", view: { id: "group.briefing" } },
  });
  await vi.advanceTimersByTimeAsync(0);

  const liveBundled = frames.views().find((view) => view.experienceKey === "exp_bundled");
  expect(liveBundled).toBeDefined();
  const win = windows.get(liveBundled!.id)!;
  frames.receive(
    new MessageEvent("message", {
      origin: window.location.origin,
      source: win.target,
      data: { type: FRAME_READY_MESSAGE },
    }),
  );
  expect(win.sent).toContainEqual(
    expect.objectContaining({ type: LOCATION_MESSAGE, tabId: "home" }),
  );
});

it("does not abort an in-flight navigation on a confirmed bundled frame or retry a view the server itself refused", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  let finishSwitch!: (value: ReturnType<typeof invocation>) => void;

  const refused = new ApiError("Repository views are not trusted.", {
    status: 403,
    url: "/api/v1/views/kb.panel/invocation",
    code: "VIEWS_UNTRUSTED",
  });

  const fetchInvocation = vi.fn((req: ExperienceShowing) => {
    if (req.viewId === "kb.panel" || req.viewId === "ejected.briefing")
      return Promise.reject(refused);

    if (req.context.kind === "group" && req.context.group === "Second") {
      return new Promise<ReturnType<typeof invocation>>((resolve) => {
        finishSwitch = resolve;
      });
    }

    return Promise.resolve({
      ...invocation(req.viewId),
      invocation: { check: "/views/_bundled/_check/group", view: { id: req.viewId } },
    });
  });

  const frames = new ExperienceFrames({ fetchInvocation, fetchGeneration: async () => "g1" });
  const windows = new Map<number, { target: Window; sent: unknown[] }>();
  frames.subscribe(() => {
    for (const view of frames.views()) {
      if (windows.has(view.id)) continue;
      const element = document.createElement("iframe");
      document.body.append(element);
      const target = element.contentWindow!;
      const sent: unknown[] = [];
      vi.spyOn(target, "postMessage").mockImplementation((value) => sent.push(value));
      windows.set(view.id, { target, sent });
      frames.attach(view.id, target);
    }
  });

  // 1. Confirm bundled frame first.
  frames.show(
    {
      ...showing("group.briefing"),
      tabId: "home",
      experienceKey: "exp_bundled",
      context: { kind: "group", group: "First" },
      bundled: true,
    },
    null,
  );
  await vi.advanceTimersByTimeAsync(0);
  const frameId = frames.views()[0].id;
  const win = windows.get(frameId)!;
  frames.receive(
    new MessageEvent("message", {
      origin: window.location.origin,
      source: win.target,
      data: { type: FRAME_READY_MESSAGE },
    }),
  );

  // 2. Start switching the confirmed bundled frame to "Second" while kb.panel gets 403.
  win.sent.length = 0;
  frames.show(
    {
      ...showing("group.briefing"),
      tabId: "home",
      experienceKey: "exp_bundled",
      context: { kind: "group", group: "Second" },
      bundled: true,
    },
    null,
  );
  frames.show(
    { ...showing("kb.panel"), tabId: "panel", experienceKey: "exp_kb", panel: true },
    null,
  );
  await vi.advanceTimersByTimeAsync(0);

  finishSwitch({
    ...invocation("group.briefing"),
    invocation: { check: "/views/_bundled/_check/group", view: { id: "group.briefing" } },
  });
  await vi.advanceTimersByTimeAsync(0);
  expect(win.sent).toContainEqual(
    expect.objectContaining({ type: LOCATION_MESSAGE, tabId: "home" }),
  );

  // 3. A view whose catalog entry claimed bundled, but whose own server invocation returned 403,
  //    is refused once and never retried.
  const callsBefore = fetchInvocation.mock.calls.length;
  frames.show(
    {
      ...showing("ejected.briefing"),
      tabId: "ejected",
      experienceKey: "exp_ejected",
      bundled: true,
    },
    null,
  );
  await vi.advanceTimersByTimeAsync(0);
  expect(fetchInvocation).toHaveBeenCalledTimes(callsBefore + 1);
  expect(frames.error("ejected")).toContain("not trusted");
});
