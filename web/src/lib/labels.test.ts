// @vitest-environment node

import { describe, expect, it } from "vitest";

import { countOf, displayTitle, enumLabel, humanizeName, readableTitle } from "./labels";

describe("humanizeName", () => {
  it("sentence-cases camelCase and PascalCase identifiers", () => {
    expect(humanizeName("nextStep")).toBe("Next step");
    expect(humanizeName("potentialValue")).toBe("Potential value");
    expect(humanizeName("evidenceAsOf")).toBe("Evidence as of");
    expect(humanizeName("CoachingSession")).toBe("Coaching session");
  });

  it("keeps acronyms", () => {
    expect(humanizeName("IPOpportunity")).toBe("IP opportunity");
    expect(humanizeName("HTTPServer")).toBe("HTTP server");
  });

  it("reads enum and snake_case values", () => {
    expect(humanizeName("pursuing")).toBe("Pursuing");
    expect(humanizeName("in_progress")).toBe("In progress");
    expect(humanizeName("ready-for-decision")).toBe("Ready for decision");
  });

  it("drops field source prefixes", () => {
    expect(humanizeName("frontmatter.clientRef")).toBe("Client ref");
  });

  it("leaves authored labels alone", () => {
    expect(humanizeName("Affected people or teams")).toBe("Affected people or teams");
    expect(humanizeName("1:1 Sync")).toBe("1:1 Sync");
    expect(humanizeName("")).toBe("");
    expect(humanizeName(undefined)).toBe("");
  });
});

describe("displayTitle", () => {
  it("unwraps wikilinks, keeping aliases", () => {
    expect(displayTitle("[[Tech Lead Sync]] 2022-05-12")).toBe("Tech Lead Sync 2022-05-12");
    expect(displayTitle("Call with [[Notes/Mike Levy|Mike]]")).toBe("Call with Mike");
    expect(displayTitle("See [[Plan#Goals]]")).toBe("See Plan");
  });

  it("strips emphasis, code, links, and heading marks", () => {
    expect(displayTitle("**AI in Healthcare Principles**")).toBe("AI in Healthcare Principles");
    expect(displayTitle("# A *quick* `rzm` [guide](https://x.dev)")).toBe("A quick rzm guide");
  });

  it("keeps ordinary punctuation and identifiers", () => {
    expect(displayTitle('"Code is a means of communication"')).toBe(
      '"Code is a means of communication"',
    );
    expect(displayTitle("snake_case_name notes")).toBe("snake_case_name notes");
    expect(displayTitle("2 * 3 = 6")).toBe("2 * 3 = 6");
  });
});

describe("readableTitle", () => {
  it("keeps an authored title's casing, stripping its Markdown", () => {
    expect(readableTitle("Reminders go out the day before")).toBe(
      "Reminders go out the day before",
    );
    expect(readableTitle("**iPhone** rollout")).toBe("iPhone rollout");
    expect(readableTitle("iPhone", "fallback")).toBe("iPhone");
    expect(readableTitle("COVID-19")).toBe("COVID-19");
    expect(readableTitle("nginx")).toBe("nginx");
    expect(readableTitle("nginx", "", "web")).toBe("nginx");
  });

  it("title-cases a slug title, a single word only when it is the node's stem, or, with no title, the fallback", () => {
    expect(readableTitle("patient-reminders-sent-day-before")).toBe(
      "Patient Reminders Sent Day Before",
    );
    expect(readableTitle("open_questions")).toBe("Open Questions");
    expect(readableTitle("requirements", "", "requirements")).toBe("Requirements");
    expect(readableTitle("", "section-b")).toBe("Section B");
    expect(readableTitle(undefined, "AssertionSources")).toBe("Assertion Sources");
    expect(readableTitle(null, "Node")).toBe("Node");
  });
});

describe("enumLabel", () => {
  it("prefers a schema label and humanizes an echoed value", () => {
    expect(enumLabel("ready", "Ready for decision")).toBe("Ready for decision");
    expect(enumLabel("active", "active")).toBe("Active");
    expect(enumLabel("in_progress")).toBe("In progress");
  });
});

it("counts one of a plural label in the singular", () => {
  expect(countOf(1, "Efforts")).toBe("1 effort");
  expect(countOf(1, "User stories")).toBe("1 user story");
  expect(countOf(1, "Branches")).toBe("1 branch");
  expect(countOf(1, "Progress")).toBe("1 progress");
  expect(countOf(0, "Efforts")).toBe("0 efforts");
});
