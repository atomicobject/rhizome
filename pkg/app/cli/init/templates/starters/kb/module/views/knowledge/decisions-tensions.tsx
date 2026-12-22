// Decisions' Tensions & conflicts tab: everything waiting on a call, in bands by how severe it is,
// with the open item's sides, options and next request on its leaf (decisions-brief.tsx).
import { Fragment } from "react";
import { Answer, Band, Empty, Ledger, Mark, Row, useLedgerSelection } from "@rhizome/kit";
import type { Conflict, Tension } from "./lib/decisions.ts";
import { capital, plural, sentence } from "./lib/labels.ts";
import { isClaimOpenStatus, isNativeTensionOrOpportunity } from "./lib/modeling.ts";
import type { KbClaimRow, NativeModelSnapshotResult } from "./lib/modeling.ts";
import { ids, lookup, nameOf } from "./lib/records.ts";
import { AddAll } from "./chat-action.tsx";
import type { Data } from "./decisions.tsx";
import { TensionLeaf, briefParts, chatItem, kindWord } from "./decisions-brief.tsx";
import { conflictState, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { Gathered, PickAction } from "./asks.tsx";
import { listed } from "./model-record.tsx";
import { Tools, useFold } from "./sheet.tsx";

const SEVERITIES = ["critical", "high", "medium", "low"];
const low = (v?: string | null) => (v ?? "").trim().toLowerCase();

export type Item = {
  key: string;
  title: string;
  sub: string;
  tension?: Tension;
  nativeClaim?: KbClaimRow;
  nativeOpen?: boolean;
  nativeHighRisk?: boolean;
  conflicts: Conflict[];
  slugs: string[];
  products: string[];
};

export function tensionItems(
  d: Pick<Data, "claimOf" | "tensions" | "conflicts">,
  native?: NativeModelSnapshotResult,
): { open: Item[]; settled: Item[] } {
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
  const fromNative = (native?.claims ?? [])
    .filter(isNativeTensionOrOpportunity)
    .map((claim): Item => {
      const id = String(claim.kbId ?? claim.id ?? claim.notePath ?? "");
      const open = isClaimOpenStatus(claim.status);
      const highRisk = open && ["critical", "high"].includes(low(claim.severity));
      return {
        key: id,
        title: claim.headline || claim.title || id,
        sub: claim.statement ?? "",
        nativeClaim: claim,
        nativeOpen: open,
        nativeHighRisk: highRisk,
        conflicts: [],
        slugs: [],
        products: (claim.products ?? []).filter(Boolean),
      };
    });
  // Blocking conflicts & high-severity native risks/tensions first, then other open items.
  const rank = (i: Item) =>
    i.conflicts.some((c) => c.open && c.blocking) || i.nativeHighRisk
      ? 0
      : i.conflicts.some((c) => c.open) || i.nativeOpen
        ? 1
        : 2;
  const sevRank = (i: Item) => SEVERITIES.indexOf(low(i.nativeClaim?.severity)) >>> 0;
  const open = [
    ...fromTension,
    ...fromConflict.filter((i) => i.conflicts[0].open),
    ...fromNative.filter((i) => i.nativeOpen),
  ];
  return {
    open: open
      .map((item, at) => ({ item, at }))
      .sort(
        (a, b) => rank(a.item) - rank(b.item) || sevRank(a.item) - sevRank(b.item) || a.at - b.at,
      )
      .map((x) => x.item),
    settled: [
      ...fromConflict.filter((i) => !i.conflicts[0].open),
      ...fromNative.filter((i) => !i.nativeOpen),
    ],
  };
}

const blocks = (i: Item) => i.conflicts.some((c) => c.open && c.blocking);
const BANDS = [
  "Critical",
  "High",
  "Blocking conflicts",
  "Medium",
  "Low",
  "No severity",
  "Other conflicts",
  "Tensions",
];
/** An open item's band: its severity, or for a conflict whether other records wait on it. */
const bandOf = (i: Item) =>
  i.nativeClaim
    ? sentence(low(i.nativeClaim.severity)) || "No severity"
    : blocks(i)
      ? "Blocking conflicts"
      : i.conflicts.length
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
  const affects = (i: Item) =>
    ids(i.nativeClaim?.subjectIds).map((id) => nameOf(lookup(k.native, id) ?? { kbId: id }));
  const from = (i: Item) =>
    i.nativeClaim
      ? (i.nativeClaim.provenanceSpeaker ?? "")
      : listed(briefParts(k.d, i, k.expand).who);
  const all = [...open, ...settled];
  const hasAffects = all.some((i) => affects(i).length);
  const people = all.filter((i) => from(i));
  const byOf = people.every((i) => i.nativeClaim)
    ? "Raised by"
    : people.some((i) => i.nativeClaim)
      ? "Raised by, or decides"
      : "Who decides";
  const severe = open.filter((i) => i.nativeHighRisk).length;
  const blocking = open.filter(blocks).length;
  const bands = uniq(open.map(bandOf)).sort(
    (a, b) => (BANDS.indexOf(a) >>> 0) - (BANDS.indexOf(b) >>> 0),
  );
  const row = (i: Item) => {
    const chat = chatItem(k, i);
    return (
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
        title={
          <>
            {i.title} <Gathered id={i.key} />
          </>
        }
        wrap
        detail={
          settled.includes(i) &&
          (i.nativeClaim ? sentence(i.nativeClaim.status) : conflictState(i.conflicts[0]))
        }
        actions={chat && <PickAction item={chat} />}
      >
        {[
          kindWord(i),
          ...(hasAffects ? [listed(affects(i))] : []),
          ...(people.length ? [from(i)] : []),
        ]}
      </Row>
    );
  };
  return (
    <Ledger
      label="Tensions and conflicts"
      what="tensions and conflicts"
      status={k.status}
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Tension" },
        { label: "Kind", width: "92px" },
        ...(hasAffects ? [{ label: "Affects", width: "150px", narrow: "hide" as const }] : []),
        ...(people.length ? [{ label: byOf, width: "116px", narrow: "hide" as const }] : []),
      ]}
      answer={
        <>
          {open.length > 0 && (
            <Answer
              mark={<Mark kind="decision" fill="ring" label="Open" />}
              verdict={
                severe
                  ? `${severe} of ${plural(open.length, "open item")} ${severe === 1 ? "is" : "are"} critical or high.`
                  : blocking
                    ? `${plural(blocking, "conflict")} ${blocking === 1 ? "blocks" : "block"} other records.`
                    : `${plural(open.length, "item")} ${open.length === 1 ? "waits" : "wait"} on a call, none of them severe.`
              }
              after={
                severe && blocking
                  ? `${plural(blocking, "conflict")} ${blocking === 1 ? "blocks" : "block"} other records.`
                  : undefined
              }
              action={<AddAll items={open.flatMap((i) => chatItem(k, i) ?? [])} />}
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
          Tensions, risks and conflicts show here once they are recorded, the most severe first.
        </Empty>
      )}
    </Ledger>
  );
}
