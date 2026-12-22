/** What each model kind people open most says about itself: the system kinds here, people and
 * screens in kinds-people.tsx. Each reads the record's typed values and resolved links, and the
 * model index for records that name it. */
import { Leaf, LeafItem, Diagram, mermaid } from "@rhizome/kit";
import { Workflow } from "lucide-react";
import { scalars } from "../lib/model.ts";
import type { SourceValue } from "../lib/model.ts";
import { plural, sentence } from "../lib/labels.ts";
import { findByKey, namedBy, targets, val, vals } from "./data.ts";
import type { Rec } from "./data.ts";
import { T, edged, entry, join, namesOf, part, recLine, text, unique } from "./kind-parts.tsx";
import type { Ctx, KindSays } from "./kind-parts.tsx";
import { app, flow, nonUser, screen, user } from "./kinds-people.tsx";
import { RecLink } from "./shared.tsx";

/** A stored code as a person would write it; a sentence stays as written. */
const said = (value: string | undefined) => value && (/\s/.test(value) ? value : sentence(value));
const Raw = ({ children }: { children?: string }) =>
  children ? <code className="ak-key">{children}</code> : null;

function agent(ctx: Ctx): KindSays {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  const kind = (r: Rec) => ctx.label(r.typeName);
  const gate = t("human_gate");
  const accuracy = t("accuracy");
  const job = t("job").slice(0, 1);
  return {
    missing: [
      ...(gate.length
        ? []
        : ["No human gate is recorded, so its results count without a person confirming them."]),
      ...(accuracy.length ? [] : ["No accuracy bar is recorded."]),
      ...(val(own, "eval_set") ? [] : ["No evaluation set is recorded."]),
    ],
    facts: [
      { label: "Starts when", wide: true, value: val(own, "trigger") },
      { label: "Autonomy", value: said(val(own, "autonomy")) },
      { label: "Evaluation set", value: val(own, "eval_set") },
      { label: "Documents", wide: true, value: vals(own, "documents").join(", ") },
      { label: "When it fails", wide: true, value: val(own, "failure_mode") },
    ],
    parts: [
      part("starts", "What starts it", [...t("events"), ...t("timers")], {
        what: kind,
        detail: (r) => val(r, "note") ?? val(r, "what"),
      }),
      part("reads", "What it reads", [...t("inputs"), ...t("sources")], {
        what: kind,
        detail: (r) => val(r, "purpose") ?? join(said(val(r, "kind")), val(r, "tech")),
      }),
      part("checks", "What it checks", t("checks"), {
        what: kind,
        detail: (r) => val(r, "statement"),
      }),
      part("writes", "What it writes and emits", [...t("writes"), ...t("emits")], {
        what: kind,
        detail: (r) => val(r, "note"),
      }),
      part("confirms", "Where a person confirms", gate, {
        what: kind,
        detail: (r) =>
          r.kind === T.transition
            ? join(`${val(r, "from")} to ${val(r, "to")}`, val(r, "actor"))
            : join(
                vals(r, "roles").length ? `By ${namesOf(index, vals(r, "roles"))}` : "",
                val(r, "note"),
              ),
      }),
      part("accuracy", "How accurate it must be", accuracy, {
        what: kind,
        detail: (r) =>
          r.kind === T.indicator
            ? join(
                val(r, "metric"),
                val(r, "direction") && `aim ${val(r, "direction")}`,
                val(r, "threshold") ?? val(r, "baseline"),
              )
            : (val(r, "measure") ?? val(r, "statement")),
      }),
      part("bound", "What binds it", t("constraints"), {
        what: kind,
        detail: (r) => val(r, "statement"),
      }),
      part("runs", "Where it runs", [...t("service"), ...job], {
        what: kind,
        detail: (r) => (r.kind === T.job ? val(r, "trigger") : said(val(r, "kind"))),
      }),
    ],
  };
}

/** Whether a free-text trigger names an event type as a whole token. */
const mentions = (trigger: string | undefined, key: string) =>
  !!trigger &&
  new RegExp(`(^|[^\\w.])${key.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}([^\\w.]|$)`).test(trigger);

function event(ctx: Ctx): KindSays {
  const { own, index } = ctx;
  const kind = (r: Rec) => ctx.label(r.typeName);
  const starters = unique(namedBy(index, own.key, "events"));
  const jobs = (index.byKind.get(T.job) ?? []).filter((j) =>
    mentions(val(j, "trigger"), own.title),
  );
  const starts = part("starts", "What it starts", [...starters, ...jobs], {
    what: kind,
    detail: (r) =>
      r.kind === T.job ? join("Named in its trigger", val(r, "trigger")) : val(r, "purpose"),
  });
  return {
    missing: starts.rows.length ? [] : ["Nothing recorded starts on it."],
    parts: [
      part(
        "emitted",
        "What emits it",
        [
          ...namedBy(index, own.key, "emits"),
          ...namedBy(index, own.key, "event"),
          ...edged(ctx, false, "emits"),
        ],
        {
          what: kind,
          detail: (r) =>
            r.kind === T.transition
              ? join(`${val(r, "from")} to ${val(r, "to")}`, val(r, "actor"), val(r, "trigger"))
              : val(r, "purpose"),
        },
      ),
      starts,
      part("belongs", "Part of", edged(ctx, false, "made-of", T.collection), {
        what: kind,
        detail: (r) => val(r, "purpose"),
      }),
      part("moves", "Moves the record to", targets(index, own, "statuses"), {
        what: kind,
        detail: (r) => join(val(r, "stage"), val(r, "into_by")),
      }),
    ],
  };
}

function service(ctx: Ctx): KindSays {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  const kind = (r: Rec) => ctx.label(r.typeName);
  return {
    parts: [
      part("owns", "What it owns", t("owns"), { what: kind, detail: (r) => val(r, "purpose") }),
      part("reads", "What it reads", t("uses"), { what: kind }),
      part("depends", "What it depends on", t("depends_on"), {
        what: (r) => said(val(r, "kind")) ?? kind(r),
      }),
      part(
        "runs",
        "Where it runs",
        [...t("deployable"), ...namedBy(index, own.key, "hosts", T.node)],
        { what: kind, detail: (r) => join(said(val(r, "kind")), val(r, "tech")) },
      ),
      part("jobs", "Its jobs", edged(ctx, true, "made-of", T.job), {
        what: kind,
        detail: (r) => val(r, "trigger"),
      }),
      part("agents", "Agents it runs", namedBy(index, own.key, "service", T.agent), {
        what: kind,
        detail: (r) => val(r, "trigger"),
      }),
      part("capability", "What it serves", t("capability"), { what: kind }),
    ],
  };
}

function node(ctx: Ctx): KindSays {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  const kind = (r: Rec) => ctx.label(r.typeName);
  /** A connection reads as what it reaches; the connection's own leaf has the rest. */
  const line = (end: "from" | "to") => (c: Rec) => {
    const other = targets(index, c, end)[0];
    return {
      ...recLine(c, { detail: (r) => val(r, "label") }),
      title: other?.title ?? val(c, end) ?? c.title,
      what: val(c, "protocol"),
    };
  };
  return {
    facts: [{ label: "Technology", wide: true, value: val(own, "tech") }],
    parts: [
      part("sits", "Where it sits", [...t("boundary"), ...t("environment")], { what: kind }),
      part("hosts", "What it hosts", t("hosts"), { what: (r) => said(val(r, "kind")) ?? kind(r) }),
      {
        id: "to",
        title: "Connects to",
        rows: namedBy(index, own.key, "from", T.connection).map(line("to")),
      },
      {
        id: "from",
        title: "Connected from",
        rows: namedBy(index, own.key, "to", T.connection).map(line("from")),
      },
      part("agents", "Agents that read it", namedBy(index, own.key, "sources", T.agent), {
        what: kind,
      }),
    ],
  };
}

function connection({ own, index, label }: Ctx): KindSays {
  const end = (path: "from" | "to", title: string) => {
    const rec = targets(index, own, path)[0];
    return {
      id: path,
      title,
      rows: rec
        ? [recLine(rec, { what: (r) => label(r.typeName), detail: (r) => val(r, "tech") })]
        : val(own, path)
          ? [{ id: `raw:${path}`, title: <Raw>{val(own, path)}</Raw>, detail: "Not in the model" }]
          : [],
    };
  };
  return {
    facts: [
      { label: "Protocol", value: val(own, "protocol") },
      { label: "Carries", wide: true, value: val(own, "label") },
    ],
    parts: [end("from", "From"), end("to", "To")],
  };
}

/** A collection's status lifecycle: the status set that names it, or, when one of its enum
 * fields draws its values from the status records (`from: statuses`), those statuses and
 * every transition between them. */
function lifecycle(ctx: Ctx, fields: SourceValue[]) {
  const { own, index, asks } = ctx;
  const lines = ["stateDiagram-v2", "direction LR"];
  const links: Record<string, Rec["ref"]> = {};
  const set = namedBy(index, own.key, "collection", T.set)[0];
  if (set) {
    const keys = vals(set, "states[].key");
    const labels = vals(set, "states[].label");
    const id = (key: string) => (key === "start" ? "[*]" : mermaid.id(`${set.key}|${key}`));
    keys.forEach((k, i) => lines.push(`state "${mermaid.text(labels[i] ?? k)}" as ${id(k)}`));
    const moves = asks.moves.get(set.key)?.items ?? [];
    for (const move of moves)
      lines.push(
        `${id(text(move, "from"))} --> ${id(text(move, "to"))} : ${mermaid.text(text(move, "by") || text(move, "when"))}`,
      );
    return {
      caption: `From the ${set.title} status set and its moves.`,
      source: moves.length ? lines.join("\n") : "",
      links,
      states: keys.length,
    };
  }
  const field = fields.find(
    (f) =>
      text(f, "type") === "enum" &&
      val(findByKey(index, T.enumType, text(f, "enum")), "from") === "statuses",
  );
  if (!field) return { caption: "", source: "", links, states: 0 };
  const moves = index.byKind.get(T.transition) ?? [];
  // A long lifecycle laid out left to right shrinks below reading size; top to bottom keeps the leaf's width.
  if (moves.length > 10) lines[1] = "direction TB";
  const state = (r: Rec | undefined, raw?: string) => {
    if (!r) return raw ? mermaid.id(raw) : "[*]";
    const sid = mermaid.id(r.key);
    if (!links[sid]) {
      links[sid] = r.ref;
      lines.push(`state "${mermaid.text(r.title)}" as ${sid}`);
      if (val(r, "exit") === "true") lines.push(`${sid} --> [*]`);
    }
    return sid;
  };
  for (const m of moves) {
    const from = state(targets(index, m, "from")[0], val(m, "from"));
    const to = state(targets(index, m, "to")[0], val(m, "to"));
    lines.push(`${from} --> ${to} : ${mermaid.text(val(m, "event") ?? val(m, "label") ?? "")}`);
  }
  return {
    caption: `Its ${text(field, "name")} field takes the status records. Arrows are the ${plural(moves.length, "transition")}, labelled by the event each emits. Click a status to open it.`,
    source: moves.length ? lines.join("\n") : "",
    links,
    states: Object.keys(links).length,
  };
}

function collection(ctx: Ctx): KindSays {
  const { own, index } = ctx;
  const kind = (r: Rec) => ctx.label(r.typeName);
  const fields = entry(own.source?.value, "fields")?.items ?? [];
  const life = lifecycle(ctx, fields);
  return {
    parts: [
      part("owner", "Who owns it", targets(index, own, "owner"), { what: kind }),
      {
        id: "lifecycle",
        title: "Its lifecycle",
        rows: life.source
          ? [
              {
                id: "lifecycle",
                mark: <Workflow size={14} className="ak-faint" />,
                title: "The statuses it moves through",
                state: plural(life.states, "status", "statuses"),
                leaf: () => (
                  <Leaf
                    kind="Lifecycle"
                    title={`The statuses ${own.title} moves through`}
                    sentence
                    lead={life.caption}
                  >
                    <Diagram
                      label={`Status lifecycle of ${own.title}`}
                      source={life.source}
                      links={life.links}
                    />
                  </Leaf>
                ),
              },
            ]
          : [],
      },
      {
        id: "fields",
        title: "Its fields",
        rows: fields.map((f, i) => {
          const ref = text(f, "ref");
          const to = ref ? findByKey(index, T.collection, ref) : undefined;
          const values = join(text(f, "enum"), text(f, "values"));
          const name = text(f, "name");
          return {
            id: `field:${i}`,
            title: <Raw>{name}</Raw>,
            what: text(f, "type"),
            detail: ref ? `Points to ${to?.title ?? ref}` : values,
            leaf: () => (
              <Leaf
                kind={`Field of ${own.title}`}
                title={name}
                facts={[
                  { label: "Type", value: text(f, "type") },
                  { label: "Values", value: values },
                  {
                    label: "Points to",
                    value:
                      ref &&
                      (to ? (
                        <ul>
                          <LeafItem detail={val(to, "purpose")}>
                            <RecLink rec={to} />
                          </LeafItem>
                        </ul>
                      ) : (
                        <Raw>{ref}</Raw>
                      )),
                  },
                  { label: "Note", value: text(f, "note") || text(f, "description") },
                ]}
              />
            ),
          };
        }),
      },
      part(
        "written",
        "What writes it",
        [...namedBy(index, own.key, "writes"), ...namedBy(index, own.key, "owns")],
        { what: kind },
      ),
      part(
        "read",
        "What reads it",
        [
          ...namedBy(index, own.key, "inputs"),
          ...namedBy(index, own.key, "uses"),
          ...namedBy(index, own.key, "entities"),
        ],
        { what: kind },
      ),
      part("events", "Events recorded on it", edged(ctx, true, "made-of", T.event), {
        what: (r) => vals(r, "statuses").join(", "),
        detail: (r) => val(r, "note"),
      }),
    ],
  };
}

/** The records an authored list of `kind:key` tokens names. */
const named = (ctx: Ctx, path: string) =>
  vals(ctx.own, path).flatMap((token) => {
    const [tag, ...key] = token.split(":");
    return findByKey(ctx.index, tag, key.join(":")) ?? [];
  });
/** An authored list of plain sentences, or of `{id, t}` choices. */
const sentences = (own: Ctx["own"], field: string, chosen?: string) =>
  (entry(own.source?.value, field)?.items ?? []).flatMap((item, i) => {
    const title = text(item, "t") || text(item, "label") || scalars(item).join(", ");
    return title
      ? [
          {
            id: `${field}:${i}`,
            title,
            state: chosen && text(item, "id") === chosen ? "Suggested" : undefined,
            leaf: () => <Leaf title={title} sentence />,
          },
        ]
      : [];
  });

function scopeCall(ctx: Ctx): KindSays {
  const { own } = ctx;
  const kind = (r: Rec) => ctx.label(r.typeName);
  return {
    missing: val(own, "decision") || val(own, "settled") ? [] : ["Nobody has settled it yet."],
    facts: [
      { label: "Why it matters", wide: true, value: val(own, "why") },
      { label: "Settled as", wide: true, value: val(own, "decision") },
      { label: "Where it stands", value: said(val(own, "agreement")) },
    ],
    parts: [
      { id: "options", title: "The options", rows: sentences(own, "options", val(own, "suggest")) },
      part("touches", "What it touches", named(ctx, "touches"), { what: kind }),
    ],
  };
}

function decision({ own }: Ctx): KindSays {
  return {
    facts: [
      { label: "The question", wide: true, value: val(own, "question") },
      { label: "Chosen", wide: true, value: val(own, "chosen") },
      { label: "Why", wide: true, value: val(own, "rationale") },
      { label: "Not chosen", wide: true, value: val(own, "rejected") },
      { label: "Look again if", wide: true, value: val(own, "revisit_if") },
      { label: "Decided by", value: val(own, "decider") },
    ],
    parts: [],
  };
}

const requirement = ({ own }: Ctx): KindSays => ({
  facts: [{ label: "Priority", value: said(val(own, "priority")) }],
  parts: [{ id: "acceptance", title: "Accepted when", rows: sentences(own, "acceptance") }],
});

export const KINDS: Record<string, (ctx: Ctx) => KindSays> = {
  "scope-question": scopeCall,
  decision,
  requirement,
  [T.agent]: agent,
  [T.event]: event,
  [T.screen]: screen,
  [T.service]: service,
  [T.node]: node,
  [T.connection]: connection,
  [T.collection]: collection,
  [T.user]: user,
  [T.nonUser]: nonUser,
  [T.app]: app,
  [T.flow]: flow,
};
