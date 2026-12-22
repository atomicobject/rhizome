import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";

import type {
  ValidateEnvelope,
  ValidationActionSnapshot,
  ValidationDiagnostic,
  ValidationIssueGroup,
} from "../api/types";
import { emptyValidationSummariesReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { NotesIssuesHome } from "./NotesIssuesHome";

const http = withFakeFetch();

const coaching = { key: "CoachingSession,Meeting", label: "CoachingSession, Meeting" };

function group(
  code: string,
  issueCount: number,
  variant?: ValidationIssueGroup["variant"],
): ValidationIssueGroup {
  return {
    check: code === "broken_link" ? "broken_links" : "ontology",
    code,
    variant,
    issueCount,
    affectedFileCount: issueCount,
    applicableRepairCount: 0,
  };
}

// Server order: code by first diagnostic, then variants by count.
const groups = [
  group("type_ambiguous", 3, coaching),
  group("type_ambiguous", 1, { key: "Meeting,Note", label: "Meeting, Note" }),
  group("unknown_declared_type", 2, { key: "Mtg", label: "Mtg" }),
  group("broken_link", 4),
];

function ambiguous(path: string): ValidationDiagnostic {
  return {
    issueKey: `ambiguous:${path}`,
    check: "ontology",
    code: "type_ambiguous",
    message: `${path} matches multiple ontology types`,
    primaryPath: path,
    evidence: { candidateTypes: ["CoachingSession", "Meeting"] },
    variant: coaching,
  };
}

function envelope(actions: ValidationActionSnapshot[] = [], fingerprint = "plan-1") {
  return {
    status: "ok",
    health: "current_issues",
    generation: 1,
    publishedGeneration: 1,
    snapshot: {
      vaultIdentity: "vault",
      generation: 1,
      scope: "default",
      selectedChecks: ["ontology", "broken_links"],
      startedAt: 1,
      finishedAt: 2,
      durationMs: 1,
      completion: "complete",
      issueCount: 10,
      errorCount: 0,
      affectedFileCount: 10,
      affectedNoteCount: 10,
      repairActionCount: actions.length,
      repairPlanFingerprint: fingerprint || undefined,
      checks: ["ontology", "broken_links"].map((check) => ({
        check,
        outcome: "completed" as const,
        issueCount: 1,
        durationMs: 1,
      })),
      issueCodes: ["type_ambiguous", "unknown_declared_type", "broken_link"],
      actions,
    },
  } satisfies ValidateEnvelope;
}

function page(diagnostics: ValidationDiagnostic[], nextCursor?: string) {
  return jsonReply({ generation: 1, total: diagnostics.length, diagnostics, nextCursor });
}

/** Opens the kinds list, or the kind or case with this name in it. */
async function openKind(name?: RegExp) {
  fireEvent.click(await screen.findByRole("tab", { name: "By kind" }));
  const kinds = await screen.findByRole("table", { name: "Issue kinds" });

  if (name) fireEvent.click(await within(kinds).findByRole("button", { name }));

  return kinds;
}

const COACHING_CASE = /^Ambiguous type:\s*CoachingSession, Meeting$/;

function filterKind(option: RegExp) {
  fireEvent.click(screen.getByRole("button", { name: /^Filter/ }));
  const select = screen.getByRole("combobox", { name: "Issue kind" });
  fireEvent.change(select, {
    target: {
      value: within(select).getByRole<HTMLOptionElement>("option", { name: option }).value,
    },
  });
}

const diagnosticRequests = () => http.requests("GET", "/api/v1/validation/diagnostics");

beforeEach(() => {
  sessionStorage.clear();
  http.on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);
  http.json("POST", "/api/v1/validation/groups", { generation: 1, groups });
});

it("lists kinds with nested variants from one grouped read and collapses a single-variant kind", async () => {
  http.on("GET", "/api/v1/validation/diagnostics", () => page([ambiguous("a.md")]));
  renderWithQueryClient(<NotesIssuesHome validationEnvelope={envelope()} onOpenNote={vi.fn()} />);

  const kinds = await openKind();

  const rows = () =>
    [...kinds.querySelectorAll<HTMLElement>("[data-row]")].map((row) =>
      [...row.querySelectorAll("[role=cell]")].slice(1).map((cell) => cell.textContent),
    );

  await waitFor(() => expect(rows()).toHaveLength(5));
  // A case names its kind for assistive technology only. Fixable is empty: nothing here is.
  expect(rows()).toEqual([
    ["Ambiguous type", "Ontology", "", "4"],
    ["Ambiguous type: CoachingSession, Meeting", "3"],
    ["Ambiguous type: Meeting, Note", "1"],
    ["Unknown declared type Mtg", "Ontology", "", "2"],
    ["Broken link", "Broken links", "", "4"],
  ]);
  expect(http.count("POST", "/api/v1/validation/groups")).toBe(1);
});

it("requests only the variant selected in Briefing from the first read", async () => {
  http.on("GET", "/api/v1/validation/diagnostics", () => page([ambiguous("a.md")]));
  const initialKind = { check: "ontology", code: "type_ambiguous", variant: coaching.key };
  renderWithQueryClient(
    <NotesIssuesHome
      validationEnvelope={envelope()}
      initialKind={initialKind}
      onOpenNote={vi.fn()}
    />,
  );
  const leaf = await screen.findByRole("article", { name: "Ambiguous type" });
  expect(leaf).toHaveTextContent(`Case${coaching.label}`);
  await waitFor(() => expect(diagnosticRequests()).not.toHaveLength(0));
  expect(diagnosticRequests().map(({ query }) => Object.fromEntries(query))).toEqual([
    expect.objectContaining(initialKind),
  ]);
});

it("reads the findings of a selected variant or collapsed kind by code and variant", async () => {
  http.on("GET", "/api/v1/validation/diagnostics", () => page([ambiguous("a.md")]));
  renderWithQueryClient(<NotesIssuesHome validationEnvelope={envelope()} onOpenNote={vi.fn()} />);

  const kinds = await openKind(COACHING_CASE);

  await waitFor(() =>
    expect(
      diagnosticRequests().some(
        ({ query }) =>
          query.get("code") === "type_ambiguous" && query.get("variant") === coaching.key,
      ),
    ).toBe(true),
  );

  const leaf = screen.getByRole("article", { name: "Ambiguous type" });
  expect(leaf).toHaveTextContent("matches the selectors of more than one");
  expect(leaf).toHaveTextContent("CaseCoachingSession, Meeting");

  // Arrow keys move the kind selection without a pointer.
  within(kinds).getByRole("button", { name: COACHING_CASE }).focus();
  fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
  fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
  await waitFor(() =>
    expect(within(kinds).getByRole("button", { name: /^Unknown declared type/ })).toHaveFocus(),
  );
  await waitFor(() =>
    expect(
      diagnosticRequests().some(
        ({ query }) =>
          query.get("code") === "unknown_declared_type" && query.get("variant") === "Mtg",
      ),
    ).toBe(true),
  );
});

it("falls back to every issue when filters remove the selected variant", async () => {
  http.on("POST", "/api/v1/validation/groups", (request) => {
    // SAFETY: the component posts a typed issue-group request.
    const body = JSON.parse(request.body || "{}") as { filter?: { check?: string } };

    return jsonReply({
      generation: 1,
      groups: groups.filter((item) => !body.filter?.check || item.check === body.filter.check),
    });
  });
  http.on("GET", "/api/v1/validation/diagnostics", () => page([ambiguous("a.md")]));
  renderWithQueryClient(<NotesIssuesHome validationEnvelope={envelope()} onOpenNote={vi.fn()} />);

  await openKind(COACHING_CASE);
  fireEvent.click(await screen.findByRole("button", { name: "Show findings" }));
  await screen.findByText(/matches CoachingSession, Meeting\./);

  fireEvent.click(screen.getByRole("button", { name: /^Filter/ }));
  fireEvent.change(screen.getByRole("combobox", { name: "Check" }), {
    target: { value: "broken_links" },
  });

  expect(await screen.findByText(/matches broken links\./i)).toBeVisible();
  await waitFor(() => {
    const last = diagnosticRequests().at(-1)?.query;

    expect(last?.get("check")).toBe("broken_links");
    expect(last?.has("variant")).toBe(false);
  });
});

it("drops the selected case as soon as the check or kind filter changes", async () => {
  http.on("GET", "/api/v1/validation/diagnostics", () => page([ambiguous("a.md")]));
  renderWithQueryClient(
    <NotesIssuesHome validationEnvelope={envelope()} onOpenNote={vi.fn()} onStageOps={vi.fn()} />,
  );

  await openKind(COACHING_CASE);
  await screen.findByRole("button", { name: "Set type: Meeting on 3 notes" });

  fireEvent.click(screen.getByRole("tab", { name: "By file" }));
  filterKind(/^Broken link/);

  // The previous counts may stay on screen, but the old case is no longer actionable.
  expect(screen.queryByRole("button", { name: /^Set type:/ })).toBeNull();
  await waitFor(() => expect(diagnosticRequests().at(-1)?.query.get("code")).toBe("broken_link"));
  expect(diagnosticRequests().at(-1)?.query.has("variant")).toBe(false);
});

it("stages one type edit per note across every page in a single stageOps call", async () => {
  http.on("GET", "/api/v1/validation/diagnostics", ({ query }) => {
    if (query.get("limit") !== "200") return page([ambiguous("a.md")]);

    // Staging pages through the whole variant; the second page repeats a note.
    return query.get("cursor")
      ? page([ambiguous("c.md"), ambiguous("a.md")])
      : page([ambiguous("a.md"), ambiguous("b.md")], "next");
  });
  const stageOps = vi.fn().mockResolvedValue(undefined);
  const review = vi.fn();
  renderWithQueryClient(
    <NotesIssuesHome
      validationEnvelope={envelope()}
      onOpenNote={vi.fn()}
      onStageOps={stageOps}
      onReviewChanges={review}
    />,
  );

  await openKind(COACHING_CASE);
  fireEvent.click(await screen.findByRole("button", { name: "Set type: Meeting on 3 notes" }));

  await waitFor(() => expect(stageOps).toHaveBeenCalledTimes(1));
  expect(stageOps.mock.calls[0][0]).toEqual(
    ["a.md", "b.md", "c.md"].map((path) => ({
      id: `frontmatter:${encodeURIComponent(path)}:type`,
      kind: "setFrontmatter",
      path,
      property: "type",
      value: "Meeting",
    })),
  );
  expect(
    diagnosticRequests()
      .filter(({ query }) => query.get("limit") === "200")
      .map(({ query }) => [query.get("code"), query.get("variant"), query.get("cursor")]),
  ).toEqual([
    ["type_ambiguous", coaching.key, null],
    ["type_ambiguous", coaching.key, "next"],
  ]);

  expect(await screen.findByText(/on 3 notes\./)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Review changes" }));
  expect(review).toHaveBeenCalledTimes(1);
});

it("reports a failed type choice without staging part of the case", async () => {
  http.on("GET", "/api/v1/validation/diagnostics", ({ query }) => {
    if (query.get("limit") !== "200") return page([ambiguous("a.md")]);

    return query.get("cursor")
      ? jsonReply({ error: "Generation expired", code: "GENERATION_EXPIRED" }, 410)
      : page([ambiguous("a.md")], "next");
  });
  const stageOps = vi.fn().mockResolvedValue(undefined);
  renderWithQueryClient(
    <NotesIssuesHome validationEnvelope={envelope()} onOpenNote={vi.fn()} onStageOps={stageOps} />,
  );

  await openKind(COACHING_CASE);
  fireEvent.click(
    await screen.findByRole("button", { name: "Set type: CoachingSession on 3 notes" }),
  );

  expect(await screen.findByRole("alert")).toHaveTextContent("Could not stage the type change.");
  expect(stageOps).not.toHaveBeenCalled();
  expect(screen.queryByText(/^Staged/)).toBeNull();
});

it("stages exactly the safe repair actions through one repair review", async () => {
  const action = (id: string, safety: ValidationActionSnapshot["safety"]) => ({
    id,
    check: "broken_links",
    kind: "rewrite_broken_link_group",
    safety,
    title: id,
  });

  const actions = [
    action("safe-1", "safe"),
    action("confirm-1", "needs_confirmation"),
    action("safe-2", "safe"),
    action("agent-1", "agent_required"),
  ];

  http.on("GET", "/api/v1/validation/diagnostics", () => page([ambiguous("a.md")]));
  http.on("POST", "/api/v1/validation/repair-reviews", () =>
    jsonReply(
      {
        error: "Connected transaction",
        code: "REPAIR_TRANSACTION_INCOMPLETE",
        details: { requiredActionIds: ["confirm-1"] },
      },
      409,
    ),
  );

  // Without a repair plan fingerprint the browser cannot review repairs.
  const view = renderWithQueryClient(
    <NotesIssuesHome validationEnvelope={envelope(actions, "")} onOpenNote={vi.fn()} />,
  );

  expect(screen.queryByRole("button", { name: /safe fix/ })).toBeNull();
  view.rerender(<NotesIssuesHome validationEnvelope={envelope(actions)} onOpenNote={vi.fn()} />);

  fireEvent.click(screen.getByRole("button", { name: "Stage 2 safe fixes" }));
  expect(await screen.findByRole("note")).toHaveTextContent("connected transaction with 3 fixes");
  fireEvent.click(screen.getByRole("button", { name: "Include connected fixes and review" }));
  await waitFor(() => expect(http.count("POST", "/api/v1/validation/repair-reviews")).toBe(2));
  expect(
    http
      .requests("POST", "/api/v1/validation/repair-reviews")
      .map((request) => JSON.parse(request.body || "{}")),
  ).toEqual([
    { generation: 1, planFingerprint: "plan-1", actionIds: ["safe-1", "safe-2"] },
    { generation: 1, planFingerprint: "plan-1", actionIds: ["safe-1", "safe-2", "confirm-1"] },
  ]);
});
