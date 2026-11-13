package history

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

// Record is one authoritative chat snapshot, its ordered messages and usage.
// Fields needed by queries are generated from JSON, never maintained separately.
type Record struct {
	Chat        json.RawMessage
	Messages    []json.RawMessage
	Usage       []json.RawMessage
	AppendUsage []json.RawMessage
	Documents   []Document
}

type Document struct {
	Time              int64
	Role, Text, Terms string
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	if err = s.init(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) init() error {
	for _, q := range []string{"PRAGMA busy_timeout=10000", "PRAGMA foreign_keys=ON", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL"} {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 4 {
		return fmt.Errorf("history schema %d is newer than this exo supports", version)
	}
	if version == 0 {
		if err := s.create(); err != nil {
			return err
		}
	}
	if version < 2 {
		if err := s.upgradeUsage(); err != nil {
			return err
		}
	}
	if version < 3 {
		if err := s.upgradeCalls(); err != nil {
			return err
		}
	}
	if version < 4 {
		return s.upgradeWork()
	}
	return nil
}

func (s *Store) create() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE chats (
 id TEXT PRIMARY KEY CHECK(id=json_extract(data,'$.id')),
 data TEXT NOT NULL CHECK(json_valid(data)),
 ref TEXT GENERATED ALWAYS AS (json_extract(data,'$.ref')) STORED UNIQUE,
 project TEXT GENERATED ALWAYS AS (json_extract(data,'$.project')) STORED,
 status TEXT GENERATED ALWAYS AS (json_extract(data,'$.status')) STORED,
 agent TEXT GENERATED ALWAYS AS (json_extract(data,'$.agent')) STORED,
 model TEXT GENERATED ALWAYS AS (json_extract(data,'$.model')) STORED,
 updated INTEGER GENERATED ALWAYS AS (json_extract(data,'$.updated')) STORED
);
CREATE INDEX chats_project_time ON chats(project,updated);
CREATE INDEX chats_status_time ON chats(status,updated);
CREATE INDEX chats_agent_model ON chats(agent,model);
CREATE TABLE messages (
 chat TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data)),
 role TEXT GENERATED ALWAYS AS (json_extract(data,'$.role')) STORED,
 text TEXT GENERATED ALWAYS AS (json_extract(data,'$.text')) VIRTUAL,
 time INTEGER GENERATED ALWAYS AS (json_extract(data,'$.time')) STORED,
 PRIMARY KEY(chat,position)
);
CREATE TABLE usage (
 chat TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data)),
 model TEXT GENERATED ALWAYS AS (json_extract(data,'$.model')) STORED,
 agent TEXT GENERATED ALWAYS AS (json_extract(data,'$.agent')) STORED,
 time INTEGER GENERATED ALWAYS AS (json_extract(data,'$.time')) STORED,
 cost REAL GENERATED ALWAYS AS (json_extract(data,'$.cost')) STORED,
 PRIMARY KEY(chat,position)
);
CREATE INDEX usage_time_model ON usage(time,model);
CREATE VIEW tools AS SELECT m.chat,m.position AS message,j.key AS position,j.value AS data
 FROM messages m,json_each(m.data,'$.tools') j;
CREATE VIEW approvals AS SELECT chats.id AS chat,j.key AS position,j.value AS data,0 AS current
 FROM chats,json_each(chats.data,'$.approval_history') j
 UNION ALL SELECT id,-1,json_extract(data,'$.approval'),1 FROM chats
 WHERE json_type(data,'$.approval')='object';
CREATE TABLE flow_usage (
 position INTEGER PRIMARY KEY,
 flow TEXT NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data))
);
CREATE INDEX flow_usage_flow ON flow_usage(flow,position);
CREATE TABLE flow_imports (flow TEXT PRIMARY KEY);
CREATE VIRTUAL TABLE documents USING fts5(chat UNINDEXED,time UNINDEXED,role UNINDEXED,text UNINDEXED,terms,tokenize='unicode61');
PRAGMA user_version=1;
`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Save updates a snapshot atomically. Nil message/usage slices preserve stored
// rows; nonnil slices replace them. Metadata-only saves refresh title documents
// while preserving the body index. AppendUsage joins the same transaction.
func (s *Store) Save(id string, r Record) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO chats(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", id, string(r.Chat)); err != nil {
		return err
	}
	for _, table := range []string{"messages", "usage", "documents"} {
		if (table == "usage" && r.Usage == nil) || (table == "messages" && r.Messages == nil) {
			continue
		}
		query := "DELETE FROM " + table + " WHERE chat=?"
		if table == "documents" && r.Messages == nil {
			query += " AND role=''"
		}
		if _, err = tx.Exec(query, id); err != nil {
			return err
		}
	}
	for table, records := range map[string][]json.RawMessage{"messages": r.Messages, "usage": r.Usage} {
		stmt, e := tx.Prepare("INSERT INTO " + table + "(chat,position,data) VALUES(?,?,?)")
		if e != nil {
			return e
		}
		for i, data := range records {
			if _, e = stmt.Exec(id, i, string(data)); e != nil {
				stmt.Close()
				return e
			}
		}
		if e = stmt.Close(); e != nil {
			return e
		}
	}
	if err = appendUsage(tx, id, r.AppendUsage); err != nil {
		return err
	}
	for _, d := range r.Documents {
		if _, err = tx.Exec("INSERT INTO documents(chat,time,role,text,terms) VALUES(?,?,?,?,?)", id, d.Time, d.Role, d.Text, d.Terms); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Chats() ([]json.RawMessage, error) {
	rows, err := s.db.Query("SELECT data FROM chats ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(b))
	}
	return out, rows.Err()
}

// Resolve accepts an internal ID or an opaque public reference. Neither grants authorization.
func (s *Store) Resolve(ref string) (json.RawMessage, error) {
	var b []byte
	err := s.db.QueryRow("SELECT data FROM chats WHERE id=? OR ref=?", ref, ref).Scan(&b)
	return b, err
}

func (s *Store) Records(id, table string, offset, limit int) ([]json.RawMessage, error) {
	if table != "messages" && table != "usage" {
		return nil, fmt.Errorf("invalid record table")
	}
	rows, err := s.db.Query("SELECT data FROM "+table+" WHERE chat=? ORDER BY position LIMIT ? OFFSET ?", id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(b))
	}
	return out, rows.Err()
}

func (s *Store) AppendFlow(flow string, data json.RawMessage) error {
	_, err := s.db.Exec("INSERT INTO flow_usage(flow,data) VALUES(?,?)", flow, string(data))
	return err
}

// ImportFlow imports legacy records once, atomically with its migration marker.
func (s *Store) ImportFlow(flow string, records []json.RawMessage) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec("INSERT INTO flow_imports(flow) VALUES(?) ON CONFLICT DO NOTHING", flow)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	for _, data := range records {
		if _, err = tx.Exec("INSERT INTO flow_usage(flow,data) VALUES(?,?)", flow, string(data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) FlowImported(flow string) (bool, error) {
	var imported bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM flow_imports WHERE flow=?)", flow).Scan(&imported)
	return imported, err
}

func (s *Store) MessageCount(id string) (int, error) {
	var n int
	err := s.db.QueryRow("SELECT count(*) FROM messages WHERE chat=?", id).Scan(&n)
	return n, err
}
