// Definition & delivery's Follow-ups tab: what people said they would do, the late ones first, and
// the two requests an agent can take from the whole list.
import { Answer, Ask, Empty, Mark } from "@rhizome/kit";
import { MessageSquare } from "lucide-react";
import { REQUESTS } from "./lib/delivery.ts";
import { capital } from "./lib/labels.ts";
import { today } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import type { K } from "./delivery-parts.tsx";
import { FollowUps, followUpStanding, isOverdue } from "./model-rows.tsx";

export function FollowUpsTab({ k, rows }: { k: K; rows: ModelRow[] }) {
  const { open, late, verdict, rest } = followUpStanding(rows);
  const due = (r: ModelRow) => r.facts.find((f) => f.label === "due")?.value ?? "";
  const now = today();
  const urgent = open
    .filter((r) => isOverdue(r) || due(r) === now)
    .sort((a, b) => due(a).localeCompare(due(b)));
  return (
    <FollowUps
      rows={rows}
      status={k.status!}
      partial={k.partial}
      picks={k.products}
      answer={
        rows.length > 0 && (
          <Answer
            mark={
              <Mark
                kind="commitment"
                fill={!open.length ? "done" : late ? "half" : "ring"}
                label="Follow-ups"
              />
            }
            verdict={verdict}
            after={rest.length > 0 && `${capital(rest.join(", "))}.`}
            action={
              open.length > 0 && (
                <>
                  <Ask
                    text={REQUESTS.ownerLists()}
                    label="Draft each owner's list"
                    icon={<MessageSquare />}
                    shortcut={null}
                    end={false}
                  />
                  <Ask
                    text={REQUESTS.triage(
                      urgent.map((r) => r.id ?? r.title),
                      open.length,
                    )}
                    label="Propose a triage"
                    icon={<MessageSquare />}
                    shortcut={null}
                    end={false}
                  />
                </>
              )
            }
          />
        )
      }
      foot={
        open.length > 0 &&
        "A triage comes back as a proposal: AO KB has no supported writer for it yet."
      }
    >
      <Empty
        title={
          k.product ? "No follow-ups are recorded for this product" : "No follow-ups are recorded"
        }
      >
        What people said they would do shows here, by who owes it and when, once the product model
        records it.
      </Empty>
    </FollowUps>
  );
}
