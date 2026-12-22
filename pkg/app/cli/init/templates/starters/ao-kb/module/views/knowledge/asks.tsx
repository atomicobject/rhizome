// What a leaf asks an agent for: a record's first request in the foot, and the ones after it.
import { Ask, Section } from "@rhizome/kit";
import { MessageSquare } from "lucide-react";

export type Task = { label: string; prompt: string };

/** A record's first request, the foot's one "Ask" under its own verb. `keys` is off where another
 * record on the page has the keys. */
export function Tasks({ tasks, keys = true }: { tasks: Task[]; keys?: boolean }) {
  const first = tasks.at(0);
  return first ? (
    <Ask text={first.prompt} label={first.label} shortcut={keys ? "A" : null} />
  ) : null;
}
/** What else an agent can do with the record, after its parts. */
export const MoreTasks = ({ tasks }: { tasks: Task[] }) =>
  tasks.length > 1 ? (
    <Section title="Also ask an agent to">
      <div className="ak-also">
        {tasks.slice(1).map((t) => (
          <Ask
            key={t.label}
            text={t.prompt}
            label={t.label}
            shortcut={null}
            icon={<MessageSquare />}
            end={false}
          />
        ))}
      </div>
    </Section>
  ) : null;
