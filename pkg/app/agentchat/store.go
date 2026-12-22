package agentchat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
)

type Store struct {
	db        *sql.DB
	reader    *sql.DB
	writeMu   *chatWriteLock
	dbPath    string
	vaultPath string
	closeOnce sync.Once
	closeErr  error
}

// OpenStore opens the per-vault agent chat database.
//
// The database lives under .rhizome/agent rather than the shared intel store so
// chat transcripts and streamed UI events can be pruned/backed up independently
// from rebuildable retrieval indexes.
func OpenStore(ctx context.Context, vaultPath string) (*Store, error) {
	if strings.TrimSpace(vaultPath) == "" {
		return nil, fmt.Errorf("vault path is required")
	}
	dir := filepath.Join(vaultPath, ".rhizome", "agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dbPath := paths.ResolveSymlinks(filepath.Join(dir, "sessions.sqlite")).String()
	release, err := sqliteutil.LockSchemaInit(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer release()
	db, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{TxLockMode: sqliteutil.TxLockImmediate}), sqliteutil.Options{})
	if err != nil {
		return nil, err
	}
	store := &Store{db: db, writeMu: retainChatWriter(dbPath), dbPath: dbPath, vaultPath: vaultPath}
	store.writeMu.Lock()
	err = migration.EnsureDomain(ctx, db, chatMigrationPlan(), migration.EnsureOptions{})
	store.writeMu.Unlock()
	if err != nil {
		releaseChatWriter(dbPath, store.writeMu)
		_ = db.Close()
		return nil, err
	}
	reader, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ReadOnly: true}), sqliteutil.Options{})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	store.reader = reader
	return store, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.closeErr = s.db.Close()
		if s.reader != nil {
			s.closeErr = errors.Join(s.closeErr, s.reader.Close())
		}
		releaseChatWriter(s.dbPath, s.writeMu)
	})
	return s.closeErr
}

const sessionColumns = `id, title, harness, harness_session_id, last_turn_id, model, created_at, updated_at, archived,
	COALESCE(parent_session_id, ''), COALESCE(root_session_id, id), role, depth, permission_mode, permission_ceiling, task, effort, COALESCE(scheduled_task_id, '')`

const activeTaskSession = `SELECT ` + sessionColumns + ` FROM agent_sessions
 WHERE scheduled_task_id = ? AND archived = 0 AND role = 'root'`

func (s *Store) TaskSession(ctx context.Context, taskID string) (Session, error) {
	return scanSession(s.db.QueryRowContext(ctx, activeTaskSession, taskID))
}

func (s *Store) EnsureTaskSession(ctx context.Context, taskID, title string, kind harness.Kind, model string, mode harness.PermissionMode) (Session, error) {
	if strings.TrimSpace(taskID) == "" {
		return Session{}, errors.New("task id is required")
	}
	session := newRootSession(title, kind, model, mode)
	session.ScheduledTaskID = taskID
	var active Session
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := insertSession(ctx, tx, session); err != nil {
			return err
		}
		var err error
		active, err = scanSession(tx.QueryRowContext(ctx, activeTaskSession, taskID))
		return err
	})
	return active, err
}

func newRootSession(title string, kind harness.Kind, model string, mode harness.PermissionMode) Session {
	now := time.Now().UTC()
	session := Session{
		ID: newID("agt"), Title: strings.TrimSpace(title), Harness: kind, Model: strings.TrimSpace(model),
		CreatedAt: now, UpdatedAt: now, Role: rootRole, Subagents: &SubagentCounts{},
		PermissionMode: mode, permissionCeiling: harness.PermissionFullAccess,
	}
	if session.PermissionMode == "" {
		session.PermissionMode = harness.PermissionAuto
	}
	if session.Title == "" {
		session.Title = "New chat"
	}
	session.RootSessionID = session.ID
	session.ReadOnly = kind == ""
	return session
}

// CreateSession creates a root chat. A non-empty submission returns the chat
// an earlier request with that submission created on the same agent.
func (s *Store) CreateSession(ctx context.Context, title string, kind harness.Kind, model string, mode harness.PermissionMode, submission string) (Session, error) {
	session := newRootSession(title, kind, model, mode)
	session.submission = submission
	var created Session
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		created = session
		if submission != "" {
			existing, err := scanSession(tx.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM agent_sessions
				WHERE client_submission_id = ? AND harness = ? AND role = 'root'`, submission, kind))
			if err == nil {
				created = existing
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		return insertSession(ctx, tx, session)
	})
	return created, err
}

func insertSession(ctx context.Context, tx *sql.Tx, session Session) error {
	origin := ""
	if session.Role == subagentRole {
		origin = delegatedOrigin
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_sessions
		(id, title, harness, model, created_at, updated_at, parent_session_id, root_session_id, role, depth, permission_mode, permission_ceiling, task, origin, effort, client_submission_id, scheduled_task_id)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''))
		ON CONFLICT(scheduled_task_id) WHERE scheduled_task_id IS NOT NULL AND archived = 0 DO NOTHING`,
		session.ID, session.Title, session.Harness, session.Model, formatTime(session.CreatedAt), formatTime(session.UpdatedAt),
		session.ParentSessionID, session.RootSessionID, session.Role, session.Depth, session.PermissionMode, session.permissionCeiling, session.Task, origin, session.effort,
		session.submission, session.ScheduledTaskID)
	return err
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	return readSession(ctx, s.db, id)
}

type chatReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readSession(ctx context.Context, q chatReader, id string) (Session, error) {
	return scanSession(q.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM agent_sessions WHERE id = ?`, id))
}

func (s *Store) UpdateSessionHarness(ctx context.Context, id string, kind harness.Kind, harnessSessionID, turnID string) error {
	_, err := s.execWrite(ctx, `UPDATE agent_sessions SET harness = ?, harness_session_id = CASE WHEN ? = '' THEN harness_session_id ELSE ? END, last_turn_id = CASE WHEN ? = '' THEN last_turn_id ELSE ? END, updated_at = ? WHERE id = ?`,
		kind, harnessSessionID, harnessSessionID, turnID, turnID, formatTime(time.Now().UTC()), id)
	return err
}

func (s *Store) ListSessions(ctx context.Context, limit int) ([]Session, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM agent_sessions WHERE role = 'root' AND archived = 0 AND scheduled_task_id IS NULL ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []Session
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

func (s *Store) AddMessage(ctx context.Context, sessionID, role, content string, view ...*ViewContext) (Message, error) {
	msg := Message{SessionID: sessionID, Role: role, Content: content, CreatedAt: time.Now().UTC()}
	if len(view) > 0 {
		msg.Context = view[0]
	}
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return insertMessage(ctx, tx, &msg)
	})
	return msg, err
}

func insertMessage(ctx context.Context, tx *sql.Tx, msg *Message) error {
	var encoded any
	if msg.Context != nil {
		data, err := json.Marshal(msg.Context)
		if err != nil {
			return err
		}
		encoded = string(data)
	}
	citations, err := encodeCitations(msg.Citations)
	if err != nil {
		return err
	}
	var refJSON any
	if msg.TaskRunRef != nil {
		data, err := json.Marshal(msg.TaskRunRef)
		if err != nil {
			return err
		}
		refJSON = string(data)
	}
	now := formatTime(msg.CreatedAt)
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_messages (session_id, role, content, created_at, context_json, citations_json, client_submission_id, task_run_ref_json)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)`,
		msg.SessionID, msg.Role, msg.Content, now, encoded, citations, msg.ClientSubmissionID, refJSON)
	if err != nil {
		return err
	}
	msg.ID, err = res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE agent_sessions SET updated_at = ? WHERE id = ?`, now, msg.SessionID)
	return err
}

// encodeCitations stores no citations as NULL, as rows written before
// citations existed have.
func encodeCitations(citations []Citation) (sql.NullString, error) {
	if len(citations) == 0 {
		return sql.NullString{}, nil
	}
	data, err := json.Marshal(citations)
	return sql.NullString{String: string(data), Valid: true}, err
}

// Citation reads a citation sent in one of the chat's own messages; the
// latest wins if a client reused its id.
func (s *Store) Citation(ctx context.Context, sessionID, id string) (Citation, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT c.value FROM agent_messages m, json_each(m.citations_json) c
		WHERE m.session_id = ? AND m.role = 'user' AND m.citations_json IS NOT NULL AND json_extract(c.value, '$.id') = ?
		ORDER BY m.id DESC LIMIT 1`, sessionID, id).Scan(&raw)
	if err != nil {
		return Citation{}, err
	}
	var citation Citation
	if err := json.Unmarshal([]byte(raw), &citation); err != nil {
		return Citation{}, err
	}
	return citation, nil
}

const messageColumns = `id, session_id, role, content, created_at, context_json, citations_json, COALESCE(client_submission_id, ''), task_run_ref_json,
	EXISTS(SELECT 1 FROM agent_turns t WHERE t.session_id = agent_messages.session_id AND t.message_id = agent_messages.id AND t.status = 'waiting' AND t.steered_into IS NULL)`

func (s *Store) Messages(ctx context.Context, sessionID string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageColumns+` FROM agent_messages WHERE session_id = ? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var messages []Message
	for rows.Next() {
		msg, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, msg)
	}
	return messages, rows.Err()
}

const eventColumns = `id, session_id, type, role, content, tool_name, result_json, error, created_at, subagent_json, request_json, message_json`

func (s *Store) AddEvent(ctx context.Context, event Event) (Event, error) {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return insertEvent(ctx, tx, &event)
	})
	return event, err
}

func insertEvent(ctx context.Context, tx *sql.Tx, event *Event) error {
	event.CreatedAt = time.Now().UTC()
	resultJSON, err := marshalNullable(event.Result)
	if err != nil {
		return err
	}
	subagentJSON, err := marshalNullable(event.Subagent)
	if err != nil {
		return err
	}
	requestJSON, err := marshalNullable(event.Request)
	if err != nil {
		return err
	}
	messageJSON, err := marshalNullable(event.Message)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_events
		(session_id, type, role, content, tool_name, result_json, error, created_at, subagent_json, request_json, message_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, event.SessionID, event.Type, event.Role, event.Content, event.ToolName,
		resultJSON, event.Error, formatTime(event.CreatedAt), subagentJSON, requestJSON, messageJSON)
	if err != nil {
		return err
	}
	event.ID, err = res.LastInsertId()
	return err
}

func marshalNullable[T any](value *T) (string, error) {
	if value == nil {
		return "", nil
	}
	data, err := json.Marshal(value)
	return string(data), err
}

func (s *Store) EventsAfter(ctx context.Context, sessionID string, afterID int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM agent_events WHERE session_id = ? AND id > ? ORDER BY id`, sessionID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanSession(row scanner) (Session, error) {
	var s Session
	var created, updated string
	var archived int
	if err := row.Scan(&s.ID, &s.Title, &s.Harness, &s.HarnessSessionID, &s.LastTurnID, &s.Model, &created, &updated, &archived, &s.ParentSessionID, &s.RootSessionID, &s.Role, &s.Depth,
		&s.PermissionMode, &s.permissionCeiling, &s.Task, &s.effort, &s.ScheduledTaskID); err != nil {
		return Session{}, err
	}
	s.CreatedAt = parseTime(created)
	s.UpdatedAt = parseTime(updated)
	s.Archived = archived != 0
	s.ReadOnly = s.Harness == ""
	return s, nil
}

func scanMessage(row scanner) (Message, error) {
	var msg Message
	var contextJSON, citationsJSON, refJSON sql.NullString
	var created string
	if err := row.Scan(&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &created, &contextJSON, &citationsJSON, &msg.ClientSubmissionID, &refJSON, &msg.Queued); err != nil {
		return Message{}, err
	}
	if refJSON.Valid {
		if err := json.Unmarshal([]byte(refJSON.String), &msg.TaskRunRef); err != nil {
			return Message{}, err
		}
	}
	if contextJSON.Valid {
		if err := json.Unmarshal([]byte(contextJSON.String), &msg.Context); err != nil {
			return Message{}, err
		}
	}
	if citationsJSON.Valid {
		if err := json.Unmarshal([]byte(citationsJSON.String), &msg.Citations); err != nil {
			return Message{}, err
		}
	}
	msg.CreatedAt = parseTime(created)
	return msg, nil
}

func scanEvent(row scanner) (Event, error) {
	var event Event
	var resultJSON, created, subagentJSON, requestJSON, messageJSON string
	if err := row.Scan(&event.ID, &event.SessionID, &event.Type, &event.Role, &event.Content, &event.ToolName, &resultJSON, &event.Error,
		&created, &subagentJSON, &requestJSON, &messageJSON); err != nil {
		return Event{}, err
	}
	for _, field := range []struct {
		raw  string
		dest any
	}{
		{resultJSON, &event.Result}, {subagentJSON, &event.Subagent}, {requestJSON, &event.Request}, {messageJSON, &event.Message},
	} {
		if field.raw != "" {
			if err := json.Unmarshal([]byte(field.raw), field.dest); err != nil {
				return Event{}, err
			}
		}
	}
	event.CreatedAt = parseTime(created)
	return event, nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(raw string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, raw)
	return t
}
