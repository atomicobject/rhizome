// Work › Owed checks (SPEC-0143 US2): the open action items carried by landed effort notes, under the
// effort that left them, overdue first. Walkthroughs and decisions are the checks only a person can do.
import type { ReactNode } from "react";
import { Ledger, Band, Empty, Flag, Row, useViewParams } from "@rhizome/kit";
import { cap } from "./lib/answers.mjs";
import { leadOf, humanOnly, owedChecks } from "./lib/model.mjs";
import type { Context, User } from "./data.tsx";
import { CheckLeaf, owedBy, type OwedRow } from "./leaves.tsx";
import {
  CheckMark,
  EffortMark,
  InlineText,
  RECORD,
  day,
  plural,
  useOpenEffort,
  useOpenRow,
} from "./parts.tsx";

/** A check's row title: its first sentence, unless that says too little on its own. */
export const checkTitle = (text: string) => {
  const { lead } = leadOf(text);
  return cap(lead.length > 24 ? lead : text);
};

export function OwedTab({
  ctx,
  user,
  partial,
}: {
  ctx: Context;
  user: User | null;
  partial?: ReactNode;
}) {
  const params = useViewParams();
  const openTo = useOpenEffort();
  const mine = Boolean(user) && params.who !== "everyone";
  const human = params.only === "you";
  const everyone = owedChecks(ctx);
  const whose = mine ? owedChecks(ctx, { user: user?.path ?? null }) : everyone;
  const rows: OwedRow[] = human ? whose.filter((r) => humanOnly(r.kind)) : whose;
  const byEffort = new Map<string, OwedRow[]>();
  for (const r of rows) byEffort.set(r.effort.path, [...(byEffort.get(r.effort.path) ?? []), r]);
  const groups = [...byEffort.values()];
  const selection = useOpenRow({
    ids: groups.flatMap((g) => g.map((r) => r.item.ref)),
    param: RECORD,
  });
  const open = rows.find((r) => r.item.ref === selection.selected);
  const late = rows.filter((r) => r.overdue).length;
  // Where most rows are late a colour on each says nothing, so the count above says it once.
  const flagged = late * 2 <= rows.length;
  return (
    <Ledger
      label="Owed checks"
      what="owed checks"
      partial={partial}
      columns={[
        {
          label: (
            <>
              <b>{plural(rows.length, "check")}</b>{" "}
              {human
                ? rows.length === 1
                  ? "needs a person"
                  : "need a person"
                : mine
                  ? "yours or no one's"
                  : "owed on landed work"}
              {late > 0 && (
                <>
                  ,{" "}
                  <Flag tone="warning" label="past its due date, or open for more than two weeks">
                    {late} overdue
                  </Flag>
                </>
              )}
            </>
          ),
        },
        { label: "Owed by", width: "minmax(0, 0.24fr)", narrow: "hide" },
        { label: "Since", width: "72px", align: "end" },
      ]}
      selection={selection}
      leaf={open && <CheckLeaf ctx={ctx} row={open} user={user} />}
    >
      {groups.flatMap((items) => {
        const { effort } = items[0];
        return [
          <Band
            key={effort.path}
            record
            title={effort.name}
            count={items.length}
            mark={<EffortMark position={ctx.positions.get(effort.path)} />}
          />,
          ...items.map((r) => (
            <Row
              key={r.item.ref}
              id={r.item.ref}
              wrap
              title={<InlineText text={checkTitle(r.text)} />}
              mark={<CheckMark kind={r.kind} yours={owedBy(r, user) === "You"} />}
              {...openTo({ effort })}
            >
              {owedBy(r, user)}
              {r.since ? (
                r.overdue && flagged ? (
                  <Flag tone={r.item.due ? "risk" : "warning"} label="overdue">
                    {day(r.since)}
                  </Flag>
                ) : (
                  day(r.since)
                )
              ) : null}
            </Row>
          )),
        ];
      })}
      {!rows.length && (
        <Empty title={ctx.reads.owed ? "No check is owed" : "Owed checks were not read"}>
          {!ctx.reads.owed
            ? `None are listed: ${ctx.reads.owedReason}.`
            : human
              ? "No landed effort waits for a walkthrough or a decision."
              : mine && everyone.length
                ? `None is assigned to ${user?.name}. Everyone together owes ${plural(everyone.length, "check")}.`
                : "A check an effort leaves open after it lands shows here until someone closes it."}
        </Empty>
      )}
    </Ledger>
  );
}
