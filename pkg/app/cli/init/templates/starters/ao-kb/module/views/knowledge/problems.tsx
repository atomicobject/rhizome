// Records that need attention, in one list: a band per problem and a row per record that has it,
// with the record open beside them and what is wrong with it said first. Curation's Gaps & drift
// lists drift and gaps this way; the Attention page lists drift alone.
import { Fragment, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { Ask, Band, Ledger, Row, useLedgerSelection, useViewParams } from "@rhizome/kit";
import type { LeafFact, SectionStatus } from "@rhizome/kit";
import { MessageSquare } from "lucide-react";
import { Tasks } from "./asks.tsx";
import type { Task } from "./asks.tsx";

/** A row's few words as a sentence of their own. */
const closed = (words: ReactNode) =>
  typeof words === "string" && !/[.?!]$/.test(words) ? `${words}.` : words;

export type Problem = {
  /** One id per problem, so a record with two problems is two rows. */
  id: string;
  name: string;
  mark?: ReactNode;
  /** What is wrong with this record, beyond the band's words. */
  detail?: ReactNode;
  /** The same in full, where the row has it in short. */
  said?: ReactNode;
  task?: Task;
  /** The record. `facts` and `ask` are the problem's, for the leaf to show with its own. */
  leaf: (about: { facts: LeafFact[]; ask?: ReactNode }) => ReactNode;
};
export type ProblemGroup = {
  id: string;
  title: string;
  /** Why these records are listed, in a sentence. */
  why: ReactNode;
  rows: Problem[];
  /** One request for every record in the band. */
  ask?: { label: string; text: string; disabled?: boolean };
  /** The records' own page, filtered to the same ones. */
  link?: ReactNode;
  /** Kept for reference: the band starts closed. */
  settled?: boolean;
};

/** Bands start open until this many rows show; the rest open when asked. */
const OPEN_ROWS = 40;

export function Problems({
  label,
  what,
  groups,
  status,
  partial,
  onRetry,
  answer,
  foot,
  children,
}: {
  label: string;
  what: string;
  groups: ProblemGroup[];
  status: SectionStatus;
  partial?: ReactNode;
  onRetry?: () => void;
  answer?: ReactNode;
  foot?: ReactNode;
  /** What the list says when no record has a problem. */
  children: ReactNode;
}) {
  const named = useViewParams().item;
  const [set, setSet] = useState<Record<string, boolean>>({});
  const shown = useMemo(() => {
    let rows = 0;
    return groups
      .filter((g) => g.rows.length)
      .map((g, i) => {
        const fits = !g.settled && (i === 0 || rows + g.rows.length <= OPEN_ROWS);
        const open = set[g.id] ?? (fits || g.rows.some((r) => r.id === named));
        if (open) rows += g.rows.length;
        return { ...g, open };
      });
  }, [groups, set, named]);
  const ready = status.status === "ready";
  const selection = useLedgerSelection({
    ids: ready ? shown.flatMap((g) => (g.open ? g.rows.map((r) => r.id) : [])) : [],
    param: "item",
  });
  const group = shown.find((g) => g.rows.some((r) => r.id === selection.selected));
  const problem = group?.rows.find((r) => r.id === selection.selected);
  return (
    <Ledger
      label={label}
      what={what}
      status={status}
      partial={partial}
      onRetry={onRetry}
      selection={selection}
      columns={[{ label: "Record" }]}
      answer={answer}
      foot={foot}
      leaf={
        group &&
        problem &&
        problem.leaf({
          facts: [
            {
              label: "Listed for",
              value: (
                <>
                  <b>{group.title}.</b> {group.why} {problem.said ?? closed(problem.detail)}
                </>
              ),
            },
          ],
          ask: problem.task && <Tasks tasks={[problem.task]} />,
        })
      }
    >
      {shown.map((g) => (
        <Fragment key={g.id}>
          <Band
            title={g.title}
            count={g.rows.length}
            open={g.open}
            onToggle={() => setSet((all) => ({ ...all, [g.id]: !g.open }))}
            note={
              (g.link || (g.ask && g.rows.length > 1)) && (
                <span className="ak-band-end">
                  {g.link}
                  {g.ask && g.rows.length > 1 && (
                    <Ask
                      text={g.ask.text}
                      label={g.ask.label}
                      disabled={g.ask.disabled}
                      icon={<MessageSquare />}
                      shortcut={null}
                      end={false}
                    />
                  )}
                </span>
              )
            }
          />
          {g.open &&
            g.rows.map((r) => (
              <Row key={r.id} id={r.id} mark={r.mark} title={r.name} detail={r.detail} />
            ))}
        </Fragment>
      ))}
      {!shown.length && children}
    </Ledger>
  );
}
