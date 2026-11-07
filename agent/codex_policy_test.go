package agent

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type codexBuffer struct{ bytes.Buffer }

func (*codexBuffer) Close() error { return nil }
func TestCodexNativeApprovals(t *testing.T) {
	h := &fakeHost{}
	cx := &Codex{host: h}
	buf := &codexBuffer{}
	p := &codexProc{owner: cx, id: "chat", chat: Chat{ID: "chat"}, stdin: buf, pending: map[string]codexApproval{}, approved: map[string]bool{}}
	cx.procs = map[string]*codexProc{"chat": p}
	for _, method := range []string{"item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval"} {
		p.request(codexRPC{ID: json.RawMessage(`"approval"`), Method: method, Params: json.RawMessage(`{"permissions":{"network":{"enabled":true}}}`)}, "curl example.test", "network")
		if len(p.pending) != 1 {
			t.Fatal("not queued")
		}
		if err := cx.Answer(Chat{ID: "chat"}, `"approval"`, Answer{Decision: "deny"}); err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if json.Unmarshal(buf.Bytes(), &response) != nil {
			t.Fatal(buf.String())
		}
		buf.Reset()
	}
	p.chat.Ideating = true
	p.request(codexRPC{ID: json.RawMessage(`1`), Method: "item/commandExecution/requestApproval"}, "write", "escalate")
	if len(p.pending) != 0 || !strings.Contains(buf.String(), "decline") {
		t.Fatal("ideating escalated")
	}
}

func TestCodexApprovalIDsCannotCrossRestarts(t *testing.T) {
	h := &fakeHost{}
	cx := &Codex{host: h}
	p := &codexProc{owner: cx, id: "chat", approvalPrefix: "new-process", stdin: &codexBuffer{}, pending: map[string]codexApproval{}, approved: map[string]bool{}}
	cx.procs = map[string]*codexProc{"chat": p}
	p.request(codexRPC{ID: json.RawMessage(`0`), Method: "item/commandExecution/requestApproval"}, "write", "approval")
	if err := cx.Answer(Chat{ID: "chat"}, "old-process:0", Answer{Decision: "allow"}); err == nil {
		t.Fatal("old process approval accepted")
	}
	if err := cx.Answer(Chat{ID: "chat"}, "new-process:0", Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
}
