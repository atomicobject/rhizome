// Scope & horizons: what is being built now, near and later, each beside the question or scope
// call it waits on; then the calls still open, and the detail underneath: goals and measures,
// constraints, qualities, requirements, and what the scope source puts in and out.
import { Fragment } from "react";
import type { ReactNode } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Flag,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  NodeLink,
  Row,
  Section,
  useLedgerSelection,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { inProduct, slugOf } from "./lib/decisions.ts";
import type { ScopeCall } from "./lib/decisions.ts";
import {
  NO_HORIZON,
  SCOPE_KINDS,
  forProduct,
  horizonGrid,
  rowLabel,
  str,
  titled,
} from "./lib/delivery.ts";
import type { ScopeBullet, ScopeRow } from "./lib/delivery.ts";
import { refKey } from "./lib/knowledge.ts";
import { plural, sentence } from "./lib/labels.ts";
import { HORIZONS, kindLabel, lensOf } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import type { OAssertion } from "./lib/site.ts";
import { scopeRows } from "./delivery-parts.tsx";
import type { K } from "./delivery-parts.tsx";
import { ClaimLeaf, KindMark, LeafLink } from "./leaves.tsx";
import { listed } from "./model-record.tsx";
import { CallItem, ClaimName, GateItem, callState, modelName, rowName } from "./names.tsx";
import { CallLeaf } from "./scope-call.tsx";
import { DateValue } from "./parts.tsx";
import { Tools, useFold } from "./sheet.tsx";

const horizonName = (h: string) => (h === NO_HORIZON ? "No horizon" : titled(h));
const idOf = (r: ScopeRow) => `${r.kind}:${r.id}`;
const names = (v: unknown) =>
  Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
/** Kinds with bands of their own; the rest of the scope lens shares the last one. */
const OWN_BANDS = [
  "capability",
  "feature",
  "goal",
  "indicator",
  "constraint",
  "quality",
  "requirement",
];

const COLORS: Record<string, string> = {
  capability: "var(--type-1)",
  feature: "var(--type-3)",
  goal: "var(--type-2)",
  constraint: "var(--type-4)",
  quality: "var(--type-5)",
  requirement: "var(--type-6)",
};
const ScopeMark = ({ kind }: { kind: string }) => (
  <Mark kind="type" color={COLORS[kind] ?? "var(--text-faint)"} label={kindLabel(kind)} />
);

/** What the list says of a row: the capability it is part of, and what it waits on. */
type Placed = { row: ScopeRow; part?: string; own: boolean };
type Waits = { questions: string[]; calls: ScopeCall[] };

/** One of the bands under the horizons: its rows drawn by the list, their leaves by `open`. */
type Group = { id: string; title: string; note?: string; ids: string[]; rows: () => ReactNode };

function GroupBand({ g, roomy }: { g: Group; roomy: boolean }) {
  const { open, toggle } = useFold("item", (id) => g.ids.includes(id), roomy);
  return (
    <Fragment>
      <Band title={g.title} count={g.ids.length} note={g.note} open={open} onToggle={toggle} />
      {open && g.rows()}
    </Fragment>
  );
}

export function ScopeTab({ k, model }: { k: K; model: ModelRow[] }) {
  const of = (kind: string) => scopeRows(k, kind);
  const capabilities = of("capability"),
    features = of("feature"),
    goals = of("goal"),
    indicators = of("indicator");
  const calls = k.d.calls.filter(
    (call) => !call.decision && inProduct(call.products, k.product, k.includeUntagged),
  );
  const waitsOn = (r: ScopeRow): Waits => {
    const question = str(r, "gated_by");
    return {
      questions: question ? [question] : [],
      calls: calls.filter(
        (s) => s.touches.includes(idOf(r)) || (question && s.gatedBy === question),
      ),
    };
  };

  // Any other horizon a feature holds, such as never, gets a band so nothing placed goes unseen.
  const lanes = horizonGrid(capabilities, features, HORIZONS);
  const at = (r: ScopeRow) => str(r, "horizon") ?? NO_HORIZON;
  const used = new Set([...capabilities.map(at), ...lanes.flatMap((l) => Object.keys(l.cells))]);
  const others = [...used].filter((h) => !HORIZONS.includes(h) && h !== NO_HORIZON).sort();
  const horizons = [...HORIZONS, ...others, NO_HORIZON].flatMap((h) => {
    const rows = lanes.flatMap(({ capability, cells }): Placed[] => [
      ...(capability && at(capability) === h ? [{ row: capability, own: true }] : []),
      ...(cells[h] ?? []).map((p) => ({ ...p, part: capability && rowLabel(capability) })),
    ]);
    return rows.length ? [{ h, rows }] : [];
  });
  const placed = horizons.flatMap((b) => b.rows);

  const { into, out, never } = sourceScope(k);
  const callRefs = new Set(calls.map((call) => refKey(call.ref as ModelRow["ref"])));
  const other = model.filter(
    (row) =>
      lensOf(row.kind).id === "scope" &&
      !OWN_BANDS.includes(row.kind) &&
      !callRefs.has(refKey(row.ref)) &&
      inProduct(row.productUnknown ? undefined : row.products, k.product, k.includeUntagged),
  );
  const constraints = of("constraint").sort(
    (a, b) =>
      (str(a, "kind") ?? "").localeCompare(str(b, "kind") ?? "") || a.id.localeCompare(b.id),
  );
  // Requirements waiting on a question first, then by horizon.
  const order = (r: ScopeRow) => HORIZONS.indexOf(at(r)) >>> 0;
  const requirements = of("requirement").sort(
    (a, b) =>
      Number(!str(a, "gated_by")) - Number(!str(b, "gated_by")) ||
      order(a) - order(b) ||
      a.id.localeCompare(b.id),
  );
  const loose = indicators.filter((i) => !goals.some((g) => g.id === str(i, "goal")));
  const measuresOf = (g: ScopeRow) => indicators.filter((i) => str(i, "goal") === g.id);

  const all = [
    ...placed.map((p) => p.row),
    ...goals,
    ...loose,
    ...constraints,
    ...of("quality"),
    ...requirements,
  ];
  // A gap most rows have says nothing about any one of them.
  const backed = all.filter((r) => r.claims).length;
  const claimsCell = (r: ScopeRow) =>
    r.claims === null
      ? null
      : r.claims ||
        (backed * 2 > all.length ? (
          <Flag tone="warning" label="No claim supports it">
            None
          </Flag>
        ) : (
          "None"
        ));
  const waitsCell = (r: ScopeRow) => {
    const { questions, calls: touching } = waitsOn(r);
    return [
      questions.length && plural(questions.length, "question"),
      touching.length && plural(touching.length, "scope call"),
    ]
      .filter(Boolean)
      .join(", ");
  };
  // A KB with no model has claims and source lines here, and nothing for these columns to say.
  const parts = all.length > 0 || calls.length > 0 || other.length > 0;
  const cells = (part?: ReactNode, waits?: ReactNode, claims?: ReactNode) =>
    parts ? [part, waits, claims] : [];
  const row = (r: ScopeRow, part?: ReactNode, detail?: ReactNode) => (
    <Row
      key={idOf(r)}
      id={idOf(r)}
      node={r.ref as ViewNodeRef}
      mark={<ScopeMark kind={r.kind} />}
      title={rowLabel(r)}
      wrap
      detail={
        str(r, "agreement") === "contested" ? (
          <>
            <Flag tone="risk" label="The people involved do not agree on it">
              Contested
            </Flag>{" "}
            {detail}
          </>
        ) : (
          detail
        )
      }
    >
      {cells(part, waitsCell(r), claimsCell(r))}
    </Row>
  );
  const plain = (id: string, title: ReactNode, state?: ReactNode, mark?: ReactNode) => (
    <Row key={id} id={id} mark={mark ?? <ScopeMark kind="" />} title={title} wrap>
      {cells(state)}
    </Row>
  );
  const said = (r: ScopeRow, field = "statement") =>
    str(r, field) === rowLabel(r) ? undefined : str(r, field);

  const groups: Group[] = [
    {
      id: "calls",
      title: "Open scope calls",
      ids: calls.map((s) => s.id),
      rows: () =>
        [...calls]
          .sort((a, b) => callRank(a) - callRank(b) || a.id.localeCompare(b.id))
          .map((s) =>
            plain(
              s.id,
              s.q,
              callState(s),
              <Mark kind="decision" fill="ring" label={callState(s)} />,
            ),
          ),
    },
    {
      id: "goals",
      title: "Goals",
      ids: [...goals, ...loose].map(idOf),
      rows: () =>
        [...goals, ...loose].map((g) =>
          row(
            g,
            g.kind === "goal" ? undefined : "Measure",
            measuresOf(g).length > 0 && `Measured by ${listed(measuresOf(g).map(rowLabel))}`,
          ),
        ),
    },
    {
      id: "constraints",
      title: "Constraints",
      note: "limits the build has to respect",
      ids: constraints.map(idOf),
      rows: () =>
        constraints.map((r) => {
          const governs = names(r.v.governs);
          return row(
            r,
            sentence(str(r, "kind")),
            governs.length > 0 &&
              `Governs ${listed([
                ...governs.slice(0, 2).map((g) => modelName(k.rowOf, g).label),
                ...(governs.length > 2 ? [`${governs.length - 2} more`] : []),
              ])}`,
          );
        }),
    },
    {
      id: "qualities",
      title: "Qualities",
      note: "how well it has to work",
      ids: of("quality").map(idOf),
      rows: () => of("quality").map((r) => row(r, sentence(str(r, "attribute")), said(r))),
    },
    {
      id: "requirements",
      title: "Requirements",
      ids: requirements.map(idOf),
      rows: () =>
        requirements.map((r) =>
          row(
            r,
            str(r, "area"),
            <>
              {r.id}
              {str(r, "horizon") && `, ${horizonName(at(r)).toLowerCase()}`}
            </>,
          ),
        ),
    },
    {
      id: "source",
      title: "In the scope of record",
      ids: into.map((b) => `in:${b.text}`),
      rows: () =>
        into.map((b) => plain(`in:${b.text}`, b.label ? `${b.label}: ${b.text}` : b.text)),
    },
    {
      id: "out",
      title: "Not included",
      ids: [...out.map((o) => `out:${o.item}`), ...never.map((c) => c.path)],
      rows: () => [
        ...out.map((o) =>
          plain(
            `out:${o.item}`,
            o.item,
            undefined,
            <Mark kind="commitment" fill="dashed" label="Left out" />,
          ),
        ),
        ...never.map((c) => {
          const claim = k.site.byPath.get(c.path) as OAssertion | undefined;
          return plain(
            c.path,
            claim?.headline || claim?.title || slugOf(c.path),
            undefined,
            <KindMark kind={claim?.kind} />,
          );
        }),
      ],
    },
    {
      id: "other",
      title: "Other scope records",
      ids: other.map((r) => refKey(r.ref)),
      rows: () =>
        other.map((r) =>
          plain(refKey(r.ref), rowName(r), kindLabel(r.kind), <ScopeMark kind={r.kind} />),
        ),
    },
  ].filter((g) => g.ids.length > 0);

  const total = placed.length + groups.reduce((n, g) => n + g.ids.length, 0);
  const selection = useLedgerSelection({
    ids: [...placed.map((p) => idOf(p.row)), ...groups.flatMap((g) => g.ids)],
    param: "item",
  });
  const id = selection.selected;
  const now = capabilities.filter((r) => at(r) === "now").length;
  const contested = capabilities.filter((r) => str(r, "agreement") === "contested");
  const waiting = all.filter((r) => str(r, "gated_by")).length;
  const left = out.length + never.length;
  const none = SCOPE_KINDS.filter((kind) => !(k.d.scope[kind] ?? []).length);

  function leaf(): ReactNode {
    if (!id) return undefined;
    const call = calls.find((s) => s.id === id);
    if (call) return <CallLeaf key={id} k={k} s={call} />;
    const claim = never.find((c) => c.path === id);
    if (claim)
      return (
        <ClaimLeaf
          key={id}
          claim={k.site.byPath.get(id) as OAssertion}
          site={k.site}
          states={["Recorded as left out"]}
        />
      );
    const mine = all.find((r) => idOf(r) === id);
    if (mine) {
      const place = placed.find((p) => p.row === mine);
      const lane = lanes.find((l) => l.capability === mine);
      return (
        <ScopeLeaf
          key={id}
          k={k}
          r={mine}
          horizon={place && horizons.find((b) => b.rows.includes(place))?.h}
          place={place}
          waits={waitsOn(mine)}
          features={lane ? Object.entries(lane.cells) : []}
          measures={measuresOf(mine)}
        />
      );
    }
    const row = other.find((r) => refKey(r.ref) === id);
    if (row)
      return (
        <Leaf
          key={id}
          kind={
            <>
              <ScopeMark kind={row.kind} /> {kindLabel(row.kind)}
            </>
          }
          title={rowName(row)}
          actions={<OpenAsk k={k} node={row.ref as ViewNodeRef} name={rowName(row)} />}
        />
      );
    const bullet =
      into.find((b) => `in:${b.text}` === id) ?? out.find((o) => `out:${o.item}` === id)?.bullet;
    if (!bullet) return undefined;
    return <SourceLine key={id} k={k} bullet={bullet} title={id.slice(id.indexOf(":") + 1)} />;
  }

  return (
    <Ledger
      label="Scope and horizons"
      what="the scope"
      status={k.status}
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "In scope" },
        ...(parts
          ? [
              { label: "Part of", width: "168px", narrow: "hide" as const },
              { label: "Waits on", width: "132px", narrow: "hide" as const },
              { label: "Claims", width: "64px", align: "end" as const },
            ]
          : []),
      ]}
      answer={
        <>
          {capabilities.length > 0 && (
            <Answer
              mark={<Mark kind="commitment" fill={waiting ? "half" : "ring"} label="Scope" />}
              verdict={
                now
                  ? `${now} of ${plural(capabilities.length, "capability", "capabilities")} ${now === 1 ? "is" : "are"} in scope now.`
                  : capabilities.length === 1
                    ? "The one capability is not in scope now."
                    : `None of the ${capabilities.length} capabilities is in scope now.`
              }
              after={[
                waiting &&
                  `${plural(waiting, "record")} ${waiting === 1 ? "waits" : "wait"} on an open question.`,
                contested.length > 0 &&
                  `People do not agree on ${contested.length > 3 ? plural(contested.length, "capability", "capabilities") : listed(contested.map(rowLabel))}.`,
              ]
                .filter(Boolean)
                .join(" ")}
            />
          )}
          {!capabilities.length && total > 0 && (
            <Answer
              mark={<Mark kind="commitment" fill="ring" label="Scope" />}
              verdict="No capability is modelled yet."
              after={
                left > 0
                  ? `${plural(left, "thing")} ${left === 1 ? "is" : "are"} recorded as left out.`
                  : undefined
              }
            />
          )}
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      foot={
        capabilities.length > 0 && none.length > 0
          ? `Nothing is modelled yet for ${listed([
              ...none.slice(0, 4).map((kind) => `${kind.replace(/y$/, "ie")}s`),
              ...(none.length > 4 ? [`${none.length - 4} more kinds`] : []),
            ])}.`
          : undefined
      }
      leaf={leaf()}
    >
      {horizons.map(({ h, rows }) => (
        <Fragment key={h}>
          <Band title={horizonName(h)} count={rows.length} />
          {rows.map((p) => row(p.row, p.part, said(p.row)))}
        </Fragment>
      ))}
      {groups.map((g) => (
        <GroupBand key={g.id} g={g} roomy={total <= 40 || g.id === "calls"} />
      ))}
      {!total && (
        <Empty
          title={k.product ? "No scope is modelled for this product" : "No scope is modelled yet"}
        >
          Capabilities and features show here in the horizon they are placed in, with what each one
          waits on.
        </Empty>
      )}
    </Ledger>
  );
}

/** Contested calls first, then open ones. */
const callRank = (s: ScopeCall) => (s.contested || s.conflicts.length ? 0 : 1);

/** What the scope source puts in and out, and the claims a source places at horizon never. */
function sourceScope({ d, product }: K) {
  const productsOf = new Map(d.claims.map((c) => [slugOf(c.path), c.products]));
  const bullets = (d.source?.bullets ?? []).filter(
    (b) =>
      !b.claims.length || b.claims.some((slug) => inProduct(productsOf.get(slug) ?? [], product)),
  );
  const cited = new Set(bullets.flatMap((b) => b.claims));
  return {
    into: bullets.filter((b) => !b.out),
    out: bullets
      .filter((b) => b.out)
      .flatMap((bullet) => bullet.items.map((item) => ({ item, bullet }))),
    never: d.claims.filter(
      (c) => c.horizon === "never" && inProduct(c.products, product) && !cited.has(slugOf(c.path)),
    ),
  };
}

const OpenAsk = ({ k, node, name }: { k: K; node: ViewNodeRef; name: string }) => (
  <>
    <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={node}>
      Open
    </LeafAction>
    <Ask
      text={`Using the kb skill (references/model.md), help me with "${name}" (${refKey(node)}${forProduct(k.product)}): `}
    />
  </>
);

/** A line of the scope source, with the claims that record it. */
function SourceLine({ k, bullet, title }: { k: K; bullet: ScopeBullet; title: string }) {
  const { source } = k.d;
  const record = source && k.site.byPath.get(source.path);
  const claims = bullet.claims.map((slug) => k.pathOf(slug) ?? slug);
  return (
    <Leaf
      kind={bullet.out ? "Not included" : "In the scope of record"}
      aside={source?.date && <DateValue value={source.date} />}
      title={title}
      sentence
      facts={[
        { label: "Under", value: !bullet.out && bullet.label },
        { label: "From", value: record ? <LeafLink record={record} /> : source?.name },
      ]}
      actions={
        <Ask
          text={`Using the kb skill, help me with this line of the scope in ${source?.path}: "${title}"${claims.length ? ` (${claims.join(", ")})` : ""}${forProduct(k.product)}. `}
        />
      }
    >
      <Claims k={k} slugs={bullet.claims} title="Claims that record it" />
    </Leaf>
  );
}
const Claims = ({ k, slugs, title }: { k: K; slugs: string[]; title: string }) =>
  slugs.length > 0 && (
    <Section title={title} count={slugs.length}>
      <ul>
        {slugs.map((slug) => (
          <LeafItem key={slug}>
            <ClaimName k={k} slug={slug} />
          </LeafItem>
        ))}
      </ul>
    </Section>
  );

const measured = (i: ScopeRow) =>
  [
    str(i, "baseline") && `now ${str(i, "baseline")}`,
    str(i, "threshold") && `target ${str(i, "threshold")}`,
    str(i, "cadence"),
  ]
    .filter(Boolean)
    .join(", ");

function ScopeLeaf({
  k,
  r,
  horizon,
  place,
  waits,
  features,
  measures,
}: {
  k: K;
  r: ScopeRow;
  horizon?: string;
  place?: Placed;
  waits: Waits;
  features: [string, { row: ScopeRow }[]][];
  measures: ScopeRow[];
}) {
  const title = rowLabel(r);
  const fact = (label: string, field: string): LeafFact => ({
    label,
    value: str(r, field) && sentence(str(r, field)),
  });
  const governs = names(r.v.governs);
  const inside = features.flatMap(([h, list]) => list.map(({ row }) => ({ h, row })));
  const count = waits.questions.length + waits.calls.length;
  return (
    <Leaf
      kind={
        <>
          <ScopeMark kind={r.kind} /> {kindLabel(r.kind)}
          <code className="ak-key">{r.id}</code>
        </>
      }
      aside={horizon ? horizonName(horizon) : sentence(str(r, "horizon"))}
      title={title}
      sentence={title === str(r, "statement") || title === str(r, "t")}
      lead={str(r, "statement") !== title && str(r, "statement")}
      facts={[
        {
          label: "Horizon",
          value: place && !place.own && place.part && `Taken from ${place.part}`,
        },
        { label: "Part of", value: place?.part },
        fact("Agreement", "agreement"),
        fact("Kind", "kind"),
        fact("Area", "area"),
        fact("Attribute", "attribute"),
        fact("Direction", "direction"),
        { label: "Baseline", value: str(r, "baseline") },
        { label: "Target", value: str(r, "threshold") },
        fact("Read", "cadence"),
        { label: "Measured by", value: str(r, "measure") },
      ]}
      actions={<OpenAsk k={k} node={r.ref as ViewNodeRef} name={title} />}
    >
      {count > 0 && (
        <Section title="Waits on" count={count}>
          <ul>
            {waits.questions.map((q) => (
              <LeafItem
                key={q}
                mark={<Mark kind="decision" fill="ring" label="Question" />}
                note="Question"
              >
                <ClaimName k={k} slug={q} />
              </LeafItem>
            ))}
            {waits.calls.map((s) => (
              <CallItem key={s.id} call={s} />
            ))}
          </ul>
        </Section>
      )}
      {inside.length > 0 && (
        <Section title="Features" count={inside.length}>
          <ul>
            {inside.map(({ h, row }) => (
              <LeafItem key={row.id} mark={<ScopeMark kind="feature" />} note={horizonName(h)}>
                <NodeLink node={row.ref as ViewNodeRef}>{rowLabel(row)}</NodeLink>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
      {measures.length > 0 && (
        <Section title="Measured by" count={measures.length}>
          <ul>
            {measures.map((i) => (
              <LeafItem key={i.id} detail={measured(i)}>
                <NodeLink node={i.ref as ViewNodeRef}>{rowLabel(i)}</NodeLink>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
      {governs.length > 0 && (
        <Section title="Governs" count={governs.length}>
          <ul>
            {governs.map((g) => (
              <GateItem key={g} k={k} gate={g} />
            ))}
          </ul>
        </Section>
      )}
      <Claims k={k} slugs={names(r.v.supported_by).map(slugOf)} title="Claims behind it" />
      {r.claims === 0 && <Section title="Claims behind it" empty="No claim supports it." />}
    </Leaf>
  );
}
