package app

// Reading an utterance with a model when the fixed vocabulary can't. The
// Voice navigation flow gets what is open and what was said, and returns one
// intent that say then runs through the same handlers as a vocabulary match.
// Without a provider, or when the call fails, say falls back to treating the
// words as a reply, so the shortcut keeps working.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
)

// voiceRouteTimeout bounds the model call so the shortcut's own request
// doesn't time out waiting on it.
const voiceRouteTimeout = 20 * time.Second

// routedIntent is the model's reading of an utterance. Chat is the number of
// a chat in the state it was shown, Project a slug, Text the message to send
// or the answer to speak.
type routedIntent struct {
	Intent  string `json:"intent"`
	Chat    int    `json:"chat,omitempty"`
	Project string `json:"project,omitempty"`
	Picks   []int  `json:"picks,omitempty"`
	Text    string `json:"text,omitempty"`
	chatID  string
}

// Routed intents the model may answer with. "answer" speaks Text and acts on
// nothing, for questions about what is open.
const routedAnswer = "answer"

var routedIntents = map[string]bool{intentSay: true, intentStop: true, intentAllow: true, intentDeny: true, intentPick: true,
	intentNew: true, intentSwitch: true, intentBrief: true, intentNext: true, routedAnswer: true}

func (r routedIntent) describe() string {
	var b strings.Builder
	b.WriteString(r.Intent)
	if r.Chat > 0 {
		fmt.Fprintf(&b, " chat %d", r.Chat)
	}
	if r.Project != "" {
		b.WriteString(" project " + r.Project)
	}
	if len(r.Picks) > 0 {
		fmt.Fprintf(&b, " picks %v", r.Picks)
	}
	if r.Text != "" {
		b.WriteString(": " + r.Text)
	}
	return b.String()
}

const voiceRouteSystem = "You route spoken commands for exo, a tool that runs coding agents in chats, one chat per task, inside projects. " +
	"The person is speaking with no screen, so the words may hold dictation errors and sound-alike names. " +
	"Answer with one JSON object and nothing else."

const voiceRouteGuide = `Intents:
- say: a message to a chat. "text" is the message exactly as spoken, minus words that only named the chat. "chat" names the chat if the person did; else leave it 0 for the current one.
- stop: stop a chat's agent. Nothing else.
- allow / deny: answer what a chat is waiting on.
- pick: choose proposal options by number; "picks" is a list of 1-based numbers.
- new: start a chat; "project" is the project's slug and "text" the first message, if any.
- switch: make a chat current; "chat" is its number.
- brief: the person asks what needs them or what is running.
- next: the person asks to hear the next thing.
- answer: the person asks about what is open, like which chats exist or what a chat is doing; "text" is a one or two sentence spoken answer from the state.
Match chat names and project names loosely: dictation mangles them. When several chats could be meant and the words don't settle it, use "answer" to ask which, naming the candidates. Never invent chats or projects not in the state.
JSON fields: intent, chat (number or 0), project (slug or ""), picks (list), text (string).`

// voiceStateText renders what is open, numbered so the model can point at
// a chat without copying an id. The order matches OpenChats, so numbers
// are stable within a call.
func (a *App) voiceStateText(client string) (string, []string) {
	var b strings.Builder
	a.mu.RLock()
	ps := append([]Project(nil), a.projects...)
	a.mu.RUnlock()
	b.WriteString("Projects (slug: name):\n")
	for _, p := range ps {
		if !p.Archived {
			fmt.Fprintf(&b, "- %s: %s\n", p.Slug, p.Name)
		}
	}
	cur, _ := a.currentChat(client)
	var ids []string
	b.WriteString("Open chats:\n")
	for i, v := range a.OpenChats() {
		ids = append(ids, v.ID)
		p, _ := a.project(v.Project)
		mark := ""
		if v.ID == cur.ID {
			mark = " (current)"
		}
		fmt.Fprintf(&b, "%d. %s, seat %d in %s, %s%s", i+1, chatName(v.Chat), v.Seat, p.Name, a.spokenStatus(v.Chat), mark)
		if v.Title != chatName(v.Chat) {
			fmt.Fprintf(&b, "; about: %s", v.Title)
		}
		b.WriteString("\n")
	}
	if len(ids) == 0 {
		b.WriteString("(none)\n")
	}
	return b.String(), ids
}

// routeUtterance asks the voice flow what text means, given what is open.
func (a *App) routeUtterance(ctx context.Context, provider, client, text string) (routedIntent, Turn, error) {
	state, ids := a.voiceStateText(client)
	ctx, cancel := context.WithTimeout(ctx, voiceRouteTimeout)
	defer cancel()
	prompt := voiceRouteGuide + "\n\nState:\n" + state + "\nSpoken: " + strconv.Quote(strings.TrimSpace(text))
	out, t, err := a.Write(ctx, provider, voiceRouteSystem, prompt)
	if err != nil {
		return routedIntent{}, t, err
	}
	r, err := parseRouted(out)
	if err != nil {
		return routedIntent{}, t, err
	}
	if r.Chat > 0 {
		if r.Chat > len(ids) {
			return routedIntent{}, t, fmt.Errorf("the model named chat %d of %d", r.Chat, len(ids))
		}
		r.chatID = ids[r.Chat-1]
	}
	return r, t, nil
}

// parseRouted reads the model's JSON, tolerating prose or a code fence around it.
func parseRouted(out string) (routedIntent, error) {
	start, end := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		return routedIntent{}, fmt.Errorf("the model answered without JSON: %q", firstLine(out))
	}
	var r routedIntent
	if err := json.Unmarshal([]byte(out[start:end+1]), &r); err != nil {
		return routedIntent{}, fmt.Errorf("the model's JSON: %w", err)
	}
	r.Intent = strings.ToLower(strings.TrimSpace(r.Intent))
	if r.Intent == "reply" || r.Intent == "message" {
		r.Intent = intentSay
	}
	if !routedIntents[r.Intent] {
		return routedIntent{}, fmt.Errorf("the model answered an unknown intent %q", r.Intent)
	}
	r.Text = strings.TrimSpace(r.Text)
	return r, nil
}

// voiceRouted runs an utterance through the model and acts on its reading.
// It reports false when the model couldn't be used, for say to fall back.
func (a *App) voiceRouted(client, text string) (voiceReply, bool) {
	if _, err := a.provider(FlowVoice, ""); err != nil {
		return voiceReply{}, false
	}
	r, _, err := a.routeUtterance(context.Background(), "", client, text)
	if err != nil {
		log.Printf("voice route: %v", err)
		return voiceReply{}, false
	}
	if r.chatID != "" && r.Intent != intentNew {
		a.setCurrent(client, r.chatID)
	}
	switch r.Intent {
	case intentStop:
		return a.voiceSay(client, "stop"), true
	case intentAllow, intentDeny:
		return a.voiceDecide(client, r.Intent == intentAllow), true
	case intentPick:
		if len(r.Picks) == 0 {
			return voiceReply{Kind: voiceError, Text: "Which option? Say its number."}, true
		}
		return a.voicePick(client, r.Picks), true
	case intentNew:
		p, ok := a.project(r.Project)
		if !ok {
			p, ok = a.findProject(r.Project)
		}
		if !ok {
			return voiceReply{Kind: voiceError, Text: "Which project? " + a.projectNames()}, true
		}
		if r.Text == "" {
			a.voiceEdit(client, func(c *voiceClient) { c.NewIn = p.Slug })
			return voiceReply{Kind: voicePrompt, Text: "Say the first message for a new " + p.Name + " chat.", Project: p.Name}, true
		}
		return a.voiceStart(client, p, r.Text), true
	case intentSwitch:
		c, ok := a.currentChat(client)
		if r.chatID == "" || !ok {
			return voiceReply{Kind: voiceError, Text: "Which chat? " + a.chatNames()}, true
		}
		id, name, project := a.voiceAbout(c)
		return voiceReply{Kind: voiceSwitched, Text: "Now on " + name + ", " + a.spokenStatus(c) + ".", Chat: id, Name: name, Project: project}, true
	case intentBrief:
		return a.voiceBrief(), true
	case intentNext:
		return a.voiceNext(nil, client, 0), true
	case routedAnswer:
		if r.Text == "" {
			return a.voiceBrief(), true
		}
		return voiceReply{Kind: voiceList, Text: r.Text}, true
	}
	// A message. The model's text has the addressing words taken out; the
	// original stands when it gave none.
	if r.Text == "" {
		r.Text = strings.TrimSpace(text)
	}
	return a.voiceSend(client, r.Text), true
}

// chatNames lists open chats for a "which one?" answer.
func (a *App) chatNames() string {
	var names []string
	for _, v := range a.OpenChats() {
		names = append(names, chatName(v.Chat))
	}
	if len(names) == 0 {
		return "Nothing is open."
	}
	return "Open: " + joinSpoken(names) + "."
}
