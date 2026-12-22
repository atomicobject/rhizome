// Home's catch-up list, the sidebar's Recently changed: what changed, by day,
// with the reader's own marker drawn where it sits. Only the reader moves the
// marker; nothing here is inferred about who changed what.
import { Answer, Band, Leaf, Ledger, sectionStatus, useLedgerSelection } from "./ledger";
import type { HomeContext } from "./WorkspaceHome";
import { NoteLeaf, TogetherLeaf } from "./WorkspaceHomeLeaf";
import {
  MarkerBand,
  Moved,
  OlderChanges,
  changedEvents,
  changedRows,
  homePartial,
  noteColumns,
  useCaughtUp,
} from "./WorkspaceHomeParts";
import { changeSentence, fmt } from "./workspaceHomeModel";

export function WorkspaceHomeRecent(context: HomeContext) {
  const { home, now, go, route } = context;
  const { marker, catchUp, button } = useCaughtUp(context);
  const { after, before } = changedEvents(home.recentList, marker);
  const events = [...after, ...before];

  const selection = useLedgerSelection({
    ids: events.length
      ? events.map((event) => event.key)
      : home.recent.isPending
        ? ["loading"]
        : [],
    value: route.selected,
    onChange: (selected, { replace }) => go({ ...route, selected }, replace),
  });

  const event = events.find((each) => each.key === selection.selected);
  const at = event?.at ?? null;
  const onCaughtUp = catchUp && at !== null && at !== marker ? () => catchUp(at) : undefined;

  const leaf = event ? (
    event.notes.length > 1 ? (
      <TogetherLeaf event={event} context={context} onCaughtUp={onCaughtUp} />
    ) : (
      <NoteLeaf note={event.notes[0]} context={context} onCaughtUp={onCaughtUp} />
    )
  ) : (
    home.recent.isPending && <Leaf title="" status={{ status: "loading" }} what="recent changes" />
  );

  return (
    <Ledger
      label="Recently changed"
      columns={noteColumns(home)}
      markWidth={22}
      selection={selection}
      leaf={leaf}
      status={home.recent.data ? { status: "ready" } : sectionStatus(home.recent)}
      what="recent changes"
      answer={
        home.recent.data &&
        !home.recent.isError && (
          <Answer
            verdict={
              home.recent.isFetching
                ? "Checking for newer changes…"
                : changeSentence(home.recentList, { marker, total: home.recentTotal, now }) ||
                  "Nothing has changed yet."
            }
            action={button}
            after={
              marker === null &&
              home.canPin && (
                <Moved>Mark caught up, and the next changes stand out from these.</Moved>
              )
            }
          />
        )
      }
      {...homePartial(home)}
      {...(home.recent.data && home.recent.isError
        ? {
            partial: "Newer changes could not be loaded, so this list may be out of date.",
            onRetry: () => void home.recent.refetch(),
          }
        : {})}
    >
      {marker !== null && after.length > 0 && (
        <Band
          title="Since you caught up"
          count={fmt(after.reduce((sum, each) => sum + each.notes.length, 0))}
        />
      )}
      {changedRows(after, context, catchUp)}
      {marker !== null && <MarkerBand marker={marker} now={now} />}
      {changedRows(before, context, catchUp)}
      {OlderChanges({ home, go })}
    </Ledger>
  );
}
