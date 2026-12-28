import { GitCompare } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";

import type { OntologyEditOp, ValidateEnvelope, ValidationScope } from "../api/types";
import { ConfiguredViewFind } from "./ConfiguredViewFind";
import { HeaderTool, ViewHeader } from "./ConfiguredViewHeader";
import { HeaderTabs } from "./HeaderTabs";
import { Empty, Ledger, sectionStatus, useLedgerSelection } from "./ledger";
import { useValidationDiagnostics, type DiagnosticFilters } from "./useValidationDiagnostics";
import { useValidationRefresh } from "./useValidationRefresh";
import {
  usePublishedValidationRepair,
  type ValidationRepairController,
} from "./useValidationRepair";
import {
  useValidationIssueGroups,
  useValidationScopeSummaries,
  validationScopeKey,
} from "./useValidationScopeSummaries";
import { ChecksLedger, formatDuration } from "./validation/ChecksLedger";
import { FindingLeaf, isStageable } from "./validation/FindingLeaf";
import { fileGroups, FindingsLedger } from "./validation/FindingsLedger";
import {
  kindRows,
  kindSelectionKey,
  type KindRow,
  type KindSelection,
} from "./validation/issueKinds";
import { candidateTypes, checkLabel } from "./validation/issueLabels";
import { KindLeaf, KindsLedger } from "./validation/KindsLedger";
import { inFiles, issueCount, ProblemsAnswer } from "./validation/ProblemsAnswer";
import { availableChecks, ProblemsFilter, repairLabel } from "./validation/ProblemsFilter";
import { RepairActionBar, RepairNotices } from "./validation/ProblemsRepairStatus";
import { TypeChoice } from "./validation/TypeChoice";
import { ValidationRepairReviewPanel } from "./validation/ValidationRepairReviewPanel";

type Props = {
  validationEnvelope?: ValidateEnvelope | null;
  loading?: boolean;
  error?: Error | null;
  onOpenNote: (path: string) => void;
  pendingChangeCount?: number;
  onReviewChanges?: () => void;
  /** Stages edit-session operations, such as a type chosen for an ambiguous case. */
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void>;
  scope?: ValidationScope | null;
  /** Opens the problems of the whole vault, from a page that shows one scope. */
  onShowAll?: () => void;
  initialKind?: KindSelection;
  repairController?: ValidationRepairController;
  selectedIssueKey?: string | null;
  onSelectIssue?: (issueKey: string | null, options: { replace: boolean }) => void;
};

type Tab = "file" | "kind" | "check";

const TABS = [
  { id: "file", label: "By file" },
  { id: "kind", label: "By kind" },
  { id: "check", label: "Checks" },
] as const satisfies readonly { id: Tab; label: string }[];

const NO_ACTIONS: ReadonlySet<string> = new Set<string>();

const NO_COLUMNS = [{}];

const NO_IDS: string[] = [];

export function NotesIssuesHome(props: Props) {
  if (props.repairController) {
    return <NotesIssuesHomeContent {...props} repairController={props.repairController} />;
  }

  return <StandaloneNotesIssuesHome {...props} />;
}

function StandaloneNotesIssuesHome(props: Props) {
  const repairController = usePublishedValidationRepair(
    props.error ? null : props.validationEnvelope,
  );

  return <NotesIssuesHomeContent {...props} repairController={repairController} />;
}

function NotesIssuesHomeContent({
  validationEnvelope,
  loading = false,
  error = null,
  onOpenNote,
  pendingChangeCount = 0,
  onReviewChanges,
  onStageOps,
  scope = null,
  onShowAll,
  initialKind = null,
  repairController: repair,
  selectedIssueKey = null,
  onSelectIssue,
}: Props & { repairController: ValidationRepairController }) {
  const envelope = useMemo(
    () =>
      validationEnvelope ??
      (error
        ? {
            status: "error" as const,
            health: "failed" as const,
            generation: 0,
            publishedGeneration: 0,
            error: error.message,
          }
        : null),
    [validationEnvelope, error],
  );

  const id = useId();
  const refresh = useValidationRefresh();
  const snapshot = envelope?.snapshot;
  const generation = snapshot?.generation ?? null;
  const planFingerprint = snapshot?.repairPlanFingerprint;

  // A link to one kind opens on that kind; a link to one of its findings, on the finding.
  const [tab, setTab] = useState<Tab>(initialKind && !selectedIssueKey ? "kind" : "file");

  const [kindFilter, setKindFilter] = useState<KindSelection>(
    selectedIssueKey ? initialKind : null,
  );

  const [check, setCheck] = useState("");
  const [repairAvailability, setRepair] = useState<DiagnosticFilters["repairAvailability"]>("any");
  const [text, setText] = useState("");
  const [closed, setClosed] = useState<ReadonlySet<string>>(NO_ACTIONS);
  // The issue Next started from while the following page loads.
  const [pendingNext, setPendingNext] = useState<string | null>(null);

  // ---- Counts: the whole scope, then its kinds under the other filters ----

  const scoped = scope && scope.kind !== "global" ? scope : null;
  const activeScope = useMemo(() => scoped ?? { kind: "global" as const }, [scoped]);
  const summaries = useValidationScopeSummaries(generation, scoped ? [scoped] : []).summaries;
  const counts = scoped ? summaries.get(validationScopeKey(scoped)) : snapshot;
  const issues = counts?.issueCount;
  const files = counts?.affectedFileCount;
  // An unread scope count says nothing about the scope, so its findings are still read.
  const hasIssues = (issues ?? snapshot?.issueCount ?? 0) > 0;

  const groupFilter = useMemo(
    () => ({
      check: check || undefined,
      text: text || undefined,
      repairAvailability: repairAvailability === "any" ? undefined : repairAvailability,
    }),
    [check, repairAvailability, text],
  );

  const groups = useValidationIssueGroups(generation, activeScope, groupFilter, hasIssues);

  const kinds = useMemo(() => kindRows(groups.data?.groups ?? []), [groups.data]);

  const kindList = useMemo(() => kinds.filter((row) => row.selection), [kinds]);
  const kindIds = useMemo(() => kindList.map((row) => row.key), [kindList]);
  const [kindKey, setKindKey] = useState(initialKind && kindSelectionKey(initialKind));

  const kindSelection = useLedgerSelection({
    ids: kindIds,
    value: kindKey,
    onChange: setKindKey,
  });

  const openKind = kindList.find((row) => row.key === kindSelection.selected);
  // A kind the other filters no longer contain gives way to every issue.
  const filterRow = kinds.find((row) => row.key === kindSelectionKey(kindFilter));
  const kindGone = Boolean(groups.data) && !groups.isPlaceholderData && !filterRow;
  const kindApplied = kindGone ? null : kindFilter;
  const filtersActive = Boolean(check || repairAvailability !== "any" || text.trim());

  const activeCount =
    Number(Boolean(check)) +
    Number(repairAvailability !== "any") +
    Number(tab !== "kind" && Boolean(kindApplied));

  // ---- Findings ----

  // Until the kinds arrive, the kind the page was opened on is the one to read.
  const asked = groups.data ? null : initialKind;
  const listed = tab === "kind" ? (openKind?.selection ?? asked) : kindApplied;

  const serverFilters = useMemo(
    (): DiagnosticFilters => ({
      check: listed?.check ?? check,
      code: listed?.code ?? "",
      variant: listed?.variant,
      repairAvailability,
      text,
      scopeKind: scoped?.kind === "global" ? undefined : scoped?.kind,
      scopeKey: scoped?.key,
      sort: "file",
    }),
    [check, listed, repairAvailability, scoped, text],
  );

  const query = useValidationDiagnostics(generation, serverFilters, snapshot !== undefined);
  // Findings of an earlier filter or generation, kept while the current ones load.
  const updating = query.isPlaceholderData;
  // The findings are the last ones read, and may be gone or fixed by now.
  const stale = query.isRefetchError;
  // Their repairs also depend on the result they came with.
  const unsure = updating || stale || Boolean(error);

  const fileList = useMemo(
    () => fileGroups(query.diagnostics, query.fileTotals),
    [query.diagnostics, query.fileTotals],
  );

  // Visual order, so list keys and Previous/Next agree with what the user sees.
  const diagnostics = useMemo(() => fileList.flatMap((file) => file.diagnostics), [fileList]);

  const ids = useMemo(
    () =>
      fileList.flatMap((file) =>
        closed.has(file.key) ? [] : file.diagnostics.map((item) => item.issueKey),
      ),
    [closed, fileList],
  );

  // The issue the address names is in this list unless the reader has filtered it.
  const linkedIssueMissing =
    Boolean(selectedIssueKey) &&
    tab === "file" &&
    !filtersActive &&
    (!kindApplied || kindSelectionKey(kindApplied) === kindSelectionKey(initialKind)) &&
    query.data !== undefined &&
    !updating &&
    !diagnostics.some((item) => item.issueKey === selectedIssueKey);

  // A later page can still hold it, so nothing else opens until every page is read.
  const seeking = linkedIssueMissing && query.hasNextPage;
  const { fetchNextPage } = query;

  useEffect(() => {
    if (seeking && !query.isFetching && !query.isFetchNextPageError) void fetchNextPage();
  }, [seeking, query.isFetching, query.isFetchNextPageError, fetchNextPage]);

  const selection = {
    ...useLedgerSelection({
      ids: seeking ? NO_IDS : ids,
      value: selectedIssueKey,
      onChange: onSelectIssue,
    }),
    // The keys still move through the findings on screen, as when a later page fails.
    ids,
  };

  const open = diagnostics.find((item) => item.issueKey === selection.selected);
  const position = open ? diagnostics.indexOf(open) : -1;
  const { select } = selection;

  const linkedIssueGone = linkedIssueMissing && !query.hasNextPage && diagnostics.length > 0;

  useEffect(() => {
    if (pendingNext === null || query.isFetchingNextPage) return;
    // Pages extend the list in server order, so the next issue follows the current one.
    const next = ids[ids.indexOf(pendingNext) + 1];

    if (next) select(next);
    setPendingNext(null);
  }, [ids, pendingNext, query.isFetchingNextPage, select]);

  const goNext = () => {
    const next = ids[ids.indexOf(selection.selected ?? "") + 1];

    if (next) select(next);
    else if (query.hasNextPage && open)
      void query.fetchNextPage().then(() => setPendingNext(open.issueKey));
  };

  const goPrevious = () => {
    const previous = ids[ids.indexOf(selection.selected ?? "") - 1];

    if (previous) select(previous);
  };

  // ---- Repairs, bound to one generation and one repair plan ----

  const actions = useMemo(() => snapshot?.actions ?? [], [snapshot]);
  const actionMap = useMemo(() => new Map(actions.map((action) => [action.id, action])), [actions]);

  const [actionSelection, setActionSelection] = useState({
    generation,
    planFingerprint,
    ids: NO_ACTIONS,
  });

  const selectedActions =
    actionSelection.generation === generation && actionSelection.planFingerprint === planFingerprint
      ? actionSelection.ids
      : NO_ACTIONS;

  const selectActions = (next: ReadonlySet<string>) =>
    setActionSelection({ generation, planFingerprint, ids: next });

  const [reviewedSelectionCount, setReviewedSelectionCount] = useState(0);
  const requestedActionCount = useRef(0);

  const safeActionIds = useMemo(
    () => actions.filter((action) => action.safety === "safe").map((action) => action.id),
    [actions],
  );

  const fixableActionIds = useMemo(
    () =>
      unsure
        ? []
        : [
            ...new Set(
              diagnostics.flatMap((item) =>
                (item.actionIds ?? []).filter(
                  (id) => isStageable(actionMap.get(id)) && !selectedActions.has(id),
                ),
              ),
            ),
          ],
    [actionMap, diagnostics, selectedActions, unsure],
  );

  /** Stage `actionIds` for review; a connected-transaction expansion keeps the requested count. */
  const stageActions = async (actionIds: string[]) => {
    try {
      const review = await repair.stage(actionIds);

      if (!review) return;
      setReviewedSelectionCount(requestedActionCount.current);
      selectActions(NO_ACTIONS);
    } catch {
      // The hook retains the typed failure and the selection remains available for retry.
    }
  };

  const requestStage = (actionIds: string[]) => {
    requestedActionCount.current = actionIds.length;
    void stageActions(actionIds);
  };

  const refreshing =
    refresh.busy || Boolean(envelope?.refreshPending) || envelope?.status === "running";

  if (repair.review) {
    return (
      <ValidationRepairReviewPanel
        review={repair.review}
        canApply={repair.canApply}
        validationPending={!error && (loading || refreshing)}
        requestedActionCount={reviewedSelectionCount || repair.review.actionIds.length}
        applying={repair.busy === "apply"}
        restoring={repair.busy === "restore"}
        onRetryRecovery={repair.recoveryFailed ? repair.retryRecovery : undefined}
        error={repair.error}
        result={repair.result}
        onApply={(confirmations) => void repair.apply(confirmations).catch(() => undefined)}
        onClose={repair.close}
        onReviewDrafts={onReviewChanges}
      />
    );
  }

  const clearFilters = () => {
    setKindFilter(null);
    setCheck("");
    setRepair("any");
    setText("");
  };

  const showFindings = (kind: KindSelection) => {
    setKindFilter(kind);
    setTab("file");
  };

  const showKind = (row: KindRow | undefined) => {
    if (!row) return;
    setKindKey(row.key);
    setTab("kind");
  };

  const staging = repair.busy === "stage";
  const canStage = repair.canStage && !staging;
  const filtered = filtersActive || (tab === "file" && kindApplied !== null);
  const counted = (tab === "file" ? filterRow : undefined) ?? kinds[0];

  // The list knows its own count, so the sentence does not wait for the kinds.
  const matches =
    tab === "file" && query.data && !updating ? query.total : groups.data && counted.count;

  const filteredBy = [
    tab === "file" && kindApplied && (filterRow?.variantLabel ?? filterRow?.kindLabel),
    check && checkLabel(check),
    repairAvailability !== "any" && repairLabel(repairAvailability).toLowerCase(),
    text.trim() && `“${text.trim()}”`,
  ].filter(Boolean);

  const answer = (
    <>
      <ProblemsAnswer
        envelope={envelope}
        scope={scoped ? `${scoped.kind} ${scoped.key}` : undefined}
        issues={issues}
        files={files}
        kinds={kindList}
        filtered={
          filtered && hasIssues && matches !== undefined
            ? { matches, by: filteredBy.join(", ") }
            : undefined
        }
        onClearFilters={clearFilters}
        onShowAll={onShowAll}
        onRefresh={refresh.refresh}
        refreshing={refreshing}
        refreshError={refresh.error ?? (validationEnvelope ? error : null)}
      >
        {/* These fixes are the whole vault's, so a page of one scope leaves them out. */}
        {planFingerprint && !scoped && safeActionIds.length > 0 && (
          <button
            type="button"
            className="rz-text-button"
            disabled={!canStage || Boolean(error)}
            title="Review every safe repair in this validation result"
            onClick={() => requestStage(safeActionIds)}
          >
            Stage {safeActionIds.length} safe {safeActionIds.length === 1 ? "fix" : "fixes"}
          </button>
        )}
        {tab === "file" && hasIssues && fixableActionIds.length > 1 && (
          <button
            type="button"
            className="rz-text-button"
            onClick={() => selectActions(new Set([...selectedActions, ...fixableActionIds]))}
          >
            Select {fixableActionIds.length} repairs
          </button>
        )}
      </ProblemsAnswer>
      {initialKind && !filtersActive && isGone(initialKind, kinds, groups) && (
        <p className="problems-notice" role="status">
          This group is no longer in the results. Showing all matching issues.
        </p>
      )}
      {linkedIssueGone && (
        <p className="problems-notice" role="status">
          The linked issue is no longer in the results. Showing the issues that are.
        </p>
      )}
      <RepairNotices
        repair={repair}
        onIncludeConnected={(actionIds) => void stageActions(actionIds)}
        onReviewChanges={onReviewChanges}
      />
      {actions.some(isStageable) && !planFingerprint && (
        <p className="problems-notice" role="note">
          Browser review is unavailable for this result. Repairs show with each finding; to preview
          and apply them, run <code>rzm validate fix</code>.
        </p>
      )}
    </>
  );

  const nothingMatches = (
    <Empty key="empty" title="No issues match these filters.">
      <p>
        {issueCount(issues ?? 0)} {issues === 1 ? "exists" : "exist"} in the current validation
        result.
      </p>
      <p>
        <button type="button" className="rz-text-button" onClick={clearFilters}>
          Clear filters
        </button>
      </p>
    </Empty>
  );

  const list = () => {
    if (!snapshot)
      return (
        <Ledger
          label="Problems"
          columns={NO_COLUMNS}
          answer={envelope || !loading ? answer : undefined}
          status={envelope || !loading ? undefined : { status: "loading" }}
          what="the last result"
        >
          <Empty title="No result to show yet">
            Validation checks links, types, fields and identifiers. What it finds is listed here by
            file, with the fix beside it.
          </Empty>
        </Ledger>
      );

    // The checks count the whole vault, which is not what this page is about.
    if (scoped && !hasIssues)
      return (
        <Ledger label="Problems" columns={NO_COLUMNS} answer={answer}>
          <Empty title="No issues in this result">
            What validation finds for {scoped.kind} {scoped.key} is listed here by file, with the
            fix beside it.
          </Empty>
        </Ledger>
      );

    if (tab === "check" || !hasIssues)
      return (
        <ChecksLedger
          answer={answer}
          snapshot={snapshot}
          computedAt={envelope?.computedAt}
          kinds={kindList}
          onShowFindings={(name) => {
            setCheck(name);
            showFindings(null);
          }}
          onShowKind={showKind}
        />
      );

    if (tab === "kind")
      return (
        <KindsLedger
          rows={kindList}
          selection={kindSelection}
          answer={answer}
          status={sectionStatus(groups)}
          leaf={
            openKind && (
              <KindLeaf
                key={openKind.key}
                row={openKind}
                diagnostics={updating ? [] : query.diagnostics}
                status={
                  updating
                    ? { status: "loading" }
                    : query.data && !stale
                      ? { status: "ready" }
                      : sectionStatus(query)
                }
                typeChoice={typeChoice(openKind)}
                fixableActionIds={planFingerprint ? fixableActionIds : []}
                onSelectActions={(actionIds) =>
                  selectActions(new Set([...selectedActions, ...actionIds]))
                }
                onShowFindings={() => showFindings(openKind.selection)}
                onOpenFinding={(issueKey) => {
                  showFindings(openKind.selection);
                  select(issueKey);
                }}
              />
            )
          }
        >
          {groups.data && kindList.length === 0 && filtersActive && nothingMatches}
        </KindsLedger>
      );

    return (
      <FindingsLedger
        files={fileList}
        closed={closed}
        onToggleFile={(key) => setClosed((current) => toggled(current, key))}
        selection={selection}
        answer={answer}
        status={
          seeking && !query.isFetchNextPageError
            ? { status: "loading" }
            : query.data
              ? { status: "ready" }
              : sectionStatus(query)
        }
        remaining={query.total - query.diagnostics.length}
        loadingMore={query.isFetchingNextPage}
        partial={
          query.data &&
          query.error &&
          `${stale ? "These issues are from before a refresh that failed." : "More issues could not be loaded."} ${query.error.message}`
        }
        onRetry={() => void (stale ? query.refetch() : query.fetchNextPage())}
        onLoadMore={
          query.hasNextPage && !updating && !query.isFetchNextPageError
            ? () => void query.fetchNextPage()
            : undefined
        }
        onOpenNote={onOpenNote}
        leaf={
          open && (
            <FindingLeaf
              diagnostic={open}
              actions={
                updating ? [] : (open.actionIds?.flatMap((id) => actionMap.get(id) ?? []) ?? [])
              }
              updating={unsure}
              hasPlan={Boolean(planFingerprint)}
              canStage={canStage}
              selectedActions={selectedActions}
              onToggleAction={(id) => selectActions(toggled(selectedActions, id))}
              onReview={requestStage}
              onOpenNote={onOpenNote}
              onOpenCase={
                onStageOps && open.variant ? () => showKind(kindOf(open, kindList)) : undefined
              }
              position={position}
              total={Math.max(query.total, position + 1)}
              onPrevious={goPrevious}
              onNext={goNext}
            />
          )
        }
      >
        {query.data && !updating && diagnostics.length === 0 && nothingMatches}
      </FindingsLedger>
    );
  };

  /** The case's candidate types, once its own findings say what they are. */
  const typeChoice = (row: KindRow) => {
    const types =
      row.selection?.variant && !updating && !stale && query.diagnostics[0]
        ? candidateTypes(query.diagnostics[0])
        : [];

    return types.length > 0 && onStageOps && generation !== null ? (
      <TypeChoice
        generation={generation}
        filters={serverFilters}
        types={types}
        noteCount={row.count}
        onStageOps={onStageOps}
        onReviewChanges={onReviewChanges}
      />
    ) : undefined;
  };

  return (
    <section className="problems-workspace" aria-label="Problems">
      <ViewHeader
        title="Problems"
        // With no issues, the answer says so; a 0 here would repeat it.
        count={hasIssues ? issues : undefined}
        countRisk
        about={
          hasIssues && issues !== undefined && files !== undefined ? (
            <>
              <span>{inFiles(issues, files)}</span>
              {snapshot && (
                <dl>
                  <dt>Checks</dt>
                  <dd>{snapshot.selectedChecks.length}</dd>
                  <dt>Took</dt>
                  <dd>{formatDuration(snapshot.durationMs)}</dd>
                </dl>
              )}
            </>
          ) : (
            "Validation results for this vault"
          )
        }
        facts={
          scoped?.key && (
            <span className="view-header__fact">
              {scoped.kind} · {scoped.key}
            </span>
          )
        }
        tabs={
          hasIssues && (
            <HeaderTabs id={id} label="Show problems" tabs={TABS} active={tab} onSelect={setTab} />
          )
        }
        tools={
          <>
            {pendingChangeCount > 0 && onReviewChanges && (
              <HeaderTool
                icon={<GitCompare size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
                label={`Review ${pendingChangeCount} staged ${pendingChangeCount === 1 ? "change" : "changes"}`}
                onClick={onReviewChanges}
              />
            )}
            {hasIssues && tab !== "check" && (
              <>
                <ProblemsFilter
                  activeCount={activeCount}
                  checks={availableChecks(envelope, query.diagnostics)}
                  check={check}
                  onCheck={(next) => {
                    setCheck(next);

                    // A new check supersedes a kind of another one.
                    if (next && kindFilter?.check !== next) setKindFilter(null);
                  }}
                  kinds={tab === "file" ? kinds : undefined}
                  kindKey={filterRow?.key ?? "all"}
                  onKind={(row) => setKindFilter(row.selection)}
                  repair={repairAvailability}
                  onRepair={setRepair}
                  onClear={clearFilters}
                />
                <ConfiguredViewFind
                  active
                  label="Search issues"
                  placeholder="Search issues…"
                  value={text}
                  onChange={setText}
                />
              </>
            )}
          </>
        }
      />
      <div
        id={`${id}-panel`}
        className="problems-body"
        {...(hasIssues && { role: "tabpanel", "aria-labelledby": `${id}-${tab}` })}
      >
        {list()}
      </div>
      <RepairActionBar
        selectedCount={stale || error ? 0 : selectedActions.size}
        hasPlan={Boolean(planFingerprint)}
        canStage={canStage}
        staging={staging}
        onClear={() => selectActions(NO_ACTIONS)}
        onStage={() => requestStage([...selectedActions])}
      />
    </section>
  );
}

const isGone = (
  kind: NonNullable<KindSelection>,
  rows: readonly KindRow[],
  groups: { data?: unknown; isPlaceholderData: boolean },
) =>
  groups.data !== undefined &&
  !groups.isPlaceholderData &&
  !rows.some((row) => row.key === kindSelectionKey(kind));

/** The row of a finding's case, or of its kind when its case has no row of its own. */
const kindOf = (
  { check, code, variant }: { check: string; code?: string; variant?: { key: string } },
  rows: readonly KindRow[],
) =>
  rows.find((row) => row.key === kindSelectionKey({ check, code, variant: variant?.key })) ??
  rows.find((row) => row.key === kindSelectionKey({ check, code }));

function toggled(current: ReadonlySet<string>, key: string): ReadonlySet<string> {
  const next = new Set(current);

  if (next.has(key)) next.delete(key);
  else next.add(key);

  return next;
}
