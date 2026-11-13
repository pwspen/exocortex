package app

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestApprovalSurvivesCompletionAndJSON(t *testing.T) {
	c := Chat{Mode: ModeImplement, Approval: approval("proposal", "existing authorized work")}
	first := *c.Approval
	c.recordApproval(approval("proposal", "chosen plan and user note"))
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var restored Chat
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if !restored.approved() || restored.Approval.Scope != "chosen plan and user note" || !reflect.DeepEqual(restored.ApprovalHistory[0], first) {
		t.Fatalf("approval lost: %+v", restored)
	}
	completed := *restored.Approval
	completed.Completed = nowMs()
	restored.Approval = &completed
	if restored.approved() || restored.Approval.Scope == "" {
		t.Fatal("completion must retain scope without authorizing another task")
	}
}
