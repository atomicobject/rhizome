import { expect, it } from "vitest";

import { BURST, NOW, PATHS } from "./__fixtures__/groups.ts";
import { fixtureModel } from "./__fixtures__/harness.tsx";
import {
  BURST_SIZE,
  STRIP_DAYS,
  changeDays,
  dayStrip,
  dayTitle,
  shortDay,
  sparse,
  splitDays,
  type ChangeDay,
} from "./changes.ts";
import type { GroupRecord } from "./model.ts";

const DAY = 86_400_000;

const planning = [...fixtureModel("Planning").records.values()];

const days = (records: readonly GroupRecord[]) => changeDays(records, (record) => record.updatedAt);

const titles = (list: readonly ChangeDay<GroupRecord>[]) =>
  list.map((day) => day.changes.map((change) => change.items.map((record) => record.title)));

it("lists changes newest first by day, with items saved in one minute together", () => {
  const list = days(planning);

  expect(titles(list).slice(0, 4)).toEqual([
    [["Checkout redesign"], ["Tax rounding"]],
    [["Loop B", "Loop A", "Winter release", "Fall release"], ["Fall checklist"]],
    [["Gift cards"]],
    [["Login loop"]],
  ]);
  expect(list[1].changes[0]).toMatchObject({ time: BURST + 30_000 });
  expect(list[1].changes[0].items).toHaveLength(BURST_SIZE);
  // The day counts its items; the save is one row of it.
  expect(list[1].count).toBe(5);
  expect(new Set(list.map((day) => day.day)).size).toBe(list.length);
});

it("keeps fewer than four changes in a minute apart", () => {
  const list = days(planning.filter((record) => record.path !== PATHS.loopB));

  expect(titles(list)[1]).toEqual([
    ["Loop A"],
    ["Winter release"],
    ["Fall release"],
    ["Fall checklist"],
  ]);
});

it("leaves out an item with no change time", () => {
  expect(changeDays([{ at: null }, { at: NOW }], (item) => item.at)).toMatchObject([{ count: 1 }]);
});

it("keeps whole days until they fill the rows, and knows days too sparse to head", () => {
  const list = days(planning);
  const { recent, earlier } = splitDays(list, 3);

  // The second day starts below the limit, so all of it shows.
  expect(recent).toEqual(list.slice(0, 2));
  expect(earlier).toEqual(list.slice(2));
  expect(splitDays(list, 1_000).earlier).toEqual([]);

  expect(sparse(list)).toBe(true);
  expect(sparse(changeDays([0, 1, 2], (index) => NOW - index * 60_000))).toBe(false);
});

it("names a day by how far off it is", () => {
  expect(dayTitle("2026-10-03", NOW)).toBe("Today");
  expect(dayTitle("2026-10-02", NOW)).toBe("Friday, Oct 2");
  expect(dayTitle("2025-10-02", NOW)).toBe("Thursday, Oct 2, 2025");
  expect(shortDay("2026-10-02")).toBe("Oct 2");
});

it("counts items per day over the last weeks, most common kind first", () => {
  const items = [
    { at: NOW, kind: "a" },
    { at: NOW - DAY, kind: "b" },
    { at: NOW - DAY, kind: "b" },
    { at: NOW - DAY, kind: "b" },
    { at: NOW - 3 * DAY, kind: "a" },
    { at: NOW - 3 * DAY, kind: "b" },
    { at: NOW - STRIP_DAYS * DAY, kind: "too old" },
    { at: null, kind: "undated" },
  ];

  const strip = dayStrip(
    items,
    (item) => item.at,
    (item) => item.kind,
    NOW,
  );

  expect(strip?.days).toHaveLength(STRIP_DAYS);
  expect(strip?.kinds).toEqual(["b", "a"]);
  expect(strip?.total).toBe(6);
  expect(strip?.busiest).toMatchObject({ day: "2026-10-02", count: 3 });
  expect(strip?.days.at(-4)?.kinds).toEqual([
    { kind: "b", count: 1 },
    { kind: "a", count: 1 },
  ]);
  expect(strip?.days.at(-1)).toMatchObject({ day: "2026-10-03", weekend: true, count: 1 });

  // Two days say less than a sentence would.
  expect(
    dayStrip(
      items.slice(0, 4),
      (item) => item.at,
      (item) => item.kind,
      NOW,
    ),
  ).toBeNull();
});
