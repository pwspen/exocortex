package history

// Friction is the person correcting their agents: a held tool call they
// denied, a work request they dismissed, or a chat closed with commits that
// never landed. Each kind is counted on the UTC day of the correction.

// FrictionDay counts corrections of each kind on one UTC day.
type FrictionDay struct {
	Date      string `json:"date"`
	Denied    int    `json:"denied"`
	Dismissed int    `json:"dismissed"`
	Unmerged  int    `json:"unmerged"`
}

// FrictionEvent is one correction, with the chat it happened in so the person
// can follow the count down to the conversation.
type FrictionEvent struct {
	Kind   string `json:"kind"`
	Time   int64  `json:"time"`
	Chat   string `json:"chat"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// frictionEvents lists every correction for a project as (kind, time, chat,
// chat title, detail). Sync reconciliation requests are the system's own and
// don't count when dismissed.
const frictionEvents = `
SELECT 'denied' AS kind,t.decided AS time,t.chat AS chat,coalesce(json_extract(c.data,'$.title'),'') AS title,t.title AS detail
 FROM tool_calls t JOIN chats c ON c.id=t.chat
 WHERE c.project=?1 AND t.decision='deny' AND t.source='human' AND t.decided>=?2 AND t.decided<?3
UNION ALL
SELECT 'dismissed',json_extract(w.data,'$.updated'),coalesce(w.source_chat,''),
 coalesce(json_extract(c.data,'$.title'),''),json_extract(w.data,'$.title')
 FROM work_items w LEFT JOIN chats c ON c.id=w.source_chat
 WHERE w.project=?1 AND json_extract(w.data,'$.state')='dismissed'
 AND coalesce(json_extract(w.data,'$.origin'),'')<>'sync'
 AND json_extract(w.data,'$.updated')>=?2 AND json_extract(w.data,'$.updated')<?3
UNION ALL
SELECT 'unmerged',c.updated,c.id,coalesce(json_extract(c.data,'$.title'),''),
 CASE json_array_length(c.data,'$.commits')-coalesce(json_extract(c.data,'$.landed'),0)
  WHEN 1 THEN '1 commit not landed'
  ELSE (json_array_length(c.data,'$.commits')-coalesce(json_extract(c.data,'$.landed'),0))||' commits not landed' END
 FROM chats c
 WHERE c.project=?1 AND c.status='closed'
 AND json_array_length(c.data,'$.commits')>coalesce(json_extract(c.data,'$.landed'),0)
 AND c.updated>=?2 AND c.updated<?3`

// ProjectFrictionDays counts corrections per UTC day in [start, end).
func (s *Store) ProjectFrictionDays(project string, start, end int64) ([]FrictionDay, error) {
	rows, err := s.db.Query(`SELECT date(time/1000,'unixepoch'),
 sum(kind='denied'),sum(kind='dismissed'),sum(kind='unmerged')
 FROM (SELECT kind,time FROM (`+frictionEvents+`)) GROUP BY 1 ORDER BY 1`, project, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := []FrictionDay{}
	for rows.Next() {
		var d FrictionDay
		if err := rows.Scan(&d.Date, &d.Denied, &d.Dismissed, &d.Unmerged); err != nil {
			return nil, err
		}
		days = append(days, d)
	}
	return days, rows.Err()
}

// ProjectFrictionEvents lists the newest corrections in [start, end).
func (s *Store) ProjectFrictionEvents(project string, start, end int64, limit int) ([]FrictionEvent, error) {
	rows, err := s.db.Query(`SELECT kind,time,chat,title,detail FROM (`+frictionEvents+`)
 ORDER BY time DESC LIMIT ?4`, project, start, end, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []FrictionEvent{}
	for rows.Next() {
		var e FrictionEvent
		if err := rows.Scan(&e.Kind, &e.Time, &e.Chat, &e.Title, &e.Detail); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
