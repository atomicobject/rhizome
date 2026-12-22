import type { ReactNode } from "react";

import { publicOntologyListItemRef } from "../api/client";
import type { OntologyAtlasResponse, OntologyNoteListItem, TypeFieldDoc } from "../api/types";
import { buildNoteWebHref } from "../lib/content";
import { humanizeName } from "../lib/labels";
import { useTypeAccentColor } from "../lib/typeAccent";
import { Leaf, LeafItem, type LeafProps, Mark, Section } from "./ledger";
import { notifyLocationChange } from "./locationStore";
import { type OpenNote, useNotePreviewTrigger } from "./notePreview/NoteLinkPreview";
import { buildNotesPath } from "./notesRoute";
import { PathText } from "./PathText";
import { buildOntologyPath } from "./ontologyRoute";
import { implementors, isRelation, ontologyEntries, referencesTo } from "./ontologyTypes";
import type { OntologyEntry } from "./ontologyTypes";
import { useTypeLabel } from "./typeLabels";

export const KIND_LABELS = {
  note: "Note",
  embedded: "Inside notes",
  interface: "Interface",
  section: "Section",
} as const;

/**
 * Identifiers and example values inside schema prose: IDs such as
 * EFF-2026-08-05-14-32, file names, paths, camelCase names, and backticked
 * code. Each renders as one unbreakable mono span, so a line never splits
 * one mid-token.
 */
const IDENTIFIER =
  /`[^`]+`|\b[A-Z][A-Z0-9]*-[\w-]*\d[\w-]*|[\w./-]*\.(?:html|md|ya?ml|json|go|tsx?)\b|\b[a-z]+[A-Z]\w*/g;

export function Prose({ text }: { text?: string }) {
  if (!text) return null;
  const parts: ReactNode[] = [];
  let last = 0;

  for (const match of text.matchAll(IDENTIFIER)) {
    const index = match.index ?? 0;

    const identifier = match[0].replace(/^`|`$/g, "");

    if (index > last) parts.push(text.slice(last, index));
    parts.push(
      // One too long for a narrow line has to break somewhere.
      <code key={index} className={identifier.length <= 32 ? "type-ident" : undefined}>
        {identifier}
      </code>,
    );
    last = index + match[0].length;
  }

  if (last < text.length) parts.push(text.slice(last));

  return <>{parts}</>;
}

/** Schema descriptions wrap at any width, so a line break in one is only a space. */
export function firstSentence(text = ""): string {
  return /^.*?[.!?](?=\s|$)/.exec(text.replace(/\s+/g, " "))?.[0] ?? text;
}

/** A type, linked to its page. */
export function TypeLink({ name }: { name: string }) {
  const typeLabel = useTypeLabel();
  const href = buildOntologyPath({ kind: "type", name });

  return (
    <a
      href={href}
      title={name}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        window.history.pushState({}, "", href);
        notifyLocationChange();
      }}
    >
      {typeLabel(name)}
    </a>
  );
}

/** What a field holds, at the end of its line: "Date time, required", or a list of a type. */
function FieldType({ field }: { field: TypeFieldDoc }) {
  const type = field.typeName;

  return (
    <>
      {isRelation(field) && type ? (
        <TypeLink name={type} />
      ) : (
        humanizeName(type || field.kind || "string")
      )}
      {field.list && " list"}
      {field.required && ", required"}
    </>
  );
}

/** One line per field: its name as people say it, the names files use, and what it holds. */
function FieldItem({ field }: { field: TypeFieldDoc }) {
  const { name = "", source } = field;
  const label = humanizeName(name);
  const values = field.enumValues ?? [];

  return (
    <LeafItem
      note={<FieldType field={field} />}
      detail={
        <>
          <Prose text={field.description} />
          {values.length > 0 && (
            <div className="type-field__values">
              {values.map((value) => (
                <code key={value}>{value}</code>
              ))}
            </div>
          )}
        </>
      }
    >
      <span className="type-field__name">{label}</span>
      {label.toLowerCase() !== name.toLowerCase() && <code>{name}</code>}
      {source && source !== name && (
        <span className="type-field__source">
          written as <code>{source}</code>
        </span>
      )}
    </LeafItem>
  );
}

function FieldList({ title, fields }: { title: string; fields: readonly TypeFieldDoc[] }) {
  if (fields.length === 0) return null;

  return (
    <Section title={title} count={fields.length} className="type-fields">
      <ul>
        {fields.map((field) => (
          <FieldItem key={field.name} field={field} />
        ))}
      </ul>
    </Section>
  );
}

const openNoteTarget: OpenNote = (target, mode) => {
  const href = buildNoteWebHref(target);

  if (mode === "beside") {
    window.open(href, "_blank", "noopener,noreferrer");

    return;
  }

  window.history.pushState({}, "", href);
  notifyLocationChange();
};

function Example({ note }: { note: OntologyNoteListItem }) {
  const target = publicOntologyListItemRef(note);
  const preview = useNotePreviewTrigger<HTMLAnchorElement>({ target, open: openNoteTarget });

  return (
    <LeafItem
      detail={<PathText path={note.path} />}
      note={note.hasIssues ? <span className="rz-failure">Has problems</span> : undefined}
    >
      <a
        className="type-example"
        {...preview.triggerProps}
        href={buildNoteWebHref(target)}
        onClick={preview.close}
      >
        {note.title || note.path}
      </a>
      {preview.preview}
    </LeafItem>
  );
}

function Codes({ values }: { values: readonly string[] }) {
  return (
    <ul className="type-codes">
      {values.map((value) => (
        <li key={value}>
          <PathText path={value} />
        </li>
      ))}
    </ul>
  );
}

const EXAMPLES = 6;

/**
 * A type of the ontology: what it is for, how a record is recognized, what it
 * holds, and what points at it. The list opens it beside its rows, and the
 * type's own page adds records read with `notes`.
 */
export function OntologyTypeLeaf({
  entry,
  atlas,
  notes,
  ...leaf
}: {
  entry: OntologyEntry;
  atlas: OntologyAtlasResponse | null;
  notes?: readonly OntologyNoteListItem[];
} & Pick<LeafProps, "actions" | "status" | "partial" | "onRetry">) {
  const { doc, name } = entry;
  const typeLabel = useTypeLabel();
  const accent = useTypeAccentColor(name);
  const fields = doc.fields ?? [];
  const members = entry.kind === "interface" ? implementors(ontologyEntries(atlas), name) : [];
  const references = referencesTo(atlas, name);
  const examples = (notes ?? []).slice(0, EXAMPLES);
  // Two starters can name the same document.
  const readWith = [...new Map(doc.companionDocs?.map((item) => [item.path, item])).values()];
  const records = `${entry.count.toLocaleString("en-US")} ${entry.count === 1 ? "record" : "records"}`;

  return (
    <Leaf
      {...leaf}
      className="type-leaf"
      what="this type"
      kind={
        <>
          <Mark kind="type" color={accent} label={KIND_LABELS[entry.kind]} showLabel />
          <code>{name}</code>
        </>
      }
      title={typeLabel(name)}
      lead={doc.description && <Prose text={doc.description} />}
      facts={[
        {
          label: "Records",
          // A section is part of its record, so it has none of its own.
          value:
            entry.kind === "section" ? null : entry.count ? (
              <a href={buildNotesPath({ kind: "type", typeName: name })}>{records}</a>
            ) : (
              "None yet"
            ),
        },
        {
          label: "Problems",
          value: entry.problems > 0 && (
            <span className="rz-failure">
              {entry.problems.toLocaleString("en-US")}{" "}
              {entry.problems === 1 ? "record fails" : "records fail"} validation
            </span>
          ),
        },
        {
          label: "Implements",
          value: doc.implements?.length ? (
            <span className="type-links">
              {doc.implements.map((parent) =>
                // Rhizome's own interfaces, such as Section, are not in the schema and have no page.
                atlas?.interfaces?.some((known) => known.name === parent) ? (
                  <TypeLink key={parent} name={parent} />
                ) : (
                  <span key={parent}>{typeLabel(parent)}</span>
                ),
              )}
            </span>
          ) : null,
        },
        { label: "Found in", value: doc.paths?.length ? <Codes values={doc.paths} /> : null },
        {
          label: "Recognized by",
          value: doc.matches?.length ? <Codes values={doc.matches} /> : null,
        },
        {
          label: "Read with",
          value: readWith.length ? (
            <ul className="type-codes">
              {readWith.map(({ path, purpose }) => (
                <li key={path}>
                  <a href={`/notes?note=${encodeURIComponent(path)}`}>{path}</a>
                  {purpose && <div className="rz-leaf-item-detail">{purpose}</div>}
                </li>
              ))}
            </ul>
          ) : null,
        },
      ]}
    >
      <div className="type-main">
        {entry.kind === "interface" && (
          <Section
            title="Implemented by"
            count={members.length || undefined}
            empty={members.length === 0 && "No type implements it yet."}
          >
            <ul>
              {members.map((member) => (
                <LeafItem
                  key={member.name}
                  note={member.count.toLocaleString("en-US")}
                  detail={<Prose text={firstSentence(member.doc.description)} />}
                >
                  <TypeLink name={member.name} />
                </LeafItem>
              ))}
            </ul>
          </Section>
        )}
        <FieldList title="Fields" fields={fields.filter((field) => !isRelation(field))} />
        <FieldList title="Relations" fields={fields.filter(isRelation)} />
        {fields.length === 0 && (
          <Section title="Fields" empty="The schema gives this type no fields of its own." />
        )}
      </div>
      <div className="type-side">
        {examples.length > 0 && (
          <Section
            title="Examples"
            controls={
              entry.count > examples.length && (
                <a className="rz-more" href={buildNotesPath({ kind: "type", typeName: name })}>
                  See all {entry.count.toLocaleString("en-US")}
                </a>
              )
            }
          >
            <ul>
              {examples.map((note) => (
                <Example key={note.path} note={note} />
              ))}
            </ul>
          </Section>
        )}
        {references.length > 0 && (
          <Section title="Referenced by" count={references.length}>
            <ul>
              {references.map(({ from, field }) => (
                <LeafItem
                  key={`${from}.${field.name}`}
                  note={<code>{field.name}</code>}
                  detail={<Prose text={field.description} />}
                >
                  <TypeLink name={from} />
                </LeafItem>
              ))}
            </ul>
          </Section>
        )}
      </div>
    </Leaf>
  );
}
