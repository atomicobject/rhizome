// The Tensions tab's detail pane: one tension, conflict, risk or opportunity as a brief, with the
// claims on each side, who decides, and the next requests that prepare and record the call.
import { NodeLink, Section } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { REQUESTS } from "./lib/decision-requests.ts";
import { answerers, callsFor, sidesOf } from "./lib/decisions.ts";
import type { Conflict, Tagged } from "./lib/decisions.ts";
import { isRestrictedSensitivityValue } from "./lib/modeling.ts";
import { ChatAction, SeverityMark } from "./chat-action.tsx";
import type { ChatItem } from "./chat-action.tsx";
import { sentenceCase } from "./lib/labels.ts";
import type { Data } from "./decisions.tsx";
import { ClaimLink, ClaimRow, ConflictMark, Gate, Linked, NOT_STATED, Options, CallButton, day, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import type { Item } from "./decisions-tensions.tsx";

/** The question claims a tension is asked as, their model questions, and who the text names as
 * deciding. Home's Decides column reads the same. */
function briefParts(d: Data, item: Item, expand: (name: string) => string) {
  const questions = item.slugs.flatMap((s) => {
    const c = d.claimOf(s);
    return c?.kind === "question" ? [c] : [];
  });
  const asked = questions.map((q) => q.slug);
  const modelQuestions = d.questions.filter((q) => asked.includes(q.slug));
  const who = uniq(
    answerers(
      [item.tension?.text, ...questions.map((q) => q.text), ...modelQuestions.map((q) => q.note)]
        .filter(Boolean)
        .join("\n"),
    ).map(expand),
  );
  return { questions, asked, modelQuestions, who };
}

function Sides({ k, conflicts }: { k: Shared; conflicts: Conflict[] }) {
  const column = (claims: Tagged[]) => (
    <div className="ak-d-side">
      {claims.map((c) => (
        <ClaimRow key={c.slug} k={k} slug={c.slug} tag={c.tag} />
      ))}
    </div>
  );
  return (
    <div>
      {sidesOf(conflicts).map((s) => (
        <div key={s.key} className="ak-d-sides">
          {column(s.left)}
          {column(s.right)}
        </div>
      ))}
    </div>
  );
}

function NativeBrief({ k, item }: { k: Shared; item: Item }) {
  const claim = item.nativeClaim!;
  const id = String(claim.kbId ?? claim.id ?? item.key);
  const open = item.nativeOpen !== false;
  const subkind = (claim.subkind ?? "").trim().toLowerCase();
  const typeLabel =
    subkind === "risk" || claim.kind === "risk"
      ? "Risk"
      : subkind === "opportunity"
        ? "Opportunity"
        : "Tension";
  const subjects = claim.subjectIds ?? [];
  const objects = claim.objectIds ?? [];
  const evidence = claim.evidenceIds ?? [];
  const options = claim.optionGroup
    ? (k.native?.items ?? []).filter(
        (it) =>
          (it.kind ?? "").toLowerCase() === "option" &&
          (it.subkind === claim.optionGroup ||
            (k.native?.hypothesisArena?.groups ?? []).some(
              (g) =>
                g.optionGroup === claim.optionGroup &&
                g.options.some((o) => o.id === (it.kbId ?? it.id)),
            )),
      )
    : [];

  const renderTarget = (tid: string) => {
    const rec = k.native?.byId.get(tid);
    if (rec?.ref?.notePath && rec.ref.kind) {
      return (
        <NodeLink key={tid} node={rec.ref as ViewNodeRef} className="ak-prose-link">
          {rec.name || rec.title || rec.headline || tid}
        </NodeLink>
      );
    }
    const mdPath = k.pathOf(tid);
    if (mdPath) {
      return <ClaimLink key={tid} k={k} slug={mdPath} className="ak-prose-link" />;
    }
    return (
      <span key={tid} className="ak-mrow-id">
        {tid}
      </span>
    );
  };

  return (
    <div className="ak-d-brief">
      <header>
        <h2 title={id}>
          {claim.ref?.notePath && claim.ref.kind ? (
            <NodeLink node={claim.ref as ViewNodeRef} className="link-title">
              {item.title}
            </NodeLink>
          ) : (
            item.title
          )}
        </h2>
        <div className="ak-d-meta">
          <SeverityMark value={claim.severity} />
          <span>
            {typeLabel} · {claim.status || (open ? "open" : "resolved")}
          </span>
          <Lock value={claim.sensitivity} />
        </div>
        {open && <Next k={k} item={item} />}
        {claim.statement && <p className="ak-d-sub">{claim.statement}</p>}
        <dl className="ak-d-kv">
          {claim.provenanceSpeaker && (
            <>
              <dt>Raised by</dt>
              <dd>
                {claim.provenanceSpeaker}
                {claim.provenanceSpeakerRole && (
                  <span className="ak-d-muted"> · {claim.provenanceSpeakerRole}</span>
                )}
              </dd>
            </>
          )}
          {claim.reopeningCondition && (
            <>
              <dt>Revisit / trigger</dt>
              <dd>{claim.reopeningCondition}</dd>
            </>
          )}
          {subjects.length > 0 && (
            <>
              <dt>Affects</dt>
              <dd className="ak-d-list">{subjects.map(renderTarget)}</dd>
            </>
          )}
          {objects.length > 0 && (
            <>
              <dt>Related to</dt>
              <dd className="ak-d-list">{objects.map(renderTarget)}</dd>
            </>
          )}
          {evidence.length > 0 && (
            <>
              <dt>Evidence</dt>
              <dd className="ak-d-list">{evidence.map(renderTarget)}</dd>
            </>
          )}
        </dl>
      </header>
      {options.length > 0 && (
        <Section title="Competing options" count={options.length}>
          {() => (
            <ul className="ak-d-rows">
              {options.map((opt) => (
                <li key={String(opt.kbId ?? opt.id)}>
                  {renderTarget(String(opt.kbId ?? opt.id))}
                  {opt.status && <span className="ak-d-muted"> · {opt.status}</span>}
                </li>
              ))}
            </ul>
          )}
        </Section>
      )}
    </div>
  );
}

/** What an item is, in one word: its native kind or subkind, a conflict, or a tension. */
export function kindWord(i: Item) {
  const c = i.nativeClaim;
  if (c) {
    const sub = (c.subkind ?? "").trim();
    return sub ? sentenceCase(sub) : c.kind === "risk" ? "Risk" : "Tension";
  }
  return i.tension ? "Tension" : "Conflict";
}

/** The next steps an open item offers, as task and request; the first is the item's default. */
function nextActions(k: Shared, item: Item): { label: string; prompt: string }[] {
  const claim = item.nativeClaim;
  if (claim) {
    if (item.nativeOpen === false) return [];
    const id = String(claim.kbId ?? claim.id ?? item.key);
    return [
      {
        label: "Plan approach",
        prompt: `Using the kb skill (references/steer.md), help decide a concrete approach for ${id} ("${item.title}") and recommend the cheapest effective definition strategy. Write nothing until I confirm.`,
      },
      {
        label: "Record decision",
        prompt: `Using the kb skill (references/steer.md), once I confirm what we decided for ${id} ("${item.title}"), record a KbClaim(kind: "decision", predicate: "resolves", objects: ["${id}"]) with deciders and reopeningCondition and mark ${id} resolved. Write nothing until I confirm.`,
      },
    ];
  }
  const { d } = k;
  const openConflicts = item.conflicts.filter((c) => c.open);
  if (item.conflicts.length > 0 && !openConflicts.length) return [];
  const { asked, who } = briefParts(d, item, k.expand);
  const calls = callsFor(d.calls, asked, item.conflicts.map((c) => c.id));
  const claims = item.slugs.map(d.claimOf);
  const ask = item.conflicts.length || calls.length || who.length;
  return [
    ask
      ? {
          label: "Prepare the ask",
          prompt: REQUESTS.prepareAsk({
            title: item.title,
            who,
            conflicts: openConflicts.map((c) => c.id),
            claims,
            calls,
            product: k.product,
          }),
        }
      : { label: "Draft a brief", prompt: REQUESTS.tensionBrief({ title: item.title, claims, product: k.product }) },
    ...(openConflicts.length
      ? [{ label: "Record resolution", prompt: REQUESTS.recordResolution(openConflicts, d.claimOf) }]
      : []),
  ];
}

const chatItem = (item: Item, a: { label: string; prompt: string }): ChatItem => ({
  id: item.key,
  title: item.title,
  task: a.label,
  prompt: a.prompt,
});

/** The item's default chat item, for the row checkbox; undefined when nothing is left to do. */
export function rowItem(k: Shared, item: Item) {
  const [first] = nextActions(k, item);
  return first && chatItem(item, first);
}

function Next({ k, item }: { k: Shared; item: Item }) {
  const actions = nextActions(k, item);
  if (!actions.length) return null;
  return (
    <div className="ak-d-next">
      <span className="ak-d-muted">Next</span>
      {actions.map((a) => (
        <ChatAction key={a.label} label={a.label} prompt={a.prompt} item={chatItem(item, a)} />
      ))}
    </div>
  );
}

const LOCK = (
  <svg viewBox="0 0 24 24" width="12" height="12" aria-hidden="true" className="kb-ico">
    <rect x="4" y="11" width="16" height="10" rx="2" />
    <path d="M8 11V7a4 4 0 0 1 8 0v4" />
  </svg>
);
/** A restricted sensitivity as a lock and its plain name, e.g. "Team only". */
function Lock({ value }: { value?: string | null }) {
  return isRestrictedSensitivityValue(value) ? (
    <span className="ak-d-lock">
      {LOCK}
      {sentenceCase(String(value))}
    </span>
  ) : null;
}

export function Brief({ k, item }: { k: Shared; item: Item }) {
  if (item.nativeClaim) return <NativeBrief k={k} item={item} />;
  const { d } = k;
  const { questions, asked, modelQuestions, who } = briefParts(d, item, k.expand);
  const calls = callsFor(
    d.calls,
    asked,
    item.conflicts.map((c) => c.id),
  );
  const openConflicts = item.conflicts.filter((c) => c.open);
  const settled = item.conflicts.length > 0 && !openConflicts.length;
  const inPairs = new Set(item.conflicts.flatMap((c) => c.pair));
  const questionPaths = new Set(questions.map((q) => q.path));
  const also = item.slugs.filter((s) => !inPairs.has(s) && !questionPaths.has(s));
  const gates = uniq([
    ...modelQuestions.flatMap((q) => q.gates),
    ...calls.flatMap((s) => s.touches),
  ]);
  const dependents = item.conflicts.flatMap((c) => c.dependents);
  return (
    <div className="ak-d-brief">
      <header>
        <h2 title={item.key}>{item.title}</h2>
        <div className="ak-d-meta">
          <span>{kindWord(item)}</span>
          {item.conflicts.map((c) => (
            <ConflictMark key={c.id} c={c} />
          ))}
        </div>
        {!settled && <Next k={k} item={item} />}
        {item.tension && item.sub && <p className="ak-d-sub">{item.sub}</p>}
        <dl className="ak-d-kv">
          {!settled && (
            <>
              <dt>Who decides</dt>
              <dd>
                {who.length ? (
                  <>
                    <span className="ak-d-b">{who.join(", ")}</span>{" "}
                    <span className="ak-d-muted">
                      inferred from the question text, not a recorded field
                    </span>
                  </>
                ) : (
                  <span className="ak-d-muted">{NOT_STATED}</span>
                )}
              </dd>
            </>
          )}
          {questions.length > 0 && (
            <>
              <dt>Asked as</dt>
              <dd className="ak-d-list">
                {questions.map((q) => (
                  <ClaimLink key={q.path} k={k} slug={q.path} className="ak-prose-link" />
                ))}
              </dd>
            </>
          )}
          {item.conflicts.map((c) => (
            <Conflicted key={c.id} k={k} c={c} />
          ))}
        </dl>
        {openConflicts
          .filter((c) => c.fields.Rule)
          .map((c) => (
            <p key={c.id} className="ak-d-note">
              <span className="ak-mrow-id">{c.id}</span> Still open because: {c.fields.Rule}.
            </p>
          ))}
      </header>
      {item.conflicts.length > 0 && <Sides k={k} conflicts={item.conflicts} />}
      {also.length > 0 && (
        <div>
          <h3 className="ak-d-h3">
            {item.conflicts.length ? "Also bears on it" : "Claims on this tension"}
          </h3>
          {also.map((s) => (
            <ClaimRow key={s} k={k} slug={s} />
          ))}
        </div>
      )}
      {!settled &&
        (calls.length ? (
          calls.map((s) => (
            <Section
              key={s.id}
              title="Options"
              count={s.options.length}
              caption={
                <>
                  Scope call: <CallButton k={k} call={s} />
                </>
              }
            >
              {() => <Options call={s} />}
            </Section>
          ))
        ) : (
          <p className="ak-empty">
            No options are modelled for this tension yet. A scope call in scope-questions.yaml would
            add them.
          </p>
        ))}
      {!settled && (
        <Section
          title="What rests on it"
          count={dependents.length + gates.length}
          caption="Claims that rest on one side, and model rows that wait for the answer."
          empty={
            dependents.length + gates.length
              ? undefined
              : "Nothing is recorded as waiting on this yet."
          }
        >
          {() => (
            <ul className="ak-d-rows">
              {dependents.map((x) => (
                <li key={`${x.slug}>${x.on}`}>
                  <ClaimLink k={k} slug={x.slug} />{" "}
                  <span className="ak-d-muted">{x.kind === "artifact" ? "cites" : "rests on"}</span>{" "}
                  <ClaimLink k={k} slug={x.on} className="ak-prose-link" />
                </li>
              ))}
              {gates.map((g) => (
                <li key={g}>
                  <Gate k={k} gate={g} />
                </li>
              ))}
            </ul>
          )}
        </Section>
      )}
    </div>
  );
}

/** One conflict entry's facts as rows of the brief's list. */
function Conflicted({ k, c }: { k: Shared; c: Conflict }) {
  return (
    <>
      <dt>Conflict</dt>
      <dd className="ak-d-list">
        <NodeLink node={c.ref as ViewNodeRef} className="ak-mrow-id">
          {c.id}
        </NodeLink>
        <ConflictMark c={c} />
        {c.fields.Detected && <span className="ak-d-muted">detected {day(c.fields.Detected)}</span>}
      </dd>
      {!c.open && c.fields.Winner && (
        <>
          <dt>Stands</dt>
          <dd>
            <ClaimLink k={k} slug={c.fields.Winner} className="ak-prose-link" />
          </dd>
        </>
      )}
      {!c.open && c.fields.Rule && (
        <>
          <dt>Rule</dt>
          <dd>{c.fields.Rule}</dd>
        </>
      )}
      {c.fields.Resolution && (
        <>
          <dt>Resolution</dt>
          <dd>
            <Linked k={k} text={c.fields.Resolution} />
          </dd>
        </>
      )}
    </>
  );
}

