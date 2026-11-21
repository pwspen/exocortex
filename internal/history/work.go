package history

import "encoding/json"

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
