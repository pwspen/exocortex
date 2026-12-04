package history

// Friction is the person correcting their agents: a held tool call they
// denied, a work request they dismissed, or a chat closed with commits that
// never landed. The friction_events view in store.go derives each from the
// table that records it, dated by the correction, and the metrics view counts
// them as "friction.<kind>" beside the ledger's own events.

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

// ProjectFrictionDays counts corrections per UTC day in [start, end).
func (s *Store) ProjectFrictionDays(project string, start, end int64) ([]FrictionDay, error) {
	rows, err := s.db.Query(`SELECT date(time/1000,'unixepoch'),
 sum(kind='denied'),sum(kind='dismissed'),sum(kind='unmerged')
 FROM friction_events WHERE project=? AND time>=? AND time<? GROUP BY 1 ORDER BY 1`, project, start, end)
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
	rows, err := s.db.Query(`SELECT kind,time,chat,title,detail FROM friction_events
 WHERE project=? AND time>=? AND time<? ORDER BY time DESC LIMIT ?`, project, start, end, limit)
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
