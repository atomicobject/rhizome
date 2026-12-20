// @vitest-environment node

import { describe, expect, it } from "vitest";
import type { AgentSkill } from "../../api/types";
import { applySkillSelection, findSkillTrigger, matchSkills, nativeSkillSigil } from "./skillMatch";

describe("findSkillTrigger", () => {
  it("matches $ and / at start of input or after whitespace", () => {
    expect(findSkillTrigger("$", 1)).toEqual({ char: "$", start: 0, end: 1, query: "" });
    expect(findSkillTrigger("/", 1)).toEqual({ char: "/", start: 0, end: 1, query: "" });
    expect(findSkillTrigger("Run $rhiz", 9)).toEqual({
      char: "$",
      start: 4,
      end: 9,
      query: "rhiz",
    });
    expect(findSkillTrigger("Line 1\n/ao-punchit:p", 20)).toEqual({
      char: "/",
      start: 7,
      end: 20,
      query: "ao-punchit:p",
    });
  });

  it("extends end to the full token when the caret is mid-word", () => {
    expect(findSkillTrigger("Use $rhizome today", 8)).toEqual({
      char: "$",
      start: 4,
      end: 12,
      query: "rhi",
    });
    expect(findSkillTrigger("Use $rhizome today", 4)).toBeNull();
    expect(findSkillTrigger("/Users/drew", 6)).toBeNull();
  });

  it("ignores mid-word slashes, file paths, double sigils, and range selections", () => {
    expect(findSkillTrigger("pkg/app", 7)).toBeNull();
    expect(findSkillTrigger("/Users/drew", 11)).toBeNull();
    expect(findSkillTrigger("$$", 2)).toBeNull();
    expect(findSkillTrigger("$rhi", 1, 4)).toBeNull();
    expect(findSkillTrigger("$rhi ", 5)).toBeNull();
    expect(findSkillTrigger("", 0)).toBeNull();
  });
});

describe("matchSkills", () => {
  const skills: AgentSkill[] = [
    { name: "babysit-pr", description: "Monitor pull requests", scope: "user" },
    { name: "rhizome", description: "Project context", scope: "project" },
    { name: "rhizome-ops", description: "Gateway operations", scope: "project" },
    { name: "action-items", description: "Track commitments", scope: "project" },
    { name: "ao-punchit:punch", description: "Timesheet helper", scope: "user" },
    { name: "diagnosing-bugs", description: "Find root cause of failures", scope: "user" },
    { name: "fable-advisor:orchestration", description: "Coordinate lanes", scope: "user" },
  ];

  it("lists project skills before user skills when query is empty", () => {
    expect(matchSkills(skills, "").map((skill) => skill.name)).toEqual([
      "action-items",
      "rhizome",
      "rhizome-ops",
      "ao-punchit:punch",
      "babysit-pr",
      "diagnosing-bugs",
      "fable-advisor:orchestration",
    ]);
  });

  it("ranks exact, prefix, segment prefix, substring, initials, and description matches", () => {
    expect(matchSkills(skills, "rhi").map((skill) => skill.name)).toEqual([
      "rhizome",
      "rhizome-ops",
    ]);
    expect(matchSkills(skills, "rhizome").map((skill) => skill.name)).toEqual([
      "rhizome",
      "rhizome-ops",
    ]);
    expect(matchSkills(skills, "punch").map((skill) => skill.name)).toEqual(["ao-punchit:punch"]);
    expect(matchSkills(skills, "pr").map((skill) => skill.name)[0]).toBe("babysit-pr");
    expect(matchSkills(skills, "db").map((skill) => skill.name)).toEqual(["diagnosing-bugs"]);
    expect(matchSkills(skills, "timesheet").map((skill) => skill.name)).toEqual([
      "ao-punchit:punch",
    ]);
    expect(matchSkills(skills, "999")).toEqual([]);
  });
});

describe("applySkillSelection", () => {
  it("replaces the active token with the chosen sigil and adds a trailing space", () => {
    expect(
      applySkillSelection("$rhi", { char: "$", start: 0, end: 4, query: "rhi" }, "rhizome", "$"),
    ).toEqual({
      value: "$rhizome ",
      caret: 9,
    });
    expect(
      applySkillSelection(
        "Use $rhi",
        { char: "$", start: 4, end: 8, query: "rhi" },
        "rhizome",
        nativeSkillSigil("claude"),
      ),
    ).toEqual({
      value: "Use /rhizome ",
      caret: 13,
    });
    expect(
      applySkillSelection(
        "Use /rhi",
        { char: "/", start: 4, end: 8, query: "rhi" },
        "rhizome",
        nativeSkillSigil("codex"),
      ),
    ).toEqual({
      value: "Use $rhizome ",
      caret: 13,
    });
  });

  it("replaces the full token without duplicating suffix when completing mid-word", () => {
    const trigger = findSkillTrigger("Use $rhizome today", 8);

    expect(trigger).not.toBeNull();
    expect(applySkillSelection("Use $rhizome today", trigger!, "rhizome", "$")).toEqual({
      value: "Use $rhizome today",
      caret: 13,
    });
  });

  it("does not double-space when a space already follows the token", () => {
    expect(
      applySkillSelection(
        "Run $rhi on this",
        { char: "$", start: 4, end: 8, query: "rhi" },
        "rhizome",
      ),
    ).toEqual({
      value: "Run $rhizome on this",
      caret: 13,
    });
  });
});
