package history

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schemaVersion = 10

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
	if version > schemaVersion {
		return fmt.Errorf("history schema %d is newer than this exo supports", version)
	}
	if version == schemaVersion {
		return nil
	}

	// Older schemas have the same chat and message tables. Supply the missing
	// feature objects in place, keeping all existing history rows.
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Schema 7 kept one review per call. Its reviews were the decision model's.
	var oneReview bool
	if err = tx.QueryRow(`SELECT count(*)=5 FROM pragma_table_info('tool_call_reviews')`).Scan(&oneReview); err != nil {
		return err
	}
	if oneReview {
		if _, err = tx.Exec("ALTER TABLE tool_call_reviews RENAME TO tool_call_reviews_v7"); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS chats (
 id TEXT PRIMARY KEY CHECK(id=json_extract(data,'$.id')),
 data TEXT NOT NULL CHECK(json_valid(data)),
 ref TEXT GENERATED ALWAYS AS (json_extract(data,'$.ref')) STORED UNIQUE,
 project TEXT GENERATED ALWAYS AS (json_extract(data,'$.project')) STORED,
 status TEXT GENERATED ALWAYS AS (json_extract(data,'$.status')) STORED,
 agent TEXT GENERATED ALWAYS AS (json_extract(data,'$.agent')) STORED,
 model TEXT GENERATED ALWAYS AS (json_extract(data,'$.model')) STORED,
 updated INTEGER GENERATED ALWAYS AS (json_extract(data,'$.updated')) STORED
);
CREATE INDEX IF NOT EXISTS chats_project_time ON chats(project,updated);
CREATE INDEX IF NOT EXISTS chats_status_time ON chats(status,updated);
CREATE INDEX IF NOT EXISTS chats_agent_model ON chats(agent,model);
CREATE TABLE IF NOT EXISTS messages (
 chat TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data)),
 role TEXT GENERATED ALWAYS AS (json_extract(data,'$.role')) STORED,
 text TEXT GENERATED ALWAYS AS (json_extract(data,'$.text')) VIRTUAL,
 time INTEGER GENERATED ALWAYS AS (json_extract(data,'$.time')) STORED,
 PRIMARY KEY(chat,position)
);
CREATE TABLE IF NOT EXISTS usage (
 chat TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data)),
 model TEXT GENERATED ALWAYS AS (json_extract(data,'$.model')) STORED,
 agent TEXT GENERATED ALWAYS AS (json_extract(data,'$.agent')) STORED,
 time INTEGER GENERATED ALWAYS AS (json_extract(data,'$.time')) STORED,
 cost REAL GENERATED ALWAYS AS (json_extract(data,'$.cost')) STORED,
 PRIMARY KEY(chat,position)
);
CREATE INDEX IF NOT EXISTS usage_time_model ON usage(time,model);
CREATE VIEW IF NOT EXISTS tools AS SELECT m.chat,m.position AS message,j.key AS position,j.value AS data
 FROM messages m,json_each(m.data,'$.tools') j;
CREATE TABLE IF NOT EXISTS flow_usage (
 position INTEGER PRIMARY KEY,
 flow TEXT NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data))
);
CREATE INDEX IF NOT EXISTS flow_usage_flow ON flow_usage(flow,position);
CREATE VIRTUAL TABLE IF NOT EXISTS documents USING fts5(chat UNINDEXED,time UNINDEXED,role UNINDEXED,text UNINDEXED,terms,tokenize='unicode61');
CREATE INDEX IF NOT EXISTS flow_usage_time ON flow_usage(json_extract(data,'$.time'));
CREATE VIEW IF NOT EXISTS usage_records AS
 SELECT u.chat,c.project,json_extract(c.data,'$.title') AS title,'' AS flow,
 coalesce(u.model,'') AS model,coalesce(nullif(u.agent,''),c.agent,'') AS agent,coalesce(u.time,0) AS time,
 coalesce(json_extract(u.data,'$.billing'),'') AS billing,coalesce(u.cost,0) AS cost,
 coalesce(json_extract(u.data,'$.cost_unknown'),0) AS unknown,
 coalesce(json_extract(u.data,'$.input'),0) AS input,
 coalesce(json_extract(u.data,'$.output'),0) AS output,
 coalesce(json_extract(u.data,'$.cache_read'),0) AS cache_read,
 coalesce(json_extract(u.data,'$.cache_write'),0) AS cache_write
 FROM usage u JOIN chats c ON c.id=u.chat
 UNION ALL
 SELECT '','','',f.flow,coalesce(json_extract(data,'$.model'),''),'',coalesce(json_extract(data,'$.time'),0),
 coalesce(json_extract(data,'$.billing'),''),coalesce(json_extract(data,'$.cost'),0),
 coalesce(json_extract(data,'$.cost_unknown'),0),coalesce(json_extract(data,'$.input'),0),
 coalesce(json_extract(data,'$.output'),0),coalesce(json_extract(data,'$.cache_read'),0),
 coalesce(json_extract(data,'$.cache_write'),0) FROM flow_usage f;
CREATE TABLE IF NOT EXISTS tool_calls (
 id TEXT PRIMARY KEY,
 chat TEXT NOT NULL,
 tool TEXT NOT NULL,
 title TEXT NOT NULL,
 args TEXT NOT NULL,
 kind TEXT NOT NULL,
 server TEXT NOT NULL,
 cwd TEXT NOT NULL,
 boundary TEXT NOT NULL,
 scope TEXT NOT NULL,
 source TEXT NOT NULL,
 held INTEGER NOT NULL,
 decision TEXT NOT NULL DEFAULT '',
 decided INTEGER NOT NULL DEFAULT 0,
 started INTEGER NOT NULL DEFAULT 0,
 finished INTEGER NOT NULL DEFAULT 0,
 result TEXT NOT NULL DEFAULT '',
 error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS tool_calls_chat ON tool_calls(chat,held);
CREATE INDEX IF NOT EXISTS tool_calls_tool ON tool_calls(tool,held);
CREATE TABLE IF NOT EXISTS tool_call_reviews (
 call_id TEXT NOT NULL REFERENCES tool_calls(id) ON DELETE CASCADE,
 stage TEXT NOT NULL,
 position INTEGER NOT NULL,
 safety REAL,
 threshold REAL NOT NULL,
 outcome TEXT NOT NULL,
 reason TEXT NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(call_id,stage)
);
CREATE TABLE IF NOT EXISTS work_items (
 id TEXT PRIMARY KEY CHECK(id=json_extract(data,'$.id')),
 data TEXT NOT NULL CHECK(json_valid(data)),
 project TEXT GENERATED ALWAYS AS (json_extract(data,'$.project')) STORED,
 source_chat TEXT GENERATED ALWAYS AS (json_extract(data,'$.source_chat')) STORED
);
CREATE INDEX IF NOT EXISTS work_source ON work_items(source_chat);
DROP VIEW IF EXISTS approvals;
CREATE VIEW approvals AS SELECT chats.id AS chat,j.key AS position,j.value AS data,0 AS current
 FROM chats,json_each(chats.data,'$.approval_history') j
 UNION ALL SELECT id,-1,json_extract(data,'$.approval'),1 FROM chats
 WHERE json_type(data,'$.approval')='object'
 UNION ALL SELECT source_chat,j.key,j.value,0 FROM work_items,json_each(work_items.data,'$.approval_history') j
 UNION ALL SELECT source_chat,-1,json_extract(data,'$.approval'),1 FROM work_items
 WHERE json_type(data,'$.approval')='object';
DROP TABLE IF EXISTS flow_imports;
DROP TABLE IF EXISTS work_imports;
CREATE TABLE IF NOT EXISTS events (
 id INTEGER PRIMARY KEY,
 time INTEGER NOT NULL,
 project TEXT NOT NULL,
 kind TEXT NOT NULL,
 value REAL NOT NULL DEFAULT 1,
 ref TEXT NOT NULL DEFAULT '',
 chat TEXT NOT NULL DEFAULT '',
 data TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(data))
);
CREATE INDEX IF NOT EXISTS events_project_kind_time ON events(project,kind,time);
CREATE UNIQUE INDEX IF NOT EXISTS events_kind_ref ON events(kind,ref) WHERE ref<>'';
DROP VIEW IF EXISTS friction_events;
CREATE VIEW friction_events AS
 SELECT 'denied' AS kind,t.decided AS time,c.project AS project,t.chat AS chat,t.id AS ref,
  coalesce(json_extract(c.data,'$.title'),'') AS title,t.title AS detail
  FROM tool_calls t JOIN chats c ON c.id=t.chat
  WHERE t.decision='deny' AND t.source='human'
 UNION ALL
 SELECT 'dismissed',json_extract(w.data,'$.updated'),w.project,coalesce(w.source_chat,''),w.id,
  coalesce(json_extract(c.data,'$.title'),''),json_extract(w.data,'$.title')
  FROM work_items w LEFT JOIN chats c ON c.id=w.source_chat
  WHERE json_extract(w.data,'$.state')='dismissed' AND coalesce(json_extract(w.data,'$.origin'),'')<>'sync'
 UNION ALL
 SELECT 'unmerged',c.updated,c.project,c.id,c.id,coalesce(json_extract(c.data,'$.title'),''),
  CASE json_array_length(c.data,'$.commits')-coalesce(json_extract(c.data,'$.landed'),0)
   WHEN 1 THEN '1 commit not landed'
   ELSE (json_array_length(c.data,'$.commits')-coalesce(json_extract(c.data,'$.landed'),0))||' commits not landed' END
  FROM chats c WHERE c.status='closed'
  AND json_array_length(c.data,'$.commits')>coalesce(json_extract(c.data,'$.landed'),0);
DROP VIEW IF EXISTS metrics;
CREATE VIEW metrics AS
 SELECT time,project,kind,value,ref,chat FROM events
 UNION ALL
 SELECT time,project,'tokens',input+output+cache_write,'',chat FROM usage_records WHERE flow='' AND project<>''
 UNION ALL
 SELECT time,project,'friction.'||kind,1,ref,chat FROM friction_events;
` + fmt.Sprintf("PRAGMA user_version=%d;", schemaVersion))
	if err != nil {
		return err
	}
	// Schema 10 added the reviewer's summary of the request.
	var summary bool
	if err = tx.QueryRow(`SELECT count(*)>0 FROM pragma_table_info('tool_call_reviews') WHERE name='summary'`).Scan(&summary); err != nil {
		return err
	}
	if !summary {
		if _, err = tx.Exec(`ALTER TABLE tool_call_reviews ADD COLUMN summary TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if oneReview {
		if _, err = tx.Exec(`INSERT INTO tool_call_reviews(call_id,stage,position,safety,threshold,outcome,reason)
 SELECT call_id,'decision',0,safety,threshold,outcome,reason FROM tool_call_reviews_v7;
DROP TABLE tool_call_reviews_v7;`); err != nil {
			return err
		}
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

func (s *Store) MessageCount(id string) (int, error) {
	var n int
	err := s.db.QueryRow("SELECT count(*) FROM messages WHERE chat=?", id).Scan(&n)
	return n, err
}
