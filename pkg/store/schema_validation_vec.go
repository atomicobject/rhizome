package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func validateIntelVecOwnerPartitionsTx(ctx context.Context, tx *sql.Tx) error {
	targets, err := collectIntelVecPartitionTargets(ctx, tx)
	if err != nil {
		return err
	}
	for _, target := range targets {
		table := intelVecTableName(target.dims)
		if !target.physicalVecTable {
			return intelSchemaDrift("missing vector table %s", table)
		}
		hasOwnerPartition, err := vecOwnerPartitionReadyQuery(ctx, tx, table)
		if err != nil {
			return err
		}
		if !hasOwnerPartition {
			return intelSchemaDrift("vector table %s is missing owner_type partition", table)
		}
	}
	return nil
}

func vecOwnerPartitionReadyQuery(ctx context.Context, q queryRower, table string) (bool, error) {
	exists, hasOwnerPartition, err := inspectIntelVecTableSchemaQuery(ctx, q, table)
	if err != nil || !exists {
		return false, err
	}
	return hasOwnerPartition, nil
}

func inspectIntelVecTableSchemaQuery(ctx context.Context, q queryRower, table string) (exists bool, hasOwnerPartition bool, err error) {
	var ddl string
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = ? LIMIT 1`, table).Scan(&ddl); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, false, nil
		}
		return false, false, err
	}
	return true, ddlHasVecOwnerPartition(ddl), nil
}

func isCanonicalIntelVecDDL(ddl string) bool {
	normalized := strings.ToLower(strings.Join(strings.Fields(ddl), " "))
	return strings.HasPrefix(normalized, "create virtual table ") &&
		(strings.Contains(normalized, "using vec0(") || strings.Contains(normalized, "using vec0 ") || strings.HasSuffix(normalized, "using vec0"))
}

func ddlHasVecOwnerPartition(ddl string) bool {
	if !isCanonicalIntelVecDDL(ddl) {
		return false
	}
	normalized := strings.ToLower(strings.Join(strings.Fields(ddl), " "))
	return strings.Contains(normalized, "owner_type text partition key")
}
