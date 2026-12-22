// One recommendation as a leaf: what it proposes, why, its evidence, and what
// the reviewer can do with it. The workspace shows it beside the list, and the
// compounding-item view as a page. Every call goes through the module's actions.
import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  Ask,
  DisclosureIcon,
  Flag,
  Leaf,
  LeafAction,
  LeafItem,
  NoteLink,
  RelativeTime,
  Section,
  citeTarget,
  openView,
  sectionStatus,
  useActionCommand,
  useActionQuery,
  type LeafFact,
} from "@rhizome/kit";
import { Markdown } from "@rhizome/kit/markdown";
import { Input } from "@rhizome/ui";
import { ArrowUpRight, Check, EyeOff, Play, X } from "lucide-react";

export type Recommendation = {
  /** `proposal:<cluster>` or `finding:<path>`. */
  ref: string;
  kind: "proposal" | "finding";
  response: string | null;
  summary: string;
  cluster?: string;
  tier?: string;
  status?: string;
  /** The draft as it stands; approving or rejecting an older one is refused. */
  revision?: string;
  path?: string;
  assignee?: string | null;
  actionItem?: string | null;
  reviewedOn?: string;
};

type Evidence = {
  harness: string;
  session: string;
  ts?: string;
  toolCalls?: number;
  text: string;
};

type Proposal = {
  statement: string;
  why?: string;
  responseReason?: string;
  change?: string;
  guardRule?: {
    tool: string;
    command?: string;
    path?: string;
    reason: string;
    alternative: string;
  };
  edit?: { document: string; old: string; new: string };
  question?: string;
  owner?: string;
  appliesTo?: string[];
  commands?: string[];
  target?: string;
  workaround?: boolean;
  recurrence?: { finding: string };
  rejected?: { reason: string; notes?: string };
  verification?: { path: string; checked: string }[];
  verified?: { at?: string };
};

type Item = Recommendation & {
  /** Still a recommendation, so its actions apply. */
  current: boolean;
  proposal?: Proposal;
  sources?: Evidence[];
  open?: boolean;
  note?: string;
};

export const RESPONSE_LABEL: Record<string, string> = {
  remember: "Remember",
  document: "Document",
  fix: "Fix",
  guard: "Guard",
  ask: "Ask",
  none: "Not chosen",
};
export const responseLabel = (response: string | null | undefined) =>
  RESPONSE_LABEL[response ?? "none"] ?? response;

export const RESPONSE_USE = {
  remember: "A fact that agents cannot learn from the code",
  document: "An edit to a document that is wrong or silent",
  fix: "A change to the code or a tool",
  guard: "A check that stops a repeated mistake",
  ask: "A question for the person who decides",
};

/** What an approval does to the repository, so the reader knows before pressing it. */
const APPROVAL: Record<string, string> = {
  remember: "Approving saves this as a context shard, which agents read when it applies.",
  document: "Approving makes this edit in the document.",
  fix: "Approving opens an action item for this change, and your agent starts on it.",
  guard: "Approving opens an action item for this check, and your agent starts on it.",
  ask: "Approving opens an action item with this question.",
  none: "Your agent will ask you which response fits.",
};

/** What handing over an approved finding asks the agent to do. */
const START: Record<string, string> = {
  fix: "Start the fix",
  guard: "Start the guard",
  ask: "Send the question",
};

const ago = new Intl.RelativeTimeFormat("en", { numeric: "auto" });

/** "yesterday", "3 hours ago", then "on Dec 2". */
export function when(value: string) {
  const time = new Date(value);
  const minutes = Math.round((Date.now() - time.getTime()) / 60_000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return ago.format(-minutes, "minute");
  if (minutes < 24 * 60) return ago.format(-Math.round(minutes / 60), "hour");
  const days = Math.round(minutes / (24 * 60));
  return days < 7 ? ago.format(-days, "day") : `on ${shortDay(value)}`;
}

/** "Dec 2", with the year when it is another one. A bare date is that day everywhere. */
export function shortDay(value: string) {
  const time = new Date(value);
  return time.toLocaleDateString("en", {
    month: "short",
    day: "numeric",
    year: time.getFullYear() === new Date().getFullYear() ? undefined : "numeric",
    timeZone: value.length === 10 ? "UTC" : undefined,
  });
}

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${n.toLocaleString("en")} ${n === 1 ? one : many}`;

/** The first sentence names the record, and the rest is its lead. */
export function sentences(statement: string): [string, string] {
  const [, first, rest] = statement.match(/^(.{20,}?[.!?])\s+(?=[A-Z`"“])([\s\S]*)$/) ?? [
    "",
    statement,
    "",
  ];
  return [first.replace(/\.$/, ""), rest];
}

/** Prose from a proposal, with its `code` set as code. */
export function Prose({ children }: { children: string }) {
  return children
    .split(/(`[^`]+`)/)
    .map((part, k) => (k % 2 ? <code key={k}>{part.slice(1, -1)}</code> : part));
}

/** A person link as findings write it, `[[docs/people/sam|Sam]]`. */
export function personOf(link: string | null | undefined) {
  const [, path, alias] = link?.match(/^\[\[([^\]|]+)(?:\|(.*))?\]\]$/) ?? [];
  return path ? { path: `${path}.md`, name: alias || path.split("/").at(-1)! } : null;
}

function Person({ link }: { link?: string | null }) {
  const person = personOf(link);
  return person ? <NoteLink path={person.path}>{person.name}</NoteLink> : link;
}

const Code = ({ children }: { children: ReactNode }) => (
  <pre className="mt-1.5 overflow-auto whitespace-pre-wrap rounded-md bg-sunk px-3 py-2 font-mono text-xs leading-5">
    {children}
  </pre>
);

/** Paths or commands, one a line; nothing for none, so a leaf drops the fact. */
export const codes = (values: string[] = []) =>
  values.length > 0 && (
    <ul className="m-0 list-none p-0">
      {values.map((value) => (
        <li key={value}>
          <code>{value}</code>
        </li>
      ))}
    </ul>
  );

export const openItem = (ref: string) =>
  openView("compounding-item", { kind: "standalone" }, { item: ref });

/** Builds the module's request for some recommendations, each pinned to the draft that was read. */
export function useRequest() {
  const command = useActionCommand<{ prompt: string }>("compounding/prompt");
  return async (items: { ref: string; revision?: string }[]) => {
    const { prompt } = await command.mutateAsync({
      items: items.map(({ ref, revision }) => (revision ? `${ref}@${revision}` : ref)),
    });
    return prompt;
  };
}

const REASONS = ["Not relevant", "Wrong", "Already fixed"];

/** The foot while a proposal is being rejected: why, and it is gone from this review. */
function RejectActions({
  cluster,
  revision,
  onDone,
  onCancel,
}: {
  cluster: string;
  revision: string;
  onDone: () => void;
  onCancel: () => void;
}) {
  const dismiss = useActionCommand("compounding/dismiss");
  const [typed, setTyped] = useState("");
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => form.current?.querySelector<HTMLElement>(":scope > button")?.focus(), []);
  const reject = (reason: string) =>
    dismiss.mutate({ cluster, revision, reason }, { onSuccess: onDone });
  return (
    <form
      ref={form}
      aria-label="Why reject it"
      className="contents"
      onKeyDown={(event) => {
        if (event.key !== "Escape") return;
        event.preventDefault();
        onCancel();
      }}
      onSubmit={(event) => {
        event.preventDefault();
        if (typed.trim() && !dismiss.isPending) reject(typed.trim());
      }}
    >
      <div className="flex w-full items-center">
        <p
          className="m-0 flex-1 px-2 text-muted-foreground"
          role={dismiss.error ? "alert" : undefined}
        >
          {dismiss.error ? (
            <span className="text-risk">Not rejected: {dismiss.error.message}</span>
          ) : (
            "Why? This changes your own review only."
          )}
        </p>
        <LeafAction end onClick={onCancel}>
          Cancel
        </LeafAction>
      </div>
      {REASONS.map((reason) => (
        <LeafAction
          key={reason}
          disabled={dismiss.isPending}
          onClick={() => reject(reason.toLowerCase())}
        >
          {reason}
        </LeafAction>
      ))}
      <Input
        className="mx-1 h-[30px] w-40"
        aria-label="Another reason"
        placeholder="Another reason"
        value={typed}
        onChange={(event) => setTyped(event.target.value)}
      />
    </form>
  );
}

/** A note's own sections. Its heading, statement, and action item are already on the leaf. */
export const NoteSections = ({ note }: { note: string }) =>
  note
    .replace(/\r\n/g, "\n")
    .split(/\n(?=## )/)
    .slice(1)
    .map((section) => section.match(/^## (.*)\n([\s\S]*)$/))
    .map(
      (match) =>
        match &&
        match[1] !== "Action item" &&
        match[2].trim() && (
          <Section key={match[1]} title={match[1]}>
            <Markdown>{match[2]}</Markdown>
          </Section>
        ),
    );

/** Every field a proposal can carry; the leaf leaves out the blank ones. */
const proposalFacts = (p: Proposal, response: string | null, status?: string): LeafFact[] => [
  {
    label: "Approved before",
    value:
      status === "missing" &&
      "Its file is on no branch, so it is back for review as it was approved.",
  },
  {
    label: "Came back",
    value: p.recurrence && (
      <>
        Agents hit this again after <NoteLink path={p.recurrence.finding}>its finding</NoteLink> was
        marked done.
      </>
    ),
  },
  {
    label: "Not confirmed",
    value:
      p.rejected &&
      `The check against the repository did not confirm it: ${p.rejected.reason.replaceAll("_", " ")}. ${p.rejected.notes ?? ""}`,
  },
  {
    label: "Response",
    value: (
      <>
        <strong className="font-semibold">{responseLabel(response)}.</strong>{" "}
        {p.responseReason && <Prose>{p.responseReason}</Prose>}{" "}
        <span className="text-muted-foreground">{APPROVAL[response ?? "none"]}</span>
      </>
    ),
  },
  {
    label: "Edit",
    value: p.edit && (
      <>
        <NoteLink path={p.edit.document}>{p.edit.document}</NoteLink>
        <Code>
          <del className="text-muted-foreground">{p.edit.old}</del>
          {"\n"}
          <ins className="font-semibold no-underline">{p.edit.new}</ins>
        </Code>
      </>
    ),
  },
  { label: "Change", value: p.change && <Prose>{p.change}</Prose> },
  {
    label: "Rule",
    value: p.guardRule && (
      <>
        Stops {p.guardRule.tool} on <code>{p.guardRule.command ?? p.guardRule.path}</code>, and
        tells the agent: “{p.guardRule.reason}” Instead: <code>{p.guardRule.alternative}</code>
      </>
    ),
  },
  { label: "Question", value: p.question && <Prose>{p.question}</Prose> },
  { label: "Owner", value: p.owner && <Person link={p.owner} /> },
  { label: "Why it matters", value: p.why && <Prose>{p.why}</Prose> },
  {
    label: "Caution",
    value: p.workaround && (
      <Flag tone="warning" label="it is a workaround">
        It teaches agents to work around a defect, so the defect stays.
      </Flag>
    ),
  },
  { label: "Applies to", value: codes(p.appliesTo) },
  { label: "Commands", value: codes(p.commands) },
  { label: "Target", value: p.target && <code>{p.target}</code> },
];

const tier = (value?: string) =>
  value === "A"
    ? "Seen in two or more sessions"
    : "Seen in one session and confirmed in the repository";

function Source({ source, first }: { source: Evidence; first: boolean }) {
  const [open, setOpen] = useState(first);
  return (
    <details open={open} onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary className="flex cursor-pointer list-none items-center gap-1.5 py-1">
        <DisclosureIcon open={open} />
        <span>
          {source.harness === "codex" ? "Codex" : "Claude"} session{" "}
          <code>{source.session.slice(0, 8)}</code>
          <span className="text-muted-foreground">
            {source.ts && `, ${shortDay(source.ts)}`}
            {source.toolCalls ? `, ${plural(source.toolCalls, "tool call")}` : ""}
          </span>
        </span>
      </summary>
      <blockquote className="mx-0 mb-2 mt-1 max-h-72 overflow-auto whitespace-pre-wrap border-0 border-l-2 border-solid border-[var(--rule)] py-0 pl-3 text-muted-foreground">
        {source.text}
      </blockquote>
    </details>
  );
}

function Evidence({ item }: { item: Item }) {
  const sources = item.sources ?? [];
  const checks = item.proposal?.verification ?? [];
  return (
    <>
      {sources.length > 0 && (
        <Section
          title="Evidence"
          count={sources.length}
          caption={`${tier(item.tier)}. Secrets are removed.`}
        >
          {sources.map((source, k) => (
            <Source key={k} source={source} first={k === 0} />
          ))}
        </Section>
      )}
      {checks.length > 0 && (
        <Section title="Checked in the repository" count={checks.length}>
          <ul>
            {checks.map((check) => (
              <LeafItem key={check.path} detail={<code>{check.path}</code>}>
                <Prose>{check.checked}</Prose>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </>
  );
}

export type ItemLeafProps = {
  itemRef: string;
  /** What the list already has, shown while the rest loads. */
  row?: Recommendation;
  /** The draft the reader has read; it goes with every approval and rejection. */
  revision?: string;
  onRead: (revision: string) => void;
  /** Mining holds the review, so nothing can be approved or rejected. */
  locked?: boolean;
  /** Handed to an agent on this visit. */
  asked?: boolean;
  onAsked?: () => void;
  onRemoved?: () => void;
  /** The label of the one request for everything, such as "Approve 6, start 3". */
  batch?: string;
  held?: boolean;
  onHold?: () => void;
  /** The leaf is the whole page, so no key works and it has no page to open. */
  page?: boolean;
};

export function ItemLeaf({
  itemRef,
  row,
  revision,
  onRead,
  locked = false,
  asked = false,
  onAsked,
  onRemoved,
  batch,
  held = false,
  onHold,
  page = false,
}: ItemLeafProps) {
  const query = useActionQuery<Item>("compounding/item", { ref: itemRef });
  const request = useRequest();
  const hide = useActionCommand("compounding/hide");
  const [rejecting, setRejecting] = useState(false);
  const item = query.data;
  const known = item ?? row;

  // Opening a proposal reads its draft. One redrafted while it is open does
  // not count as read until the reader says so.
  const drafted = item?.revision;
  const opened = useRef(false);
  useEffect(() => {
    if (!drafted || opened.current) return;
    opened.current = true;
    onRead(drafted);
  }, [drafted, onRead]);
  const redrafted = opened.current && drafted && revision && drafted !== revision;

  const key = (letter: string) => (page ? undefined : letter);
  const [title, lead] = sentences(known?.summary ?? itemRef);
  // `proposal:<cluster>` or `finding:<path>`.
  const [, kind, id] = itemRef.match(/^(\w+):(.*)$/) ?? ["", "proposal", itemRef];
  const finding = kind === "finding";
  const current = item ? item.current : row !== undefined;
  const p = item?.proposal;
  const off = locked || !item;

  const hand = async () => {
    const text = await request([{ ref: itemRef, revision }]);
    onAsked?.();
    return text;
  };

  // In the leaf and not in its foot, which has room for one line of actions.
  const inBatch: LeafFact = {
    label: "All at once",
    value: current && onHold && !asked && (
      <>
        {held ? "Left out" : "Part"}
        {batch && ` of “${batch}”`}.{" "}
        <button
          type="button"
          className="rz-text-button"
          title={`${held ? "Include it" : "Hold it back"} (H)`}
          aria-keyshortcuts="H"
          onClick={onHold}
        >
          {held ? "Include it" : "Hold it back"}
        </button>
      </>
    ),
  };

  const actions = rejecting ? (
    <RejectActions
      cluster={id}
      revision={revision ?? ""}
      onCancel={() => setRejecting(false)}
      onDone={() => {
        setRejecting(false);
        onRemoved?.();
      }}
    />
  ) : (
    <>
      {current && (
        <Ask
          mode="send"
          end={false}
          icon={finding ? <Play /> : <Check />}
          label={finding ? START[known?.response ?? "fix"] : "Approve"}
          shortcut={key("Y") ?? null}
          disabled={off || Boolean(redrafted)}
          text={hand}
        />
      )}
      {current && !finding && (
        <LeafAction
          icon={<X />}
          shortcut={key("N")}
          disabled={off || Boolean(redrafted)}
          onClick={() => setRejecting(true)}
        >
          Reject
        </LeafAction>
      )}
      {current && finding && (
        <LeafAction
          icon={<EyeOff />}
          shortcut={key("N")}
          disabled={off || hide.isPending}
          title="Take it out of your list. Its action item stays open for the team."
          onClick={() => hide.mutate({ path: id }, { onSuccess: onRemoved })}
        >
          Hide
        </LeafAction>
      )}
      {finding && (
        <LeafAction
          icon={<ArrowUpRight />}
          shortcut={key("Enter")}
          node={{ notePath: id, kind: "note" }}
        >
          Open
        </LeafAction>
      )}
      {!finding && (
        <Ask
          shortcut={key("A") ?? null}
          text={`Help me decide on the compounding proposal \`${id}\`: ${title}. Read it with \`node .rhizome/modules/compounding/scripts/shards.mjs show ${id}\` and check it against the repository.\n\n`}
        />
      )}
    </>
  );

  return (
    <Leaf
      {...(finding
        ? citeTarget({ label: title, inspection: { primary: { notePath: id, kind: "note" } } })
        : undefined)}
      kind={
        finding ? (
          "Agent finding"
        ) : (
          <>
            Proposal
            {page ? (
              <code>{id}</code>
            ) : (
              <button
                type="button"
                className="rz-text-button"
                title="Open on its own page (Enter)"
                aria-keyshortcuts="Enter"
                onClick={() => openItem(itemRef)}
              >
                <code>{id}</code>
              </button>
            )}
          </>
        )
      }
      aside={
        p?.verified?.at ? (
          <>
            Drafted <RelativeTime value={p.verified.at} />
          </>
        ) : known?.reviewedOn ? (
          `Approved ${shortDay(known.reviewedOn)}`
        ) : undefined
      }
      title={<Prose>{title}</Prose>}
      sentence
      lead={lead && <Prose>{lead}</Prose>}
      what={finding ? "the finding" : "the proposal"}
      status={sectionStatus(query)}
      partial={
        redrafted ? (
          <>
            Mining redrafted this while you were reading. Read it again, then{" "}
            <button type="button" className="rz-text-button" onClick={() => onRead(drafted)}>
              use the new draft
            </button>
            .
          </>
        ) : hide.error ? (
          `Not hidden: ${hide.error.message}`
        ) : undefined
      }
      facts={
        p
          ? [
              ...(asked
                ? [
                    {
                      label: "Sent",
                      value: "Your agent has it. It leaves this list once it is approved.",
                    },
                  ]
                : []),
              ...proposalFacts(p, item?.response ?? null, item?.status),
              inBatch,
            ]
          : [
              {
                label: "Status",
                value: asked ? "Your agent has it." : item && !item.open ? "Done" : "Open",
              },
              { label: "Response", value: responseLabel(known?.response) },
              { label: "Owner", value: <Person link={known?.assignee} /> },
              {
                label: "Action item",
                // As approved, it repeats the title.
                value: known?.actionItem &&
                  !known.summary.startsWith(known.actionItem.replace(/^[^:]+: |…$/g, "")) && (
                    <Prose>{known.actionItem}</Prose>
                  ),
              },
              inBatch,
            ]
      }
      actions={actions}
    >
      {item && !finding && <Evidence item={item} />}
      {item?.note && <NoteSections note={item.note} />}
    </Leaf>
  );
}
