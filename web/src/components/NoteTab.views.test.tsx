import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import { isString } from "../api/parse";
import type { PublicNode, PublicNodeIdentityData } from "../api/publicGraphQLTypes";
import type { OntologyEditSessionResponse, ViewCatalog, ViewCatalogEntry } from "../api/types";
import { SET_HEADER_MESSAGE, type ViewHeaderChrome } from "../lib/customViewMessages";
import { RECORD_READ_ONLY } from "../lib/readOnly";
import { publishVaultEvent } from "../query/vaultEvents";
import { EDITOR_FLUSH_EVENT } from "./editing/editorFlush";
import { deferredReply, graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { withFakeEventSource } from "../test/fakeEventSource";
import { preferenceServer } from "../viewPreferences/testServer";
import { NoteTab } from "./NoteTab";
import { viewSegment } from "../test/workspaceView";

const definition: ViewCatalogEntry = {
  id: "delivery.effort-detail",
  name: "Effort detail",
  source: { kind: "custom", entry: "detail.html" },
  mount: { kind: "node", type: "EffortNote", default: true },
  defaults: {},
  variants: {},
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "delivery.effort-detail",
    name: "Effort detail",
    source: { kind: "custom", entry: "detail.html" },
    mount: { kind: "node", type: "EffortNote", default: true },
    variants: {},
  },
};

const customChoiceId = 'view:["delivery.effort-detail","custom"]';

const catalog: ViewCatalog = {
  views: [definition],
  targets: [
    {
      kind: "node",
      name: "EffortNote",
      defaultChoiceId: customChoiceId,
      panel: { kind: "none" },
      choices: [
        { id: "builtin:read", name: "Structure", renderer: "read" },
        { id: "builtin:source", name: "Markdown", renderer: "source" },
        { id: customChoiceId, name: definition.name, renderer: "custom", viewId: definition.id },
      ],
    },
  ],
};

const noop = () => {};

const stage = async () => {};

function tab(path = "notes/a.md", presentation?: string) {
  return { id: `note:${path}`, kind: "note" as const, path, dirty: false, presentation };
}

let fingerprint = "fingerprint-1";

function node(ref: string): PublicNode {
  const [path, fragment] = ref.split("#", 2);

  return {
    ref: {
      ref,
      notePath: path,
      path,
      kind: fragment ? "EMBEDDED" : "NOTE",
      fragment,
      nodeId: fragment ? `embedded:${fragment}` : `note:${path}`,
      structural: fragment ? fingerprint : undefined,
    },
    nodeId: fragment ? `embedded:${fragment}` : `note:${path}`,
    nodeKind: fragment ? "EMBEDDED" : "NOTE",
    path,
    title: fragment || "Effort",
    resolvedType: "EffortNote",
    content: "Effort narrative",
    locator: {
      sourceLocator: ref,
      status: "linkable",
      wikilink: `[[${ref}]]`,
      exists: true,
      requiresFix: false,
      linkTarget: {
        wikilink: `[[${ref}]]`,
        exists: true,
        requiresFix: false,
      },
    },
  };
}

function identityData(ref: string, notePath: string): PublicNodeIdentityData {
  const item = node(ref);

  return {
    node: {
      ref: item.ref,
      nodeId: item.nodeId,
      nodeKind: item.nodeKind,
      path: item.path || notePath,
      title: item.title,
      resolvedType: item.resolvedType,
      locator: item.locator,
      workspace: {
        capabilities: {
          readOnlyReason: null,
          canEdit: true,
          canEditFields: true,
          canEditCollections: false,
          canNavigateChildren: true,
          canSubscribe: true,
        },
      },
    },
    note: {
      ref: { ref: notePath, notePath, path: notePath, kind: "NOTE" },
      title: "Effort",
      resolvedType: "EffortNote",
      format: "markdown",
      sourceCapabilities: ["root_metadata_mutation", "structural_content_mutation"],
    },
  };
}

function props() {
  return {
    active: true,
    anchor: null,
    editSession: null,
    editing: false,
    onOpen: noop,
    onTitle: noop,
    registerContext: noop,
    onStageOps: stage,
    views: catalog,
    vaultKey: "vault-a",
  };
}

function select(name: string) {
  fireEvent.click(viewSegment(name));
}

function frameContext() {
  const frame = screen.getByTitle<HTMLIFrameElement>(definition.name);

  return JSON.parse(new URL(frame.src).searchParams.get("context") || "null");
}

describe("focused node presentations", () => {
  const http = withFakeFetch();
  const EventSourceFake = withFakeEventSource();

  // WHY: the Markdown presentation lazy-loads the source editor. Its first
  // import transforms @atomic-editor/editor, which on a loaded worker outlasts
  // a findBy timeout. Loading it here keeps module transform time out of the
  // presentation assertions.
  beforeAll(async () => {
    await import("./markdownEditor/AtomicMarkdownEditor");
  });
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    fingerprint = "fingerprint-1";
    http.onGraphQL("PublicNodeIdentity", (request) => {
      const vars = graphQLRequestBody(request).variables;
      const ref = isString(vars?.ref) ? vars.ref : "notes/a.md";
      const notePath = isString(vars?.notePath) ? vars.notePath : "notes/a.md";

      return jsonReply({ data: identityData(ref, notePath) });
    });
    http.onGraphQL("PublicNodeDetail", (request) => {
      const value = graphQLRequestBody(request).variables?.ref;

      return jsonReply({ data: { node: node(isString(value) ? value : "notes/a.md") } });
    });
  });

  const graphQLOps = () =>
    http.requests("POST", "/api/v1/graphql").map((request) => {
      const body = graphQLRequestBody(request);

      return {
        op: body.operationName,
        ref: isString(body.variables?.ref) ? body.variables.ref : "",
      };
    });

  it("opens the catalog default and switches among custom, structured, and source", async () => {
    render(<NoteTab {...props()} tab={tab()} />);
    await screen.findByTitle(definition.name);
    expect(viewSegment(definition.name)).toHaveAttribute("aria-pressed", "true");
    expect(frameContext()).toMatchObject({
      kind: "node",
      type: "EffortNote",
      ref: { notePath: "notes/a.md", kind: "NOTE" },
    });
    select("Structure");
    expect(await screen.findByText("Effort narrative")).toBeVisible();
    expect(screen.queryByTitle(definition.name)).toBeNull();
    select("Markdown");
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
    select(definition.name);
    await screen.findByTitle(definition.name);
    expect(screen.queryByRole("textbox", { name: "Note source" })).toBeNull();
  });

  it("uses an explicit presentation ahead of the configured default", async () => {
    render(<NoteTab {...props()} tab={tab("notes/a.md", "builtin:source")} />);
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
    expect(screen.queryByTitle(definition.name)).toBeNull();
  });

  it("uses canonical embedded identity and isolates preferences by node and vault", async () => {
    const onTitle = vi.fn();
    const first = render(<NoteTab {...props()} tab={tab()} anchor="^effort-1" onTitle={onTitle} />);
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));
    expect(onTitle.mock.calls.map(([, title]) => title)).toEqual(["Effort"]);
    expect(frameContext().ref).toMatchObject({
      kind: "EMBEDDED",
      nodeId: "embedded:^effort-1",
      structuralFingerprint: "fingerprint-1",
    });
    select("Markdown");
    await screen.findByRole("textbox", { name: "Note source" });
    first.unmount();

    const otherNode = render(<NoteTab {...props()} tab={tab()} anchor="^effort-2" />);
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-2"));
    otherNode.unmount();

    const again = render(<NoteTab {...props()} tab={tab()} anchor="^effort-1" />);
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
    again.unmount();

    // Each vault has its own preference server.
    preferenceServer(http);
    render(<NoteTab {...props()} vaultKey="vault-b" tab={tab()} anchor="^effort-1" />);
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));
  });

  it("keeps a node's remembered presentation when its structural fingerprint changes", async () => {
    const first = render(<NoteTab {...props()} tab={tab()} anchor="^effort-1" />);
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));
    select("Markdown");
    await screen.findByRole("textbox", { name: "Note source" });
    first.unmount();

    fingerprint = "fingerprint-2";
    render(<NoteTab {...props()} tab={tab()} anchor="^effort-1" />);
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
  });

  it("opens a canonical embedded reference even without a fragment", async () => {
    const onTitle = vi.fn();
    render(
      <NoteTab
        {...props()}
        onTitle={onTitle}
        tab={{
          ...tab(),
          nodeKind: "EMBEDDED",
          nodeId: "effort-1",
          nodeRef: { notePath: "notes/a.md", kind: "EMBEDDED", nodeId: "effort-1" },
        }}
      />,
    );
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("node:effort-1"));
    await waitFor(() =>
      expect(onTitle).toHaveBeenCalledExactlyOnceWith("note:notes/a.md", "node:effort-1"),
    );
    expect(graphQLOps()).toEqual([{ op: "PublicNodeIdentity", ref: "notes/a.md#node:effort-1" }]);
  });

  it("keeps source-only validation navigation visible despite a custom default", async () => {
    render(<NoteTab {...props()} tab={tab()} anchor="issue:unit=line&start=1" />);
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
    expect(screen.queryByTitle(definition.name)).toBeNull();
    select(definition.name);
    await screen.findByTitle(definition.name);
  });

  it("preserves an explicitly linked custom view ahead of a legacy preference", async () => {
    window.sessionStorage.setItem("rhizome:notes:view-mode:v1:notes/a.md", "source");
    const onPresentation = vi.fn();
    render(
      <NoteTab
        {...props()}
        tab={tab("notes/a.md", definition.id)}
        onPresentation={onPresentation}
      />,
    );
    await screen.findByTitle(definition.name);
    expect(viewSegment(definition.name)).toHaveAttribute("aria-pressed", "true");
    expect(onPresentation).not.toHaveBeenCalled();
  });

  it("migrates the former root source preference once", async () => {
    window.sessionStorage.setItem("rhizome:notes:view-mode:v1:notes/a.md", "source");
    render(<NoteTab {...props()} tab={tab()} />);
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
    expect(window.sessionStorage.getItem("rhizome:notes:view-mode:v1:notes/a.md")).toBeNull();
  });

  it("drops a former read preference so the configured default still wins", async () => {
    window.sessionStorage.setItem("rhizome:notes:view-mode:v1:notes/a.md", "read");
    const onPresentation = vi.fn();
    render(<NoteTab {...props()} tab={tab()} onPresentation={onPresentation} />);
    await screen.findByTitle(definition.name);
    await waitFor(() =>
      expect(window.sessionStorage.getItem("rhizome:notes:view-mode:v1:notes/a.md")).toBeNull(),
    );
    expect(viewSegment(definition.name)).toHaveAttribute("aria-pressed", "true");
    expect(onPresentation).not.toHaveBeenCalled();
  });

  it("retains the former root preference until the vault identity arrives", async () => {
    const legacyKey = "rhizome:notes:view-mode:v1:notes/a.md";

    window.sessionStorage.setItem(legacyKey, "source");
    const { rerender } = render(<NoteTab {...props()} vaultKey={null} tab={tab()} />);

    await screen.findByTitle(definition.name);
    expect(window.sessionStorage.getItem(legacyKey)).toBe("source");
    expect(window.localStorage.length).toBe(0);
    rerender(<NoteTab {...props()} tab={tab()} />);
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
    expect(window.sessionStorage.getItem(legacyKey)).toBeNull();
  });

  it("keeps the current presentation when editor staging fails", async () => {
    render(<NoteTab {...props()} tab={tab()} />);
    await screen.findByTitle(definition.name);
    select("Markdown");
    await screen.findByRole("textbox", { name: "Note source" });

    const flush = (event: Event) => {
      // SAFETY: flushEditors dispatches this event with its typed waitUntil detail.
      (event as CustomEvent<{ waitUntil: (pending: Promise<void>) => void }>).detail.waitUntil(
        Promise.reject(new Error("Edit conflict")),
      );
    };

    window.addEventListener(EDITOR_FLUSH_EVENT, flush);

    try {
      select(definition.name);
      expect(await screen.findByRole("alert")).toHaveTextContent("Edit conflict");
      expect(screen.getByRole("textbox", { name: "Note source" })).toBeVisible();
      expect(screen.queryByTitle(definition.name)).toBeNull();
    } finally {
      window.removeEventListener(EDITOR_FLUSH_EVENT, flush);
    }
  });

  it("flushes pending editor operations before changing presentation", async () => {
    const pending = deferredReply<null>();

    const flush = vi.fn((event: Event) => {
      // SAFETY: flushEditors dispatches this event with its typed waitUntil detail.
      (event as CustomEvent<{ waitUntil: (pending: Promise<void>) => void }>).detail.waitUntil(
        pending.promise.then(() => undefined),
      );
    });

    render(<NoteTab {...props()} tab={tab()} />);
    await screen.findByTitle(definition.name);
    select("Markdown");
    await screen.findByRole("textbox", { name: "Note source" });
    window.addEventListener(EDITOR_FLUSH_EVENT, flush);

    try {
      select(definition.name);
      expect(flush).toHaveBeenCalledOnce();
      expect(screen.getByRole("textbox", { name: "Note source" })).toBeVisible();
      await act(async () => pending.resolve(null));
      await screen.findByTitle(definition.name);
      expect(screen.queryByRole("textbox", { name: "Note source" })).toBeNull();
    } finally {
      window.removeEventListener(EDITOR_FLUSH_EVENT, flush);
    }
  });

  it("opens an embedded YAML custom record with lightweight identity, Copy link, breadcrumb, and read-only reason", async () => {
    const recordRef = "model/coverage.yaml#record:item-1";
    const onOpen = vi.fn();
    const onTitle = vi.fn();
    const writeText = vi.fn().mockResolvedValue(undefined);

    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });

    const yamlCatalog: ViewCatalog = {
      views: [
        {
          ...definition,
          id: "kb.record-item",
          name: "Model record",
          mount: { kind: "node", type: "KbItem", default: true },
        },
      ],
      targets: [
        {
          kind: "node",
          name: "KbItem",
          defaultChoiceId: 'view:["kb.record-item","custom"]',
          panel: { kind: "none" },
          choices: [
            { id: "builtin:read", name: "Structure", renderer: "read" },
            { id: "builtin:source", name: "Markdown", renderer: "source" },
            {
              id: 'view:["kb.record-item","custom"]',
              name: "Model record",
              renderer: "custom",
              viewId: "kb.record-item",
            },
          ],
        },
      ],
    };

    http.onGraphQL("PublicNodeIdentity", () =>
      jsonReply({
        data: {
          node: {
            ref: {
              ref: recordRef,
              kind: "EMBEDDED",
              notePath: "model/coverage.yaml",
              path: "model/coverage.yaml",
              fragment: "record:item-1",
              nodeId: "record-item-1",
              typeName: "KbItem",
            },
            nodeId: "record-item-1",
            nodeKind: "EMBEDDED",
            path: "model/coverage.yaml",
            title: "Service Component 001",
            resolvedType: "KbItem",
            locator: {
              sourceLocator: recordRef,
              status: "linkable",
              markdown: "[Service Component 001](model/coverage.yaml#record:item-1)",
              exists: true,
              requiresFix: false,
              linkTarget: {
                markdown: "[Service Component 001](model/coverage.yaml#record:item-1)",
                exists: true,
                requiresFix: false,
              },
            },
            workspace: {
              capabilities: {
                readOnlyReason: null,
                canEdit: false,
                canEditFields: false,
                canEditCollections: false,
                canNavigateChildren: false,
                canSubscribe: true,
              },
            },
          },
          note: {
            ref: {
              ref: "model/coverage.yaml",
              kind: "NOTE",
              notePath: "model/coverage.yaml",
              path: "model/coverage.yaml",
            },
            title: "coverage",
            resolvedType: "KbModel",
            format: "yaml",
            sourceCapabilities: ["source_reading", "structural_reading"],
          },
        },
      }),
    );

    render(
      <NoteTab
        {...props()}
        views={yamlCatalog}
        onOpen={onOpen}
        onTitle={onTitle}
        anchor="record:item-1"
        tab={tab("model/coverage.yaml")}
      />,
    );

    await screen.findByTitle("Model record");
    expect(graphQLOps()).toEqual([{ op: "PublicNodeIdentity", ref: recordRef }]);
    // S1: resolved lightweight embedded record must not stay in refreshing/loading state.
    expect(screen.queryByText("Refreshing note…")).toBeNull();
    expect(screen.getByText(RECORD_READ_ONLY)).toBeVisible();
    expect(onTitle).toHaveBeenCalledWith("note:model/coverage.yaml", "Service Component 001");
    expect(viewSegment("Preview")).toBeVisible();
    expect(viewSegment("Source")).toBeVisible();

    const crumbs = screen.getByRole("navigation", { name: "Node path" });
    // The page and the tab carry the record's own title; this line is the way out.
    expect(crumbs).toHaveTextContent(/^in\s*Coverage$/);
    fireEvent.click(within(crumbs).getByRole("button", { name: "Coverage" }));
    expect(onOpen).toHaveBeenCalledWith("model/coverage.yaml", "activate");

    // A page that links to its record's note itself takes the line's place, until it goes.
    const setHeader = (header: ViewHeaderChrome | null) =>
      act(() => {
        window.dispatchEvent(
          new MessageEvent("message", {
            source: screen.getByTitle<HTMLIFrameElement>("Model record").contentWindow,
            origin: window.location.origin,
            data: { type: SET_HEADER_MESSAGE, header },
          }),
        );
      });

    setHeader({ subtitle: "Item" });
    expect(crumbs).toBeVisible();
    setHeader({ parent: true });
    expect(screen.queryByRole("navigation", { name: "Node path" })).toBeNull();
    setHeader(null);
    expect(screen.getByRole("navigation", { name: "Node path" })).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "Copy link" }));
    expect(await screen.findByText("Copied link.")).toBeVisible();
    expect(writeText).toHaveBeenCalledWith(
      "[Service Component 001](model/coverage.yaml#record:item-1)",
    );
  });

  it("hydrates full PublicNodeDetail on demand when info pane opens or editing starts without refetching on close", async () => {
    const rendered = render(<NoteTab {...props()} tab={tab()} infoPaneOpen={false} />);

    await screen.findByTitle(definition.name);
    expect(graphQLOps()).toEqual([{ op: "PublicNodeIdentity", ref: "notes/a.md" }]);

    rendered.rerender(<NoteTab {...props()} tab={tab()} infoPaneOpen />);
    await waitFor(() =>
      expect(graphQLOps()).toEqual([
        { op: "PublicNodeIdentity", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md" },
      ]),
    );

    // Closing the right pane keeps the hydrated workspace without refetching identity.
    rendered.rerender(<NoteTab {...props()} tab={tab()} infoPaneOpen={false} />);
    await screen.findByTitle(definition.name);
    expect(graphQLOps()).toEqual([
      { op: "PublicNodeIdentity", ref: "notes/a.md" },
      { op: "PublicNodeDetail", ref: "notes/a.md" },
    ]);
  });

  it("hydrates full PublicNodeDetail when editing begins on a custom view", async () => {
    const rendered = render(<NoteTab {...props()} tab={tab()} editing={false} />);

    await screen.findByTitle(definition.name);
    expect(graphQLOps()).toEqual([{ op: "PublicNodeIdentity", ref: "notes/a.md" }]);

    rendered.rerender(<NoteTab {...props()} tab={tab()} editing />);
    await waitFor(() =>
      expect(graphQLOps()).toEqual([
        { op: "PublicNodeIdentity", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md" },
      ]),
    );
  });

  it("shows read-only ownership permissions and disables Make linkable on custom views", async () => {
    const reason = "Managed by external tool.";

    http.onGraphQL("PublicNodeIdentity", () =>
      jsonReply({
        data: {
          ...identityData("notes/a.md#^effort-1", "notes/a.md"),
          node: {
            ...identityData("notes/a.md#^effort-1", "notes/a.md").node!,
            locator: {
              sourceLocator: "notes/a.md#^effort-1",
              status: "requires_fix",
              exists: true,
              requiresFix: true,
            },
            workspace: {
              capabilities: {
                readOnlyReason: reason,
                canEdit: false,
                canEditFields: false,
                canEditCollections: false,
                canNavigateChildren: false,
                canSubscribe: true,
              },
            },
          },
        },
      }),
    );

    render(<NoteTab {...props()} tab={tab()} anchor="^effort-1" />);
    await screen.findByTitle(definition.name);
    expect(screen.getByText(reason)).toBeVisible();
    expect(screen.getByRole("button", { name: "Make linkable" })).toBeDisabled();
    expect(graphQLOps()).toEqual([{ op: "PublicNodeIdentity", ref: "notes/a.md#^effort-1" }]);
  });

  it("loads sourceRevision before enabling Make linkable for a list item on a custom view", async () => {
    const onStageOps = vi.fn(async () => {});
    const itemRef = "notes/a.md#item-42";
    const detail = deferredReply();

    const itemLocator = {
      sourceLocator: itemRef,
      status: "requires_fix" as const,
      exists: true,
      requiresFix: true,
      fixActions: [
        {
          ref: {
            ref: "notes/a.md#struct:fingerprint-1",
            notePath: "notes/a.md",
            path: "notes/a.md",
            kind: "EMBEDDED" as const,
            fragment: "item-42",
            nodeId: itemRef,
            structural: "fingerprint-1",
          },
          blockId: "call",
        },
      ],
    };

    http.onGraphQL("PublicNodeIdentity", () => {
      const base = identityData(itemRef, "notes/a.md");

      return jsonReply({
        data: {
          ...base,
          node: {
            ...base.node!,
            ref: { ...base.node!.ref, nodeId: itemRef },
            nodeId: itemRef,
            locator: itemLocator,
          },
        },
      });
    });

    http.onGraphQL("PublicNodeDetail", (request) => {
      const requested = graphQLRequestBody(request).variables?.ref;

      if (requested === "notes/a.md") {
        return jsonReply({ data: { node: node("notes/a.md") } });
      }

      return detail.promise;
    });

    render(<NoteTab {...props()} tab={tab()} anchor="item-42" onStageOps={onStageOps} />);
    await screen.findByTitle(definition.name);

    const button = screen.getByRole("button", { name: "Make linkable" });
    expect(button).toBeDisabled();

    const baseNode = node(itemRef);

    await waitFor(() =>
      expect(graphQLOps()).toEqual([
        { op: "PublicNodeIdentity", ref: itemRef },
        { op: "PublicNodeDetail", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md#struct:fingerprint-1" },
      ]),
    );

    await act(async () =>
      detail.resolve({
        data: {
          node: {
            ...baseNode,
            ref: { ...baseNode.ref, nodeId: itemRef },
            nodeId: itemRef,
            locator: itemLocator,
            workspace: {
              bodies: [],
              fields: [],
              collections: [],
              relationGroups: [],
              sourceRevision: {
                contentFingerprint: "hash-item-42",
                content: "- [ ] Call #action-item\n",
              },
              capabilities: {
                canEdit: true,
                canEditFields: true,
                canEditCollections: false,
                canNavigateChildren: true,
                canSubscribe: true,
              },
            },
          },
        },
      }),
    );

    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(button);

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([
        {
          kind: "ensureBlockID",
          path: "notes/a.md#struct:fingerprint-1",
          nodeId: itemRef,
          structuralFingerprint: undefined,
          blockId: "call",
          expected: {
            sourceHash: "hash-item-42",
            sourceContent: "- [ ] Call #action-item\n",
          },
        },
      ]),
    );
  });

  it("handles node.deleted, node.updated relocation, and vault node.changed events on lightweight identity", async () => {
    const onFocusedTarget = vi.fn();

    const rendered = render(
      <NoteTab
        {...props()}
        tab={tab()}
        anchor="^effort-1"
        infoPaneOpen={false}
        onFocusedTarget={onFocusedTarget}
      />,
    );

    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));
    expect(graphQLOps()).toEqual([{ op: "PublicNodeIdentity", ref: "notes/a.md#^effort-1" }]);

    // Vault-level file change refreshes lightweight identity without falling back to PublicNodeDetail.
    act(() => {
      publishVaultEvent({
        event: "node.changed",
        data: JSON.stringify({ data: { paths: ["notes/a.md"] } }),
      });
    });
    await waitFor(() => expect(graphQLOps()).toHaveLength(2));
    expect(graphQLOps()[1]).toEqual({ op: "PublicNodeIdentity", ref: "notes/a.md#^effort-1" });

    // Node event relocation updates both the focused target and later full hydration.
    const nodeStream = EventSourceFake.instances.find((stream) =>
      stream.url.includes("/api/v1/nodes/events"),
    );

    expect(nodeStream).toBeDefined();
    act(() => {
      nodeStream!.emitJSON({
        id: "reloc-1",
        kind: "node.updated",
        ref: {
          notePath: "notes/a.md",
          kind: "EMBEDDED",
          fragment: "^effort-1",
          nodeId: "embedded:^effort-1",
          structuralFingerprint: "fingerprint-1",
        },
        canonicalRef: {
          notePath: "notes/a.md",
          kind: "EMBEDDED",
          fragment: "^effort-moved",
          nodeId: "embedded:^effort-moved",
          structuralFingerprint: "fingerprint-2",
        },
      });
    });

    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-moved"));
    expect(graphQLOps()[2]).toEqual({ op: "PublicNodeIdentity", ref: "notes/a.md#^effort-moved" });
    expect(onFocusedTarget).toHaveBeenCalledWith(
      "note:notes/a.md",
      "notes/a.md#^effort-moved",
      "notes/a.md#^effort-1",
    );

    const relocatedStream = EventSourceFake.instances
      .filter((stream) => stream.url.includes("/api/v1/nodes/events"))
      .at(-1);

    expect(relocatedStream).toBeDefined();
    act(() => {
      relocatedStream!.emitJSON({
        id: "del-1",
        kind: "node.deleted",
        ref: {
          notePath: "notes/a.md",
          kind: "EMBEDDED",
          fragment: "^effort-moved",
          nodeId: "embedded:^effort-moved",
          structuralFingerprint: "fingerprint-1",
        },
      });
    });

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "notes/a.md was deleted or moved on disk.",
    );

    // S3: opening Info or entering Edit after deletion stays deleted without reading a stale index.
    rendered.rerender(
      <NoteTab
        {...props()}
        tab={tab()}
        anchor="^effort-1"
        infoPaneOpen
        editing
        onFocusedTarget={onFocusedTarget}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("notes/a.md was deleted or moved on disk.");
    expect(graphQLOps().every((entry) => entry.op === "PublicNodeIdentity")).toBe(true);

    // Retry re-reads and, while Info is open, hydrates the relocated record rather than the stale URL.
    rendered.rerender(
      <NoteTab
        {...props()}
        tab={tab()}
        anchor="^effort-1"
        infoPaneOpen={false}
        editing={false}
        onFocusedTarget={onFocusedTarget}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-moved"));
    expect(graphQLOps().every((entry) => entry.op === "PublicNodeIdentity")).toBe(true);

    // S2: opening Info after relocation hydrates the relocated ref and does not
    // push a third pane for the stale ^effort-1 URL after identity clears.
    rendered.rerender(
      <NoteTab
        {...props()}
        tab={tab()}
        anchor="^effort-1"
        infoPaneOpen
        onFocusedTarget={onFocusedTarget}
      />,
    );
    await waitFor(() =>
      expect(graphQLOps().filter((entry) => entry.op === "PublicNodeDetail")).toEqual([
        { op: "PublicNodeDetail", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md#^effort-moved" },
      ]),
    );
    // Flush effects after full hydration clears lightweight identity and assert settled state.
    await act(async () => {
      await Promise.resolve();
    });
    expect(frameContext()?.ref?.fragment).toBe("^effort-moved");
    expect(graphQLOps().filter((entry) => entry.op === "PublicNodeDetail")).toEqual([
      { op: "PublicNodeDetail", ref: "notes/a.md" },
      { op: "PublicNodeDetail", ref: "notes/a.md#^effort-moved" },
    ]);
  });

  it("forwards staged edit sessions on lightweight identity and refreshes when touched", async () => {
    const session: OntologyEditSessionResponse = {
      sessionId: "edit-1",
      revision: 1,
      status: "rebased",
      hasUncommittedChanges: true,
      ops: [],
      touchedPaths: ["notes/a.md"],
      stalePaths: ["notes/a.md"],
      createdAt: "2026-12-20T00:00:00Z",
      updatedAt: "2026-12-20T00:00:00Z",
    };

    const rendered = render(<NoteTab {...props()} tab={tab()} editSession={null} />);
    await screen.findByTitle(definition.name);

    rendered.rerender(<NoteTab {...props()} tab={tab()} editSession={session} />);
    await waitFor(() => expect(graphQLOps()).toHaveLength(2));
    const secondBody = JSON.parse(String(http.requests("POST", "/api/v1/graphql")[1]?.body));
    expect(secondBody.operationName).toBe("PublicNodeIdentity");
    expect(secondBody.editSession?.sessionId).toBe("edit-1");
    expect(screen.getByText("Rebased")).toBeVisible();

    // Post-save workspaces update the tab without an extra identity refetch.
    const savedWorkspace = {
      requestedRef: "notes/a.md",
      node: {
        ref: { notePath: "notes/a.md", kind: "NOTE" as const, nodeId: "note:notes/a.md" },
        notePath: "notes/a.md",
        resolvedType: "EffortNote",
        title: "Saved Effort",
        locator: "notes/a.md",
      },
      content: {
        path: "notes/a.md",
        title: "Saved Effort",
        resolvedType: "EffortNote",
        markdown: "Saved body",
      },
      loaded: { rendered: true, assessment: false, relations: false, structure: false },
      capabilities: {
        canEdit: true,
        canEditFields: true,
        canEditCollections: false,
        canNavigateChildren: true,
        canSubscribe: true,
      },
      status: {
        dirty: false,
        validation: { issueCount: 0 },
        freshness: {},
        session: {},
        hasWarnings: false,
      },
      version: "saved-v2",
    };

    const onTitle = vi.fn();

    rendered.rerender(
      <NoteTab
        {...props()}
        tab={tab()}
        editSession={null}
        savedWorkspaces={[savedWorkspace]}
        onTitle={onTitle}
      />,
    );
    await waitFor(() => expect(onTitle).toHaveBeenCalledWith("note:notes/a.md", "Saved Effort"));
    expect(graphQLOps()).toHaveLength(2);
  });

  it("keeps an embedded custom record focused while full hydration loads its root pane first", async () => {
    const childDetail = deferredReply<{ data: { node: PublicNode } }>();

    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = graphQLRequestBody(request).variables?.ref;

      return isString(ref) && ref.includes("#")
        ? childDetail.promise
        : jsonReply({
            data: {
              node: {
                ...node("notes/a.md"),
                resolvedType: "_FallbackNote",
                title: "Root file",
              },
            },
          });
    });

    const rendered = render(
      <NoteTab {...props()} tab={tab()} anchor="^effort-1" infoPaneOpen={false} />,
    );

    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));

    // Opening the info pane triggers root then child PublicNodeDetail; the custom
    // view stays mounted on the child ref instead of flashing the root note.
    rendered.rerender(<NoteTab {...props()} tab={tab()} anchor="^effort-1" infoPaneOpen />);
    await waitFor(() =>
      expect(graphQLOps()).toEqual([
        { op: "PublicNodeIdentity", ref: "notes/a.md#^effort-1" },
        { op: "PublicNodeDetail", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md#^effort-1" },
      ]),
    );
    expect(frameContext()?.ref?.fragment).toBe("^effort-1");

    await act(async () => childDetail.resolve({ data: { node: node("notes/a.md#^effort-1") } }));
    expect(frameContext()?.ref?.fragment).toBe("^effort-1");
  });

  it("surfaces root failure and retries cleanly when switching an embedded custom record to Markdown", async () => {
    let rootAttempts = 0;

    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = graphQLRequestBody(request).variables?.ref;

      if (isString(ref) && !ref.includes("#")) {
        rootAttempts += 1;

        if (rootAttempts === 1) return jsonReply({ error: "Root unavailable" }, 500);
      }

      return jsonReply({ data: { node: node(isString(ref) ? ref : "notes/a.md") } });
    });

    render(<NoteTab {...props()} tab={tab()} anchor="^effort-1" />);
    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));
    select("Markdown");

    expect(await screen.findByRole("alert")).toHaveTextContent("Root unavailable");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("textbox", { name: "Note source" })).toBeVisible();
  });

  it("offers Retry in the custom-view error banner when Info hydration fails on the root read", async () => {
    let rootAttempts = 0;

    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = graphQLRequestBody(request).variables?.ref;

      if (isString(ref) && !ref.includes("#")) {
        rootAttempts += 1;

        if (rootAttempts === 1) return jsonReply({ error: "Root unavailable" }, 500);
      }

      return jsonReply({ data: { node: node(isString(ref) ? ref : "notes/a.md") } });
    });

    const rendered = render(
      <NoteTab {...props()} tab={tab()} anchor="^effort-1" infoPaneOpen={false} />,
    );

    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));
    rendered.rerender(<NoteTab {...props()} tab={tab()} anchor="^effort-1" infoPaneOpen />);

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByTitle("Root unavailable")).toBeVisible();
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));

    await waitFor(() =>
      expect(graphQLOps().filter((entry) => entry.op === "PublicNodeDetail")).toEqual([
        { op: "PublicNodeDetail", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md" },
        { op: "PublicNodeDetail", ref: "notes/a.md#^effort-1" },
      ]),
    );
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });

  it("prioritizes deleted identity and discards pending root hydration when deletion arrives mid-hydration", async () => {
    const rootDetail = deferredReply<{ data: { node: PublicNode } }>();

    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = graphQLRequestBody(request).variables?.ref;

      return isString(ref) && !ref.includes("#")
        ? rootDetail.promise
        : jsonReply({ data: { node: node(isString(ref) ? ref : "notes/a.md") } });
    });

    const rendered = render(
      <NoteTab {...props()} tab={tab()} anchor="^effort-1" infoPaneOpen={false} />,
    );

    await waitFor(() => expect(frameContext()?.ref?.fragment).toBe("^effort-1"));

    // Start Info hydration; root PublicNodeDetail is in flight.
    rendered.rerender(<NoteTab {...props()} tab={tab()} anchor="^effort-1" infoPaneOpen />);
    await waitFor(() =>
      expect(graphQLOps()).toEqual([
        { op: "PublicNodeIdentity", ref: "notes/a.md#^effort-1" },
        { op: "PublicNodeDetail", ref: "notes/a.md" },
      ]),
    );

    // Deletion arrives before root hydration finishes.
    const nodeStream = EventSourceFake.instances
      .filter((stream) => stream.url.includes("/api/v1/nodes/events"))
      .at(-1);

    expect(nodeStream).toBeDefined();
    act(() => {
      nodeStream!.emitJSON({
        id: "del-mid-1",
        kind: "node.deleted",
        ref: {
          notePath: "notes/a.md",
          kind: "EMBEDDED",
          fragment: "^effort-1",
          nodeId: "embedded:^effort-1",
          structuralFingerprint: "fingerprint-1",
        },
      });
    });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("notes/a.md was deleted or moved on disk.");
    expect(within(alert).getByRole("button", { name: "Retry" })).toBeVisible();

    // Even if the in-flight root promise resolves late, the deleted record stays shown.
    await act(async () => rootDetail.resolve({ data: { node: node("notes/a.md") } }));
    expect(screen.getByRole("alert")).toHaveTextContent("notes/a.md was deleted or moved on disk.");
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible();
  });

  it("skips PublicNodeDetail when a remembered custom presentation overrides a native default", async () => {
    const server = preferenceServer(http);

    const nativeDefaultCatalog: ViewCatalog = {
      views: [definition],
      targets: [
        {
          kind: "node",
          name: "EffortNote",
          defaultChoiceId: "builtin:read",
          panel: { kind: "none" },
          choices: [
            { id: "builtin:read", name: "Structure", renderer: "read" },
            { id: "builtin:source", name: "Markdown", renderer: "source" },
            {
              id: customChoiceId,
              name: definition.name,
              renderer: "custom",
              viewId: definition.id,
            },
          ],
        },
      ],
    };

    const first = render(<NoteTab {...props()} views={nativeDefaultCatalog} tab={tab()} />);
    expect(await screen.findByText("Effort narrative")).toBeVisible();
    select(definition.name);
    await waitFor(() => expect(server.writes).toHaveLength(1));
    await waitFor(() =>
      expect(document.querySelector(`iframe[title="${definition.name}"]`)).not.toBeNull(),
    );
    first.unmount();

    const beforeReopen = http.requests("POST", "/api/v1/graphql").length;
    render(<NoteTab {...props()} views={nativeDefaultCatalog} tab={tab()} />);
    await waitFor(() =>
      expect(document.querySelector(`iframe[title="${definition.name}"]`)).not.toBeNull(),
    );

    const reopenOps = http
      .requests("POST", "/api/v1/graphql")
      .slice(beforeReopen)
      .map((req) => graphQLRequestBody(req).operationName);

    expect(reopenOps).toEqual(["PublicNodeIdentity"]);
  });

  it("falls back to full PublicNodeDetail for non-custom notes, missing child sections, and schema-less vaults", async () => {
    // 1. Non-custom type in a vault with custom views falls back cleanly.
    http.onGraphQL("PublicNodeIdentity", () =>
      jsonReply({
        data: {
          node: {
            ...identityData("notes/plain.md", "notes/plain.md").node!,
            resolvedType: "_FallbackNote",
          },
          note: {
            ...identityData("notes/plain.md", "notes/plain.md").note!,
            resolvedType: "_FallbackNote",
          },
        },
      }),
    );
    http.onGraphQL("PublicNodeDetail", () =>
      jsonReply({
        data: { node: { ...node("notes/plain.md"), resolvedType: "_FallbackNote" } },
      }),
    );

    const nonCustom = render(<NoteTab {...props()} tab={tab("notes/plain.md")} />);
    expect(await screen.findByText("Effort narrative")).toBeVisible();
    expect(graphQLOps()).toEqual([
      { op: "PublicNodeIdentity", ref: "notes/plain.md" },
      { op: "PublicNodeDetail", ref: "notes/plain.md" },
    ]);
    nonCustom.unmount();

    // 2. Schema-less vault (schemaPresent=false) skips PublicNodeIdentity completely.
    const beforePlain = http.requests("POST", "/api/v1/graphql").length;

    const plain = render(
      <NoteTab {...props()} schemaPresent={false} tab={tab("notes/plain.md")} />,
    );

    expect(await screen.findByText("Effort narrative")).toBeVisible();

    const afterPlain = http
      .requests("POST", "/api/v1/graphql")
      .slice(beforePlain)
      .map((req) => graphQLRequestBody(req).operationName);

    expect(afterPlain).toEqual(["PublicNodeDetail"]);
    plain.unmount();

    // 3. Missing child section falls back so the cached root breadcrumb stays usable.
    http.onGraphQL("PublicNodeIdentity", () =>
      jsonReply({
        data: {
          node: null,
          note: identityData("notes/a.md", "notes/a.md").note,
        },
      }),
    );
    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = graphQLRequestBody(request).variables?.ref;

      return isString(ref) && ref.includes("#")
        ? jsonReply({ error: "Section not found" }, 404)
        : jsonReply({ data: { node: node("notes/a.md") } });
    });

    render(<NoteTab {...props()} tab={tab("notes/a.md")} anchor="missing-section" />);
    await screen.findByRole("alert");
    expect(screen.getByRole("button", { name: "Open the note" })).toBeVisible();
  });

  it("preserves parent navigation when a stale YAML record reports identity errors alongside a valid note", async () => {
    http.onGraphQL("PublicNodeIdentity", () =>
      jsonReply({
        data: {
          node: null,
          note: {
            ref: "model/coverage.yaml",
            title: "Coverage",
            resolvedType: "CoverageFile",
            format: "yaml",
            sourceCapabilities: ["source_reading", "structural_reading"],
          },
        },
        errors: [{ message: "record_locator_stale: record locator is stale" }],
      }),
    );
    http.onGraphQL("PublicNodeDetail", (request) => {
      const ref = graphQLRequestBody(request).variables?.ref;

      return isString(ref) && ref.includes("#")
        ? jsonReply({
            data: { node: null },
            errors: [{ message: "record_locator_stale: record locator is stale" }],
          })
        : jsonReply({
            data: {
              node: {
                ...node("model/coverage.yaml"),
                title: "Coverage",
                resolvedType: "CoverageFile",
              },
            },
          });
    });

    render(<NoteTab {...props()} tab={tab("model/coverage.yaml")} anchor="record:v1:stale" />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "record_locator_stale: record locator is stale",
    );
    expect(screen.getByRole("button", { name: "Open the note" })).toBeVisible();
  });
});
