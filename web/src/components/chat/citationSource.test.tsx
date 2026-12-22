import { QueryClient } from "@tanstack/react-query";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeAll, beforeEach, describe, expect, it } from "vitest";

import { deferredReply, withFakeFetch } from "../../test/fakeFetch";
import { renderWithQueryClient as render } from "../../test/renderWithQueryClient";
import type { NativeSourceContent } from "../../api/nativeSource";
import { workspaceWithEmbeddedRelation } from "../body/noteInfoFixtures.test-support";
import { NativeRecordValue } from "../NativeRecordValue";
import { elementLabel } from "../citations/citeTargets";
import { configuredTableRowKey } from "../ConfiguredTableCell";
import { baseView, firstRow, inLeaf, secondRow } from "../ConfiguredView.testFixtures";
import { summaryRow, typeExecution, typeView } from "../ConfiguredView.typeFixtures";
import { notifyLocationChange, useLocationSnapshot } from "../locationStore";
import type { ChatCitation } from "./citation";
import { CitationSourceStatus } from "./CitationParts";
import { matchQuote } from "./citationMatches";
import { openCitationSource, settleTiming } from "./citationSource";
import { UserMessage } from "./UserMessage";

describe("matchQuote", () => {
  it("finds a quote whose line breaks differ from the page", () => {
    const text = "Decisions\n\nWe confirmed   Friday\nfor the pilot review.";

    expect(matchQuote(text, "We confirmed Friday for the pilot review.")).toEqual({
      found: "one",
      start: text.indexOf("We"),
      end: text.length,
    });
  });

  it("tells repeats apart by the text captured around them", () => {
    const text = "East: review date Friday. West: review date Monday.";
    const match = matchQuote(text, "review date", "West: ", " Monday");

    expect(match).toEqual({ found: "one", start: 32, end: 43 });
    expect(matchQuote(text, "review date")).toEqual({ found: "many", count: 2 });
    expect(matchQuote(text, "review date", "North: ")).toEqual({ found: "many", count: 2 });
    expect(matchQuote(text, "review owner")).toEqual({ found: "none" });
  });
});

const captured = "2026-12-02T12:00:00Z";

const chatQuote = (sessionId: string, messageId: string): ChatCitation => ({
  id: "cit-1",
  number: 1,
  kind: "quote",
  label: "Friday is confirmed",
  text: "Friday is confirmed",
  source: { kind: "chat", title: "Pilot questions", sessionId, messageId, role: "assistant" },
  capturedAt: captured,
});

/** A page at `path`, shown only while the app is there, as a routed screen would be. */
function Routed({ path, children }: { path: string; children: ReactNode }) {
  const { pathname, search } = useLocationSnapshot();

  return `${pathname}${search}` === path ? children : null;
}

function Page({ citations, children }: { citations: ChatCitation[]; children?: ReactNode }) {
  return (
    <>
      <div className="app-shell__main">{children}</div>
      <aside data-right-pane>
        <UserMessage
          message={{
            id: 1,
            sessionId: "agt-1",
            role: "user",
            content: "",
            createdAt: captured,
            citations,
          }}
        />
      </aside>
      <CitationSourceStatus />
    </>
  );
}

function openSource(name: string) {
  fireEvent.click(screen.getByRole("button", { name }));
  fireEvent.click(
    within(screen.getByRole("region", { name })).getByRole("button", { name: "Open source" }),
  );
}

describe("Open source", () => {
  const http = withFakeFetch();

  // Nothing renders between React commits here, so a short quiet period settles.
  beforeAll(() => Object.assign(settleTiming, { quietMs: 20, pollMs: 10 }));

  beforeEach(() => window.history.replaceState({}, "", "/notes/pilot"));

  it("focuses a quoted message already on screen without leaving the page", async () => {
    render(
      <Page citations={[chatQuote("agt-1", "7")]}>
        <div data-cite-session-id="agt-1" data-cite-message-id="6">
          <p>Friday is confirmed for East.</p>
        </div>
        <div data-cite-session-id="agt-1" data-cite-message-id="7">
          <p>Friday is confirmed.</p>
        </div>
      </Page>,
    );

    openSource("Citation 1: Friday is confirmed");

    await waitFor(() => expect(screen.getByText("Friday is confirmed.")).toHaveFocus());
    expect(window.location.pathname).toBe("/notes/pilot");
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  });

  it.each([false, true])(
    "respects navigation during a history request (Back: %s)",
    async (back) => {
      const history = deferredReply<{ session: { id: string }; messages: { id: number }[] }>();
      http.on("GET", "/api/agent/sessions/agt-away", () => history.promise);
      const opening = openCitationSource(chatQuote("agt-away", "7"), new QueryClient());
      await waitFor(() => expect(http.count("GET", "/api/agent/sessions/agt-away")).toBe(1));
      window.history.pushState({}, "", "/notes?note=next.md");

      if (back) {
        const returned = new Promise<void>((resolve) =>
          window.addEventListener("popstate", () => resolve(), { once: true }),
        );

        window.history.back();
        await returned;
      }

      history.resolve({ session: { id: "agt-away" }, messages: [{ id: 7 }] });
      await opening;
      expect(location.pathname + location.search).toBe(
        back ? "/notes/pilot" : "/notes?note=next.md",
      );
    },
  );

  it("opens a subagent's message under its root chat", async () => {
    http.json("GET", "/api/agent/sessions/agt-sub", {
      session: {
        id: "agt-sub",
        rootSessionId: "agt-root",
        createdAt: captured,
        updatedAt: captured,
      },
      messages: [
        { id: 9, sessionId: "agt-sub", role: "assistant", content: "x", createdAt: captured },
      ],
      events: [],
    });
    const agent = "/agent?session=agt-root&subagent=agt-sub";

    render(
      <Page citations={[chatQuote("agt-sub", "9")]}>
        <Routed path={agent}>
          <div data-cite-session-id="agt-sub" data-cite-message-id="9">
            Earlier: Friday is confirmed.
          </div>
        </Routed>
      </Page>,
    );

    openSource("Citation 1: Friday is confirmed");

    await waitFor(() => expect(`${location.pathname}${location.search}`).toBe(agent));
    await waitFor(() =>
      expect(screen.getByText("Earlier: Friday is confirmed.")).toHaveAttribute(
        "data-cited-source",
      ),
    );
  });

  it("says when the chat is gone, and keeps what was captured", async () => {
    http.json("GET", "/api/agent/sessions/agt-gone", { error: "not found" }, 404);
    render(<Page citations={[chatQuote("agt-gone", "3")]} />);

    openSource("Citation 1: Friday is confirmed");

    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent(
        "The chat this came from is no longer available. The citation keeps what you captured.",
      ),
    );
    expect(window.location.pathname).toBe("/notes/pilot");
    expect(
      screen.getByRole("region", { name: "Citation 1: Friday is confirmed" }),
    ).toHaveTextContent("Friday is confirmed");
  });

  it("opens a page and says when the quote appears there more than once", async () => {
    const quote: ChatCitation = {
      id: "cit-2",
      number: 2,
      kind: "quote",
      label: "review date",
      text: "review date",
      source: { kind: "note", title: "Pilot phase summary", route: "/notes/summary" },
      capturedAt: captured,
    };

    render(
      <Page citations={[quote]}>
        <Routed path="/notes/summary">
          <p>East review date</p>
          <p>West review date</p>
        </Routed>
      </Page>,
    );

    openSource("Citation 2: review date");

    await waitFor(() => expect(window.location.pathname).toBe("/notes/summary"));
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent(
        "Pilot phase summary shows the quoted text 2 times, so none is marked.",
      ),
    );

    // Leaving that page clears what it said.
    window.history.pushState({}, "", "/notes/pilot");
    fireEvent(window, new PopStateEvent("popstate"));
    await waitFor(() => expect(screen.getByRole("status")).toBeEmptyDOMElement());
  });

  it("cancels reopening when navigation takes the reader to another note with the same passage", async () => {
    const citation: ChatCitation = {
      ...chatQuote("session", "1"),
      source: { kind: "note", title: "First decision", route: "/notes?note=first.md" },
    };

    const second = "/notes?note=second.md";
    render(
      <Page citations={[]}>
        <Routed path={second}>
          <p>{citation.text}</p>
        </Routed>
      </Page>,
    );
    const opening = openCitationSource(citation, new QueryClient());
    window.history.pushState({}, "", second);
    fireEvent(window, new PopStateEvent("popstate"));
    await opening;
    expect(screen.getByText(citation.text)).not.toHaveAttribute("data-cited-source");
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  });

  it("marks a cited record and says when its values have changed", async () => {
    const primary = { kind: "NOTE", notePath: "pilot/review.md" };

    const descriptor = (resolution: string) =>
      JSON.stringify({
        v: 1,
        label: "Review date",
        inspection: { primary, values: { Resolution: resolution } },
      });

    const row: ChatCitation = {
      id: "cit-3",
      number: 3,
      kind: "element",
      label: "Review date",
      text: "Review date | Unconfirmed",
      source: { kind: "view", title: "Open tensions", route: "/notes/pilot" },
      inspection: { primary, values: { Resolution: "Unconfirmed" } },
      capturedAt: captured,
    };

    render(
      <Page citations={[row]}>
        <table>
          <tbody>
            <tr data-rhizome-cite={descriptor("Confirmed")}>
              <td>Review date</td>
              <td>Confirmed</td>
            </tr>
          </tbody>
        </table>
        <aside data-right-pane>
          <article
            data-cite-record-path="pilot/review.md"
            data-cite-reading-panel="pilot/review.md:"
            data-rhizome-cite={descriptor("Confirmed")}
          >
            Review date
          </article>
        </aside>
      </Page>,
    );

    openSource("Citation 3: Review date");

    await waitFor(() => expect(screen.getByRole("row")).toHaveFocus());
    expect(screen.getByRole("status")).toHaveTextContent(
      "“Review date” has changed since you cited it. The citation keeps what you captured.",
    );
  });

  it("does not highlight a different section with the same title and position", async () => {
    const primary = {
      kind: "SECTION",
      notePath: "pilot/review.md",
      fragment: "decisions-11",
      nodeId: "pilot/review.md#decisions-11",
      structuralFingerprint: "original-decision",
    };

    const row: ChatCitation = {
      id: "decision",
      number: 1,
      kind: "element",
      label: "Decisions",
      text: "Confirm Friday",
      source: { kind: "note", title: "Pilot", route: "/notes/pilot" },
      inspection: { primary },
      capturedAt: captured,
    };

    render(
      <Page citations={[row]}>
        <article
          data-rhizome-cite={JSON.stringify({
            v: 1,
            label: row.label,
            inspection: { primary: { ...primary, structuralFingerprint: "other-decision" } },
          })}
        >
          Postpone the pilot
        </article>
      </Page>,
    );

    openSource("Citation 1: Decisions");
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("no longer shows"));
    expect(screen.getByRole("article")).not.toHaveAttribute("data-cited-source");
  });

  it.each([true, false])(
    "never substitutes a sibling for a removed raw property (legacy: %s)",
    async (legacy) => {
      const workspace = workspaceWithEmbeddedRelation();
      const key = "a/b  " + "x".repeat(130);
      const label = elementLabel(key);
      const address = "/rows/0/" + key.replace("/", "~1");
      const value = { kind: "string" as const, scalar: "Friday" };

      const citation: ChatCitation = {
        id: "property",
        number: 1,
        kind: "element",
        label,
        text: "Friday",
        capturedAt: captured,
        source: { kind: "note", title: "Pilot", route: "/notes/pilot" },
        inspection: {
          primary: workspace.node.ref,
          provenance: "native",
          subject: legacy ? "record" : "field",
          field: legacy ? undefined : address,
          values: { address, value },
        },
      };

      const show = (keys: string[]) => {
        const source: NativeSourceContent = {
          representation: "source_value",
          mediaType: "application/json",
          text: "",
          address: "/rows/0",
          value: { kind: "object", entries: keys.map((key) => ({ key, value })) },
        };

        return (
          <Page citations={[citation]}>
            <NativeRecordValue source={source} workspace={workspace} />
          </Page>
        );
      };

      const page = render(show([key, "other"]));
      openSource("Citation 1: " + label);
      await waitFor(() =>
        expect(
          screen.getByText(key, { collapseWhitespace: false }).closest("[data-rhizome-cite]"),
        ).toHaveFocus(),
      );
      page.rerender(show(["other"]));
      fireEvent.click(screen.getByRole("button", { name: "Open source" }));
      await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("no longer shows"));
      expect(screen.getByText("other").closest("[data-rhizome-cite]")).not.toHaveAttribute(
        "data-cited-source",
      );
    },
  );

  it("opens the closed band that holds a cited record, once for a record in two bands", async () => {
    const key = configuredTableRowKey(secondRow);
    const base = typeExecution({}, [firstRow, summaryRow(secondRow, "Friday is confirmed")]);
    const [, bravo] = base.rows;

    const band = (label: string, rowStart: number, collapsedByDefault: boolean) => ({
      field: "opportunities",
      key: label,
      value: label,
      label,
      count: 1,
      depth: 0,
      rowStart,
      rowEnd: rowStart + 1,
      collapsedByDefault,
    });

    const execution = {
      ...base,
      rows: [base.rows[0], bravo, bravo],
      groups: [band("North", 0, false), band("East", 1, true), band("West", 2, true)],
    };

    const citation: ChatCitation = {
      ...chatQuote("session", "1"),
      source: {
        kind: "view",
        title: "Bravo Spec",
        route: "/notes/pilot",
        viewId: baseView.id,
        state: JSON.stringify({ recordPanelRow: key }),
      },
    };

    // As in the app: opening a record puts it in the address.
    function AddressedView() {
      const record = new URLSearchParams(useLocationSnapshot().search).get("record");

      const onRecordChange = (id: string | null) => {
        window.history.pushState({}, "", `/notes/pilot?record=${encodeURIComponent(id ?? "")}`);
        notifyLocationChange();
      };

      return typeView({ execution, location: { record, onRecordChange } });
    }

    http.on("POST", "/api/v1/graphql", () => new Promise(() => {}));
    render(
      <Page citations={[]}>
        <AddressedView />
      </Page>,
    );
    expect(screen.getByRole("button", { name: "East 1" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );

    await openCitationSource(citation, new QueryClient());

    // The rows render a beat behind the leaf.
    expect(await screen.findByRole("button", { name: "East 1", expanded: true })).toBeVisible();
    expect(inLeaf().getByRole("heading", { name: "Bravo Spec" })).toBeVisible();
    expect(screen.getByText(citation.text)).toHaveFocus();
    expect(window.location.search).toContain("record=");
    expect(document.querySelector(".citation-source-status")?.textContent ?? "").toBe("");
  });

  it("does not mark a different warning with the same title and owning note", async () => {
    const primary = { kind: "NOTE", notePath: "notes/review.md" };

    const issue: ChatCitation = {
      id: "cit-4",
      number: 4,
      kind: "element",
      label: "Missing link",
      text: "Missing link",
      source: { kind: "problems", title: "Problems", route: "/notes/pilot" },
      capturedAt: captured,
      inspection: { primary, subject: "diagnostic", values: { issueKey: "resolved" } },
    };

    const other = JSON.stringify({
      label: issue.label,
      inspection: { primary, values: { issueKey: "other" } },
    });

    render(
      <Page citations={[issue]}>
        <article data-rhizome-cite={other}>Missing link</article>
      </Page>,
    );
    openSource("Citation 4: Missing link");
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("no longer shows"));
    expect(screen.getByRole("article")).not.toHaveAttribute("data-cited-source");
  });

  it("reopens an ordinary Markdown table row using its captured headers and cells", async () => {
    const row: ChatCitation = {
      id: "cit-5",
      number: 5,
      kind: "element",
      label: "Pilot",
      text: "Project: Pilot\nDay: Friday",
      source: { kind: "note", title: "Review", route: "/notes/pilot" },
      capturedAt: captured,
    };

    render(
      <Page citations={[row]}>
        <table>
          <thead>
            <tr>
              <th>Project</th>
              <th>Day</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>Pilot</td>
              <td>Friday</td>
            </tr>
          </tbody>
        </table>
      </Page>,
    );
    openSource("Citation 5: Pilot");
    await waitFor(() => expect(screen.getByRole("row", { name: "Pilot Friday" })).toHaveFocus());
  });

  it("reopens a picked tension card button as the whole card", async () => {
    const card: ChatCitation = {
      id: "cit-6",
      number: 6,
      kind: "element",
      label: "Agentic restructure or the current pipeline",
      text: "Agentic restructure or the current pipeline documented trade off cf-003",
      source: { kind: "view", title: "Decisions", route: "/notes/decisions" },
      capturedAt: captured,
    };

    render(
      <Page citations={[card]}>
        <nav aria-label="Tensions and conflicts">
          <button type="button">
            <span>Agentic restructure or the current pipeline</span>
            <span>documented trade off cf-003</span>
          </button>
        </nav>
      </Page>,
    );
    openSource("Citation 6: Agentic restructure or the current pipeline");
    await waitFor(() =>
      expect(
        screen.getByRole("navigation", { name: "Tensions and conflicts" }).querySelector("button"),
      ).toHaveAttribute("data-cited-source", ""),
    );
  });

  it("reopens a multi-block role=button card as the whole card rather than only its heading", async () => {
    const card: ChatCitation = {
      id: "cit-7",
      number: 7,
      kind: "element",
      label: "Program, opportunity or subprogram",
      text: "Program, opportunity or subprogram Sean proposes budget line items as the rule.",
      source: { kind: "view", title: "Decisions", route: "/notes/decisions" },
      capturedAt: captured,
    };

    render(
      <Page citations={[card]}>
        <div role="button" data-testid="card">
          <h3>Program, opportunity or subprogram</h3>
          <p>Sean proposes budget line items as the rule.</p>
        </div>
      </Page>,
    );
    openSource("Citation 7: Program, opportunity or subprogram");
    await waitFor(() =>
      expect(screen.getByTestId("card")).toHaveAttribute("data-cited-source", ""),
    );
    expect(screen.getByRole("heading", { level: 3 })).not.toHaveAttribute("data-cited-source");
  });
});
