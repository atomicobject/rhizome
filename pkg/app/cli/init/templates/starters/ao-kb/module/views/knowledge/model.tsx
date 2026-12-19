/** The record page for every product-model kind: a shared structure (facts, connections,
 * what we know, open questions, authored fields) and a dedicated section for the kinds in
 * record/kinds.tsx. Data comes from the typed ontology through record/data.ts. */
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Fact,
  Facts,
  NoteLink,
  RecordPage,
  Section,
  embedded,
  graphql,
  sectionStatus,
  useMarkReady,
  useTypeDocs,
  useViewContext,
} from "@rhizome/kit";
import { refKey } from "./lib/knowledge.ts";
import { CODE_FIELD, codePath, entries, fieldRows, scalars } from "./lib/model.ts";
import { headlineOf, usePeople } from "./lib/lenses.ts";
import type { FieldLink, FieldRow, SourceValue, TypeSpec } from "./lib/model.ts";
import { readTypeSpecs } from "./data.tsx";
import { DateValue, ModelFreshness, Record, TraceLink } from "./parts.tsx";
import { FileLink } from "./evidence.tsx";
import { AOHandoff } from "./record-parts.tsx";
import { Incomplete } from "./site/data.tsx";
import {
  evidenceLinks,
  linksOf,
  readAsks,
  readClaims,
  readIndex,
  readOwn,
  val,
  vals,
} from "./record/data.ts";
import type { Asks, ModelIndex, Own } from "./record/data.ts";
import {
  Connections,
  OpenQuestions,
  WhatWeKnow,
  connections,
  headerFacts,
  kindLabel,
  openQuestions,
} from "./record/shared.tsx";
import type { Ctx } from "./record/shared.tsx";
import { KIND_SECTIONS } from "./record/kinds.tsx";
import "./knowledge.css";
import "./record/record.css";

const basename = (path: string) => path.split("/").pop() ?? path;
/** An authored key as a sentence-case label; the exact key stays in the title. */
const human = (key: string) => key.replace(/[_-]+/g, " ").replace(/^./, (c) => c.toUpperCase());
/** The first typed value that says what the record is. */
const LEAD = ["purpose", "statement", "description", "what", "q", "lede", "measure"];

/** Authored values as indented lines, in authored order. */
function lines(value: SourceValue | null | undefined, depth = 0): string[] {
  const pad = "  ".repeat(depth);
  if (!value) return [];
  if (value.kind === "object")
    return (value.entries ?? []).flatMap((e) =>
      e.value.kind === "object" || (e.value.kind === "array" && e.value.items?.length)
        ? [`${pad}${e.key}:`, ...lines(e.value, depth + 1)]
        : [`${pad}${e.key}: ${lines(e.value)[0] ?? ""}`],
    );
  if (value.kind === "array")
    return value.items?.length
      ? value.items.flatMap((item) => {
          const [first, ...rest] = lines(item, depth + 1);
          return [`${pad}- ${(first ?? "").trimStart()}`, ...rest];
        })
      : [`${pad}[]`];
  return [
    `${pad}${value.kind === "null" ? "null" : value.kind === "string" && /^\s|\s$|^$/.test(value.scalar ?? "") ? JSON.stringify(value.scalar) : value.scalar}`,
  ];
}

function Value({ row }: { row: FieldRow }) {
  if (!row.atoms)
    return row.value.kind === "object" || row.value.kind === "array" ? (
      <pre className="ak-value">{lines(row.value).join("\n")}</pre>
    ) : (
      <>{lines(row.value)[0]}</>
    );
  const atom = (a: NonNullable<FieldRow["atoms"]>[number]) =>
    a.target ? (
      <>
        <Record record={{ ref: a.target.ref, path: a.target.key, title: a.target.title }} />{" "}
        <span className="ak-key">{a.text}</span>
      </>
    ) : (
      <>
        <span className="ak-key">{a.text}</span>{" "}
        <span className={a.state === "wildcard" ? "ak-state" : "ak-state ak-state-risk"}>
          {a.state === "wildcard"
            ? "Wildcard: every record"
            : "Not resolved: missing, ambiguous, or in another product"}
        </span>
      </>
    );
  return row.value.kind === "array" ? (
    <ol className="ak-ordered">
      {row.atoms.map((a, i) => (
        <li key={i}>{atom(a)}</li>
      ))}
    </ol>
  ) : (
    atom(row.atoms[0] ?? { text: "" })
  );
}

/** Every authored field, with reference values linked, and the authored source. */
function AuthoredFields({ own, spec, open }: { own: Own; spec?: TypeSpec; open: boolean }) {
  const links = Object.fromEntries(
    Object.entries(own.fields).map(([name, f]) => [name, f.links as FieldLink[]]),
  );
  const rows = fieldRows(own.source?.value, spec, links);
  const file = basename(own.ref.notePath);
  const address = own.source?.address;
  return (
    <details className="ak-r-fold" open={open}>
      <summary>
        All authored fields <span className="ak-key">{rows.length}</span>
      </summary>
      <dl className="ak-facts">
        {rows.map((row) => (
          <div key={row.key} className="ak-fact">
            <dt title={row.key}>{human(row.key)}</dt>
            <dd>
              <Value row={row} />
            </dd>
          </div>
        ))}
      </dl>
      <p className="ak-r-meta">
        Authored in <FileLink path={own.ref.notePath}>{file}</FileLink>
        {address && <span className="ak-key"> › {address}</span>}
        {own.updatedAt && (
          <>
            {" "}
            · file changed <DateValue value={own.updatedAt} />
          </>
        )}
      </p>
      <pre className="ak-value ak-source-value" aria-label={`Authored value of ${own.title}`}>
        {lines(own.source?.value).join("\n")}
      </pre>
    </details>
  );
}

/** The paths a record names in `implements`. Text paths, not model relationships: each opens only
 * where a file exists at exactly that path, and Trace does not count them. */
function CodePaths({ own }: { own: Own }) {
  const code = scalars(entries(own.source?.value).find((e) => e.key === CODE_FIELD)?.value).map(
    (text) => ({ text, path: codePath(text) }),
  );
  const checked = code.filter((c) => c.path);
  const reads = checked.map(
    (c, i) => `c${i}: node(ref: ${JSON.stringify(`code:${c.path}`)}) { __typename }`,
  );
  const found = useQuery({
    queryKey: ["ao-kb", "code-paths", checked.map((c) => c.path)],
    enabled: checked.length > 0,
    queryFn: () =>
      graphql<Record<string, { __typename: string } | null>>(`{ ${reads.join("\n")} }`),
  });
  if (!code.length) return null;
  return (
    <Section
      title="Referenced code paths"
      count={code.length}
      caption={`Recorded in ${CODE_FIELD}. These are text paths, not model relationships, so Trace does not count them.`}
      status={checked.length ? sectionStatus(found) : undefined}
      what="code paths"
    >
      {() => (
        <ul className="ak-r-items">
          {code.map((c, i) => {
            const exists = !!c.path && !!found.data?.[`c${checked.indexOf(c)}`];
            return (
              <li key={i} className="ak-r-item">
                <span className="ak-r-item-main">
                  {exists ? (
                    <FileLink path={c.path!}>
                      <span className="ak-key">{c.text}</span>
                    </FileLink>
                  ) : (
                    <span className="ak-key">{c.text}</span>
                  )}
                </span>
                <span className="ak-r-item-note">
                  {exists ? "In this repository" : "Not available in this repository"}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </Section>
  );
}

const stem = (path: string) => basename(path).replace(/\.md$/, "");
/** The words that created the record (a follow-up's quote), who said them, when, and the source
 * note they came from. `source` is a source note's file name, so it is matched against the sources. */
function Said({ own }: { own: Own }) {
  const quote = val(own, "quote"),
    slug = val(own, "source");
  const by = val(own, "said_by"),
    on = val(own, "said_on");
  const linked = linksOf(own, "source").find((l) => l.ref)?.ref?.notePath;
  const sources = useQuery({
    queryKey: ["ao-kb", "record-sources"],
    enabled: !!slug && !linked,
    queryFn: () =>
      graphql<{ source: { path: string; title: string; name?: string | null }[] }>(`
        {
          source(first: 5000) {
            path
            title
            name
          }
        }
      `),
  });
  const found = sources.data?.source.find((s) => s.path === linked || stem(s.path) === slug);
  const path = linked ?? found?.path;
  if (!quote && !slug) return null;
  return (
    <figure className="ak-r-said">
      {quote && <blockquote>“{quote}”</blockquote>}
      <figcaption>
        {[by, on].filter(Boolean).length > 0 && (
          <>
            {by}
            {by && on && ", "}
            {on && <DateValue value={on} />}
          </>
        )}
        {slug && (
          <>
            {(by || on) && " · "}
            {path ? (
              <NoteLink path={path}>{found?.name || found?.title || slug}</NoteLink>
            ) : (
              <span className="ak-key">{slug}</span>
            )}
          </>
        )}
      </figcaption>
    </figure>
  );
}

function Body({
  own,
  index,
  asks,
  spec,
  label,
  claims,
  claimsStatus,
  headline,
}: {
  own: Own;
  index: ModelIndex;
  asks: Asks;
  spec?: TypeSpec;
  label: (typeName: string) => string;
  claims?: Awaited<ReturnType<typeof readClaims>>;
  claimsStatus: ReturnType<typeof sectionStatus>;
  /** The record's own words, when they stand in for an identifier title. */
  headline?: string;
}) {
  const ctx: Ctx = { own, index, asks, label, token: tokenOf(own, spec) };
  const Kind = KIND_SECTIONS[own.kind];
  // The page title already says it when the record goes by its own words.
  const lead = LEAD.map((path) => val(own, path)).find(
    (v) => v && v !== headline && v !== own.title,
  );
  const note = val(own, "note");
  const said = !!(val(own, "quote") || val(own, "source"));
  // Sections with nothing in them do not lead the page; one line at the end names them.
  const open = openQuestions(ctx, claims?.closed);
  const questionStatus = open.claimIds.length ? claimsStatus : undefined;
  const incomplete = claims?.incomplete.length;
  const has = {
    connections: connections(ctx).length > 0,
    claims: evidenceLinks(own).length > 0,
    questions: open.claimIds.length > 0 || open.scope.length > 0,
  };
  const none = [
    !has.connections && "connections",
    !has.claims && "supporting claims",
    !has.questions && "open questions",
  ].filter(Boolean);
  return (
    <div className="ak-r-body">
      <ModelFreshness />
      {(lead || note) && (
        <div className="ak-r-intro">
          {lead && <p className="ak-r-lead">{lead}</p>}
          {note && <p className="ak-r-note">{note}</p>}
        </div>
      )}
      {!embedded && own.readOnlyReason && <p className="ak-footnote">{own.readOnlyReason}</p>}
      <Said own={own} />
      {Kind && <Kind ctx={ctx} />}
      {has.connections && <Connections ctx={ctx} />}
      {has.claims && <WhatWeKnow own={own} claims={claims?.byPath} status={claimsStatus} />}
      {incomplete && claims ? <Incomplete site={claims} /> : has.questions && (
        <OpenQuestions ctx={ctx} open={open} claims={claims?.byTitle} status={questionStatus} />
      )}
      {none.length > 0 && (
        <p className="ak-r-meta">
          No {none.join(none.length > 2 ? ", " : " or ").replace(/, ([^,]*)$/, " or $1")} recorded
          for this record.
        </p>
      )}
      <CodePaths own={own} />
      <AuthoredFields own={own} spec={spec} open={!Kind && !said} />
      <AOHandoff subject={`"${own.title}" (${own.ref.notePath})`} />
    </div>
  );
}

/** `kind:key`, how questions and scope calls name a record. */
function tokenOf(own: Own, spec?: TypeSpec) {
  const keyField = spec?.keyField ?? "id";
  const key =
    keyField === "id"
      ? own.aoValue
      : own.source?.value?.entries?.find((e) => e.key === keyField)?.value.scalar;
  return `${own.kind}:${key ?? own.title}`;
}

export default function ModelRecordPage() {
  const context = useViewContext();
  const key = context.kind === "node" ? refKey(context.ref) : "";
  const typeName = context.kind === "node" ? (context.ref.typeName ?? context.type) : "";
  const own = useQuery({
    queryKey: ["ao-kb", "model-own", typeName, key],
    enabled: !!key && !!typeName,
    queryFn: () => readOwn(typeName, key),
  });
  // Its own key: the frame's pages share one query cache, and System's map keeps "model-graph".
  const index = useQuery({ queryKey: ["ao-kb", "record-index"], queryFn: readIndex });
  const asks = useQuery({ queryKey: ["ao-kb", "model-asks"], queryFn: readAsks });
  const spec = useQuery({
    queryKey: ["ao-kb", "type-spec", typeName],
    enabled: !!typeName,
    queryFn: () => readTypeSpecs([typeName]),
  });
  const ready = own.data && index.data && asks.data;
  // Claims wait on the record (its evidence links) and the questions that name it.
  const wanted = useMemo(() => {
    if (!own.data || !index.data || !asks.data) return undefined;
    const ctx = {
      own: own.data,
      index: index.data,
      asks: asks.data,
      label: kindLabel,
      token: tokenOf(own.data, spec.data?.[typeName]),
    };
    return {
      paths: evidenceLinks(own.data).flatMap((l) => (l.ref ? [l.ref.notePath] : [])),
      claimIds: openQuestions(ctx).claimIds,
      types: [typeName, ...new Set(connections(ctx).map((c) => c.rec.typeName))],
    };
  }, [own.data, index.data, asks.data, spec.data, typeName]);
  const claims = useQuery({
    queryKey: ["ao-kb", "model-claims", wanted?.paths, wanted?.claimIds],
    enabled: !!wanted,
    queryFn: () => readClaims(wanted!.paths, wanted!.claimIds),
  });
  const types = useMemo(() => wanted?.types ?? [typeName], [wanted, typeName]);
  const docs = useTypeDocs(types).docs;
  const label = (t: string) => docs[t]?.label ?? kindLabel(t);
  const markReady = useMarkReady();
  useEffect(() => {
    if (ready && claims.data) markReady();
  }, [ready, claims.data, markReady]);

  const record = own.data;
  const incomplete = [...new Set([...(index.data?.partial ?? []), ...(asks.data?.incomplete ?? [])])];
  // A title that is only an identifier gives way to the record's own words; the ID stays in the facts line.
  const headline = record ? headlineOf(record.title, (field) => val(record, field)) : undefined;
  const people = usePeople();
  const facts = record ? headerFacts(record, people) : [];
  const products = record?.products ?? [];
  return (
    <main className="ak-page ak-r-page">
      {/* A model record can be titled by a sentence (a follow-up's text, a requirement's
          statement), so the title wraps instead of being cut off. */}
      <RecordPage
        wrapTitle
        kind={<span className="ak-r-kindtag">{label(typeName)}</span>}
        title={headline ?? record?.title ?? ""}
        status={sectionStatus(own, index, asks, spec)}
        what="model record"
        actions={
          record && (
            <TraceLink record={{ ref: record.ref, path: record.key, title: record.title }} />
          )
        }
        facts={
          record && (
            <Facts
              note={
                <>
                  <span className="ak-key">
                    {record.aoValue ??
                      tokenOf(record, spec.data?.[typeName]).split(":").slice(1).join(":")}
                  </span>{" "}
                  <span className="ak-r-kind">in {basename(record.ref.notePath)}</span>
                </>
              }
            >
              {facts.map((f) => (
                <Fact key={f.label} value={f.value} tone={f.tone}>
                  {f.label}
                </Fact>
              ))}
              {products.length > 0 && (
                <Fact value={products.join(", ")}>
                  {products.length === 1 ? "product" : "products"}
                </Fact>
              )}
            </Facts>
          )
        }
        partial={
          incomplete.length
            ? `Not every model record was read (${incomplete.join(", ")}); connections and questions may be incomplete.`
            : undefined
        }
      >
        {() =>
          record && index.data && asks.data ? (
            <Body
              own={record}
              index={index.data}
              asks={asks.data}
              spec={spec.data?.[typeName]}
              label={label}
              claims={claims.data}
              claimsStatus={sectionStatus(claims)}
              headline={headline}
            />
          ) : (
            <p>No model record at {key || "this location"}.</p>
          )
        }
      </RecordPage>
    </main>
  );
}
