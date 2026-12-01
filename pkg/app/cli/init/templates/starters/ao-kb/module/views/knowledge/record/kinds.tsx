/** Dedicated sections for the model kinds people open most: the system kinds here, people and
 * screens in kinds-people.tsx. Each reads the record's typed values and resolved links, and the
 * model index for records that name it. */
import type { ReactNode } from "react";
import { Diagram, Section, mermaid } from "@rhizome/kit";
import type { SourceValue } from "../lib/model.ts";
import { findByKey, namedBy, targets, val, vals } from "./data.ts";
import type { Rec } from "./data.ts";
import { Item, Items, RecLink, Row, Text } from "./shared.tsx";
import type { Ctx } from "./shared.tsx";
import { Code, Contract, Risk, T, edged, entry, join, text, unique } from "./kind-parts.tsx";
import { App, Flow, NonUser, Screen, User } from "./kinds-people.tsx";

function Agent({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  const gate = t("human_gate");
  const accuracy = t("accuracy");
  const job = t("job")[0];
  const autonomy = val(own, "autonomy");
  return (
    <Contract
      title="Contract"
      caption="Read top to bottom: what starts a run, what it reads and checks, what it writes, who confirms, and how its accuracy is measured."
    >
      <Row label="1 · Starts when">
        <Text value={val(own, "trigger")} />
        <Items
          recs={[...t("events"), ...t("timers")]}
          aside={(r) => ctx.label(r.typeName)}
          note={(r) => val(r, "note") ?? val(r, "what")}
        />
      </Row>
      <Row label="2 · Reads">
        <Items
          recs={t("inputs")}
          aside={(r) => ctx.label(r.typeName)}
          note={(r) => val(r, "purpose")}
        />
        {t("sources").length > 0 && (
          <Items
            recs={t("sources")}
            aside={(r) => ctx.label(r.typeName)}
            note={(r) => join(val(r, "kind"), val(r, "tech"))}
          />
        )}
        {vals(own, "documents").length > 0 && (
          <p className="ak-r-meta">Documents: {vals(own, "documents").join(", ")}</p>
        )}
      </Row>
      <Row label="3 · Checks">
        <Items recs={t("checks")} note={(r) => val(r, "statement")} />
      </Row>
      <Row label="4 · Writes and emits">
        <Items
          recs={[...t("writes"), ...t("emits")]}
          aside={(r) => ctx.label(r.typeName)}
          note={(r) => val(r, "note")}
        />
      </Row>
      <Row label="5 · A person confirms">
        {autonomy && <p className="ak-r-meta">Autonomy: {autonomy}</p>}
        {gate.length ? (
          <Items
            recs={gate}
            aside={(r) => ctx.label(r.typeName)}
            note={(r) =>
              r.kind === T.transition
                ? join(`${val(r, "from")} → ${val(r, "to")}`, val(r, "actor"))
                : join(
                    vals(r, "roles").length ? `roles ${vals(r, "roles").join(", ")}` : "",
                    val(r, "note"),
                  )
            }
          />
        ) : (
          <Risk>No human gate recorded: results count without a person confirming them.</Risk>
        )}
      </Row>
      <Row label="6 · Accuracy bar">
        {accuracy.length ? (
          <Items
            recs={accuracy}
            aside={(r) => ctx.label(r.typeName)}
            note={(r) =>
              r.kind === T.indicator
                ? join(
                    val(r, "metric"),
                    val(r, "direction") && `aim ${val(r, "direction")}`,
                    val(r, "threshold") ?? val(r, "baseline"),
                  )
                : (val(r, "measure") ?? val(r, "statement"))
            }
          />
        ) : (
          <Risk>No accuracy bar recorded.</Risk>
        )}
        <p className="ak-r-meta">
          Evaluation set: {val(own, "eval_set") ?? <Risk>not recorded</Risk>}
        </p>
      </Row>
      <Row label="7 · Bound by">
        <Items recs={t("constraints")} note={(r) => val(r, "statement")} />
      </Row>
      <Row label="8 · Runs in">
        <Items recs={t("service")} note={(r) => val(r, "kind")} />
        {job && (
          <ul className="ak-r-items">
            <Item rec={job} aside="Worker job" note={val(job, "trigger")} />
          </ul>
        )}
        {val(own, "failure_mode") && (
          <p className="ak-r-meta">When it fails: {val(own, "failure_mode")}</p>
        )}
      </Row>
    </Contract>
  );
}

/** Whether a free-text trigger names an event type as a whole token. */
const mentions = (trigger: string | undefined, key: string) =>
  !!trigger &&
  new RegExp(`(^|[^\\w.])${key.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}([^\\w.]|$)`).test(trigger);

function Event({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const emitters = unique([
    ...namedBy(index, own.key, "emits"),
    ...namedBy(index, own.key, "event"),
    ...edged(ctx, false, "emits"),
  ]);
  const starters = unique(namedBy(index, own.key, "events"));
  const jobs = (index.byKind.get(T.job) ?? []).filter((j) =>
    mentions(val(j, "trigger"), own.title),
  );
  const parent = edged(ctx, false, "made-of", T.collection);
  return (
    <Contract
      title="Event"
      caption="Who emits it, what it starts, the record it belongs to, and the status it moves that record to."
    >
      <Row label="Emitted by">
        <Items
          recs={emitters}
          aside={(r) => ctx.label(r.typeName)}
          note={(r) =>
            r.kind === T.transition
              ? join(`${val(r, "from")} → ${val(r, "to")}`, val(r, "actor"), val(r, "trigger"))
              : val(r, "purpose")
          }
        />
      </Row>
      <Row label="Starts">
        {starters.length + jobs.length ? (
          <>
            {starters.length > 0 && (
              <Items
                recs={starters}
                aside={(r) => ctx.label(r.typeName)}
                note={(r) => val(r, "purpose")}
              />
            )}
            {jobs.length > 0 && (
              <Items
                recs={jobs}
                aside={() => "Worker job, named in its trigger"}
                note={(r) => val(r, "trigger")}
              />
            )}
          </>
        ) : (
          <span className="ak-r-none">Nothing recorded starts on it</span>
        )}
      </Row>
      <Row label="Part of">
        <Items recs={parent} note={(r) => val(r, "purpose")} />
      </Row>
      <Row label="Moves the record to">
        <Items
          recs={targets(index, own, "statuses")}
          note={(r) => join(val(r, "stage"), val(r, "into_by"))}
        />
      </Row>
    </Contract>
  );
}

function Service({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  return (
    <Contract
      title="Service"
      caption="What it owns and reads, where it runs, its jobs, and the agents it runs."
    >
      <Row label="Owns">
        <Items recs={t("owns")} note={(r) => val(r, "purpose")} />
      </Row>
      <Row label="Reads">
        <Items recs={t("uses")} />
      </Row>
      <Row label="Depends on">
        <Items recs={t("depends_on")} note={(r) => val(r, "kind")} />
      </Row>
      <Row label="Runs on">
        <Items
          recs={unique([...t("deployable"), ...namedBy(index, own.key, "hosts", T.node)])}
          note={(r) => join(val(r, "kind"), val(r, "tech"))}
        />
      </Row>
      <Row label="Jobs">
        <Items recs={edged(ctx, true, "made-of", T.job)} note={(r) => val(r, "trigger")} />
      </Row>
      <Row label="Agents it runs">
        <Items
          recs={namedBy(index, own.key, "service", T.agent)}
          aside={(r) => val(r, "job")}
          note={(r) => val(r, "trigger")}
        />
      </Row>
      {t("capability").length > 0 && (
        <Row label="Capability">
          <Items recs={t("capability")} />
        </Row>
      )}
    </Contract>
  );
}

const connectionNote = (ctx: Ctx, c: Rec, end: "from" | "to") => {
  const other = targets(ctx.index, c, end)[0];
  return join(
    `${end === "to" ? "to" : "from"} ${other?.title ?? val(c, end) ?? "?"}`,
    val(c, "protocol"),
    val(c, "label"),
  );
};
function Node({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  return (
    <Contract
      title="Architecture node"
      caption="Where it sits, what it hosts, and what connects to it."
    >
      <Row label="Technology">{val(own, "tech") && <Text value={val(own, "tech")} />}</Row>
      <Row label="Boundary and environment">
        <Items
          recs={[...t("boundary"), ...t("environment")]}
          aside={(r) => ctx.label(r.typeName)}
        />
      </Row>
      <Row label="Hosts">
        <Items recs={t("hosts")} note={(r) => val(r, "kind")} />
      </Row>
      <Row label="Connects to">
        <Items
          recs={namedBy(index, own.key, "from", T.connection)}
          note={(r) => connectionNote(ctx, r, "to")}
        />
      </Row>
      <Row label="Connected from">
        <Items
          recs={namedBy(index, own.key, "to", T.connection)}
          note={(r) => connectionNote(ctx, r, "from")}
        />
      </Row>
      <Row label="Read by agents">
        <Items recs={namedBy(index, own.key, "sources", T.agent)} />
      </Row>
    </Contract>
  );
}

function Connection({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const from = targets(index, own, "from")[0];
  const to = targets(index, own, "to")[0];
  return (
    <Contract title="Connection">
      <Row label="From → to">
        {from ? <RecLink rec={from} /> : <Code>{val(own, "from")}</Code>} →{" "}
        {to ? <RecLink rec={to} /> : <Code>{val(own, "to")}</Code>}
      </Row>
      <Row label="Protocol">{val(own, "protocol")}</Row>
      <Row label="Carries">{val(own, "label")}</Row>
    </Contract>
  );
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
    for (const move of asks.moves.get(set.key)?.items ?? [])
      lines.push(
        `${id(text(move, "from"))} --> ${id(text(move, "to"))} : ${mermaid.text(text(move, "by") || text(move, "when"))}`,
      );
    return {
      caption: `From the ${set.title} status set and its moves.`,
      source: lines.length > 2 + keys.length ? lines.join("\n") : "",
      links,
    };
  }
  const field = fields.find(
    (f) =>
      text(f, "type") === "enum" &&
      val(findByKey(index, T.enumType, text(f, "enum")), "from") === "statuses",
  );
  if (!field) return { caption: "", source: "", links };
  const moves = index.byKind.get(T.transition) ?? [];
  // A long lifecycle laid out left to right shrinks below reading size; top to bottom keeps the page's width.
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
    caption: `Its ${text(field, "name")} field takes the status records (enum ${text(field, "enum")}); arrows are the ${moves.length} transitions, labelled by the event each emits. Click a status to open it.`,
    source: moves.length ? lines.join("\n") : "",
    links,
  };
}
function Collection({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const events = edged(ctx, true, "made-of", T.event);
  const fields = entry(own.source?.value, "fields")?.items ?? [];
  const readers = unique([
    ...namedBy(index, own.key, "inputs"),
    ...namedBy(index, own.key, "uses"),
    ...namedBy(index, own.key, "entities"),
  ]);
  const writers = unique([
    ...namedBy(index, own.key, "writes"),
    ...namedBy(index, own.key, "owns"),
  ]);
  const life = lifecycle(ctx, fields);
  return (
    <>
      <Contract
        title="Collection"
        caption="Who owns, reads and writes it, its fields, and the events recorded on it."
      >
        <Row label="Owner">
          <Items recs={targets(index, own, "owner")} />
        </Row>
        <Row label="Written by">
          <Items recs={writers} aside={(r) => ctx.label(r.typeName)} />
        </Row>
        <Row label="Read by">
          <Items recs={readers} aside={(r) => ctx.label(r.typeName)} />
        </Row>
        <Row label="Fields">
          {fields.length ? (
            <ul className="ak-r-fields">
              {fields.map((f, i) => {
                const ref = text(f, "ref");
                const to = ref ? findByKey(index, T.collection, ref) : undefined;
                return (
                  <li key={i}>
                    <Code>{text(f, "name")}</Code>{" "}
                    <span className="ak-r-kind">{text(f, "type")}</span>
                    {ref && <> → {to ? <RecLink rec={to} /> : <Code>{ref}</Code>}</>}
                    {text(f, "enum") && <span className="ak-r-kind"> {text(f, "enum")}</span>}
                    {text(f, "values") && <span className="ak-r-kind"> {text(f, "values")}</span>}
                  </li>
                );
              })}
            </ul>
          ) : (
            <span className="ak-r-none">None recorded</span>
          )}
        </Row>
        <Row label="Events">
          <Items
            recs={events}
            aside={(r) => vals(r, "statuses").join(", ")}
            note={(r) => val(r, "note")}
          />
        </Row>
      </Contract>
      {life.source && (
        <Section title="Status lifecycle" caption={life.caption}>
          <Diagram
            label={`Status lifecycle of ${own.title}`}
            source={life.source}
            links={life.links}
            className="ak-r-chart"
          />
        </Section>
      )}
    </>
  );
}

export const KIND_SECTIONS: Record<string, (props: { ctx: Ctx }) => ReactNode> = {
  [T.agent]: Agent,
  [T.event]: Event,
  [T.screen]: Screen,
  [T.service]: Service,
  [T.node]: Node,
  [T.connection]: Connection,
  [T.collection]: Collection,
  [T.user]: User,
  [T.nonUser]: NonUser,
  [T.app]: App,
  [T.flow]: Flow,
};
