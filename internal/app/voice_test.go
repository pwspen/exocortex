package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"exocortex/agent"
)

func TestVoiceTokenOpensOnlyVoiceRoutes(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{}
	tok := a.voiceToken()
	if !strings.HasPrefix(tok, "voice.") || len(tok) < 40 {
		t.Fatalf("voice token %q", tok)
	}
	serve := func(path, bearer string) int {
		r := httptest.NewRequest("GET", "http://127.0.0.1:7777"+path, nil)
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		a.guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, r)
		return w.Code
	}
	if code := serve("/api/voice/brief", tok); code != http.StatusOK {
		t.Fatalf("the voice token opens voice routes, got %d", code)
	}
	if code := serve("/api/state", tok); code != http.StatusUnauthorized {
		t.Fatalf("the voice token opens nothing else, got %d", code)
	}
	if code := serve("/api/voice/brief", "voice.0000"); code != http.StatusUnauthorized {
		t.Fatalf("a wrong voice token is refused, got %d", code)
	}
	a.ResetVoiceToken()
	if code := serve("/api/voice/brief", tok); code != http.StatusUnauthorized {
		t.Fatalf("a reset token is refused, got %d", code)
	}
	if next := a.voiceToken(); next == tok || serve("/api/voice/brief", next) != http.StatusOK {
		t.Fatal("the new token works")
	}
}

func TestParseIntent(t *testing.T) {
	cases := []struct {
		said  string
		kind  string
		picks []int
		rest  string
	}{
		{"Stop.", intentStop, nil, ""},
		{"interrupt the agent", intentStop, nil, ""},
		{"Yes", intentAllow, nil, ""},
		{"approve it", intentAllow, nil, ""},
		{"Deny.", intentDeny, nil, ""},
		{"Two", intentPick, []int{2}, ""},
		{"pick 3", intentPick, []int{3}, ""},
		{"Options one and three.", intentPick, []int{1, 3}, ""},
		{"take the bins out", intentSay, nil, "take the bins out"},
		{"What's up?", intentBrief, nil, ""},
		{"status", intentBrief, nil, ""},
		{"Where am I", intentWhere, nil, ""},
		{"Next", intentNext, nil, ""},
		{"New chat on exocortex: fix the sidebar", intentNew, nil, "exocortex: fix the sidebar"},
		{"start a chat in exocortex", intentNew, nil, "exocortex"},
		{"Switch to the sidebar chat", intentSwitch, nil, "the sidebar chat"},
		{"go to exocortex two", intentSwitch, nil, "exocortex two"},
		{"Please make the tests pass, and stop logging.", intentSay, nil, "Please make the tests pass, and stop logging."},
	}
	for _, tc := range cases {
		got := parseIntent(tc.said)
		if got.Kind != tc.kind || got.Rest != tc.rest || len(got.Picks) != len(tc.picks) {
			t.Errorf("%q: got %+v, want %s %v %q", tc.said, got, tc.kind, tc.picks, tc.rest)
			continue
		}
		for i, k := range tc.picks {
			if got.Picks[i] != k {
				t.Errorf("%q: picks %v, want %v", tc.said, got.Picks, tc.picks)
			}
		}
	}
}

type voiceRunner struct {
	quietRunner
	answered *[]string
}

func (r voiceRunner) Answer(_ agent.Chat, call string, ans Answer) error {
	*r.answered = append(*r.answered, call+":"+ans.Decision)
	return nil
}

func voiceApp(t *testing.T) *App {
	a := flowApp(t)
	a.hub = &Hub{}
	a.msgs = map[string][]Msg{}
	a.projects = []Project{{Slug: "exocortex", Name: "exocortex"}, {Slug: "site", Name: "Garden site"}}
	a.chats["done"] = &Chat{ID: "done", Project: "exocortex", Short: "Sidebar icons", Title: "fix the sidebar icons", Seat: 1, Agent: "claude",
		Status: StatusIdle, Unseen: true, Since: 10, Created: 1, Updated: 10}
	a.msgs["done"] = []Msg{{Role: "user", Text: "fix the sidebar icons"}, {Role: "assistant", Text: "## Done\n\nThe icons now **line up**. See `sidebar.tsx`.\n\n```ts\nconst x = 1;\n```"}}
	a.chats["busy"] = &Chat{ID: "busy", Project: "exocortex", Short: "Quota pacing", Title: "pace quota", Seat: 2, Agent: "claude",
		Status: StatusWorking, Since: 20, Created: 2, Updated: 20}
	// Hearing a reply marks it seen, which saves the chat in a goroutine that
	// would reopen the history after the fixture closed it, under the temp
	// dir's removal. A save sets the chat's Ref first and holds its history
	// lock until it is done, so wait for every seen chat's save to finish.
	t.Cleanup(func() {
		waitFor(t, "seen chats to be saved", func() bool {
			a.mu.RLock()
			defer a.mu.RUnlock()
			for id, c := range a.chats {
				if c.SeenAt == 0 {
					continue
				}
				l := repoLock("history:" + id)
				if c.Ref == "" || !l.TryLock() {
					return false
				}
				l.Unlock()
			}
			return true
		})
	})
	return a
}

func TestVoiceNextReadsThenGoesQuiet(t *testing.T) {
	a := voiceApp(t)
	got := a.voiceNext(nil, "phone", 0)
	if got.Kind != voiceReplyK || got.Chat != "done" {
		t.Fatalf("the finished chat is read first: %+v", got)
	}
	if strings.Contains(got.Text, "#") || strings.Contains(got.Text, "`") || strings.Contains(got.Text, "const") || !strings.Contains(got.Text, "Code omitted") {
		t.Fatalf("spoken form drops markup and code: %q", got.Text)
	}
	if a.chats["done"].Unseen {
		t.Fatal("hearing a reply marks it seen")
	}
	if cur := a.voiceCursor("phone"); cur.Chat != "done" || cur.Heard["done"] == "" {
		t.Fatalf("the heard chat is current: %+v", cur)
	}
	start := time.Now()
	got = a.voiceNext(nil, "phone", 50*time.Millisecond)
	if got.Kind != voiceQuiet || !strings.Contains(got.Text, "One chat is working") || time.Since(start) < 50*time.Millisecond {
		t.Fatalf("nothing more to hear waits, then says so: %+v", got)
	}
	// A change wakes the wait. The wait returns as soon as the event is sent,
	// so the test waits for the publish itself before cleanup can close the
	// history it may still touch.
	published := make(chan struct{})
	go func() {
		defer close(published)
		time.Sleep(20 * time.Millisecond)
		a.mu.Lock()
		a.chats["busy"].set(StatusIdle)
		a.chats["busy"].Unseen = true
		a.mu.Unlock()
		a.msgs["busy"] = []Msg{{Role: "assistant", Text: "Paced."}}
		a.publish("busy")
	}()
	got = a.voiceNext(nil, "phone", 5*time.Second)
	<-published
	if got.Kind != voiceReplyK || got.Chat != "busy" || got.Text != "Quota pacing: Paced." {
		t.Fatalf("a finishing chat is heard as soon as it ends: %+v", got)
	}
}

func TestVoiceSayRoutesIntents(t *testing.T) {
	a := voiceApp(t)
	var answered []string
	a.runners = map[string]Runner{"claude": voiceRunner{answered: &answered}}
	if got := a.voiceSay("phone", "what's up"); got.Kind != voiceBrief || !strings.Contains(got.Text, "One chat needs you. Sidebar icons: finished.") || !strings.Contains(got.Text, "Quota pacing is working") {
		t.Fatalf("brief: %+v", got)
	}
	if got := a.voiceSay("phone", "switch to exocortex two"); got.Kind != voiceSwitched || got.Chat != "busy" {
		t.Fatalf("a chat is found by project and seat: %+v", got)
	}
	if got := a.voiceSay("phone", "also update the docs"); got.Kind != voiceError || !strings.Contains(got.Text, "still working") {
		t.Fatalf("a message to a working chat is refused with advice: %+v", got)
	}
	if got := a.voiceSay("phone", "stop"); got.Kind != voiceStopped || got.Chat != "busy" {
		t.Fatalf("stop stops the current chat: %+v", got)
	}
	if got := a.voiceSay("phone", "switch to sidebar"); got.Kind != voiceSwitched || got.Chat != "done" {
		t.Fatalf("a chat is found by part of its name: %+v", got)
	}
	if got := a.voiceSay("phone", "stop"); got.Kind != voiceError || !strings.Contains(got.Text, "isn't running") {
		t.Fatalf("stop on an idle chat says so: %+v", got)
	}
	if got := a.voiceSay("phone", "allow"); got.Kind != voiceError || !strings.Contains(got.Text, "Nothing is waiting") {
		t.Fatalf("allow with nothing pending: %+v", got)
	}
	a.mu.Lock()
	a.chats["done"].set(StatusBlocked)
	a.chats["done"].Asks = []Ask{{ID: "q1", Kind: "shell", Tool: "Bash", Detail: "rm -rf dist"}}
	a.mu.Unlock()
	if got := a.voiceSay("phone", "deny"); got.Kind != voiceAnswered || got.Text != "Denied run rm -rf dist." || len(answered) != 1 || answered[0] != "q1:deny" {
		t.Fatalf("deny answers the ask: %+v %v", got, answered)
	}
	a.mu.Lock()
	a.chats["done"].set(StatusIdle)
	a.chats["done"].Asks = nil
	a.chats["done"].Proposal = &Proposal{Question: "Which first?", Options: []Option{{Label: "Docs"}, {Label: "Tests"}}}
	a.mu.Unlock()
	if got := a.voiceSay("phone", "pick five"); got.Kind != voiceError || !strings.Contains(got.Text, "only 2 options") {
		t.Fatalf("an out of range pick: %+v", got)
	}
	if got := a.voiceNext(nil, "phone", 0); got.Kind != voicePick || got.Text != "Sidebar icons asks: Which first? Option 1: Docs. Option 2: Tests. Pick one by number." {
		t.Fatalf("a proposal is read with numbered options: %+v", got)
	}
	if got := a.voiceSay("phone", "new chat on the moon"); got.Kind != voiceError || !strings.Contains(got.Text, "I know exocortex and Garden site") {
		t.Fatalf("an unknown project lists the known ones: %+v", got)
	}
	if got := a.voiceSay("phone", "new chat on garden"); got.Kind != voicePrompt || a.voiceCursor("phone").NewIn != "site" {
		t.Fatalf("a project alone waits for the first message: %+v", got)
	}
	if got := a.voiceSay("phone", "where am I"); !strings.Contains(got.Text, "Sidebar icons in exocortex") {
		t.Fatalf("where: %+v", got)
	}
}

func TestSpokenTextCutsAtASentence(t *testing.T) {
	long := strings.Repeat("This sentence is here to pad things out a bit. ", 30)
	got := spokenText("Short lead in. " + long + "Final [link](http://x) and https://example.com here.")
	if len([]rune(got)) > spokenRunes+60 || !strings.HasSuffix(got, "That's the gist; the rest is on screen.") {
		t.Fatalf("long text is cut with a note: %d %q", len(got), got[len(got)-60:])
	}
	if !strings.HasPrefix(got, "Short lead in. This sentence") {
		t.Fatalf("the start is kept: %q", got[:40])
	}
	if cut := strings.TrimSuffix(got, " That's the gist; the rest is on screen."); !strings.HasSuffix(cut, "bit.") {
		t.Fatalf("the cut lands on a sentence end: %q", cut[len(cut)-30:])
	}
	if got := spokenText("- one\n- two\n\n1. three"); got != "one two three" {
		t.Fatalf("list markers go: %q", got)
	}
	if got := spokenText("See [the guide](docs/guide.md) or https://example.com/x."); got != "See the guide or a link" {
		t.Fatalf("links become their text: %q", got)
	}
}
