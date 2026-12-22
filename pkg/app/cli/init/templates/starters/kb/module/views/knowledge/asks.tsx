// What a list and a leaf ask an agent for: a record's requests, the ones after the first, and the
// request several records are gathered into. The tray that sends it is in chat-action.tsx.
import { Ask, LeafAction, RowAction, Section } from "@rhizome/kit";
import { Check, ListChecks, ListPlus, ListX, MessageSquare } from "lucide-react";
import { selection, useSelection, useSent } from "./lib/selection.ts";
import type { ChatItem } from "./lib/selection.ts";
import type { Task } from "./model-record.tsx";

/** Adds a record to the request being gathered, from its row. */
export function PickAction({ item }: { item: ChatItem }) {
  const picked = useSelection().items.some((i) => i.id === item.id);
  return (
    <RowAction
      icon={picked ? <ListX /> : <ListPlus />}
      label={picked ? "Remove from the request" : "Add to a request"}
      onClick={() => (picked ? selection.remove([item.id]) : selection.add([item]))}
    />
  );
}

/** Every request after a record's first. */
export const OtherTasks = ({ tasks }: { tasks: Task[] }) =>
  tasks
    .slice(1)
    .map((t) => (
      <Ask
        key={t.label}
        text={t.prompt}
        label={t.label}
        shortcut={null}
        icon={<MessageSquare />}
        end={false}
      />
    ));
/** What else an agent can do with the record, after its parts. The foot has the first request. */
export const MoreTasks = ({ tasks }: { tasks: Task[] }) =>
  tasks.length > 1 ? (
    <Section title="Also ask an agent to">
      <div className="ak-also">
        <OtherTasks tasks={tasks} />
      </div>
    </Section>
  ) : null;

/** A record's first request, the foot's one "Ask" under its own verb. `pick` adds it to the
 * request being gathered; `keys` is off where another record on the page has the keys. */
export function Tasks({
  id,
  title,
  tasks,
  keys = true,
  pick = false,
}: {
  id: string;
  title: string;
  tasks: Task[];
  keys?: boolean;
  pick?: boolean;
}) {
  const picked = useSelection().items.some((i) => i.id === id);
  const first = tasks.at(0);
  if (!first) return null;
  const item = { id, title, task: first.label, prompt: first.prompt };
  return (
    <>
      {pick && (
        <LeafAction
          icon={picked ? <ListX /> : <ListPlus />}
          title={picked ? "Take it out of the request" : "Ask about several records in one request"}
          onClick={() => (picked ? selection.remove([id]) : selection.add([item]))}
        >
          {picked ? "Remove from request" : "Add to request"}
        </LeafAction>
      )}
      <Ask text={first.prompt} label={first.label} shortcut={keys ? "A" : null} />
    </>
  );
}

/** Marks a row whose record is in the request being gathered, or already went to chat. */
export function Gathered({ id }: { id: string }) {
  const picked = useSelection().items.some((i) => i.id === id);
  const sent = useSent().has(id);
  if (!picked && !sent) return null;
  const Icon = picked ? ListChecks : Check;
  return (
    <Icon
      className="ak-gathered"
      size={14}
      aria-label={picked ? "In the request" : "Sent to chat"}
    />
  );
}
