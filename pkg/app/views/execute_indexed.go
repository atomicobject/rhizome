package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/atomicobject/rhizome/pkg/sourceownership"
)

const (
	// High-cardinality groups fall back to the general path so per-bucket page
	// queries stay bounded.
	maxIndexedGroupBuckets = 64
	maxIndexedPageBuckets  = 16
)

// tryExecuteIndexedPageFirst executes an eligible ontology-backed configured or
// generated view using index-only SQL aggregates for stats, facets, and group
// counts, hydrating only the requested page window. Returns (resp, true, nil)
// when handled, (zero, false, nil) to fall back to the general path, or an
// error for invalid requests / store failures.
func (s *Service) tryExecuteIndexedPageFirst(
	ctx context.Context,
	entry CatalogEntry,
	def viewconfig.ViewDefinition,
	defFP string,
	variant string,
	state ExecutionState,
	req ExecuteRequest,
	warnings []diag.Warning,
) (ExecuteResponse, *preboundRuntimeFilters, bool, error) {
	vp, eligible, err := s.prepareIndexedViewPlan(ctx, def, state, req)
	if err != nil {
		return ExecuteResponse{}, nil, true, err
	}
	if !eligible {
		return ExecuteResponse{}, vp.prebound, false, nil
	}

	profile := vp.profile
	schemaCaps := vp.schemaCaps

	var (
		fallback       bool
		meta           readmodel.ViewSnapshotMeta
		summary        readmodel.ViewMatchedSummary
		capabilities   []FieldCapability
		laneWarning    *diag.Warning
		stats          *ExecutionStats
		counted        []string
		allGroups      []TableGroup
		pageNodeRows   []readmodel.NodeRow
		first, offset  int
		defaultLaneKey string
	)

	err = vp.viewStore.WithOntologyViewRead(ctx, func(reader readmodel.ViewPlanReader) error {
		var err error
		meta, err = reader.SnapshotMeta(ctx, s.opts.Schema.Hash, ontology.OntologyMaterializationVersion)
		if err != nil {
			return err
		}
		if !meta.SummaryReady || (vp.hasPrePlanMeta && meta != vp.prePlanMeta) {
			fallback = true
			return nil
		}
		counts, err := reader.MatchedCounts(ctx, vp.basePlan, vp.capPolicy.Limit)
		if err != nil {
			return err
		}
		if counts.Capped {
			fallback = true
			return nil
		}
		first = state.Page.First
		if first <= 0 {
			first = 200
		}
		offset = min(max(0, state.Page.Offset), counts.Total)
		pageEnd := min(offset+first, counts.Total)

		// Reject high-cardinality groups via a bounded DISTINCT+LIMIT probe
		// before touching ontology_note_assessments, ambiguity checks, or full
		// bucket aggregation. Each off-page row can hide at most one single-valued
		// bucket, so any page of size > 0 can survive at most 16 + omitted buckets.
		var precomputed precomputedGroupCounts
		var orderedGroupBuckets []indexedGroupBucket
		deferDetails := false
		if counts.Total > 0 && vp.group != nil && vp.groupFieldName != "" {
			bucketLimit := maxIndexedGroupBuckets
			if pageSize := pageEnd - offset; pageSize > 0 {
				omitted := counts.Total - pageSize
				bucketLimit = min(maxIndexedGroupBuckets, maxIndexedPageBuckets+omitted)
			}
			exceeded, mayExceedPage, err := reader.GroupExceedsLimit(ctx, vp.basePlan, readmodel.ViewGroupCountRequest{
				FieldName:     vp.groupFieldName,
				ValueKind:     vp.groupValueKind,
				IsMonthBucket: vp.isMonthBucket,
				MaxBuckets:    bucketLimit,
				PageBuckets:   maxIndexedPageBuckets,
			})
			if err != nil {
				return err
			}
			if exceeded {
				fallback = true
				return nil
			}
			deferDetails = mayExceedPage && pageEnd > offset
		}
		summary = readmodel.ViewMatchedSummary{
			Total:  counts.Total,
			Capped: counts.Capped,
			Kinds:  counts.Kinds,
		}
		loadDetails := func() (bool, error) {
			if counts.Total == 0 {
				return true, nil
			}
			issueCount, hasAmbiguous, err := reader.MatchedDetails(ctx, vp.basePlan, vp.allNotes)
			if err != nil {
				return false, err
			}
			if hasAmbiguous {
				return false, nil
			}
			summary.IssueCount = issueCount
			return true, nil
		}
		if !deferDetails {
			okDetails, err := loadDetails()
			if err != nil {
				return err
			}
			if !okDetails {
				fallback = true
				return nil
			}
		}

		// Compute group counts and verify page-bucket intersection. When
		// deferDetails is true (17–64 bucket band), defer MatchedDetails and
		// stale counts until intersecting <= maxIndexedPageBuckets is proven.
		if vp.group != nil && vp.groupFieldName != "" && summary.Total > 0 {
			schemaCapMap := capabilityMap(schemaCaps)
			groupCap := schemaCapMap[vp.groupFields[0]]
			matchesLifecycle := !vp.isMonthBucket && profile != nil && profile.LifecycleField != "" && strings.EqualFold(vp.groupFieldName, profile.LifecycleField)
			var activeValues []string
			var staleBefore int64
			if matchesLifecycle {
				if _, _, okBind := uniformFieldSourceBinding(s.opts.Schema, vp.typeNames, profile.LifecycleField); !okBind {
					fallback = true
					return nil
				}
				if !deferDetails {
					if lc, ok := schemaCapMap[profile.LifecycleField]; ok {
						if lc.List {
							fallback = true
							return nil
						}
						activeValues, staleBefore = staleQuerySpec(lc)
					}
				}
			}
			groupKnown := uniformKnownEnumValueMap(s.opts.Schema, vp.typeNames, vp.groupFieldName)
			mayHaveMultiRow := deferDetails || summary.IssueCount > 0 || fieldMayRepeatInIndex(s.opts.Schema, vp.typeNames, vp.groupFieldName)
			gcRes, err := reader.GroupCounts(ctx, vp.basePlan, readmodel.ViewGroupCountRequest{
				FieldName:           vp.groupFieldName,
				ValueKind:           vp.groupValueKind,
				IsMonthBucket:       vp.isMonthBucket,
				NoteOnly:            vp.allNotes,
				MayHaveMultiRow:     mayHaveMultiRow,
				AllowNormFastPath:   !deferDetails && vp.allNotes && summary.IssueCount == 0 && len(groupKnown) > 0,
				KnownValues:         groupKnown,
				ActiveValues:        activeValues,
				StaleBefore:         staleBefore,
				UseCatalogUpdatedAt: vp.usesCatalogPlan,
			})
			if err != nil {
				return err
			}
			if gcRes.ExceededBucketLimit || gcRes.HasMultiBucketNode || gcRes.HasUnsupportedFormat || len(gcRes.Counts) > maxIndexedGroupBuckets {
				fallback = true
				return nil
			}
			overrides := groupValueOverrides(vp.group)
			allGroups, orderedGroupBuckets = buildIndexedGroups(
				vp.groupFields[0], vp.groupField, vp.groupFieldName, vp.groupValueKind, vp.isMonthBucket,
				gcRes.Counts, summary.Total, groupCap, overrides, entry.Generated,
			)
			if len(allGroups) > maxIndexedGroupBuckets {
				fallback = true
				return nil
			}
			if pageEnd > offset {
				intersecting := 0
				for _, g := range allGroups {
					if g.RowEnd > offset && g.RowStart < pageEnd {
						intersecting++
					}
				}
				if intersecting > maxIndexedPageBuckets {
					fallback = true
					return nil
				}
			}
			if deferDetails {
				okDetails, err := loadDetails()
				if err != nil {
					return err
				}
				if !okDetails {
					fallback = true
					return nil
				}
			}
			precomputed.groupCounts = gcRes.Counts
			if matchesLifecycle && !deferDetails {
				precomputed.hasLifecycle = true
				precomputed.lifecycleCounts = gcRes.Counts
				precomputed.staleCount = gcRes.StaleCount
			}
		}

		var lifecycleCounts map[string]int
		var staleCount int
		var capsOK bool
		capabilities, lifecycleCounts, staleCount, _, capsOK, err = buildIndexedCapabilitiesAndCounts(
			ctx, reader, s.opts.Schema, vp.typeNames, vp.basePlan, schemaCaps, profile, summary, vp.allNotes,
			vp.usesCatalogPlan, vp.groupFieldName, vp.groupValueKind, vp.isMonthBucket, precomputed,
		)
		if err != nil {
			return err
		}
		if !capsOK {
			fallback = true
			return nil
		}

		if err := checkGroupBucket(vp.group, capabilities); err != nil {
			return err
		}
		laneWarning, err = checkBoardFields(def, profile, &state, strings.TrimSpace(req.LaneField) != "", capabilities)
		if err != nil {
			return err
		}

		if profile != nil {
			counted = projectedCountFields(s.opts.Schema, def, vp.execReq, capabilities)
			var statsOK bool
			stats, statsOK, err = buildIndexedExecutionStats(
				ctx, reader, s.opts.Schema, def, *profile, vp.typeNames, vp.basePlan, capabilities,
				counted, summary, vp.allNotes, lifecycleCounts, staleCount,
			)
			if err != nil {
				return err
			}
			if !statsOK {
				fallback = true
				return nil
			}
		}

		if pageEnd > offset {
			if len(allGroups) == 0 {
				pagePlan := vp.basePlan
				pagePlan.Limit = pageEnd - offset
				pagePlan.Offset = offset
				allowCutoff := vp.primarySortSingleValued && (len(vp.basePlan.Predicates) == 0 || summary.Total > 512)
				pageNodeRows, err = reader.PageNodes(ctx, pagePlan, nil, allowCutoff)
				if err != nil {
					return err
				}
				if len(pageNodeRows) != pagePlan.Limit {
					fallback = true
					return nil
				}
			} else {
				pageNodeRows = make([]readmodel.NodeRow, 0, pageEnd-offset)
				for i, g := range allGroups {
					if g.RowEnd <= offset || g.RowStart >= pageEnd {
						continue
					}
					bStart := max(g.RowStart, offset)
					bEnd := min(g.RowEnd, pageEnd)
					bPlan := vp.basePlan
					bPlan.Limit = bEnd - bStart
					bPlan.Offset = bStart - g.RowStart
					// Only use the covering sort-index cutoff when the bucket is
					// large enough relative to the type to beat driving from the
					// bucket's field index directly.
					bNeed := bEnd - g.RowStart
					allowCutoff := vp.primarySortSingleValued && len(vp.basePlan.Predicates) == 0 &&
						g.Count > 512 && g.Count*4 >= summary.Total && bNeed*2 < g.Count
					if orderedGroupBuckets[i].filter.Op == readmodel.ViewBucketMissing && len(vp.missingBucketSort) > 0 {
						bPlan.Sort = vp.missingBucketSort
						allowCutoff = false
					}
					bucketRows, err := reader.PageNodes(ctx, bPlan, orderedGroupBuckets[i].filter, allowCutoff)
					if err != nil {
						return err
					}
					if len(bucketRows) != bPlan.Limit {
						fallback = true
						return nil
					}
					pageNodeRows = append(pageNodeRows, bucketRows...)
				}
			}
		}

		if variant == "kanban" && def.Variants.Kanban != nil && vp.group != nil && state.LaneField == "" {
			if colCap, ok := resolveCapability(capabilities, strings.TrimSpace(vp.group.Field)); ok {
				var laneOK bool
				defaultLaneKey, laneOK, err = indexedDefaultLaneField(ctx, reader, s.opts.Schema, vp.typeNames, profile, colCap.Key, capabilities, stats, summary, vp.allNotes, vp.basePlan)
				if err != nil {
					return err
				}
				if !laneOK {
					fallback = true
					return nil
				}
			}
		}
		return nil
	})
	if err != nil {
		return ExecuteResponse{}, nil, true, err
	}
	if fallback {
		return ExecuteResponse{}, vp.prebound, false, nil
	}

	scope := vp.resolver.nodeReadScope()
	attachOntologyEditCandidates(ctx, vp.resolver, scope, capabilities)

	pageRows := make([]TableRow, 0, len(pageNodeRows))
	for _, nr := range pageNodeRows {
		pageRows = append(pageRows, tableRowFromCatalogNodeRow(nr, vp.usesCatalogPlan))
	}
	var hydrateWarnings []diag.Warning
	if len(pageRows) > 0 {
		pageRows, hydrateWarnings = vp.resolver.hydrateRowsWithScope(ctx, scope, pageRows)
		pageRows, err = vp.resolver.projectReferencedRelationCounts(ctx, scope, def, vp.execReq, pageRows, schemaCaps)
		if err != nil {
			return ExecuteResponse{}, nil, true, err
		}
		pageRows = normalizeRows(pageRows)
	}

	warnings = append(warnings, vp.plan.Warnings...)
	warnings = append(warnings, hydrateWarnings...)
	if laneWarning != nil {
		warnings = append(warnings, *laneWarning)
	}

	clock := clockDependent(profile, vp.plan.ResidualConstraints.Filters, capabilities)
	caller := slices.ContainsFunc(state.Filters, func(filter viewconfig.FilterSpec) bool {
		return strings.TrimSpace(filter.ValueFrom) != ""
	})

	pageInfo := PageInfo{
		Total:    summary.Total,
		Records:  summary.Total,
		Offset:   offset,
		First:    first,
		Returned: len(pageRows),
		HasMore:  offset+len(pageRows) < summary.Total,
	}

	var relationErr error
	if len(pageRows) > 0 {
		var rErr error
		pageRows, rErr = hydrateParentNoteTitles(ctx, scope, pageRows)
		relationErr = cmp.Or(relationErr, rErr)
		pageRows, rErr = hydrateRelationValueTitles(ctx, scope, pageRows)
		relationErr = cmp.Or(relationErr, rErr)
		if variant == "card" || variant == "kanban" {
			pageRows, rErr = hydrateReverseRelationValues(ctx, scope, s.opts.Schema, projectedReverseFields(profile, counted), pageRows)
			relationErr = cmp.Or(relationErr, rErr)
			pageRows, rErr = hydrateRelationStatuses(ctx, scope, s.opts.Schema, pageRows)
			relationErr = cmp.Or(relationErr, rErr)
		}
	}
	if relationErr != nil {
		warnings = append(warnings, diag.Warning{Code: "view_relation_hydration_failed", Message: relationErr.Error()})
	}

	ownership := sourceownership.Load(s.opts.VaultPath)
	for i := range pageRows {
		pageRows[i].ReadOnlyReason = ownership.ReadOnlyReason(pageRows[i].Ref.NotePath)
	}

	groups := groupsForPage(allGroups, pageInfo.Offset, pageInfo.Returned)
	columns := tableColumns(def, capabilities)
	var card *CardLayout
	var board *BoardLayout
	if variant == "card" || variant == "kanban" {
		card = resolveCardLayout(def, variant, capabilities)
	}
	if variant == "kanban" {
		var boardWarning *diag.Warning
		board, boardWarning = resolveBoardLayout(def, vp.group, capabilities, pageRows, allGroups, pageInfo)
		if boardWarning != nil {
			warnings = append(warnings, *boardWarning)
		}
		if board != nil {
			laneField := state.LaneField
			if laneField == "" {
				laneField = defaultLaneKey
			}
			if capability, ok := resolveCapability(capabilities, laneField); ok && laneField != laneFieldNone {
				board.LaneField = capability.Key
				laneRows, err := hydrateLinkRanks(ctx, scope, s.opts.Schema, pageRows, capabilities, []string{capability.Key})
				if err != nil {
					warnings = append(warnings, diag.Warning{Code: "view_relation_hydration_failed", Message: err.Error()})
				}
				board.Lanes = boardLanes(board, capability, laneRows)
			}
		}
	}

	// Recheck snapshot generation after post-transaction hydration so a
	// concurrent write cannot mix rows from a newer generation with aggregates
	// and fingerprints from the earlier transaction.
	var afterMeta readmodel.ViewSnapshotMeta
	if err := vp.viewStore.WithOntologyViewRead(ctx, func(reader readmodel.ViewPlanReader) error {
		var err error
		afterMeta, err = reader.SnapshotMeta(ctx, s.opts.Schema.Hash, ontology.OntologyMaterializationVersion)
		return err
	}); err != nil {
		return ExecuteResponse{}, nil, true, err
	}
	if !afterMeta.SummaryReady ||
		afterMeta.WriteGeneration != meta.WriteGeneration ||
		afterMeta.NotesHash != meta.NotesHash ||
		afterMeta.OntologyLoaded != meta.OntologyLoaded {
		return ExecuteResponse{}, vp.prebound, false, nil
	}

	planSummary := ConstraintPlanSummary{
		Pushed:             vp.plan.PushedConstraints,
		Residual:           vp.plan.ResidualConstraints,
		CandidateLimit:     vp.capPolicy.Limit,
		CandidateCount:     summary.Total,
		CapPolicy:          vp.capPolicy,
		SourceCompleteness: SourceComplete,
		Reliability:        ConstraintsExact,
	}
	planSummary.Warnings = appendPlanWarnings(planSummary.Warnings, warnings)
	sourceFP := fingerprintIndexedSource(def, vp.plan.indexedPredicates, meta, summary.Total)
	execFP := fingerprintExecution(defFP, sourceFP, state, variant)

	if pageRows == nil {
		pageRows = []TableRow{}
	}
	if columns == nil {
		columns = []TableColumn{}
	}
	if capabilities == nil {
		capabilities = []FieldCapability{}
	}

	return ExecuteResponse{
		View:                  entry,
		Variant:               variant,
		State:                 state,
		Capabilities:          capabilities,
		Columns:               columns,
		Rows:                  pageRows,
		Groups:                groups,
		Card:                  card,
		Board:                 board,
		PageInfo:              pageInfo,
		Profile:               profile,
		Stats:                 stats,
		Warnings:              warnings,
		ConstraintPlan:        true,
		PushedConstraints:     vp.plan.PushedConstraints,
		ResidualConstraints:   vp.plan.ResidualConstraints,
		Plan:                  planSummary,
		DefinitionFingerprint: defFP,
		SourceFingerprint:     sourceFP,
		ExecutionFingerprint:  execFP,
		ClockDependent:        clock,
		CallerDependent:       caller,
	}, nil, true, nil
}
