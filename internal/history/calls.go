package history

import "errors"

// Call records a tool request, its authorization and its execution. These rows
// are independent of transcript snapshots and outlive the chat.
type Call struct {
	ID, Chat, Tool, Title, Args                string
	Kind, Server, Cwd, Boundary, Scope, Source string
	Held, Decided, Started, Finished           int64
	Decision, Result, Error                    string
	Reviews                                    []Review
}

// Review is one stage's assessment of a call, kept apart from its
// authorization. Position orders the stages a call went through.
type Review struct {
	Stage           string
	Position        int
	Safety          *float64
	Threshold       float64
	Outcome, Reason string
	// Summary is the reviewer's sentence on what the request does and risks.
	Summary string
}

func (s *Store) RecordCall(c Call) error {
	_, err := s.db.Exec(`INSERT INTO tool_calls(id,chat,tool,title,args,kind,server,cwd,boundary,scope,source,held)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET title=excluded.title,args=excluded.args,kind=excluded.kind,
 server=excluded.server,cwd=excluded.cwd,boundary=excluded.boundary,scope=excluded.scope,
 source=excluded.source WHERE excluded.source IN ('review','policy') AND tool_calls.source='native'`,
		c.ID, c.Chat, c.Tool, c.Title, c.Args, c.Kind, c.Server, c.Cwd, c.Boundary, c.Scope, c.Source, c.Held)
	return err
}

// RecordCallReview saves one stage's assessment independently of authorization.
func (s *Store) RecordCallReview(id string, r Review) error {
	_, err := s.db.Exec(`INSERT INTO tool_call_reviews(call_id,stage,position,safety,threshold,outcome,reason,summary)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(call_id,stage) DO NOTHING`, id, r.Stage, r.Position, r.Safety, r.Threshold, r.Outcome, r.Reason, r.Summary)
	return err
}

func (s *Store) DecideCall(id, decision, source string, at int64) error {
	_, err := s.db.Exec(`UPDATE tool_calls SET decision=?,source=?,decided=?,
 finished=CASE WHEN ?='allow' THEN finished ELSE ? END WHERE id=? AND finished=0`,
		decision, source, at, decision, at, id)
	return err
}

// StartCall records the execution boundary before a held call can have effects.
func (s *Store) StartCall(id string, at int64) error {
	result, err := s.db.Exec("UPDATE tool_calls SET started=? WHERE id=? AND decision='allow' AND started=0 AND finished=0", at, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("tool call is no longer approved to start")
	}
	return err
}

func (s *Store) FinishCall(id string, at int64, result, failure string) error {
	_, err := s.db.Exec("UPDATE tool_calls SET finished=?,result=?,error=? WHERE id=? AND finished=0", at, result, failure, id)
	return err
}

func (s *Store) LoadCall(id string) (Call, error) {
	var c Call
	err := s.db.QueryRow(`SELECT id,chat,tool,title,args,kind,server,cwd,boundary,scope,source,
 held,decision,decided,started,finished,result,error FROM tool_calls WHERE id=?`, id).
		Scan(&c.ID, &c.Chat, &c.Tool, &c.Title, &c.Args, &c.Kind, &c.Server, &c.Cwd, &c.Boundary, &c.Scope, &c.Source,
			&c.Held, &c.Decision, &c.Decided, &c.Started, &c.Finished, &c.Result, &c.Error)
	if err != nil {
		return c, err
	}
	rows, err := s.db.Query(`SELECT stage,position,safety,threshold,outcome,reason,summary FROM tool_call_reviews
 WHERE call_id=? ORDER BY position`, id)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Review
		if err = rows.Scan(&r.Stage, &r.Position, &r.Safety, &r.Threshold, &r.Outcome, &r.Reason, &r.Summary); err != nil {
			return c, err
		}
		c.Reviews = append(c.Reviews, r)
	}
	return c, rows.Err()
}

// ExpireCalls closes requests whose runtime ended when exo stopped. Waiting
// gateway reviews saved with an open chat remain actionable after a restart.
func (s *Store) ExpireCalls(at int64) error {
	_, err := s.db.Exec(`UPDATE tool_calls
 SET decision=CASE WHEN source='review' AND decision='' THEN 'expired' ELSE decision END,
 source=CASE WHEN source='review' AND decision='' THEN 'lifecycle' ELSE source END,
 decided=CASE WHEN source='review' AND decision='' THEN ? ELSE decided END,
 error=CASE WHEN source='review' AND decision='' THEN error ELSE 'execution interrupted' END,
 finished=?
 WHERE finished=0 AND NOT (
  started=0 AND kind IN ('gateway','host_command') AND EXISTS (
   SELECT 1 FROM chats c,json_each(c.data,'$.calls') x
   WHERE c.id=tool_calls.chat AND c.status NOT IN ('closed','merged','imported')
    AND json_extract(x.value,'$.id')=tool_calls.id
  )
 )`, at, at)
	return err
}
