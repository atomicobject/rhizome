package query

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// requireIndexedTypedRoot rejects a type with no typed root, and staged edits,
// which an index-only read cannot include.
func (e *executor) requireIndexedTypedRoot(typeName string) error {
	if typeName == "" || e.rootTypes[queryRootFieldName(typeName)] != typeName {
		return fmt.Errorf("type %q has no typed root", typeName)
	}
	if e.deps.ReadOverlay != nil && !e.deps.ReadOverlay.Empty() {
		return fmt.Errorf("this root reads the index and cannot include staged edits")
	}
	return nil
}

// indexedRootNodes reads the nodes a typed root's filters select from index
// rows alone. A filter the index cannot evaluate is an error, never a partial
// selection.
func (e *executor) indexedRootNodes(ctx context.Context, typeName string, filters any) ([]semdb.OntologyGroupNode, []string, error) {
	e = e.withInterfaceLinkResolver(typeName)
	var err error
	if e.schema.Interfaces[typeName] != nil {
		err = e.validateInterfaceRootConstraints(ctx, typeName, map[string]any{"filters": filters})
	} else {
		err = e.validateLinkRootFilters(ctx, typeName, filters)
	}
	if err != nil {
		return nil, nil, err
	}
	plan := e.indexedOntologyNodeRootPlan(ctx, typeName, map[string]any{"filters": filters})
	if len(plan.residual) > 0 {
		names := make([]string, 0, len(plan.residual))
		for _, filter := range plan.residual {
			names = append(names, fmt.Sprintf("%s %s", filter.Field, cmp.Or(filter.Op, "eq")))
		}
		return nil, nil, fmt.Errorf("filters [%s] cannot be evaluated from the index, so the result would be partial; use an indexed field and operator", strings.Join(names, ", "))
	}
	return e.groupReads.nodes(ctx, e.deps.Store, plan.indexed)
}

// groupReads shares groupCounts index reads across the roots of one request,
// so a view that batches many counts over the same records reads each plan's
// nodes and each field's values once. Values are read for every node of the
// plan's types and joined to a plan's nodes by owner.
type groupReads struct {
	mu   sync.Mutex
	runs map[string]*groupRead
}

type groupRead struct {
	once      sync.Once
	nodes     []semdb.OntologyGroupNode
	typeNames []string
	byOwner   map[string][]string
	err       error
}

func newGroupReads() *groupReads {
	return &groupReads{runs: map[string]*groupRead{}}
}

func (r *groupReads) run(key string, read func(*groupRead)) *groupRead {
	r.mu.Lock()
	run := r.runs[key]
	if run == nil {
		run = &groupRead{}
		r.runs[key] = run
	}
	r.mu.Unlock()
	run.once.Do(func() { read(run) })
	return run
}

// nodes reads the nodes a plan matches. Datetime range predicates filter the
// nodes of the plan without them, from one read of the field's values that
// every plan in the request shares, so roots that differ only in a time
// cutoff scan the index once.
func (r *groupReads) nodes(ctx context.Context, store Store, plan readmodel.NodeQueryPlan) ([]semdb.OntologyGroupNode, []string, error) {
	base := readmodel.NodeQueryPlan{TypeNames: plan.TypeNames}
	var ranges []readmodel.FieldPredicate
	for _, predicate := range plan.Predicates {
		if dateTimeRange(predicate) {
			ranges = append(ranges, predicate)
		} else {
			base.Predicates = append(base.Predicates, predicate)
		}
	}
	key, err := json.Marshal([]any{"nodes", base.TypeNames, base.Predicates})
	if err != nil {
		return nil, nil, err
	}
	run := r.run(string(key), func(run *groupRead) {
		run.nodes, run.typeNames, run.err = store.OntologyGroupNodes(ctx, base)
	})
	if run.err != nil || len(ranges) == 0 {
		return run.nodes, run.typeNames, run.err
	}
	nodes := run.nodes
	for _, predicate := range ranges {
		field := strings.ToLower(strings.TrimSpace(predicate.FieldName))
		key, err := json.Marshal([]any{"datetimes", run.typeNames, field})
		if err != nil {
			return nil, nil, err
		}
		values := r.run(string(key), func(values *groupRead) {
			values.byOwner, values.err = store.OntologyGroupDateTimes(ctx, run.typeNames, field)
		})
		if values.err != nil {
			return nil, nil, values.err
		}
		bound := *predicate.Values[0].ValueDateTime
		nodes = slices.DeleteFunc(slices.Clone(nodes), func(node semdb.OntologyGroupNode) bool {
			return !slices.ContainsFunc(values.byOwner[node.NodeID], func(value string) bool {
				switch predicate.Op {
				case readmodel.FieldOpGT:
					return value > bound
				case readmodel.FieldOpGTE:
					return value >= bound
				case readmodel.FieldOpLT:
					return value < bound
				default:
					return value <= bound
				}
			})
		})
	}
	return nodes, run.typeNames, nil
}

// dateTimeRange reports whether a predicate compares a field's canonical
// datetime (the value_datetime column the store's range SQL reads).
func dateTimeRange(predicate readmodel.FieldPredicate) bool {
	switch predicate.Op {
	case readmodel.FieldOpGT, readmodel.FieldOpGTE, readmodel.FieldOpLT, readmodel.FieldOpLTE:
	default:
		return false
	}
	switch strings.ToLower(strings.TrimSpace(predicate.FieldName)) {
	case "", "path", "notepath":
		return false
	}
	if len(predicate.Values) == 0 {
		return false
	}
	value := predicate.Values[0]
	return value.ValueBool == nil && value.ValueInt == nil && value.ValueReal == nil && value.ValueDate == nil && value.ValueDateTime != nil
}

func (r *groupReads) values(ctx context.Context, store Store, typeNames []string, source semdb.OntologyGroupKey) (map[string][]string, error) {
	key, err := json.Marshal([]any{"values", typeNames, source})
	if err != nil {
		return nil, err
	}
	run := r.run(string(key), func(run *groupRead) {
		run.byOwner, run.err = store.OntologyGroupKeyValues(ctx, typeNames, source)
	})
	return run.byOwner, run.err
}
