package agentchat

import (
	"context"
	"database/sql"

	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
)

func chatMigrationPlan() migration.DomainPlan {
	return migration.DomainPlan{Domain: "agent_chat", Target: 6, Steps: []migration.Step{
		{To: 1, Name: "chat_base", Run: migrateChatBase},
		{To: 2, Name: "message_context", Run: func(ctx context.Context, tx *sql.Tx) error {
			exists, err := chatColumnExists(ctx, tx, "agent_messages", "context_json")
			if err != nil {
				return err
			}
			if exists {
				return nil
			}
			_, err = tx.ExecContext(ctx, `ALTER TABLE agent_messages ADD COLUMN context_json TEXT CHECK(context_json IS NULL OR json_valid(context_json))`)
			return err
		}},
		{To: 3, Name: "subagent_turns", Run: migrateSubagents},
		{To: 4, Name: "message_citations", Run: migrateCitations},
		{To: 5, Name: "scheduled_task_chats", Run: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `ALTER TABLE agent_sessions ADD COLUMN scheduled_task_id TEXT;
				CREATE UNIQUE INDEX agent_sessions_scheduled_task ON agent_sessions(scheduled_task_id) WHERE scheduled_task_id IS NOT NULL AND archived = 0;
				ALTER TABLE agent_messages ADD COLUMN task_run_ref_json TEXT CHECK(task_run_ref_json IS NULL OR json_valid(task_run_ref_json));`)
			return err
		}},
		{To: 6, Name: "steered_messages", Run: func(ctx context.Context, tx *sql.Tx) error {
			// steered_into names the running turn a waiting message was sent
			// into, and maybe_read says the agent may have read a turn's message;
			// message_json carries a message-updated event's message.
			_, err := tx.ExecContext(ctx, `ALTER TABLE agent_turns ADD COLUMN steered_into TEXT REFERENCES agent_turns(id);
				ALTER TABLE agent_turns ADD COLUMN maybe_read INTEGER NOT NULL DEFAULT 0;
				CREATE INDEX agent_turns_steered ON agent_turns(steered_into) WHERE steered_into IS NOT NULL;
				ALTER TABLE agent_events ADD COLUMN message_json TEXT NOT NULL DEFAULT '';`)
			return err
		}},
	}, Validate: validateSubagentSchema}
}

// migrateCitations stores a message's citations beside its text, and each
// send's client id so a retried request finds what the first one stored.
// Earlier rows have none.
func migrateCitations(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE agent_messages ADD COLUMN citations_json TEXT CHECK(citations_json IS NULL OR json_valid(citations_json))`,
		`ALTER TABLE agent_messages ADD COLUMN client_submission_id TEXT`,
		`CREATE UNIQUE INDEX agent_messages_submission ON agent_messages(session_id, client_submission_id) WHERE client_submission_id IS NOT NULL`,
		`ALTER TABLE agent_sessions ADD COLUMN client_submission_id TEXT`,
		`CREATE UNIQUE INDEX agent_sessions_submission ON agent_sessions(client_submission_id, harness) WHERE client_submission_id IS NOT NULL`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func migrateChatBase(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS agent_sessions (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			engine TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			harness TEXT NOT NULL DEFAULT '',
			harness_session_id TEXT NOT NULL DEFAULT '',
			last_turn_id TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			archived INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS agent_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			created_at TEXT NOT NULL,
			FOREIGN KEY(session_id) REFERENCES agent_sessions(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS agent_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			type TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL DEFAULT '',
			tool_name TEXT NOT NULL DEFAULT '',
			args_json TEXT NOT NULL DEFAULT '',
			result_json TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			FOREIGN KEY(session_id) REFERENCES agent_sessions(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_messages_session ON agent_messages(session_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_events_session ON agent_events(session_id, id)`,
	}
	for _, stmt := range stmts {
		// Adopt pre-versioned chat databases without changing their rows.
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	for _, column := range []struct {
		name string
		sql  string
	}{
		{name: "harness", sql: `ALTER TABLE agent_sessions ADD COLUMN harness TEXT NOT NULL DEFAULT ''`},
		{name: "harness_session_id", sql: `ALTER TABLE agent_sessions ADD COLUMN harness_session_id TEXT NOT NULL DEFAULT ''`},
		{name: "last_turn_id", sql: `ALTER TABLE agent_sessions ADD COLUMN last_turn_id TEXT NOT NULL DEFAULT ''`},
	} {
		exists, err := chatColumnExists(ctx, tx, "agent_sessions", column.name)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := tx.ExecContext(ctx, column.sql); err != nil {
				return err
			}
		}
	}
	return nil
}

func chatColumnExists(ctx context.Context, tx *sql.Tx, table, name string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var columnName, columnType string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&cid, &columnName, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, err
		}
		if columnName == name {
			return true, nil
		}
	}
	return false, rows.Err()
}

func migrateSubagents(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE agent_sessions ADD COLUMN parent_session_id TEXT REFERENCES agent_sessions(id)`,
		`ALTER TABLE agent_sessions ADD COLUMN root_session_id TEXT REFERENCES agent_sessions(id)`,
		`UPDATE agent_sessions SET root_session_id = id`,
		`ALTER TABLE agent_sessions ADD COLUMN role TEXT NOT NULL DEFAULT 'root'`,
		`ALTER TABLE agent_sessions ADD COLUMN depth INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_sessions ADD COLUMN permission_mode TEXT NOT NULL DEFAULT 'auto'`,
		`ALTER TABLE agent_sessions ADD COLUMN permission_ceiling TEXT NOT NULL DEFAULT 'full-access'`,
		`ALTER TABLE agent_sessions ADD COLUMN task TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_sessions ADD COLUMN origin TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_sessions ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_events ADD COLUMN subagent_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_events ADD COLUMN request_json TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX agent_sessions_root ON agent_sessions(root_session_id)`,
		`CREATE TABLE agent_turns (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL REFERENCES agent_sessions(id),
			message_id INTEGER NOT NULL REFERENCES agent_messages(id),
			trigger TEXT NOT NULL CHECK(trigger IN ('human', 'delegation', 'delivery')),
			status TEXT NOT NULL CHECK(status IN ('waiting', 'queued', 'running', 'completed', 'failed', 'cancelled')),
			process_generation TEXT NOT NULL DEFAULT '',
			provider_turn_id TEXT NOT NULL DEFAULT '',
			dispatched INTEGER NOT NULL DEFAULT 0,
			failure TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			completed_at TEXT
		)`,
		`CREATE UNIQUE INDEX agent_turns_active ON agent_turns(session_id) WHERE status IN ('queued', 'running')`,
		`CREATE INDEX agent_turns_session ON agent_turns(session_id, status, message_id)`,
		`CREATE TABLE agent_delegations (
			id TEXT PRIMARY KEY,
			parent_session_id TEXT NOT NULL REFERENCES agent_sessions(id),
			parent_turn_id TEXT NOT NULL REFERENCES agent_turns(id),
			child_session_id TEXT NOT NULL UNIQUE REFERENCES agent_sessions(id),
			client_request_id TEXT,
			request_hash TEXT NOT NULL,
			status TEXT NOT NULL CHECK(status IN ('queued', 'running', 'completed', 'failed', 'cancelled')),
			summary TEXT NOT NULL DEFAULT '',
			failure TEXT NOT NULL DEFAULT '',
			activity TEXT NOT NULL DEFAULT '',
			tool_count INTEGER NOT NULL DEFAULT 0,
			activity_published_at INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			completed_at TEXT,
			UNIQUE(parent_session_id, client_request_id)
		)`,
		`CREATE TABLE agent_input_requests (
			id TEXT NOT NULL,
			harness_request_id TEXT NOT NULL,
			session_id TEXT NOT NULL REFERENCES agent_sessions(id),
			root_session_id TEXT NOT NULL REFERENCES agent_sessions(id),
			turn_id TEXT NOT NULL REFERENCES agent_turns(id),
			process_generation TEXT NOT NULL,
			source TEXT NOT NULL CHECK(source IN ('harness', 'mcp')),
			kind TEXT NOT NULL CHECK(kind IN ('approval', 'question')),
			payload_json TEXT NOT NULL,
			status TEXT NOT NULL CHECK(status IN ('pending', 'answering', 'answered', 'declined', 'cancelled', 'expired')),
			response_json TEXT,
			created_at TEXT NOT NULL,
			resolved_at TEXT,
			PRIMARY KEY(session_id, id),
			UNIQUE(turn_id, source, harness_request_id)
		)`,
		`CREATE INDEX agent_input_requests_pending ON agent_input_requests(root_session_id, created_at) WHERE status IN ('pending', 'answering')`,
		`CREATE INDEX agent_input_requests_turn ON agent_input_requests(turn_id, status)`,
		`CREATE TABLE agent_deliveries (
			id INTEGER PRIMARY KEY,
			destination_session_id TEXT NOT NULL REFERENCES agent_sessions(id),
			delegation_id TEXT NOT NULL REFERENCES agent_delegations(id),
			child_turn_id TEXT NOT NULL UNIQUE REFERENCES agent_turns(id),
			state TEXT NOT NULL CHECK(state IN ('pending', 'attached', 'delivered', 'needs_review')),
			attached_turn_id TEXT REFERENCES agent_turns(id),
			status TEXT NOT NULL,
			summary TEXT NOT NULL,
			failure TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX agent_deliveries_destination ON agent_deliveries(destination_session_id, state, id)`,
		`CREATE INDEX agent_deliveries_attached ON agent_deliveries(attached_turn_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func validateSubagentSchema(ctx context.Context, tx *sql.Tx) error {
	for _, query := range []string{
		`SELECT ` + sessionColumns + ` FROM agent_sessions LIMIT 0`,
		`SELECT ` + eventColumns + ` FROM agent_events LIMIT 0`,
		`SELECT ` + messageColumns + ` FROM agent_messages LIMIT 0`,
		`SELECT client_submission_id FROM agent_sessions INDEXED BY agent_sessions_scheduled_task WHERE scheduled_task_id IS NOT NULL AND archived = 0 LIMIT 0`,
		`SELECT id, trigger, process_generation, status, steered_into, maybe_read FROM agent_turns LIMIT 0`,
		`SELECT child_session_id, request_hash, status FROM agent_delegations LIMIT 0`,
		`SELECT session_id, payload_json, response_json FROM agent_input_requests LIMIT 0`,
		`SELECT destination_session_id, attached_turn_id, state FROM agent_deliveries LIMIT 0`,
	} {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
