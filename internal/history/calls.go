package history

// Call is one tool call held for the person to approve: what the agent asked
// for, what the person decided and how it ran. Times are Unix milliseconds,
// zero until they happen. Rows outlive their chat so the log stays complete,
// and plain columns keep it readable in any viewer.
type Call struct {
	ID, Chat, Tool, Title, Args string
	Held, Decided, Finished     int64
	Decision, Result, Error     string
}

func (s *Store) upgradeCalls() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE held_calls (
 id TEXT PRIMARY KEY,
 chat TEXT NOT NULL,
 tool TEXT NOT NULL,
 title TEXT NOT NULL,
 args TEXT NOT NULL,
 held INTEGER NOT NULL,
 decision TEXT NOT NULL DEFAULT '',
 decided INTEGER NOT NULL DEFAULT 0,
 finished INTEGER NOT NULL DEFAULT 0,
 result TEXT NOT NULL DEFAULT '',
 error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX held_calls_chat ON held_calls(chat,held);
CREATE INDEX held_calls_tool ON held_calls(tool,held);
PRAGMA user_version=3;
`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// HoldCall records a call as the agent makes it.
func (s *Store) HoldCall(c Call) error {
	_, err := s.db.Exec("INSERT INTO held_calls(id,chat,tool,title,args,held) VALUES(?,?,?,?,?,?)",
		c.ID, c.Chat, c.Tool, c.Title, c.Args, c.Held)
	return err
}

// DecideCall records the person's decision on a call.
func (s *Store) DecideCall(id, decision string, at int64) error {
	_, err := s.db.Exec("UPDATE held_calls SET decision=?,decided=? WHERE id=?", decision, at, id)
	return err
}

// FinishCall records how an approved call ran.
func (s *Store) FinishCall(id string, at int64, result, failure string) error {
	_, err := s.db.Exec("UPDATE held_calls SET finished=?,result=?,error=? WHERE id=?", at, result, failure, id)
	return err
}

// LoadCall reads one call back, or sql.ErrNoRows.
func (s *Store) LoadCall(id string) (Call, error) {
	var c Call
	err := s.db.QueryRow("SELECT id,chat,tool,title,args,held,decision,decided,finished,result,error FROM held_calls WHERE id=?", id).
		Scan(&c.ID, &c.Chat, &c.Tool, &c.Title, &c.Args, &c.Held, &c.Decision, &c.Decided, &c.Finished, &c.Result, &c.Error)
	return c, err
}
