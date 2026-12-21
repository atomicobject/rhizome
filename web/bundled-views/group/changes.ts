// What changed, by day and by save, for the Briefings. Pure; `now` is passed in.
//
// - changeDays(items, timeOf): items newest first, by local day, with the ones
//   saved in the same minute together once there are BURST_SIZE of them.
// - splitDays(days, lines): whole days until they fill `lines` rows, then the rest.
// - sparse(days): whether the days hold too few rows to head each one.
// - dayTitle(day, now), shortDay(day): "Today" or "Sunday, Dec 20"; "Dec 20".
// - dayStrip(items, ...): items per day over the last weeks, by kind.

/** Items saved in the same minute become one row from this many. */
export const BURST_SIZE = 4;

/** Days the strip covers, today included. */
export const STRIP_DAYS = 42;

const MINUTE = 60_000;

export type Change<Item> = {
  /** The newest change time among the items, in epoch milliseconds. */
  time: number;
  /** One item, or `BURST_SIZE` or more that were saved in the same minute. */
  items: readonly Item[];
};

export type ChangeDay<Item> = {
  /** The local calendar day, `YYYY-MM-DD`. */
  day: string;
  changes: readonly Change<Item>[];
  /** Items changed that day. */
  count: number;
};

const pad = (part: number) => String(part).padStart(2, "0");

/** The local calendar day of a time, `YYYY-MM-DD`. */
export function localDay(time: number) {
  const date = new Date(time);

  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** Noon of a local day, so a change of clocks never moves it to the day before. */
const noonOf = (day: string) => new Date(`${day}T12:00:00`);

export function changeDays<Item>(
  items: readonly Item[],
  timeOf: (item: Item) => number | null,
): ChangeDay<Item>[] {
  const changed = items
    .flatMap((item) => {
      const time = timeOf(item);

      return time === null ? [] : [{ item, time }];
    })
    .sort((a, b) => b.time - a.time);

  const minutes: { at: number; time: number; items: Item[] }[] = [];

  for (const { item, time } of changed) {
    const at = Math.floor(time / MINUTE);
    const last = minutes.at(-1);

    if (last?.at === at) last.items.push(item);
    else minutes.push({ at, time, items: [item] });
  }

  const days: { day: string; changes: Change<Item>[]; count: number }[] = [];

  for (const { time, items: saved } of minutes) {
    const day = localDay(time);
    let last = days.at(-1);

    if (last?.day !== day) {
      last = { day, changes: [], count: 0 };
      days.push(last);
    }

    last.count += saved.length;

    if (saved.length >= BURST_SIZE) last.changes.push({ time, items: saved });
    else for (const item of saved) last.changes.push({ time, items: [item] });
  }

  return days;
}

/** The newest whole days that fill `lines` rows, and the days before them. */
export function splitDays<Item>(days: readonly ChangeDay<Item>[], lines: number) {
  let used = 0;
  let at = 0;

  while (at < days.length && used < lines) {
    used += days[at].changes.length;
    at += 1;
  }

  return { recent: days.slice(0, at), earlier: days.slice(at) };
}

/** Rows a day needs, on average, before the days are worth a heading each. */
const BUSY_DAY = 3;

/** Whether most days hold a row or two, so headings by day would outnumber the rows. */
export const sparse = (days: readonly ChangeDay<unknown>[]) =>
  days.reduce((sum, day) => sum + day.changes.length, 0) < days.length * BUSY_DAY;

/** "Today", else the weekday and date, with the year when it is not this one. */
export function dayTitle(day: string, now: number) {
  if (day === localDay(now)) return "Today";

  return noonOf(day).toLocaleDateString(undefined, {
    weekday: "long",
    month: "short",
    day: "numeric",
    year: day.slice(0, 4) === localDay(now).slice(0, 4) ? undefined : "numeric",
  });
}

/** "Dec 20", for a column of dates. */
export const shortDay = (day: string) =>
  noonOf(day).toLocaleDateString(undefined, { month: "short", day: "numeric" });

export type StripDay = {
  day: string;
  weekend: boolean;
  count: number;
  /** Items by kind, in the strip's kind order. */
  kinds: readonly { kind: string; count: number }[];
};

export type DayStripData = {
  days: readonly StripDay[];
  /** The kinds present, most items first. */
  kinds: readonly string[];
  total: number;
  /** The most items in one day. */
  busiest: StripDay;
};

/** Days with changes a strip needs before it says more than a sentence would. */
const STRIP_MIN_DAYS = 3;

/**
 * Items on the day they last changed, over the `STRIP_DAYS` days that end
 * today. Null when fewer than `STRIP_MIN_DAYS` of them saw a change.
 */
export function dayStrip<Item>(
  items: readonly Item[],
  timeOf: (item: Item) => number | null,
  kindOf: (item: Item) => string,
  now: number,
): DayStripData | null {
  const byDay = new Map<string, Map<string, number>>();
  const totals = new Map<string, number>();
  const today = noonOf(localDay(now));

  const span = Array.from({ length: STRIP_DAYS }, (_, index) => {
    const date = new Date(today);

    date.setDate(date.getDate() - (STRIP_DAYS - 1 - index));

    return { day: localDay(date.getTime()), weekend: date.getDay() % 6 === 0 };
  });

  const covered = new Set(span.map((entry) => entry.day));

  for (const item of items) {
    const time = timeOf(item);

    if (time === null) continue;
    const day = localDay(time);

    if (!covered.has(day)) continue;
    const kind = kindOf(item);
    const kinds = byDay.get(day) ?? new Map<string, number>();

    kinds.set(kind, (kinds.get(kind) ?? 0) + 1);
    byDay.set(day, kinds);
    totals.set(kind, (totals.get(kind) ?? 0) + 1);
  }

  if (byDay.size < STRIP_MIN_DAYS) return null;

  const kinds = [...totals].sort((a, b) => b[1] - a[1]).map(([kind]) => kind);

  const days = span.map(({ day, weekend }): StripDay => {
    const held = kinds.flatMap((kind) => {
      const count = byDay.get(day)?.get(kind) ?? 0;

      return count ? [{ kind, count }] : [];
    });

    return { day, weekend, kinds: held, count: held.reduce((sum, { count }) => sum + count, 0) };
  });

  return {
    days,
    kinds,
    total: days.reduce((sum, { count }) => sum + count, 0),
    busiest: days.reduce((best, day) => (day.count > best.count ? day : best)),
  };
}
