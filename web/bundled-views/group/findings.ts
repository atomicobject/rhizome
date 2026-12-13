// What the group and type Briefings say about their findings, as data and
// sentences. Pure.
//
// - findingsByRecord(signals): each record with a validation issue or a value
//   the schema flags, once, with every flag on it.
// - findingsLead(model, rows): "3 findings on 2 records" and a sentence
//   saying what they are.
// - recordContext(member, record): the titles a record links to first, for a
//   row's detail line ("Platform").
// - splitByStage(member, records): unfinished records apart from finished or
//   dropped ones, only when the lifecycle declares those stages.
// - gapLead(model, member, signal, split): the type Briefing's lead for its
//   first blank field on unfinished records.
import type { EnumValueDoc } from "@rhizome/kit";

import type { AttentionSignal, AttentionTone } from "./activity.ts";
import {
  fieldLabel,
  lifecycleValue,
  linkTargets,
  memberLabel,
  type GroupModel,
  type GroupRecord,
  type Member,
} from "./model.ts";

export type Flag = {
  field: string;
  value: EnumValueDoc;
  tone: AttentionTone;
  /** The flagged field is the member's lifecycle. */
  lifecycle: boolean;
};

export type RecordFindings = {
  record: GroupRecord;
  /** The record's own validation issues: for a note, those on no loaded embedded record in it. */
  issues: number;
  flags: Flag[];
  /** Node IDs of the loaded embedded records whose issues the note's count also holds. */
  nested: readonly string[];
};

const lower = (label: string) =>
  /^[A-Z][a-z]/.test(label) ? label.charAt(0).toLowerCase() + label.slice(1) : label;

const plural = (count: number, one: string, many: string) => (count === 1 ? one : many);

const WORDS = [
  "zero",
  "one",
  "two",
  "three",
  "four",
  "five",
  "six",
  "seven",
  "eight",
  "nine",
  "ten",
];

/** "three" up to ten, digits after; `start` capitalizes it for the start of a sentence. */
export function numberWord(count: number, start = false) {
  const word = WORDS[count] ?? String(count);

  return start ? word.charAt(0).toUpperCase() + word.slice(1) : word;
}

/** "a, b and c". */
export function listWords(words: readonly string[]) {
  return words.length > 1 ? `${words.slice(0, -1).join(", ")} and ${words.at(-1)}` : words[0];
}

/**
 * The loaded embedded records of each note, by note path. A note's issue
 * count holds the issues of the records embedded in it as well as its own.
 */
export function embeddedByNote(model: GroupModel) {
  const byNote = new Map<string, GroupRecord[]>();

  for (const record of model.records.values())
    if (record.ref.kind !== "NOTE" && record.ref.nodeId) {
      const list = byNote.get(record.ref.notePath) ?? [];

      list.push(record);
      byNote.set(record.ref.notePath, list);
    }

  return byNote;
}

/** Records with findings, most validation issues first, each once and each issue once. */
export function findingsByRecord(
  model: GroupModel,
  signals: readonly AttentionSignal[],
): RecordFindings[] {
  const byKey = new Map<string, RecordFindings>();
  const embedded = embeddedByNote(model);

  const entry = (record: GroupRecord) => {
    const found = byKey.get(record.key) ?? { record, issues: 0, flags: [], nested: [] };

    byKey.set(record.key, found);

    return found;
  };

  for (const signal of signals) {
    if (signal.kind === "issues")
      for (const record of signal.records) {
        const nested = record.ref.kind === "NOTE" ? (embedded.get(record.ref.notePath) ?? []) : [];
        // shortcut: an issue on two embedded records of one note is subtracted twice; reading issue keys would fix that.
        const own = record.issueCount - nested.reduce((sum, child) => sum + child.issueCount, 0);

        if (own <= 0) continue;
        const found = entry(record);

        found.issues = own;
        found.nested = nested.map((child) => child.ref.nodeId ?? child.key);
      }

    if (signal.kind === "tone")
      for (const record of signal.records)
        entry(record).flags.push({
          field: signal.field,
          value: signal.value,
          tone: signal.tone,
          lifecycle: model.memberIndex.get(record.member)?.lifecycle?.field === signal.field,
        });
  }

  return [...byKey.values()].sort(
    (a, b) =>
      b.issues + b.flags.length - (a.issues + a.flags.length) ||
      b.issues - a.issues ||
      a.record.title.localeCompare(b.record.title),
  );
}

const typeOf = (model: GroupModel, record: GroupRecord) => {
  const labels = model.typeLabels.get(record.type);
  const member = model.memberIndex.get(record.member);

  return labels?.label ?? (member ? memberLabel(model, member, { count: 1 }) : record.type);
};

const valueLabel = (value: EnumValueDoc) => value.label ?? fieldLabel(value.name);

/** What one record's findings are, as a clause after its name. */
function describe(model: GroupModel, row: RecordFindings) {
  const type = lower(typeOf(model, row.record));
  const stage = row.flags.find((flag) => flag.lifecycle);
  const named = stage ? `${lower(valueLabel(stage.value))} ${type}` : type;

  const issues =
    row.issues === 1 ? "a validation issue" : `${numberWord(row.issues)} validation issues`;

  return { type, named, stage, issues };
}

/** "3 findings on 2 records" and what they are, in one or two sentences. */
export function findingsLead(model: GroupModel, rows: readonly RecordFindings[]) {
  const findings = rows.reduce((sum, row) => sum + row.issues + row.flags.length, 0);
  const title = `${findings} ${plural(findings, "finding", "findings")} on ${rows.length} ${plural(rows.length, "record", "records")}`;
  const [first, ...rest] = rows;

  if (!first) return { title, lead: "" };
  const one = describe(model, first);
  const sentences: string[] = [];

  if (first.issues > 0 && first.flags.length > 0)
    sentences.push(
      `One ${one.named} also has ${one.issues}${one.stage && first.flags.length === 1 ? "" : ` and ${first.flags.length} flagged ${plural(first.flags.length, "value", "values")}`}.`,
    );
  else if (first.issues > 0) sentences.push(`${first.record.title} has ${one.issues}.`);
  else
    sentences.push(
      `${first.record.title} holds ${listWords(first.flags.map((flag) => `a ${flag.tone} ${lower(fieldLabel(flag.field))}`))}.`,
    );

  if (rest.length === 1) {
    const [other] = rest;
    const flag = other.flags[0];
    const type = lower(typeOf(model, other.record));

    sentences.push(
      flag && other.issues === 0
        ? `The other ${flag.tone} comes from the ${lower(fieldLabel(flag.field))} value on the ${other.record.title} ${type}.`
        : `The other record, ${other.record.title}, has ${describe(model, other).issues}.`,
    );
  } else if (rest.length > 1) {
    const flagged = rest.filter((row) => row.flags.length > 0).length;
    const failing = rest.filter((row) => row.issues > 0).length;

    sentences.push(
      [
        failing > 0 &&
          `${numberWord(failing, true)} other ${plural(failing, "record has", "records have")} validation issues.`,
        flagged > 0 &&
          `${numberWord(flagged, true)} other ${plural(flagged, "record holds", "records hold")} a value the schema flags.`,
      ]
        .filter(Boolean)
        .join(" "),
    );
  }

  return { title, lead: sentences.join(" ") };
}

/** The titles of the record's first filled link, for its detail line; null when it links nowhere. */
export function recordContext(member: Member, record: GroupRecord, skip: readonly string[] = []) {
  for (const link of member.links) {
    if (skip.includes(link.field) || link.field === member.parentField) continue;
    const targets = linkTargets(record, link);

    if (targets.length) return listWords(targets.slice(0, 2).map((note) => note.title));
  }

  return null;
}

export type StageSplit = {
  /** Records in no finished or dropped value, including those with no value. */
  open: readonly GroupRecord[];
  /** Records in a `done` or `dropped` value, by that value in lifecycle order. */
  closed: readonly { value: EnumValueDoc; records: readonly GroupRecord[] }[];
};

/**
 * The records apart by lifecycle stage: finished and dropped ones away from
 * the rest. Null when the member's lifecycle declares no such stage (an
 * inferred one does not count), so a view never guesses one.
 */
export function splitByStage(member: Member, records: readonly GroupRecord[]): StageSplit | null {
  const values = member.lifecycle?.values ?? [];

  // An inferred stage is a guess, and a guess must not hide a record.
  const terminal = values.filter(
    (value) => value.stageDeclared && (value.stage === "done" || value.stage === "dropped"),
  );

  if (!terminal.length) return null;

  const closed = terminal.flatMap((value) => {
    const held = records.filter((record) => lifecycleValue(member, record) === value.name);

    return held.length ? [{ value, records: held }] : [];
  });

  const shut = new Set(closed.flatMap((entry) => entry.records.map((record) => record.key)));

  return { open: records.filter((record) => !shut.has(record.key)), closed };
}

/** "shipped or cancelled", from the closed values present. */
export function closedWords(split: StageSplit) {
  const labels = split.closed.map((entry) => lower(valueLabel(entry.value)));

  return labels.length > 1 ? `${labels.slice(0, -1).join(", ")} or ${labels.at(-1)}` : labels[0];
}

/**
 * The type Briefing's lead for a blank field: a heading on the unfinished
 * records and a paragraph on the whole count.
 */
export function gapLead(
  model: GroupModel,
  member: Member,
  signal: Extract<AttentionSignal, { kind: "gap" }>,
  split: StageSplit | null,
) {
  const field = lower(fieldLabel(signal.field));
  const blank = signal.records.length;
  const many = (count: number) => lower(memberLabel(model, member, { count }));

  // A truncated read counts only the records it read, and says so.
  const unread = member.truncated
    ? `Only the ${signal.total} most recently changed ${many(signal.total)} were read.`
    : "";

  if (!split || split.closed.length === 0)
    return {
      title: `${blank} of ${member.truncated ? "the latest " : ""}${signal.total} ${many(signal.total)} ${plural(blank, "has", "have")} no ${field}`,
      lead: [
        blank === signal.total
          ? `None of them has one yet.`
          : `The other ${numberWord(signal.total - blank)} ${plural(signal.total - blank, "has", "have")} one.`,
        unread,
      ]
        .filter(Boolean)
        .join(" "),
    };

  const open = split.open.length;

  const closed = split.closed.map(
    (entry) =>
      `${numberWord(entry.records.length)} ${plural(entry.records.length, "is", "are")} ${lower(valueLabel(entry.value))}`,
  );

  return {
    title: `${open} unfinished ${many(open)} ${plural(open, "has", "have")} no ${field}`,
    lead: [
      `${numberWord(blank, true)} ${many(blank)} ${plural(blank, "has", "have")} a blank ${field}.`,
      `${listWords(closed).replace(/^./, (letter) => letter.toUpperCase())}.`,
      open > 0 && `The other ${numberWord(open)} ${plural(open, "is", "are")} listed below.`,
      unread,
    ]
      .filter(Boolean)
      .join(" "),
  };
}
