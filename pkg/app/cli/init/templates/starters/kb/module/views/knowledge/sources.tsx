// Sources (SPEC-0135 R2a): every source, by folder or gap, with its date and the basis of that date,
// and its recorded extraction, from the orientation query. Knowledge lists them under its timeline.
import { Fragment, useEffect } from "react";
import type { ReactNode } from "react";
import {
  Band,
  DayTile,
  Empty,
  Flag,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { sourceCite } from "./lib/cite.ts";
import { GAPS, folderCounts, folderOf, gap } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import { ClearFilters, NoMatch } from "./parts.tsx";
import { SourceLeaf } from "./leaves.tsx";
import { Chip, Count, Find, Pick, Rule, SheetPage, Tools } from "./sheet.tsx";
import { folderName, incompleteNote, label, plural, useSite } from "./site/data.tsx";

const MONTH = new Intl.DateTimeFormat("en-US", { month: "long", year: "numeric", timeZone: "UTC" });
const text = (v: unknown) => (typeof v === "string" ? v : "");

export default function Sources() {
  const read = useSite(),
    markReady = useMarkReady();
  useEffect(() => {
    if (read.site) markReady();
  }, [read.site, markReady]);
  return (
    <SheetPage
      title="Sources"
      about="What the KB was built from, by date, with the claims extracted from each."
    >
      <SourceLedger read={read} />
    </SheetPage>
  );
}

/** `chart` draws the sources above their rows, and opens one in the leaf. */
export function SourceLedger({
  read: { query, site },
  picks,
  chart,
}: {
  read: ReturnType<typeof useSite>;
  picks?: ReactNode;
  chart?: (chosen: string | undefined, choose: (path: string) => void) => ReactNode;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const folder = text(params.recordFolder),
    gapId = text(params.gap),
    find = text(params.find);
  const known = GAPS.find((d) => d.id === gapId && d.list === "sources");
  const only = site && known ? new Set(gap(site, gapId)!.items) : undefined;
  const dateOf = (path: string) => site!.dates.get(path)?.date ?? "";
  // Newest first; a source without a date comes last.
  const rows = (site?.sources ?? [])
    .filter(
      (s) =>
        (!folder || folderOf(s.path) === folder) &&
        (!gapId || only?.has(s.path)) &&
        `${label(s)} ${s.kbId ?? ""}`.toLocaleLowerCase().includes(find.toLocaleLowerCase().trim()),
    )
    .sort(
      (a, b) =>
        cmp(dateOf(b.path), dateOf(a.path)) || cmp(label(a), label(b)) || cmp(a.path, b.path),
    );
  const bandOf = (path: string) => {
    const at = Date.parse(dateOf(path));
    return Number.isFinite(at) ? MONTH.format(at) : "No date";
  };
  const totals = new Map<string, number>();
  for (const s of rows) totals.set(bandOf(s.path), (totals.get(bandOf(s.path)) ?? 0) + 1);
  const selection = useLedgerSelection({ ids: rows.map((s) => s.path), param: "record" });
  const open = rows.find((s) => s.path === selection.selected);
  return (
    <Ledger
      label="Sources"
      what="sources"
      status={sectionStatus(query)}
      partial={site && incompleteNote(site)}
      markWidth={34}
      selection={selection}
      columns={[
        { label: "Source" },
        { label: "Extracted", width: "minmax(110px, 0.3fr)", align: "end" },
      ]}
      answer={
        <>
          {site && chart?.(open?.path, (path) => selection.select(path, { push: true }))}
          <Tools>
            <Find
              value={find}
              placeholder="Find sources"
              onChange={(v) => setViewParams({ find: v || null })}
            />
            {picks}
            <Pick
              label="Source folder"
              clear="the folder filter"
              all="All folders"
              value={folder}
              shown={folderName(folder)}
              options={folderCounts((site?.sources ?? []).map((s) => s.path)).map((f) => ({
                value: f.folder,
                label: folderName(f.folder),
                count: f.count,
              }))}
              onChange={(v) => setViewParams({ recordFolder: v })}
            />
            {gapId && (
              <Chip label="the gap filter" onClear={() => setViewParams({ gap: null })}>
                {known?.label ?? gapId}
              </Chip>
            )}
            {(find || folder || gapId) && <ClearFilters />}
            {site && <Count n={rows.length} one="source" />}
          </Tools>
          {gapId && <Rule>{known?.rule ?? `No source gap is named ${gapId}.`}</Rule>}
        </>
      }
      leaf={open && <SourceLeaf key={open.path} source={open} site={site!} />}
    >
      {rows.map((s, i) => {
        const d = site!.dates.get(s.path)!,
          x = site!.extraction.get(s.path)!,
          band = bandOf(s.path);
        const lost = x.unresolved.length;
        return (
          <Fragment key={s.path}>
            {(i === 0 || band !== bandOf(rows[i - 1].path)) && (
              <Band title={band} count={totals.get(band)} />
            )}
            <Row
              id={s.path}
              node={s.ref as Parameters<typeof Row>[0]["node"]}
              view="kb.source"
              mark={d.date && <DayTile date={d.date} />}
              title={label(s)}
              detail={[
                folderName(folderOf(s.path)),
                d.basis === "file" && "Date from its file name",
                d.unreadable && "Its recorded date is not a date",
              ]
                .filter(Boolean)
                .join(" · ")}
              {...sourceCite({ id: s.path, title: label(s), date: d.date, kbId: s.kbId })}
            >
              <span>
                {x.resolved.length > 0
                  ? plural(x.resolved.length, "claim")
                  : lost === 0 && <span className="ak-none">None recorded</span>}
                {lost > 0 && (
                  <>
                    {x.resolved.length > 0 && ", "}
                    <Flag tone="warning" label="extracted IDs that match no claim">
                      {lost} unmatched
                    </Flag>
                  </>
                )}
              </span>
            </Row>
          </Fragment>
        );
      })}
      {site &&
        rows.length === 0 &&
        (site.sources.length ? (
          <NoMatch what="sources" />
        ) : (
          <Empty title="No sources yet">
            Ask Rhizome chat to ingest an interview, a document or a page. It is kept here whole,
            with the claims drawn from it.
          </Empty>
        ))}
    </Ledger>
  );
}
