package app

// What a spoken utterance means. A short fixed vocabulary is recognized;
// anything else is a message to the current chat.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Intent kinds, in the order say checks them.
const (
	intentStop   = "stop"
	intentAllow  = "allow"
	intentDeny   = "deny"
	intentPick   = "pick"
	intentNew    = "new"
	intentSwitch = "switch"
	intentBrief  = "brief"
	intentWhere  = "where"
	intentNext   = "next"
	intentSay    = "say"
)

type intent struct {
	Kind string
	// Picks are 1-based option numbers.
	Picks []int
	// Rest is what followed the command: a project and message for new, a
	// chat name for switch, or the whole utterance for say.
	Rest string
}

var (
	stopRe   = regexp.MustCompile(`^(stop|interrupt|hold on|halt)( the agent| it| now| that| there)?$`)
	allowRe  = regexp.MustCompile(`^(yes|allow|approve|approved|go ahead|allow it|approve it|yes allow|yes approve|allow that)$`)
	denyRe   = regexp.MustCompile(`^(no|deny|reject|denied|deny it|reject it|no deny|deny that)$`)
	pickRe   = regexp.MustCompile(`^(?:pick|option|options|choose|select|take|number|go with)\s+(.+)$`)
	numRe    = regexp.MustCompile(`^(?:number\s+)?(one|two|three|four|five|six|seven|eight|nine|\d+)$`)
	newRe    = regexp.MustCompile(`(?is)^\W*(?:new|start|open|begin)\s+(?:a\s+)?(?:new\s+)?chat(?:\s+(?:on|in|for|about))?\s*(.*)$`)
	switchRe = regexp.MustCompile(`(?is)^\W*(?:switch|go|move|change)\s+(?:over\s+)?to\s+(.+)$`)
	briefRe  = regexp.MustCompile(`^(what s up|whats up|what is up|status|brief|briefing|what s new|whats new|what is new|anything new|update|what needs me|summary|what s going on|whats going on|what is going on)$`)
	whereRe  = regexp.MustCompile(`^(where am i|which chat|what chat|current chat|which chat is this)$`)
	nextRe   = regexp.MustCompile(`^(next|continue|go on|what did it say|read it|read|what happened|and then)$`)
)

var numberWords = map[string]int{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9}

// parseIntent reads one utterance. Matching ignores case and punctuation.
func parseIntent(text string) intent {
	n := normalizeSpeech(text)
	switch {
	case stopRe.MatchString(n):
		return intent{Kind: intentStop}
	case allowRe.MatchString(n):
		return intent{Kind: intentAllow}
	case denyRe.MatchString(n):
		return intent{Kind: intentDeny}
	case briefRe.MatchString(n):
		return intent{Kind: intentBrief}
	case whereRe.MatchString(n):
		return intent{Kind: intentWhere}
	case nextRe.MatchString(n):
		return intent{Kind: intentNext}
	}
	if picks := parsePicks(n); len(picks) > 0 {
		return intent{Kind: intentPick, Picks: picks}
	}
	if m := newRe.FindStringSubmatch(text); m != nil {
		return intent{Kind: intentNew, Rest: strings.TrimSpace(m[1])}
	}
	if m := switchRe.FindStringSubmatch(text); m != nil {
		return intent{Kind: intentSwitch, Rest: strings.TrimSpace(m[1])}
	}
	return intent{Kind: intentSay, Rest: strings.TrimSpace(text)}
}

// parsePicks reads "two", "pick 2", "options one and three". Every word must
// be a number or a joiner, so a sentence that merely starts with "take" isn't one.
func parsePicks(n string) []int {
	list := n
	if m := pickRe.FindStringSubmatch(n); m != nil {
		list = m[1]
	} else if !numRe.MatchString(n) {
		return nil
	}
	var out []int
	for _, w := range strings.Fields(list) {
		if w == "and" || w == "number" || w == "option" || w == "options" || w == "plus" {
			continue
		}
		k, ok := numberWords[w]
		if !ok {
			var err error
			if k, err = strconv.Atoi(w); err != nil {
				return nil
			}
		}
		if k < 1 || k > 9 {
			return nil
		}
		out = append(out, k)
	}
	return out
}

// splitProject finds the project named at the start of rest, longest match
// first, and returns it with what followed as the first message.
func (a *App) splitProject(rest string) (Project, string, bool) {
	words := strings.Fields(rest)
	for i := len(words); i > 0; i-- {
		p, ok := a.findProject(strings.Join(words[:i], " "))
		if !ok {
			continue
		}
		text := strings.Join(words[i:], " ")
		text = strings.TrimLeft(text, " :,.;-–—")
		for _, lead := range []string{"about ", "saying ", "that says ", "and say ", "say "} {
			if rest, ok := strings.CutPrefix(strings.ToLower(text), lead); ok {
				text = text[len(text)-len(rest):]
				break
			}
		}
		return p, strings.TrimSpace(text), true
	}
	return Project{}, "", false
}

// voiceSay acts on one utterance for a client and says what happened.
func (a *App) voiceSay(client, text string) voiceReply {
	in := parseIntent(text)
	cur := a.voiceCursor(client)
	switch in.Kind {
	case intentStop:
		c, ok := a.currentChat(client)
		if !ok {
			return voiceErr(errNoChat)
		}
		id, name, project := a.voiceAbout(c)
		if c.Status != StatusWorking && c.Status != StatusBlocked {
			return voiceReply{Kind: voiceError, Text: name + " isn't running.", Chat: id, Name: name, Project: project}
		}
		if err := a.Stop(id); err != nil {
			return voiceErr(err)
		}
		return voiceReply{Kind: voiceStopped, Text: "Stopped " + name + ".", Chat: id, Name: name, Project: project}
	case intentAllow, intentDeny:
		return a.voiceDecide(client, in.Kind == intentAllow)
	case intentPick:
		return a.voicePick(client, in.Picks)
	case intentNew:
		p, first, ok := a.splitProject(in.Rest)
		if !ok {
			if r, ok := a.voiceRouted(client, text); ok {
				return r
			}
			return voiceReply{Kind: voiceError, Text: "Which project? " + a.projectNames()}
		}
		if first == "" {
			a.voiceEdit(client, func(c *voiceClient) { c.NewIn = p.Slug })
			return voiceReply{Kind: voicePrompt, Text: "Say the first message for a new " + p.Name + " chat.", Project: p.Name}
		}
		return a.voiceStart(client, p, first)
	case intentSwitch:
		c, ok := a.findChat(in.Rest)
		if !ok {
			if r, ok := a.voiceRouted(client, text); ok {
				return r
			}
			return voiceReply{Kind: voiceError, Text: "No open chat matches " + strings.TrimSpace(in.Rest) + "."}
		}
		a.setCurrent(client, c.ID)
		id, name, project := a.voiceAbout(c)
		return voiceReply{Kind: voiceSwitched, Text: "Now on " + name + ", " + a.spokenStatus(c) + ".", Chat: id, Name: name, Project: project}
	case intentBrief:
		return a.voiceBrief()
	case intentWhere:
		c, ok := a.currentChat(client)
		if !ok {
			return voiceReply{Kind: voiceQuiet, Text: "No chat is current."}
		}
		id, name, project := a.voiceAbout(c)
		return voiceReply{Kind: voiceSwitched, Text: fmt.Sprintf("You're on %s in %s, %s.", name, project, a.spokenStatus(c)), Chat: id, Name: name, Project: project}
	case intentNext:
		return a.voiceNext(nil, client, 0)
	}
	if in.Rest == "" {
		return voiceReply{Kind: voiceError, Text: "I didn't catch anything."}
	}
	if cur.NewIn != "" {
		if p, ok := a.project(cur.NewIn); ok {
			return a.voiceStart(client, p, in.Rest)
		}
	}
	// Words the vocabulary doesn't know go to the voice flow's model, which
	// may read a chat name or a command out of them. See voice_route.go.
	if r, ok := a.voiceRouted(client, in.Rest); ok {
		return r
	}
	return a.voiceSend(client, in.Rest)
}

// voiceSend replies to the current chat. A working chat is refused with
// advice, never queued: a long turn would make a queue hard to follow by ear.
func (a *App) voiceSend(client, text string) voiceReply {
	c, ok := a.currentChat(client)
	if !ok {
		return voiceErr(errNoChat)
	}
	id, name, project := a.voiceAbout(c)
	if c.Status == StatusWorking || c.Status == StatusBlocked {
		return voiceReply{Kind: voiceError, Text: name + " is still working. Say stop to interrupt it, then say that again.", Chat: id, Name: name, Project: project}
	}
	if _, err := a.Send(id, Reply{Text: text, Voice: true}); err != nil {
		return voiceErr(err)
	}
	a.setCurrent(client, id)
	return voiceReply{Kind: voiceSent, Text: "Sent to " + name + ".", Chat: id, Name: name, Project: project}
}

// voiceStart opens a chat on the roster's default slot and makes it current.
func (a *App) voiceStart(client string, p Project, first string) voiceReply {
	c, err := a.NewChat(p.Slug, "", "", "", Reply{Text: first, Voice: true})
	if err != nil {
		return voiceErr(err)
	}
	a.setCurrent(client, c.ID)
	return voiceReply{Kind: voiceStarted, Text: "Started a " + p.Name + " chat.", Chat: c.ID, Name: chatName(c), Project: p.Name}
}

// voiceDecide answers the oldest thing the current chat is waiting on: a
// harness approval while it is blocked, else a held gateway call.
func (a *App) voiceDecide(client string, allow bool) voiceReply {
	c, ok := a.currentChat(client)
	if !ok {
		return voiceErr(errNoChat)
	}
	id, name, project := a.voiceAbout(c)
	call, title := "", ""
	if len(c.Asks) > 0 {
		call, title = c.Asks[0].ID, spokenAsk(c.Asks[0])
	} else {
		for _, h := range c.Calls {
			if h.Decision == "" {
				call, title = h.ID, h.Title
				break
			}
		}
	}
	if call == "" {
		return voiceReply{Kind: voiceError, Text: "Nothing is waiting for approval in " + name + ".", Chat: id, Name: name, Project: project}
	}
	decision, said := "deny", "Denied "
	if allow {
		decision, said = "allow", "Allowed "
	}
	if err := a.Answer(id, call, Answer{Decision: decision}); err != nil {
		return voiceErr(err)
	}
	a.setCurrent(client, id)
	return voiceReply{Kind: voiceAnswered, Text: said + title + ".", Chat: id, Name: name, Project: project}
}

// voicePick answers the current chat's proposal by option number.
func (a *App) voicePick(client string, picks []int) voiceReply {
	c, ok := a.currentChat(client)
	if !ok {
		return voiceErr(errNoChat)
	}
	id, name, project := a.voiceAbout(c)
	if c.Proposal == nil {
		return voiceReply{Kind: voiceError, Text: name + " has no options to pick from.", Chat: id, Name: name, Project: project}
	}
	if !c.Proposal.Multi && len(picks) > 1 {
		picks = picks[:1]
	}
	var idx []int
	var labels []string
	for _, k := range picks {
		if k > len(c.Proposal.Options) {
			return voiceReply{Kind: voiceError, Text: fmt.Sprintf("%s has only %d options.", name, len(c.Proposal.Options)), Chat: id, Name: name, Project: project}
		}
		idx = append(idx, k-1)
		labels = append(labels, c.Proposal.Options[k-1].Label)
	}
	if _, err := a.Send(id, Reply{Picks: idx, Voice: true}); err != nil {
		return voiceErr(err)
	}
	a.setCurrent(client, id)
	return voiceReply{Kind: voicePicked, Text: "Picked " + strings.Join(labels, " and ") + ".", Chat: id, Name: name, Project: project}
}

func (a *App) projectNames() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var names []string
	for _, p := range a.projects {
		if !p.Archived {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		return "There are no projects."
	}
	return "I know " + joinSpoken(names) + "."
}

// joinSpoken lists names the way they're said: "a, b and c".
func joinSpoken(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
