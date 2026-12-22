import { Braces } from "lucide-react";
import { useState } from "react";

import { isJsonObject, isString } from "../api/parse";
import type { OntologyEditSessionResponse, TypeDoc, TypeFieldDoc } from "../api/types";
import { displayTitle, enumLabel, humanizeName } from "../lib/labels";
import { sendToChatPane } from "./ChatDrawer";
import { Ask, Band, Leaf, LeafAction, type LeafFact, Ledger } from "./ledger";
import { TypeDot, type TypeColor } from "./CollectionMark";
import { recordsNamed, type TypeLabelFn, useTypeLabel } from "./typeLabels";
import { useOntologyTypeMetadataQuery } from "./useNotesQueries";

/**
 * A type with no records: what one is for, what it records, and how one gets
 * made, all from the schema. The leaf holds the guidance, so on a narrow page
 * a button opens it.
 */
export function ConfiguredViewEmpty({
  typeName,
  session,
  typeColor,
}: {
  typeName: string;
  session: OntologyEditSessionResponse | null | undefined;
  typeColor: TypeColor;
}) {
  const typeLabel = useTypeLabel();
  const query = useOntologyTypeMetadataQuery(typeName, session ?? null);
  const [reading, setReading] = useState(false);
  const type = query.data?.type;
  const one = typeLabel(typeName);
  const many = recordsNamed(typeName, typeLabel);

  return (
    <Ledger
      className="configured-view__none"
      label={`What a ${one.toLowerCase()} records`}
      what={`the ${one.toLowerCase()} schema`}
      columns={[{}]}
      selection={{
        ids: [],
        selected: typeName,
        reading,
        select: () => {},
        close: () => setReading(false),
      }}
      answer={
        <div className="configured-view__none-lead rz-grid">
          <h2>No {many} yet</h2>
          {type?.description && <p>{displayTitle(type.description)}</p>}
          <button type="button" className="rz-text-button" onClick={() => setReading(true)}>
            How one is made
          </button>
        </div>
      }
      leaf={
        type && (
          <Leaf
            kind={
              <>
                <TypeDot typeName={typeName} typeColor={typeColor} />
                How one is made
              </>
            }
            title={howMade(type, one)}
            sentence
            facts={guidance(type)}
            actions={
              <>
                <LeafAction
                  icon={<Braces aria-hidden />}
                  href={`/ontology/type/${encodeURIComponent(typeName)}`}
                >
                  Open schema
                </LeafAction>
                <Ask
                  label="Ask an agent to look for some"
                  text={`There are no ${many} here yet. Look through this repository for some worth recording, and list them for me before you write any.\n\n`}
                  send={sendToChatPane}
                />
              </>
            }
          />
        )
      }
    >
      {type && <Fields type={type} typeLabel={typeLabel} />}
    </Ledger>
  );
}

/** A list this short leaves most of its window for what its type is about. */
export const SHORT_LIST = 3;

/**
 * Under a type's only few records: what they are, how to write one, and what
 * each one records. It uses what the type's own page has read, so a view that
 * lists some of the type's records elsewhere goes without.
 */
export function ConfiguredViewAbout({
  typeName,
  session,
}: {
  typeName: string;
  session: OntologyEditSessionResponse | null | undefined;
}) {
  const typeLabel = useTypeLabel();
  const type = useOntologyTypeMetadataQuery(typeName, session ?? null, false).data?.type;

  if (!type) return null;

  return (
    <>
      <div role="row" className="configured-view__none-lead configured-view__about rz-grid">
        <div role="cell">
          <h2>About {recordsNamed(typeName, typeLabel)}</h2>
          {type.description && <p>{displayTitle(type.description)}</p>}
          <p>{displayTitle(type.authoring) || writtenHow(type, typeLabel(typeName))}</p>
        </div>
      </div>
      <Fields type={type} typeLabel={typeLabel} />
    </>
  );
}

/** `howMade`, naming the place where there is one. */
const writtenHow = (type: TypeDoc, label: string) =>
  type.role === "NOTE" && type.paths?.length
    ? `A note saved in ${oneOf(type.paths)} becomes one.`
    : `${howMade(type, label)}.`;

function Fields({ type, typeLabel }: { type: TypeDoc; typeLabel: TypeLabelFn }) {
  // What links here is read from the other side; nobody writes it down.
  const fields = (type.fields ?? []).filter(
    ({ kind }) => kind !== "reverse" && kind !== "neighbor",
  );

  return (
    fields.length > 0 && (
      <>
        <Band
          title="What each one records"
          count={fields.length === 1 ? "1 field" : `${fields.length} fields`}
        />
        {fields.map((field) => (
          <div key={field.name} role="row" className="configured-view__none-field rz-grid">
            <div role="cell" />
            <div role="cell">{humanizeName(field.name ?? "")}</div>
            <div role="cell">{displayTitle(field.summary) || holds(field, typeLabel)}</div>
            <div role="cell">{field.required ? "Required" : ""}</div>
          </div>
        ))}
      </>
    )
  );
}

/** What a field holds, for one the schema does not describe. */
export function holds(field: TypeFieldDoc, typeLabel: TypeLabelFn): string {
  const values = field.enum?.values?.map((value) => enumLabel(value.name ?? "", value.label)) ?? [];

  if (values.length > 0) return oneOf(values.map((value, at) => (at ? lowerFirst(value) : value)));

  if (field.kind === "section" && !field.list) return "A section of the note";

  const linked = ["link", "reverse", "section", "neighbor"].includes(field.kind ?? "");

  if (linked) {
    const label = typeLabel(field.typeName, field.list);

    return field.list ? `Any number of ${label.toLowerCase()}` : `One ${label.toLowerCase()}`;
  }

  const word = WORDS.get(field.typeName ?? "") ?? "Text";

  return field.list ? `${word}, any number of values` : word;
}

const WORDS = new Map([
  ["Boolean", "Yes or no"],
  ["Date", "A date"],
  ["DateTime", "A date and time"],
  ["Float", "A number"],
  ["Int", "A number"],
  ["URL", "A web address"],
]);

const oneOf = (words: string[]) =>
  words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} or ${words.at(-1)}`;

/** Lower-cases a word that starts a label, and leaves an acronym alone. */
const lowerFirst = (text: string) =>
  /^[A-Z][A-Z0-9]/.test(text) ? text : text.charAt(0).toLowerCase() + text.slice(1);

/** One sentence on what turns text in the vault into a record of this type. */
export function howMade(type: TypeDoc, label: string) {
  const name = label.toLowerCase();
  const source = type.annotations?.source;

  if (isJsonObject(source)) {
    const item = source.shape === "CHECKBOX_ITEM" ? "checkbox" : "list item";

    if (isString(source.marker) && source.marker)
      return `A ${item} tagged ${source.marker} becomes one`;
  }

  if (type.role === "INTERFACE") return "Several kinds of note count as one";

  if (type.role !== "NOTE") return `Each ${name} is written inside a note`;

  return type.paths?.length
    ? "A note saved in the right place becomes one"
    : `Each ${name} is a note of its own`;
}

function guidance(type: TypeDoc): LeafFact[] {
  const written = isJsonObject(type.annotations?.source)
    ? type.annotations.source.paths
    : undefined;

  const paths = type.paths ?? (Array.isArray(written) ? written.filter(isString) : []);

  return [
    { label: "What it is for", value: displayTitle(type.meaning) },
    { label: "Changing one", value: displayTitle(type.authoring) },
    { label: "For agents", value: displayTitle(type.agentImplications) },
    {
      label: type.role === "NOTE" ? "Saved in" : "Written in",
      value: paths.length > 0 && (
        <span className="configured-view__none-paths">
          {paths.map((path) => (
            <code key={path}>{path}</code>
          ))}
        </span>
      ),
    },
  ];
}
