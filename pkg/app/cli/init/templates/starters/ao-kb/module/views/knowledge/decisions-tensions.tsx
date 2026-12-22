// Decisions' Tensions & conflicts tab: everything waiting on a call, in bands by what it blocks,
// with the open item's sides, options and next request on its leaf (decisions-brief.tsx).
import { Fragment } from "react";
import { Answer, Band, Empty, Ledger, Mark, Row, useLedgerSelection } from "@rhizome/kit";
import { plain } from "./lib/decisions.ts";
import type { Conflict, Tension } from "./lib/decisions.ts";
import { capital, listed, plural } from "./lib/labels.ts";
import type { Data } from "./decisions.tsx";
import { TensionLeaf, briefParts, kindWord } from "./decisions-brief.tsx";
import { conflictState, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { Tools, useFold } from "./sheet.tsx";

export type Item = {
  key: string;
  title: string;
  sub: string;
  tension?: Tension;
  conflicts: Conflict[];
  slugs: string[];
  products: string[];
};

export function tensionItems(d: Data): { open: Item[]; settled: Item[] } {
  const headline = (slug: string) => d.claimOf(slug)?.headline ?? slug;
  const productsOf = (slugs: string[]) => uniq(slugs.flatMap((s) => d.claimOf(s)?.products ?? []));
  const named = new Set(d.tensions.flatMap((t) => t.conflicts));
  const fromTension = d.tensions.map((t): Item => {
    const conflicts = d.conflicts.filter((c) => t.conflicts.includes(c.id));
    const slugs = uniq([
      ...t.slugs.map((target) => d.claimOf(target)?.path ?? target),
      ...conflicts.flatMap((c) => c.claims),
    ]);
    return {
      key: t.key,
      title: t.title,
      sub: capital(t.text),
      tension: t,
      conflicts,
      slugs,
      products: productsOf(slugs),
    };
  });
  const fromConflict = d.conflicts
    .filter((c) => !c.open || !named.has(c.id))
    .map((c): Item => ({
      key: c.id,
      title: c.pair.map(headline).join(" vs ") || c.id,
      sub: c.fields.Rule ?? "",
      conflicts: [c],
      slugs: c.claims,
      products: productsOf(c.claims),
    }));
  // Blocking conflicts first, then other open conflicts, then tensions with no conflict pair.
  const rank = (i: Item) =>
    i.conflicts.some((c) => c.open && c.blocking) ? 0 : i.conflicts.some((c) => c.open) ? 1 : 2;
  const open = [...fromTension, ...fromConflict.filter((i) => i.conflicts[0].open)];
  return {
    open: open
      .map((item, at) => ({ item, at }))
      .sort((a, b) => rank(a.item) - rank(b.item) || a.at - b.at)
      .map((x) => x.item),
    settled: fromConflict.filter((i) => !i.conflicts[0].open),
  };
}

const blocks = (i: Item) => i.conflicts.some((c) => c.open && c.blocking);
/** An open item's band: whether other records wait on it, then whether two claims conflict. */
const BANDS = ["Blocking conflicts", "Other conflicts", "Tensions"];
const bandOf = (i: Item) =>
  blocks(i)
    ? "Blocking conflicts"
    : i.conflicts.some((c) => c.open)
      ? "Other conflicts"
      : "Tensions";

export function TensionsTab({ k, items }: { k: Shared; items: { open: Item[]; settled: Item[] } }) {
  const { open, settled } = items;
  const fold = useFold("item", (id) => settled.some((i) => i.key === id), !open.length);
  const selection = useLedgerSelection({
    ids: [...open, ...(fold.open ? settled : [])].map((i) => i.key),
    param: "item",
  });
  const selected = [...open, ...settled].find((i) => i.key === selection.selected);
  const decides = new Map([...open, ...settled].map((i) => [i, briefParts(k.d, i, k.expand).who]));
  const waits = (i: Item) => i.conflicts.reduce((n, c) => n + c.dependents.length, 0);
  const anyone = [...decides.values()].some((who) => who.length);
  const resting = open.some(waits);
  const blocking = open.filter(blocks).length;
  const nobody = open.filter((i) => !decides.get(i)!.length).length;
  const bands = BANDS.filter((b) => open.some((i) => bandOf(i) === b));
  const row = (i: Item) => (
    <Row
      key={i.key}
      id={i.key}
      mark={
        <Mark
          kind="decision"
          fill={settled.includes(i) ? "done" : "ring"}
          label={settled.includes(i) ? "Settled" : "Open"}
        />
      }
      title={i.title}
      wrap
      detail={
        settled.includes(i) ? conflictState(i.conflicts[0]) : i.tension ? plain(i.sub) : undefined
      }
    >
      {[
        kindWord(i),
        ...(anyone ? [listed(decides.get(i)!)] : []),
        ...(resting ? [waits(i) || null] : []),
      ]}
    </Row>
  );
  return (
    <Ledger
      label="Tensions and conflicts"
      what="tensions and conflicts"
      status={k.status}
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Tension" },
        { label: "Kind", width: "76px" },
        ...(anyone ? [{ label: "Who decides", width: "132px", narrow: "hide" as const }] : []),
        ...(resting ? [{ label: "Rests on it", width: "76px", align: "end" as const }] : []),
      ]}
      answer={
        <>
          {open.length > 0 && (
            <Answer
              mark={<Mark kind="decision" fill="ring" label="Open" />}
              verdict={
                blocking
                  ? `${plural(blocking, "conflict")} ${blocking === 1 ? "blocks" : "block"} other records.`
                  : `${plural(open.length, "item")} ${open.length === 1 ? "waits" : "wait"} on a call, and nothing is blocked.`
              }
              after={[
                blocking > 0 &&
                  `${plural(open.length, "item")} ${open.length === 1 ? "waits" : "wait"} on a call.`,
                nobody > 0 &&
                  `${nobody === open.length ? "None names" : `${nobody} ${nobody === 1 ? "does" : "do"} not name`} who decides.`,
              ]
                .filter(Boolean)
                .join(" ")}
            />
          )}
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      leaf={selected && <TensionLeaf key={selected.key} k={k} item={selected} />}
    >
      {bands.map((band) => {
        const list = open.filter((i) => bandOf(i) === band);
        return (
          <Fragment key={band}>
            <Band title={band} count={list.length} />
            {list.map(row)}
          </Fragment>
        );
      })}
      {settled.length > 0 && (
        <Fragment key="settled">
          <Band title="Settled" count={settled.length} open={fold.open} onToggle={fold.toggle} />
          {fold.open && settled.map(row)}
        </Fragment>
      )}
      {!open.length && !settled.length && (
        <Empty
          title={k.product ? "Nothing is waiting for this product" : "Nothing is waiting on a call"}
        >
          Tensions from phase-state.md and conflicts from the registry show here, the ones that
          block other records first.
        </Empty>
      )}
    </Ledger>
  );
}
