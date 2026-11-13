package history

import "strings"

type Filter struct {
	Project string `json:"project,omitempty"`
	Status  string `json:"status,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Model   string `json:"model,omitempty"`
	After   int64  `json:"after,omitempty"`
	Before  int64  `json:"before,omitempty"`
}

type Hit struct {
	Chat       []byte
	Time       int64
	Role, Text string
	Score      float64
}

// Search returns the best document per chat. An empty expression browses metadata.
// FTS is maintained transactionally with its authoritative messages.
func (s *Store) Search(expression string, f Filter, limit int) ([]Hit, error) {
	where := []string{"1=1"}
	args := []any{}
	for _, v := range []struct{ column, value string }{{"project", f.Project}, {"status", f.Status}, {"agent", f.Agent}, {"model", f.Model}} {
		if v.value != "" {
			where = append(where, "c."+v.column+"=?")
			args = append(args, v.value)
		}
	}
	if f.Status == "" {
		where = append(where, "c.status IN ('merged','closed','imported')")
	}
	if f.After != 0 {
		where = append(where, "c.updated>=?")
		args = append(args, f.After)
	}
	if f.Before != 0 {
		where = append(where, "c.updated<?")
		args = append(args, f.Before)
	}
	query := "SELECT c.data,0,'',json_extract(c.data,'$.title'),0 FROM chats c WHERE " + strings.Join(where, " AND ") + " ORDER BY c.updated DESC LIMIT ?"
	if expression != "" {
		query = `WITH matches AS MATERIALIZED (
 SELECT c.id,c.data,c.updated,d.time,d.role,d.text,
 -bm25(documents)*(CASE WHEN d.time=0 THEN 2.0 ELSE 1.0 END) AS score
 FROM documents d JOIN chats c ON c.id=d.chat WHERE documents MATCH ? AND ` + strings.Join(where, " AND ") + `
), ranked AS (SELECT *,row_number() OVER(PARTITION BY id ORDER BY score DESC,time) AS n FROM matches)
 SELECT data,time,role,text,score FROM ranked WHERE n=1 ORDER BY score DESC,updated DESC LIMIT ?`
		args = append([]any{expression}, args...)
	}
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hit{}
	for rows.Next() {
		var h Hit
		if err = rows.Scan(&h.Chat, &h.Time, &h.Role, &h.Text, &h.Score); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
