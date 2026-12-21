// Plain-language explanations of validation findings for the Briefings. Pure.
//
// - issueKind(check, code): what a code means, what fixes it, and how to name
//   one of its variants with a count ("25 files declare “field-log”").
// - parseFindings(json): a page of `GET /api/v1/validation/diagnostics`.
// - findingText(finding, typeLabel): one finding on one record, as a title and
//   a line of explanation.
// - findingGroups(findings, typeLabel): a record's findings, each kind once.
// - caseNotes(findings, variant): the notes behind one case of a check.
//
// Codes this file does not know fall back to a humanized code and the check's
// description, so a new check still reads as a sentence.

import { isJsonObject, isNumber, isString, type JsonValue } from "./api.ts";

export type IssueKind = {
  /** Section heading: "Unknown types". */
  title: string;
  /** One record's finding: "Unknown type". */
  one: string;
  /** What the check found, for a reader who has not seen it before. */
  about: string;
  /** What fixes one variant's findings; `count` is how many share it. */
  hint: (count: number) => string;
  /** What a variant names: "type name". */
  variantNoun: readonly [string, string];
  /** What one finding sits in: a file, a link, a record. */
  unit: readonly [string, string];
  /**
   * How a folded row counts what it holds: by variant ("Show 7 names") when a
   * variant is a name each finding repeats, else by finding ("Show 15 links").
   */
  foldBy: "variants" | "issues";
  /** A variant's row: "25 files declare “field-log”". */
  row: (label: string, issues: number, files: number) => string;
  /** The lead's advice when one variant holds a large share: check one before changing all. */
  advice: (count: number) => string;
};

const plural = (count: number, one: string, many: string) => (count === 1 ? one : many);

export const humanize = (code: string) => {
  const text = code.replace(/[_-]+/g, " ").trim();

  return text.charAt(0).toUpperCase() + text.slice(1);
};

const filesDeclare = (label: string, _issues: number, files: number) =>
  `${files} ${plural(files, "file declares", "files declare")} “${label}”`;

const linksTo = (label: string, issues: number) =>
  `${issues} ${plural(issues, "link", "links")} to “${label}”`;

/** "Type · field" variant labels, from the ontology's type-field variants. */
function typeField(label: string) {
  const [type, field] = label.split(" · ");

  return field ? { type, field } : null;
}

const inFields = (noun: string) => (label: string, issues: number) =>
  `${issues} ${plural(issues, noun, `${noun}s`)} in ${label}`;

const checkFirst = (unit: string) => (count: number) =>
  `Check one ${unit} before changing all ${count}.`;

type KindText = Omit<IssueKind, "foldBy" | "advice" | "unit"> &
  Partial<Pick<IssueKind, "foldBy" | "advice" | "unit">>;

const KINDS = new Map<string, KindText>(
  Object.entries({
    unknown_declared_type: {
      title: "Unknown types",
      one: "Unknown type",
      about: "A note names a type that the vault schema does not define.",
      hint: (count) =>
        count === 2
          ? "The same type appears in both files."
          : "Check the spelling or add the missing type to the schema.",
      variantNoun: ["type name", "type names"],
      unit: ["file", "files"],
      foldBy: "variants",
      row: filesDeclare,
      advice: (count) => `Check how one file is classified before changing all ${count} files.`,
    },
    note_metadata_invalid: {
      title: "Notes whose header does not parse",
      one: "Header does not parse",
      about:
        "A note's frontmatter does not parse, so it is indexed without its properties and loses its type.",
      hint: () => "Quote the named field's value if it contains a colon followed by a space.",
      variantNoun: ["note", "notes"],
      unit: ["file", "files"],
      row: (label, issues) => `${issues} ${plural(issues, "file", "files")}: ${label}`,
    },
    declared_type_mismatch: {
      title: "Types that do not match their path",
      one: "Type does not match path",
      about: "A note declares one type, but its path matches another type's paths.",
      hint: () => "Move the file, or change the type it declares.",
      variantNoun: ["type pairing", "type pairings"],
      unit: ["file", "files"],
      foldBy: "variants",
      row: filesDeclare,
    },
    missing_required_field: {
      title: "Missing required fields",
      one: "Required field missing",
      about: "A record leaves out a field its type requires.",
      hint: () => "Fill it in, or make the field optional in the schema.",
      variantNoun: ["field", "fields"],
      unit: ["record", "records"],
      row: (label, issues) => {
        const parts = typeField(label);

        return parts
          ? `${humanize(parts.field)} is missing on ${issues} ${parts.type} ${plural(issues, "record", "records")}`
          : `${label} missing on ${issues} ${plural(issues, "record", "records")}`;
      },
    },
    field_type_mismatch: {
      title: "Values of the wrong kind",
      one: "Value of the wrong kind",
      about: "A field holds a value its schema type does not accept.",
      hint: () => "Correct the value, or change the field's type in the schema.",
      variantNoun: ["field", "fields"],
      unit: ["value", "values"],
      row: inFields("value"),
    },
    // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- the server's issue code
    field_shape_mismatch: {
      title: "Lists where one value belongs",
      one: "List or single value mismatch",
      about: "A field holds a list where the schema expects one value, or the reverse.",
      hint: () => "Match the value to the field's shape, or change the schema.",
      variantNoun: ["field", "fields"],
      unit: ["value", "values"],
      row: inFields("value"),
    },
    wrong_target_type: {
      title: "Links to the wrong type",
      one: "Link to the wrong type",
      about: "A relation field links to a note of a type the schema does not allow there.",
      hint: () => "Link a note of the expected type, or widen the field's target.",
      variantNoun: ["field", "fields"],
      unit: ["link", "links"],
      row: inFields("link"),
    },
    inverse_mismatch: {
      title: "Links that disagree",
      one: "Links disagree",
      about: "Two records link to each other through paired fields, but only one side says so.",
      hint: () => "Update one side so both links agree.",
      variantNoun: ["field", "fields"],
      unit: ["pair", "pairs"],
      row: inFields("pair"),
    },
    broken_note_link: {
      title: "Broken note links",
      one: "Broken note link",
      about: "A link points to a note Rhizome could not find.",
      hint: () => "Check whether the target moved or needs a new note.",
      variantNoun: ["missing note", "missing notes"],
      unit: ["link", "links"],
      row: linksTo,
      advice: (count) => `Check whether the target moved before fixing all ${count} links.`,
    },
    broken_heading_link: {
      title: "Broken heading links",
      one: "Broken heading link",
      about: "A link names a heading its target note does not have.",
      hint: () => "Check whether the heading was renamed.",
      variantNoun: ["missing heading", "missing headings"],
      unit: ["link", "links"],
      row: linksTo,
    },
    broken_block_link: {
      title: "Broken block links",
      one: "Broken block link",
      about: "A link names a block ID its target note does not have.",
      hint: () => "Check whether the block was removed or its ID changed.",
      variantNoun: ["missing block", "missing blocks"],
      unit: ["link", "links"],
      row: linksTo,
    },
  }),
);

/** What a whole check covers, for codes without their own entry. */
const CHECKS = new Map<string, string>(
  Object.entries({
    ontology: "A note's type or fields do not match the vault schema.",
    broken_links: "A link points to something Rhizome could not find.",
    link_hygiene: "A link works but is written in a fragile or nonstandard way.",
    placeholder_links: "A link was left as a placeholder to fill in later.",
    identifiers: "A record identifier does not follow the vault's identifier rules.",
    fragile_external_link: "A link into another note's heading breaks if the heading changes.",
    orphan_block_ids: "A block ID that nothing links to.",
    views: "A saved view cannot load.",
    query_recipes: "A saved query cannot run.",
    code_anchors: "A code anchor no longer matches its source.",
    companion_docs: "A type's companion doc is missing or out of date.",
    frozen_scope_drift: "A frozen record changed after it was frozen.",
  }),
);

export function issueKind(check: string, code: string | null): IssueKind {
  const known = code ? KINDS.get(code) : undefined;

  if (known)
    return {
      foldBy: "issues",
      unit: ["finding", "findings"],
      advice: checkFirst(known.unit?.[0] ?? "finding"),
      ...known,
    };
  const title = humanize(code ?? check);

  return {
    title,
    one: title,
    about: CHECKS.get(check) ?? "",
    hint: () => "",
    variantNoun: ["case", "cases"],
    unit: ["finding", "findings"],
    foldBy: "issues",
    row: (label, issues) => `${issues} ${plural(issues, "finding", "findings")}: ${label}`,
    advice: checkFirst("finding"),
  };
}

/** One finding of `GET /api/v1/validation/diagnostics`, the fields the Briefing reads. */
export type Finding = {
  key: string;
  check: string;
  code: string | null;
  message: string;
  field: string | null;
  /** What a broken link points to. */
  target: string | null;
  /** The note it sits in; null for a finding about the vault. */
  path: string | null;
  line: number | null;
  /** The records it touches, by node ID. */
  nodes: readonly string[];
};

const text = (value: JsonValue | undefined) => (isString(value) && value ? value : null);

/** A page of diagnostics, in the server's order. */
export function parseFindings(json: JsonValue): Finding[] {
  const list = isJsonObject(json) && Array.isArray(json.diagnostics) ? json.diagnostics : [];

  return list.filter(isJsonObject).map((item, index) => {
    const { location } = item;

    return {
      key: text(item.issueKey) ?? String(index),
      check: text(item.check) ?? "",
      code: text(item.code),
      message: text(item.message) ?? "",
      field: text(item.field),
      target: text(item.target),
      path: text(item.primaryPath),
      line:
        isJsonObject(location) && location.unit === "line" && isNumber(location.start)
          ? location.start
          : null,
      nodes: Array.isArray(item.affectedNodeIds) ? item.affectedNodeIds.filter(isString) : [],
    };
  });
}

const fieldWords = (name: string) =>
  name
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/[_-]+/g, " ")
    .toLowerCase();

const BROKEN_LINKS = new Set(["broken_note_link", "broken_heading_link", "broken_block_link"]);

const article = (word: string) => (/^[aeiou]/i.test(word) ? "an" : "a");

/** A finding on one record: "Severity is missing", "The schema requires a severity on every bug." */
export function findingText(finding: Finding, typeLabel: string) {
  const kind = issueKind(finding.check, finding.code);

  if (finding.code === "missing_required_field" && finding.field) {
    // A nested path ("tasks.tasks.cost") names a field of the entries under it, not of the record.
    const path = finding.field.split(".").filter((part, index, all) => part !== all[index - 1]);
    const words = fieldWords(path.at(-1) ?? finding.field);
    const within = path.slice(0, -1).map(fieldWords).join(" › ");

    return {
      title: `${words.charAt(0).toUpperCase()}${words.slice(1)} is missing`,
      detail: within
        ? `The schema requires ${article(words)} ${words} on each entry in ${within}.`
        : `The schema requires ${article(words)} ${words} on every ${typeLabel.toLowerCase()}.`,
    };
  }

  if (BROKEN_LINKS.has(finding.code ?? "") && finding.target)
    return {
      title: kind.one,
      detail: finding.line
        ? `Line ${finding.line} links to “${finding.target}”, which does not exist.`
        : `A link to “${finding.target}” leads nowhere.`,
    };

  return { title: kind.one, detail: finding.message || kind.about };
}

/** One kind of finding on a record: said once, with each place it was found. */
export type FindingGroup = {
  title: string;
  /** What is wrong, and what settles it. */
  detail: string;
  /** Empty for a finding made once, whose `detail` says where. */
  places: readonly { key: string; text: string; line: number | null }[];
};

/** A record's findings, each kind once, in the order they were first made. */
export function findingGroups(findings: readonly Finding[], typeLabel: string): FindingGroup[] {
  const byTitle = new Map<string, Finding[]>();

  for (const finding of findings) {
    const { title } = findingText(finding, typeLabel);

    byTitle.set(title, [...(byTitle.get(title) ?? []), finding]);
  }

  return [...byTitle].map(([title, same]) => {
    const [first] = same;
    const kind = issueKind(first.check, first.code);
    const count = same.length;

    const words = (detail: string) => [detail, kind.hint(count)].filter(Boolean).join(" ");

    if (count === 1)
      return { title, detail: words(findingText(first, typeLabel).detail), places: [] };

    return {
      title:
        title === kind.one && kind.title !== kind.one
          ? `${count} ${kind.title.charAt(0).toLowerCase()}${kind.title.slice(1)}`
          : `${title} in ${count} places`,
      detail: words(kind.about),
      places: same.map(({ key, target, message, line }) => ({
        key,
        text: target ?? message,
        line,
      })),
    };
  });
}

/** Codes whose case already names all there is to say: the type, the field, or the target. */
const NAMED_BY_CASE = new Set(["unknown_declared_type", "missing_required_field"]);

/** A note behind one case of a check. */
export type CaseNote = {
  path: string;
  /** What its finding adds to the case's own title; null when that says it all. */
  detail: string | null;
  /** The line of its one finding. */
  line: number | null;
  findings: number;
};

/** The notes behind a case, each once, in the order they were found. */
export function caseNotes(findings: readonly Finding[], variant: string | null): CaseNote[] {
  const notes = new Map<string, Finding[]>();

  for (const finding of findings)
    if (finding.path) notes.set(finding.path, [...(notes.get(finding.path) ?? []), finding]);

  const listed = [...notes].map(([path, [first, ...more]]) => {
    const code = first.code ?? "";
    const said = NAMED_BY_CASE.has(code) || (BROKEN_LINKS.has(code) && first.target === variant);

    return {
      path,
      detail: said || more.length > 0 ? null : (first.target ?? (first.message || null)),
      line: more.length > 0 ? null : first.line,
      findings: more.length + 1,
    };
  });

  // A detail every note repeats is the case itself, which its title already names.
  const details = new Set(listed.flatMap(({ detail }) => detail ?? []));

  return listed.length > 1 && details.size === 1
    ? listed.map((note) => ({ ...note, detail: null }))
    : listed;
}
