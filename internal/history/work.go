package history

import "encoding/json"

func (s *Store) upgradeWork() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE work_items (
 id TEXT PRIMARY KEY CHECK(id=json_extract(data,'$.id')),
 data TEXT NOT NULL CHECK(json_valid(data)),
 project TEXT GENERATED ALWAYS AS (json_extract(data,'$.project')) STORED,
 source_chat TEXT GENERATED ALWAYS AS (json_extract(data,'$.source_chat')) STORED
);
CREATE INDEX work_source ON work_items(source_chat);
DROP VIEW approvals;
CREATE VIEW approvals AS SELECT chats.id AS chat,j.key AS position,j.value AS data,0 AS current
 FROM chats,json_each(chats.data,'$.approval_history') j
 UNION ALL SELECT id,-1,json_extract(data,'$.approval'),1 FROM chats
 WHERE json_type(data,'$.approval')='object'
 UNION ALL SELECT source_chat,j.key,j.value,0 FROM work_items,json_each(work_items.data,'$.approval_history') j
 UNION ALL SELECT source_chat,-1,json_extract(data,'$.approval'),1 FROM work_items
 WHERE json_type(data,'$.approval')='object';
CREATE TABLE work_imports (name TEXT PRIMARY KEY);
PRAGMA user_version=4;
`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) WorkItems() ([]json.RawMessage, error) {
	rows, err := s.db.Query("SELECT data FROM work_items ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		items = append(items, json.RawMessage(data))
	}
	return items, rows.Err()
}

func (s *Store) SaveWork(id string, data json.RawMessage) error {
	_, err := s.db.Exec("INSERT INTO work_items(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", id, string(data))
	return err
}

func (s *Store) WorkImported() (bool, error) {
	var exists bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM work_imports WHERE name='legacy')").Scan(&exists)
	return exists, err
}

// ImportWork retains existing rows on retry and marks the entire import atomically.
func (s *Store) ImportWork(items []json.RawMessage) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, data := range items {
		if _, err := tx.Exec("INSERT INTO work_items(id,data) VALUES(json_extract(?,'$.id'),?) ON CONFLICT(id) DO NOTHING", string(data), string(data)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO work_imports(name) VALUES('legacy')"); err != nil {
		return err
	}
	return tx.Commit()
}
