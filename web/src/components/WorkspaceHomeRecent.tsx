// Home's catch-up list, the sidebar's Recently changed: what changed since the
// reader's own marker, grouped by day and note type, with the marker drawn
// where it sits. Only the reader moves the marker; nothing here is inferred
// about who changed what.
import { BookmarkCheck, CheckCheck, TriangleAlert } from "lucide-react";
import { useMemo, useState } from "react";

import { checkLabel, issueLabel } from "./validation/issueLabels";
import { formatCheckedAt, snapshotTime } from "./validation/validationPresentation";
import { useValidationIssueGroups } from "./useValidationScopeSummaries";
import { useValidationQuery } from "./useNotesQueries";
import type { HomeContext } from "./WorkspaceHome";
import {
  ActionLink,
  BatchRow,
  ICON,
  More,
  ReadingSections,
  Retry,
  Section,
  fmt,
  plural,
} from "./WorkspaceHomeParts";
import { latestChange, recentBatches, shortDate, splitAtMarker } from "./workspaceHomeModel";

const EARLIER = 4;

const OVERVIEW_VIEW = "workspace.overview";

const GLOBAL = { kind: "global" } as const;

const NO_FILTER = {};

export function WorkspaceHomeRecent(context: HomeContext) {
  const { home, now, open, go, services } = context;
  const marker = home.marker.value;
  // Only a settled read that succeeded can say nothing changed or move the marker:
  // a refresh in flight may hold changes the cached list does not show.
  const loaded = home.recent.isSuccess && !home.recent.isFetching;
  // Caught up means up to the newest change this read showed, never the clock.
  const caughtUpTo = latestChange(home.recentList, marker);
  const [moving, setMoving] = useState(false);
  const [earlier, setEarlier] = useState(EARLIER);

  const { after, before } = useMemo(
    () => splitAtMarker(home.recentList, marker),
    [home.recentList, marker],
  );

  const newer = useMemo(() => recentBatches(after, home.names), [after, home.names]);
  const older = useMemo(() => recentBatches(before, home.names), [before, home.names]);

  // Home reads a bounded window; when every note in it is newer than the marker, more may be.
  const capped =
    marker !== null &&
    after.length === home.recentList.length &&
    home.recentList.length < (home.recent.data?.count ?? 0);

  const setMarker = (time: number | null) => {
    setMoving(false);
    void home.marker.update(() => time).catch(() => {});
  };

  const lead = !loaded
    ? home.recent.isFetching && home.recent.data && !home.recent.isError
      ? "Checking for newer changes…"
      : null
    : marker === null
      ? `${plural(home.recentList.length, "recent change")}, grouped by day and note type. Mark caught up to remember this point.`
      : after.length
        ? `${capped ? "At least " : ""}${plural(after.length, "note")} changed after your marker. Grouped by day and note type.`
        : "Nothing changed after your marker.";

  const bounded = loaded && home.recentTotal > home.recentList.length;

  const moveHere = (time: number | null) =>
    moving &&
    loaded &&
    time !== null && (
      <button type="button" className="workspace-home__link" onClick={() => setMarker(time)}>
        <BookmarkCheck {...ICON} size={14} />
        Caught up to here
      </button>
    );

  return (
    <div className="workspace-home__grid is-recent">
      <div className="workspace-home__main">
        <Section
          title={marker === null ? "Recently changed" : "Since you caught up"}
          action={
            home.canPin && (
              <button
                type="button"
                className="workspace-home__button"
                disabled={!loaded || caughtUpTo === null}
                title={loaded ? undefined : "Available once recent changes load"}
                onClick={() => setMarker(caughtUpTo)}
              >
                <CheckCheck {...ICON} size={15} />
                Mark caught up
              </button>
            )
          }
        >
          {lead && <p className="workspace-home__lead">{lead}</p>}
          {home.recent.isError && (
            <Retry onRetry={() => void home.recent.refetch()}>
              Recent changes could not be loaded, so Home cannot tell what changed after your
              marker.
            </Retry>
          )}
          {home.marker.error && (
            <p role="alert" className="workspace-home__hint">
              Your marker could not be saved.
            </p>
          )}
          {home.recent.isLoading && <p className="workspace-home__hint">Loading…</p>}
          <ul className="workspace-home__feed">
            {newer.map((batch, index) => (
              <BatchRow
                key={batch.key}
                batch={batch}
                now={now}
                onOpen={open}
                defaultOpen={index === 0}
                boxed
                edge={moveHere(batch.newest)}
              />
            ))}
          </ul>
          {marker !== null && (
            <div className="workspace-home__caught" role="separator">
              <span />
              <BookmarkCheck {...ICON} size={15} />
              Caught up to here
              <span className="workspace-home__sep" aria-hidden="true">
                ·
              </span>
              <span className="num">{shortDate(marker, now)}</span>
              {home.canPin && loaded && (
                <>
                  <span className="workspace-home__sep" aria-hidden="true">
                    ·
                  </span>
                  <ActionLink onClick={() => setMoving(!moving)}>
                    {moving ? "Done" : "Move marker"}
                  </ActionLink>
                </>
              )}
              <span />
            </div>
          )}
          <ul className="workspace-home__feed is-earlier">
            {older.slice(0, earlier).map((batch) => (
              <BatchRow
                key={batch.key}
                batch={batch}
                now={now}
                onOpen={open}
                boxed
                edge={moveHere(batch.newest)}
              />
            ))}
          </ul>
          {older.length > earlier && (
            <ActionLink onClick={() => setEarlier(earlier + EARLIER * 2)}>
              Show {fmt(Math.min(older.length - earlier, EARLIER * 2))} earlier
            </ActionLink>
          )}
          {bounded && older.length <= earlier && (
            <p className="workspace-home__hint">
              These are the newest {fmt(home.recentList.length)} of{" "}
              {plural(home.recentTotal, "note")}.{" "}
              <More onClick={() => go({ mode: "map", map: "folders" })}>Every note by folder</More>
            </p>
          )}
        </Section>
      </div>
      <aside className="workspace-home__side">
        <ReadingSections context={context} title="Pick up where you left off" />
        {home.introText?.summary && (
          <Section
            title="About this vault"
            className="is-cut"
            action={<ActionLink onClick={() => go({ mode: "guide" })}>Open guide</ActionLink>}
          >
            <p className="workspace-home__text is-clamped">{home.introText.summary}</p>
          </Section>
        )}
        <VaultChecks context={context} />
        <Section title="All notes" className="is-cut">
          <div className="workspace-home__actions">
            {(home.areaKind || home.groups.length > 0) && (
              <ActionLink onClick={() => go({ mode: "map" })}>
                {home.areaKind ? "By area" : "By group"}
              </ActionLink>
            )}
            <ActionLink onClick={() => go({ mode: "map", map: "folders" })}>By folder</ActionLink>
            {home.hasCatalogView(OVERVIEW_VIEW) && (
              <ActionLink
                onClick={() => services.onOpenView?.(OVERVIEW_VIEW, { kind: "workspace" })}
              >
                By type
              </ActionLink>
            )}
          </div>
        </Section>
      </aside>
    </div>
  );
}

/** The vault's largest validation finding, with when it was checked and a filtered link. */
function VaultChecks({ context }: { context: HomeContext }) {
  const { home, services } = context;
  const validation = useValidationQuery(false).data;
  const generation = validation?.snapshot?.generation ?? null;
  const groups = useValidationIssueGroups(generation, GLOBAL, NO_FILTER);

  const top = [...(groups.data?.groups ?? [])].sort(
    (a, b) => b.affectedFileCount - a.affectedFileCount,
  )[0];

  if (!top) return null;

  const total = groups.data?.groups.reduce((sum, group) => sum + group.issueCount, 0) ?? 0;

  const what = [issueLabel(top.code) || checkLabel(top.check), top.variant?.label]
    .filter(Boolean)
    .join(": ");

  const checked = snapshotTime(validation?.snapshot ?? undefined, home.validationAt);

  return (
    <Section
      title="Vault checks"
      className="is-cut"
      action={<ActionLink onClick={() => services.onOpenIssues?.()}>Open Problems</ActionLink>}
    >
      <div className="workspace-home__check">
        <TriangleAlert {...ICON} />
        <div>
          <div>
            {plural(top.affectedFileCount, "file")} {top.affectedFileCount === 1 ? "has" : "have"}{" "}
            {what.toLowerCase()}
            {total > top.issueCount && ` (${plural(total, "issue")} in all)`}.
          </div>
          <p className="workspace-home__detail">
            Checked {formatCheckedAt(checked)}
            <span className="workspace-home__sep" aria-hidden="true">
              ·
            </span>
            <ActionLink
              onClick={() =>
                services.onOpenIssues?.({
                  kind: "group",
                  check: top.check,
                  code: top.code ?? "",
                  variant: top.variant?.key ?? "",
                })
              }
            >
              Review {plural(top.affectedFileCount, "file")}
            </ActionLink>
          </p>
        </div>
      </div>
    </Section>
  );
}
