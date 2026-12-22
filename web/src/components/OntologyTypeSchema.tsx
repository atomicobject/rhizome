import { isJsonObject, type JsonObject, type JsonValue } from "../api/parse";
import type { EnumDoc, EnumValueDoc, TypeDoc, TypeFieldDoc } from "../api/types";
import { humanizeName } from "../lib/labels";
import { Leaf, type LeafFact, type LeafProps, Section } from "./ledger";
import { Markdown } from "./markdown/Markdown";

/** The whole schema of a type as authored: its directives, its guidance, and every field and enum. */
export function SchemaPanel({
  type,
  title,
  ...leaf
}: { type: TypeDoc; title: string } & Pick<LeafProps, "status" | "partial" | "onRetry">) {
  const enums = type.enums ?? [];
  const fields = type.fields ?? [];

  const directives = Object.entries(type.annotations ?? {}).flatMap(([name, args]) =>
    name === "guidance" ? [] : [{ name, args: isJsonObject(args) ? args : {} }],
  );

  return (
    <Leaf
      {...leaf}
      what="this type"
      className="type-schema"
      title={title}
      kind={
        <code>
          {type.role?.toLowerCase() === "interface" ? "interface" : "type"} {type.name}
          {type.implements?.length ? ` implements ${type.implements.join(" & ")}` : ""}
        </code>
      }
      lead={type.summary?.trim() || type.description}
      facts={[
        ...guidanceFacts(type),
        ...typeFacts(type),
        { label: "Directives", value: directives.length > 0 && <Directives list={directives} /> },
      ]}
    >
      <Section
        title="Fields"
        count={fields.length || undefined}
        empty={fields.length === 0 && "The schema gives this type no fields of its own."}
      >
        <ul className="schema-list">
          {fields.map((field) => (
            <SchemaField key={field.name} field={field} />
          ))}
        </ul>
      </Section>
      {enums.length > 0 && (
        <Section title="Enums" count={enums.length}>
          <ul className="schema-list">
            {enums.map((enumDoc) => (
              <SchemaEnum key={enumDoc.name} enumDoc={enumDoc} />
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}

/** What the schema tells people and agents beyond the one-line summary. */
function guidanceFacts(doc: TypeDoc | TypeFieldDoc | EnumDoc | EnumValueDoc): LeafFact[] {
  return [
    { label: "Meaning", value: guidance(doc.meaning) },
    { label: "Authoring", value: guidance(doc.authoring) },
    { label: "For agents", value: guidance(doc.agentImplications) },
  ];
}

const guidance = (text?: string) => text?.trim() && <Markdown>{text}</Markdown>;

function Codes({ values }: { values?: readonly string[] }) {
  return (
    <ul className="type-codes">
      {values?.map((value) => (
        <li key={value}>
          <code>{value}</code>
        </li>
      ))}
    </ul>
  );
}

function typeFacts(type: TypeDoc): LeafFact[] {
  const settings = [
    { name: "role", value: type.role },
    { name: "semantics", value: type.semantics },
    { name: "locator", value: type.locator },
    { name: "property case", value: type.propertyCase },
    { name: "key field", value: type.keyField },
  ].flatMap(({ name, value }) => (value ? [{ name, value }] : []));

  return [
    {
      label: "Settings",
      value: settings.length > 0 && (
        <span className="schema-settings">
          {settings.map(({ name, value }) => (
            <span key={name}>
              {name} <code>{value}</code>
            </span>
          ))}
        </span>
      ),
    },
    {
      label: "Labels",
      value: [type.label, type.pluralLabel].filter(Boolean).join(", "),
    },
    {
      label: "Color",
      value: type.color && (
        <span className="schema-color">
          <span style={{ background: type.color }} />
          <code>{type.color}</code>
        </span>
      ),
    },
    { label: "Paths", value: type.paths?.length ? <Codes values={type.paths} /> : null },
    { label: "Matches", value: type.matches?.length ? <Codes values={type.matches} /> : null },
  ];
}

type SchemaDirective = { name: string; args: JsonObject };

/** Directives as the schema writes them: `@field(source: "created-at")`. */
function Directives({ list }: { list: readonly SchemaDirective[] }) {
  return (
    <ul className="type-codes">
      {list.map(({ name, args }) => {
        const entries = Object.entries(args).flatMap(([key, value]) =>
          value === undefined || value === null || value === "" ? [] : [{ key, value }],
        );

        return (
          <li key={name}>
            <code>
              <span className="schema-directive">@{name}</span>
              {entries.length > 0 && (
                <>
                  (
                  {entries.map(({ key, value }, index) => (
                    <span key={key}>
                      {index > 0 && ", "}
                      {key}: <span>{formatDirectiveValue(value)}</span>
                    </span>
                  ))}
                  )
                </>
              )}
            </code>
          </li>
        );
      })}
    </ul>
  );
}

function formatDirectiveValue(value: JsonValue): string {
  if (Array.isArray(value)) return `[${value.map(formatDirectiveValue).join(", ")}]`;

  return JSON.stringify(value);
}

function fieldSignatureType(field: TypeFieldDoc): string {
  const inner = field.typeName || "?";
  const base = field.list ? `[${inner}]` : inner;

  return field.required ? `${base}!` : base;
}

/** The facts of a field or an enum value, in the leaf's own two columns. */
function Facts({ facts }: { facts: readonly LeafFact[] }) {
  const shown = facts.filter((fact) => fact.value);

  return shown.length > 0 ? (
    <dl className="schema-guidance">
      {shown.map(({ label, value }, index) => (
        <div key={index}>
          <dt>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  ) : null;
}

function SchemaField({ field }: { field: TypeFieldDoc }) {
  const directives = collectFieldDirectives(field);
  const values = field.enum?.values ?? [];

  return (
    <li>
      <div className="schema-signature">
        <code>
          <strong>{field.name}</strong>: {fieldSignatureType(field)}
        </code>
        {field.kind && <span className="rz-leaf-item-note">{humanizeName(field.kind)}</span>}
        <Directives list={directives} />
        {values.length > 0 && (
          <div className="type-field__values">
            {values.map((value) => (
              <code key={value.name}>{value.name}</code>
            ))}
          </div>
        )}
      </div>
      <div>
        {field.summary?.trim() || field.description}
        <Facts facts={guidanceFacts(field)} />
      </div>
    </li>
  );
}

function collectFieldDirectives(field: TypeFieldDoc): SchemaDirective[] {
  const out: SchemaDirective[] = [];
  const seen = new Set<string>();
  const fromAnnotations = field.annotations ?? {};

  for (const [name, args] of Object.entries(fromAnnotations)) {
    if (name === "guidance") continue;
    out.push({ name, args: isJsonObject(args) ? args : {} });
    seen.add(name);
  }

  // Synthesize directive summaries from typed columns when annotations are absent.
  if (field.kind === "link" && !seen.has("link")) {
    const args: JsonObject = {};

    if (field.direction) args.direction = field.direction;

    if (field.inverse) args.inverse = field.inverse;
    out.push({ name: "link", args });
  }

  if (field.kind === "reverse" && !seen.has("reverse")) {
    out.push({ name: "reverse", args: field.reverseField ? { field: field.reverseField } : {} });
  }

  if (field.kind === "neighbor" && !seen.has("neighbors")) {
    const args: JsonObject = {};

    if (field.direction) args.direction = field.direction;

    if (field.scope) args.scope = field.scope;

    if (field.includeBodyLinks) args.includeBodyLinks = true;

    if (field.includeBacklinks) args.includeBacklinks = true;
    out.push({ name: "neighbors", args });
  }

  if (field.kind === "section" && !seen.has("section")) {
    const args: JsonObject = {};

    if (field.sectionHeading) args.heading = field.sectionHeading;

    if (field.sectionLevel) args.level = field.sectionLevel;

    if (field.sectionRequired) args.required = true;

    if (field.sectionDisplay) args.display = field.sectionDisplay;
    out.push({ name: "section", args });
  }

  if (
    (field.kind === "scalar" || field.kind === "field") &&
    !seen.has("field") &&
    (field.source || field.sourceKind)
  ) {
    const args: JsonObject = {};

    if (field.source) args.source = field.source;

    if (field.sourceKind) args.sourceKind = field.sourceKind;

    if (field.sourceAliases?.length) args.aliases = field.sourceAliases;
    out.push({ name: "field", args });
  }

  if (field.semantics && !seen.has("semantics")) {
    out.push({ name: "semantics", args: { kind: field.semantics } });
  }

  if (isJsonObject(field.policy) && !seen.has("policy")) {
    out.push({ name: "policy", args: field.policy });
  }

  return out;
}

function SchemaEnum({ enumDoc }: { enumDoc: EnumDoc }) {
  return (
    <>
      <li>
        <div className="schema-signature">
          <code>
            enum <strong>{enumDoc.name}</strong>
          </code>
        </div>
        <div>
          {enumDoc.summary}
          <Facts facts={guidanceFacts(enumDoc)} />
        </div>
      </li>
      {(enumDoc.values ?? []).map((value) => (
        <li key={value.name} className="schema-enum-value">
          <div className="schema-signature">
            <code>{value.name}</code>
          </div>
          <div>
            {value.summary}
            <Facts facts={guidanceFacts(value)} />
          </div>
        </li>
      ))}
    </>
  );
}
