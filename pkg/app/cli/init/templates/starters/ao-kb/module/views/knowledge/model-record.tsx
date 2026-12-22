// One reading of a model record, used twice: the leaf beside any list that names it, and its own
// page (model.tsx). `describe` says what the record is, what is missing from it, and the parts it
// has; what a part names is another record, with a leaf of its own.
import { useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Diagram,
  Flag,
  Leaf,
  LeafAction,
  Mark,
  graphql,
  sectionStatus,
  useTypeDocs,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { FileCode, FileText, ListTree, Waypoints } from "lucide-react";
import { readTypeSpecs } from "./data.tsx";
import { KindMark, TypeMark } from "./leaves.tsx";
import { POSITIONAL, isPositional, name, refKey } from "./lib/knowledge.ts";
import { plural, sentence } from "./lib/labels.ts";
import { headlineOf, inWords, isId, lensOf, usePeople } from "./lib/lenses.ts";
import type { People } from "./lib/lenses.ts";
import {
  CODE_FIELD,
  codePath,
  entries,
  fieldRows,
  isOpenFollowUpStatus,
  kindOf,
  scalars,
} from "./lib/model.ts";
import type { FieldLink, FieldRow, SourceValue, TypeSpec } from "./lib/model.ts";
import { shortDate } from "./lib/replacements.ts";
import { NoteLeaf, REQUESTS_ROW, RequestsLeaf } from "./note-page.tsx";
import { DateValue, FileLink, useFreshnessNote } from "./parts.tsx";
import {
  evidenceLinks,
  findByKey,
  linksOf,
  readAsks,
  readClaims,
  readIndex,
  readOwn,
  targets,
  val,
} from "./record/data.ts";
import type { Claim, Own, Rec } from "./record/data.ts";
import { KINDS } from "./record/kinds.tsx";
import { part, recLine } from "./record/kind-parts.tsx";
import type { Ctx, Fact, Line, Part } from "./record/kind-parts.tsx";
import {
  RecLink,
  connWords,
  connections,
  connectionsChart,
  headerFacts,
  kindLabel,
  openQuestions,
} from "./record/shared.tsx";
import type { Ref } from "./lib/knowledge.ts";

const basename = (path: string) => path.split("/").pop() ?? path;
const stem = (path: string) => basename(path).replace(/\.md$/, "");

// ---- Marks

/** A colour for each perspective the model is read by, so a list of mixed kinds sorts by eye. */
const LENS_COLOR: Record<string, string> = {
  automation: "var(--type-5)",
  records: "var(--type-3)",
  integrations: "var(--type-1)",
  people: "var(--type-2)",
  scope: "var(--type-4)",
};
/** A model record's mark: a box for something owed, a diamond for something to decide, and
 * otherwise a dot in its perspective's colour. */
export function ModelMark({ kind, status }: { kind: string; status?: string | null }) {
  const label = [sentence(kind), status && sentence(status).toLowerCase()]
    .filter(Boolean)
    .join(", ");
  if (kind === "follow-up")
    return (
      <Mark
        kind="commitment"
        fill={status === "dropped" ? "dashed" : isOpenFollowUpStatus(status) ? "ring" : "done"}
        label={label}
      />
    );
  if (["question", "scope-question", "decision", "concern"].includes(kind))
    return (
      <Mark
        kind="decision"
        fill={
          /^(settled|resolved|decided|accepted|answered|closed)$/.test(status ?? "")
            ? "done"
            : "ring"
        }
        label={label}
      />
    );
  return (
    <Mark kind="type" color={LENS_COLOR[lensOf(kind).id] ?? "var(--text-faint)"} label={label} />
  );
}

// ---- What a record says

export type Description = {
  own: Own;
  kind: string;
  key: string;
  mark: ReactNode;
  title: string;
  /** The title is a sentence someone said or asked, not a thing's name. */
  isSentence: boolean;
  lead?: string;
  note?: string;
  missing: string[];
  quote?: { text: string; by?: string; on?: string };
  facts: Fact[];
  parts: Part[];
};

type Claims = Awaited<ReturnType<typeof readClaims>>;
type Said = { path?: string; title?: string; slug?: string };

/** `kind:key`, how questions and scope calls name a record. */
function tokenOf(own: Own, spec?: TypeSpec) {
  const keyField = spec?.keyField ?? "id";
  const key =
    keyField === "id"
      ? own.aoValue
      : own.source?.value?.entries?.find((e) => e.key === keyField)?.value.scalar;
  return `${own.kind}:${key ?? own.title}`;
}

/** The first typed value that says what the record is. */
const LEAD = ["purpose", "statement", "description", "what", "q", "lede", "measure"];
const CONFIDENCE = ["validated", "hypothesis", "guess"];
const rank = (c?: string | null) => CONFIDENCE.indexOf(c ?? "") + 1 || CONFIDENCE.length + 1;

function claimLine(id: string, claim: Claim | undefined, key: string, what?: string): Line {
  return claim
    ? {
        id: key,
        mark: <KindMark kind={claim.kind} />,
        title: name(claim),
        what: what ?? (claim.kind && sentence(claim.kind)),
        state: claim.confidence ? sentence(claim.confidence) : "No confidence",
        ref: claim.ref,
        leaf: () => <NoteLeaf path={claim.path} />,
      }
    : {
        id: key,
        mark: <Mark kind="type" label="Claim" />,
        title: <code className="ak-key">{id}</code>,
        detail: "No claim has this id",
        what,
        state: (
          <Flag tone="risk" label="The record names a claim this KB does not have">
            Missing
          </Flag>
        ),
        leaf: () => (
          <Leaf title={id} sentence>
            <p className="ak-note">
              The record names this claim, and no claim here has that id or file name.
            </p>
          </Leaf>
        ),
      };
}

function describe(
  ctx: Ctx,
  {
    claims,
    said,
    people,
    partial,
  }: { claims?: Claims; said?: Said; people?: People; partial: boolean },
): Description {
  const { own, index } = ctx;
  const says = KINDS[own.kind]?.(ctx) ?? { parts: [] };
  // Two records joined read by their names, not the ids the record joins them with.
  const end = (field: string) =>
    targets(index, own, field).map((r) => r.title)[0] ?? val(own, field);
  const headline = headlineOf(own.title, (field) =>
    field === "from" || field === "to" ? end(field) : val(own, field),
  );
  const title = headline ?? own.title;
  const kindOfRec = (r: Rec) => ctx.label(r.typeName);
  const named = new Set(says.parts.flatMap((p) => p.rows.flatMap((r) => r.rec?.key ?? [])));
  const links = connections(ctx);
  // What the kind's own parts already name is not said again; one row per record says every way
  // the rest connect.
  const rest = new Map<string, { rec: Rec; words: string[] }>();
  for (const c of links)
    if (!named.has(c.rec.key)) {
      const held = rest.get(c.rec.key) ?? { rec: c.rec, words: [] };
      held.words.push(connWords(c, own.kind));
      rest.set(c.rec.key, held);
    }
  const evidence = evidenceLinks(own)
    .map((l) => ({ id: l.value, claim: l.ref ? claims?.byPath.get(l.ref.notePath) : undefined }))
    .sort((a, b) => rank(a.claim?.confidence) - rank(b.claim?.confidence));
  const validated = evidence.filter((e) => e.claim?.confidence === "validated").length;
  const open = openQuestions(ctx, claims?.closed);
  const quote = val(own, "quote");
  const chart = links.length > 1 ? connectionsChart(own, links, ctx.label) : undefined;
  const truncated = own.out.truncated || own.in.truncated;
  // A question is asked of a claim, and holds records back until it is answered.
  const asked = ctx.asks.questions.find((q) => q.key === own.key);
  const held = (asked?.gates ?? []).flatMap((gate) => {
    const [tag, ...key] = gate.split(":");
    return findByKey(index, tag, key.join(":")) ?? [];
  });
  const parts: Part[] = [
    ...says.parts,
    {
      id: "asked",
      title: "The claim it asks about",
      rows:
        claims && asked?.claimId
          ? [claimLine(asked.claimId, claims.byTitle.get(asked.claimId), "asked")]
          : [],
    },
    part("held", "What waits on the answer", held, { what: kindOfRec }),
    {
      id: "said",
      title: "Where it was said",
      rows: said?.slug
        ? [
            {
              id: "said",
              mark: <TypeMark type="Source" />,
              title: said.title ?? said.slug,
              what: "Source",
              state: val(own, "said_on") && shortDate(val(own, "said_on")),
              leaf: () =>
                said.path ? (
                  <NoteLeaf path={said.path} />
                ) : (
                  <Leaf title={said.slug} sentence>
                    <p className="ak-note">No source here has this name.</p>
                  </Leaf>
                ),
            },
          ]
        : [],
    },
    {
      id: "questions",
      title: "Open questions",
      // A count that leaves some claims out would read as all of them.
      rows:
        claims && !claims.incomplete.length
          ? [
              ...(open.gate
                ? [claimLine(open.gate, claims.byTitle.get(open.gate), "gate", "Holds it back")]
                : []),
              ...open.questions.map(({ rec, claimId }): Line => {
                const claim = claims.byTitle.get(claimId);
                return {
                  ...recLine(rec, { detail: (r) => val(r, "text") ?? val(r, "note") }),
                  id: `question:${rec.key}`,
                  title: claim && rec.title === claimId ? name(claim) : inWords(rec.title),
                  what: "Open question",
                };
              }),
              ...open.scope.map((s) => ({
                ...recLine(s, { what: kindOfRec, detail: (r) => val(r, "q") }),
                state: val(s, "agreement") ? sentence(val(s, "agreement")) : "Open",
              })),
            ]
          : [],
    },
    {
      id: "claims",
      title: "What it rests on",
      note: claims && evidence.length > 1 ? `${validated || "None"} validated` : undefined,
      // A claim listed twice keeps both rows, so the key is its position.
      rows: claims ? evidence.map((e, i) => claimLine(e.id, e.claim, `claim:${i}`)) : [],
    },
    {
      id: "connected",
      title: named.size ? "Also connected to" : "Connected to",
      note: truncated
        ? "More links than one read returns"
        : partial
          ? "Not every record was read"
          : undefined,
      rows: [...rest.values()].map(({ rec, words }) => ({
        ...recLine(rec, { what: kindOfRec }),
        detail: [...new Set(words)].join(", "),
      })),
    },
    {
      id: "drawn",
      title: "On a map",
      rows: chart
        ? [
            {
              id: "drawn",
              mark: <Waypoints size={14} className="ak-faint" />,
              title: "What it connects to, drawn",
              what: plural(new Set(links.map((l) => l.rec.key)).size, "record"),
              leaf: () => (
                <Leaf kind="Connections" title={`What ${title} connects to`} sentence>
                  <Diagram
                    label={`Connections of ${title}`}
                    source={chart.source}
                    links={chart.links as Record<string, ViewNodeRef>}
                  />
                </Leaf>
              ),
            },
          ]
        : [],
    },
  ];
  // The page's title already says it when the record goes by its own words.
  const lead = LEAD.map((path) => val(own, path)).find(
    (v) => v && v !== headline && v !== own.title,
  );
  const products = own.products ?? [];
  return {
    own,
    kind: ctx.label(own.typeName),
    key: own.aoValue ?? ctx.token.split(":").slice(1).join(":"),
    mark: <ModelMark kind={own.kind} status={val(own, "status")} />,
    title,
    isSentence: !!headline || title.length > 60,
    lead,
    note: val(own, "note"),
    missing: says.missing ?? [],
    quote: quote ? { text: quote, by: val(own, "said_by"), on: val(own, "said_on") } : undefined,
    facts: [
      ...headerFacts(own, people)
        // Its own kind says no more than its label, and an owner that is a record has a row.
        .filter((f) => sentence(f.value) !== ctx.label(own.typeName))
        .filter((f) => f.label !== "owner" || !linksOf(own, "owner").some((l) => l.ref))
        .map((f): Fact => ({
          label: sentence(f.label),
          value: f.label.startsWith("due") ? (
            f.tone === "risk" ? (
              <Flag tone="risk" label="Past its date">
                {shortDate(f.value) ?? f.value}
              </Flag>
            ) : (
              <DateValue value={f.value} />
            )
          ) : f.label === "owner" ? (
            f.value
          ) : (
            sentence(f.value)
          ),
        })),
      ...(says.facts ?? []),
      { label: products.length === 1 ? "Product" : "Products", value: products.join(", ") },
    ].filter((f) => f.value),
    parts: parts.filter((p) => p.rows.length),
  };
}

// ---- Reading it

/** A model record with everything its leaf and its page say, each read shared by the frame. */
export function useModelRecord(
  ref: { notePath: string; fragment?: string | null; typeName?: string | null } | undefined,
) {
  const key = ref ? refKey(ref) : "";
  const typeName = ref?.typeName ?? "";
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
  const people = usePeople();
  const notice = useFreshnessNote();
  const record = own.data;
  const token = record ? tokenOf(record, spec.data?.[typeName]) : "";
  const wanted = useMemo(() => {
    if (!record || !index.data || !asks.data) return undefined;
    const ctx = { own: record, index: index.data, asks: asks.data, label: kindLabel, token };
    return {
      paths: evidenceLinks(record).flatMap((l) => (l.ref ? [l.ref.notePath] : [])),
      claimIds: [
        ...openQuestions(ctx).claimIds,
        ...asks.data.questions.flatMap((q) => (q.key === record.key && q.claimId) || []),
      ],
      types: [typeName, ...new Set(connections(ctx).map((c) => c.rec.typeName))],
    };
  }, [record, index.data, asks.data, token, typeName]);
  // Claims wait on the record (its evidence links) and the questions that name it.
  const claims = useQuery({
    queryKey: ["ao-kb", "model-claims", wanted?.paths, wanted?.claimIds],
    enabled: !!wanted,
    queryFn: () => readClaims(wanted!.paths, wanted!.claimIds),
  });
  const slug = val(record ?? undefined, "source");
  const linked = linksOf(record ?? undefined, "source").find((l) => l.ref)?.ref?.notePath;
  const sources = useQuery({
    queryKey: ["ao-kb", "record-sources"],
    enabled: !!slug,
    queryFn: () =>
      graphql<{ source: { path: string; title: string; name?: string | null }[] }>(
        "{ source(first: 5000) { path title name } }",
      ),
  });
  const found = sources.data?.source.find(
    (s) => s.path === linked || (!linked && stem(s.path) === slug),
  );
  const types = useMemo(() => wanted?.types ?? [typeName], [wanted, typeName]);
  const docs = useTypeDocs(types).docs;
  const label = (t: string) => docs[t]?.label ?? kindLabel(t);
  const short = [...new Set([...(index.data?.partial ?? []), ...(asks.data?.incomplete ?? [])])];
  const description =
    record && index.data && asks.data
      ? describe(
          { own: record, index: index.data, asks: asks.data, label, token },
          {
            claims: claims.data,
            said: slug
              ? { slug, path: linked ?? found?.path, title: found?.name || found?.title }
              : undefined,
            people,
            partial: short.length > 0,
          },
        )
      : undefined;
  return {
    description,
    record,
    missing: own.isSuccess && !record,
    spec: spec.data?.[typeName],
    settled: !!description && !claims.isPending,
    status: sectionStatus(own, index, asks, spec),
    claims: sectionStatus(claims),
    kind: typeName ? label(typeName) : "Model record",
    notes: [
      notice,
      short.length > 0 &&
        `Not every model record was read (${short.join(", ")}), so connections and questions may be incomplete.`,
      !!claims.data?.incomplete.length &&
        `Incomplete: ${claims.data.incomplete
          .map((r) => `${r.root} read ${plural(r.returned, "record")} (${r.status})`)
          .join("; ")}. Open questions are left out rather than counted short.`,
    ].filter((n): n is string => !!n),
  };
}

// ---- Everything recorded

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
      <pre className="ak-authored">{lines(row.value).join("\n")}</pre>
    ) : (
      <>{lines(row.value)[0]}</>
    );
  return (
    <ul className="ak-atoms">
      {row.atoms.map((a, i) => (
        <li key={i}>
          {a.target ? (
            <RecLink rec={{ ref: a.target.ref, title: a.target.title } as Rec} />
          ) : (
            <code className="ak-key">{a.text}</code>
          )}
          {a.state === "wildcard" && <span className="ak-state">Every record</span>}
          {a.state === "unresolved" && (
            <span className="ak-state" data-tone="risk">
              Matches nothing, or something in another product
            </span>
          )}
        </li>
      ))}
    </ul>
  );
}

/** Every authored field, with the records its values name linked, and the value as written. */
function FieldsLeaf({ own, spec, title }: { own: Own; spec?: TypeSpec; title: string }) {
  const rows = fieldRows(
    own.source?.value,
    spec,
    Object.fromEntries(Object.entries(own.fields).map(([n, f]) => [n, f.links as FieldLink[]])),
  );
  return (
    <Leaf
      kind="Everything recorded"
      title={title}
      sentence
      facts={[
        { label: "File", value: <FileLink path={own.ref.notePath}>{own.ref.notePath}</FileLink> },
        {
          label: "Place in it",
          value: own.source?.address && (
            <>
              <code className="ak-key">{own.source.address}</code>
              {isPositional(own.ref) && ` ${POSITIONAL}.`}
            </>
          ),
        },
        { label: "File changed", value: own.updatedAt && <DateValue value={own.updatedAt} /> },
        ...rows.map((row) => ({
          label: sentence(row.key),
          value: <Value row={row} />,
        })),
      ]}
    >
      <details className="ak-authored-fold">
        <summary>As written in the file</summary>
        <pre className="ak-authored" aria-label={`Authored value of ${own.title}`}>
          {lines(own.source?.value).join("\n")}
        </pre>
      </details>
    </Leaf>
  );
}

/** The paths a record names in `implements`. Text paths, not model relationships: each opens only
 * where a file exists at exactly that path, and Trace does not count them. */
export function useCodePart(own: Own | null | undefined): Part | undefined {
  const code = scalars(entries(own?.source?.value).find((e) => e.key === CODE_FIELD)?.value).map(
    (text) => ({ text, path: codePath(text) }),
  );
  const checked = code.filter((c) => c.path);
  const found = useQuery({
    queryKey: ["ao-kb", "code-paths", checked.map((c) => c.path)],
    enabled: checked.length > 0,
    queryFn: () =>
      graphql<Record<string, { __typename: string } | null>>(`{ ${checked
        .map((c, i) => `c${i}: node(ref: ${JSON.stringify(`code:${c.path}`)}) { __typename }`)
        .join("\n")} }`),
  });
  if (!code.length) return undefined;
  return {
    id: "code",
    title: "Code it names",
    note: found.error ? "Could not check these paths" : undefined,
    rows: code.map((c, i): Line => {
      const here = !!c.path && !!found.data?.[`c${checked.indexOf(c)}`];
      return {
        id: `code:${i}`,
        mark: <FileCode size={14} className="ak-faint" />,
        title: <code className="ak-key">{c.text}</code>,
        what: "Path",
        state: here
          ? "In this repository"
          : checked.length && found.isPending
            ? "Checking…"
            : "Not here",
        leaf: () => (
          <Leaf
            kind="Code path"
            title={c.text}
            sentence
            facts={[
              {
                label: "File",
                value: here ? (
                  <FileLink path={c.path!}>{c.text}</FileLink>
                ) : (
                  "Not in this repository"
                ),
              },
            ]}
          >
            <p className="ak-note">
              The record names this path as text. It is not a model relationship, so Trace does not
              count it.
            </p>
          </Leaf>
        ),
      };
    }),
  };
}

/** The record's own fields, and the requests about it. */
export const recordPart = (d: Description, spec: TypeSpec | undefined): Part => ({
  id: "record",
  title: "The record itself",
  rows: [
    {
      id: "fields",
      mark: <ListTree size={14} className="ak-faint" />,
      title: "Everything recorded",
      detail: `As ${basename(d.own.ref.notePath)} has it, field by field`,
      leaf: () => <FieldsLeaf own={d.own} spec={spec} title={d.title} />,
    },
    { ...REQUESTS_ROW, leaf: () => <RequestsLeaf path={`"${d.title}" (${d.own.ref.notePath})`} /> },
  ],
});

export const OpenFile = ({ path }: { path: string }) => (
  <LeafAction icon={<FileText />} node={{ notePath: path, kind: "NOTE" } as ViewNodeRef}>
    Open its file
  </LeafAction>
);
export const kindName = (ref: Pick<Ref, "typeName"> | undefined) =>
  ref?.typeName ? sentence(kindOf(ref.typeName)) : "Model record";
export { isId };
