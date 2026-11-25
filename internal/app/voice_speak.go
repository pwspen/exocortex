package app

// What exo says: the brief, the next thing worth hearing, and chat text in a
// form that reads aloud.

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"exocortex/agent"
)

// voiceWaitMax caps a long poll, under the request timeout of Shortcuts and
// most HTTP clients.
const voiceWaitMax = 30 * time.Second

// spokenRunes is about how much of a reply is read before it's cut at a
// sentence end. Anything longer is on screen.
const spokenRunes = 700

// voiceItem is one thing a client should hear from a chat. Key tells it apart
// from what the client already heard there.
type voiceItem struct {
	key   string
	rank  int
	since int64
	seen  bool // hearing it counts as reading the chat
	reply voiceReply
}

// voiceItemFor is what a chat has to say, following attention's priorities.
func (a *App) voiceItemFor(v ChatView, msgs []Msg) (voiceItem, bool) {
	c := v.Chat
	id, name, project := a.voiceAbout(c)
	item := voiceItem{rank: v.Rank, since: c.Since}
	item.reply = voiceReply{Chat: id, Name: name, Project: project}
	switch {
	case c.Status == StatusBlocked && len(c.Asks) > 0:
		item.key = "ask:" + c.Asks[0].ID
		item.reply.Kind, item.reply.Text = voiceAsk, name+" wants to "+spokenAsk(c.Asks[0])+". Allow or deny?"
	case c.Status == StatusIdle && slices.ContainsFunc(c.Calls, func(x Call) bool { return x.Decision == "" }):
		i := slices.IndexFunc(c.Calls, func(x Call) bool { return x.Decision == "" })
		item.key = "call:" + c.Calls[i].ID
		item.reply.Kind, item.reply.Text = voiceAsk, name+" held "+c.Calls[i].Title+". Allow or deny?"
	case c.Status == StatusIdle && c.Proposal != nil:
		item.key = "pick:" + proposalKey(*c.Proposal)
		item.reply.Kind, item.reply.Text = voicePick, spokenProposal(name, *c.Proposal)
	case c.QuotaPause != "":
		item.key = "quota:" + c.QuotaPause
		item.reply.Kind, item.reply.Text = voiceFailed, name+" is paused: "+c.QuotaPause+"."
	case c.Status == StatusFailed:
		item.key, item.seen = "failed:"+strconv.FormatInt(c.Since, 10), true
		why := "the agent failed"
		if c.Limited {
			why = "it ran out of quota"
		} else if c.Error != "" {
			why = strings.TrimSuffix(c.Error, ".")
		}
		item.reply.Kind, item.reply.Text = voiceFailed, name+" stopped: "+why+"."
	case c.Error != "":
		item.key = "merge:" + c.Error
		item.reply.Kind, item.reply.Text = voiceFailed, name+" couldn't merge: "+strings.TrimSuffix(c.Error, ".")+"."
	case c.Status == StatusInterrupted && c.Unseen:
		item.key, item.seen = "stopped:"+strconv.FormatInt(c.Since, 10), true
		item.reply.Kind, item.reply.Text = voiceFailed, name+" was interrupted."
	case c.Status == StatusIdle && c.Checks != nil && !c.Checks.OK:
		item.key, item.seen = "checks:"+strconv.FormatInt(c.Since, 10), true
		item.reply.Kind, item.reply.Text = voiceChecks, name+" finished, but its checks failed. "+spokenReply(msgs)
	case c.Status == StatusIdle && c.Unseen:
		item.key, item.seen = "reply:"+strconv.FormatInt(c.Since, 10), true
		item.reply.Kind, item.reply.Text = voiceReplyK, name+": "+spokenReply(msgs)
	default:
		return voiceItem{}, false
	}
	return item, true
}

// nextItem is the first unheard item for a client, lowest rank first, the
// current chat before others, then oldest first.
func (a *App) nextItem(client string) (voiceItem, bool) {
	cur := a.voiceCursor(client)
	views := a.OpenChats()
	a.mu.RLock()
	msgs := map[string][]Msg{}
	for _, v := range views {
		msgs[v.ID] = a.msgs[v.ID]
	}
	a.mu.RUnlock()
	var items []voiceItem
	for _, v := range views {
		item, ok := a.voiceItemFor(v, msgs[v.ID])
		if !ok || cur.Heard[v.ID] == item.key {
			continue
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return voiceItem{}, false
	}
	slices.SortFunc(items, func(x, y voiceItem) int {
		if x.rank != y.rank {
			return x.rank - y.rank
		}
		if (x.reply.Chat == cur.Chat) != (y.reply.Chat == cur.Chat) {
			if x.reply.Chat == cur.Chat {
				return -1
			}
			return 1
		}
		if x.since != y.since {
			if x.since < y.since {
				return -1
			}
			return 1
		}
		return strings.Compare(x.reply.Chat, y.reply.Chat)
	})
	return items[0], true
}

// hear records an item as heard, makes its chat current and, when hearing is
// reading, marks the chat seen.
func (a *App) hear(client string, item voiceItem) {
	open := map[string]bool{}
	for _, v := range a.OpenChats() {
		open[v.ID] = true
	}
	a.voiceEdit(client, func(c *voiceClient) {
		if c.Heard == nil {
			c.Heard = map[string]string{}
		}
		for id := range c.Heard {
			if !open[id] {
				delete(c.Heard, id)
			}
		}
		c.Heard[item.reply.Chat] = item.key
		c.Chat, c.NewIn = item.reply.Chat, ""
	})
	if item.seen {
		a.MarkSeen(item.reply.Chat)
	}
}

// voiceNext waits up to wait for something to hear. Pages' event stream is
// the signal: subscribing before looking means no change slips between them.
func (a *App) voiceNext(ctx context.Context, client string, wait time.Duration) voiceReply {
	if ctx == nil {
		ctx = context.Background()
	}
	wait = min(wait, voiceWaitMax)
	deadline := time.Now().Add(wait)
	for {
		var sub *subscriber
		if a.hub != nil {
			sub = a.hub.add()
		}
		item, ok := a.nextItem(client)
		if ok {
			if sub != nil {
				a.hub.drop(sub)
			}
			a.hear(client, item)
			return item.reply
		}
		left := time.Until(deadline)
		if sub == nil || left <= 0 {
			if sub != nil {
				a.hub.drop(sub)
			}
			return a.quiet(client)
		}
		timer := time.NewTimer(left)
		select {
		case <-sub.ch:
		case <-sub.gone:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		a.hub.drop(sub)
		if ctx.Err() != nil {
			return a.quiet(client)
		}
	}
}

// quiet is what next says when nothing new is waiting.
func (a *App) quiet(client string) voiceReply {
	working := 0
	for _, v := range a.OpenChats() {
		if v.Status == StatusWorking {
			working++
		}
	}
	if c, ok := a.currentChat(client); ok && (c.Status == StatusWorking || c.Status == StatusBlocked) {
		id, name, project := a.voiceAbout(c)
		return voiceReply{Kind: voiceWorking, Text: name + " is still " + a.spokenStatus(c) + ".", Chat: id, Name: name, Project: project}
	}
	switch working {
	case 0:
		return voiceReply{Kind: voiceQuiet, Text: "Nothing new."}
	case 1:
		return voiceReply{Kind: voiceQuiet, Text: "Nothing new. One chat is working."}
	}
	return voiceReply{Kind: voiceQuiet, Text: fmt.Sprintf("Nothing new. %d chats are working.", working)}
}

// voiceBrief sums up what needs a person and what is running.
func (a *App) voiceBrief() voiceReply {
	views := a.OpenChats()
	var needs []ChatView
	var working []string
	for _, v := range views {
		if v.Rank >= 0 {
			needs = append(needs, v)
		} else if v.Status == StatusWorking {
			working = append(working, chatName(v.Chat))
		}
	}
	slices.SortFunc(needs, func(x, y ChatView) int {
		if x.Rank != y.Rank {
			return x.Rank - y.Rank
		}
		return strings.Compare(x.ID, y.ID)
	})
	var b strings.Builder
	switch len(needs) {
	case 0:
		b.WriteString("Nothing needs you.")
	case 1:
		b.WriteString("One chat needs you.")
	default:
		fmt.Fprintf(&b, "%d chats need you.", len(needs))
	}
	for i, v := range needs {
		if i == 5 {
			fmt.Fprintf(&b, " And %d more.", len(needs)-i)
			break
		}
		fmt.Fprintf(&b, " %s: %s.", chatName(v.Chat), strings.ToLower(v.Reason))
	}
	switch len(working) {
	case 0:
		if len(views) == 0 {
			b.WriteString(" Nothing is open.")
		} else {
			b.WriteString(" Nothing is working.")
		}
	case 1:
		fmt.Fprintf(&b, " %s is working.", working[0])
	default:
		if len(working) > 5 {
			working = append(working[:5], fmt.Sprintf("%d more", len(working)-5))
		}
		fmt.Fprintf(&b, " %d are working: %s.", len(working), joinSpoken(working))
	}
	return voiceReply{Kind: voiceBrief, Text: b.String()}
}

// spokenStatus is a chat's state in a few words.
func (a *App) spokenStatus(c Chat) string {
	if rank, why := attention(&c); rank >= 0 {
		return strings.ToLower(why)
	}
	switch c.Status {
	case StatusWorking:
		switch c.phase.Kind {
		case agent.PhaseCalling:
			if c.phase.Tool != "" {
				return "running " + c.phase.Tool
			}
			return "running a tool"
		case agent.PhaseWriting:
			return "writing"
		case agent.PhaseThinking:
			return "thinking"
		}
		return "working"
	case StatusBlocked:
		return "waiting on an approval"
	case StatusIdle:
		return "idle"
	}
	return c.Status
}

// spokenAsk describes a harness approval request in words.
func spokenAsk(q Ask) string {
	detail := strings.TrimSpace(q.Detail)
	if detail == "" {
		detail = strings.TrimSpace(string(q.Args))
	}
	detail = firstLine(detail)
	if r := []rune(detail); len(r) > 120 {
		detail = string(r[:120]) + "…"
	}
	switch q.Kind {
	case "shell":
		return "run " + detail
	case "file":
		return strings.ToLower(q.Tool) + " " + detail
	case "web":
		return "reach the web for " + detail
	}
	if detail == "" {
		return "use " + q.Tool
	}
	return "use " + q.Tool + " with " + detail
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

// proposalKey tells one set of options from the next.
func proposalKey(p Proposal) string {
	var labels []string
	for _, o := range p.Options {
		labels = append(labels, o.Label)
	}
	return p.Question + "|" + strings.Join(labels, "|")
}

// spokenProposal numbers the options so a pick can name one.
func spokenProposal(name string, p Proposal) string {
	var b strings.Builder
	switch {
	case p.Question != "":
		fmt.Fprintf(&b, "%s asks: %s", name, strings.TrimSuffix(strings.TrimSpace(p.Question), "?")+"?")
	case p.Plan:
		fmt.Fprintf(&b, "%s proposes %d plans.", name, len(p.Options))
	default:
		fmt.Fprintf(&b, "%s offers %d options.", name, len(p.Options))
	}
	for i, o := range p.Options {
		fmt.Fprintf(&b, " Option %d: %s.", i+1, strings.TrimSuffix(strings.TrimSpace(o.Label), "."))
	}
	if p.Multi {
		b.WriteString(" Pick any by number.")
	} else {
		b.WriteString(" Pick one by number.")
	}
	return b.String()
}

var (
	fenceRe    = regexp.MustCompile("(?s)```.*?```")
	linkRe     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	urlRe      = regexp.MustCompile(`https?://\S+`)
	imageRe    = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	markRe     = regexp.MustCompile(`(?m)^\s*(?:#{1,6}\s+|[-*+]\s+|\d+[.)]\s+|>\s*)`)
	emphasisRe = regexp.MustCompile("[*_`~]+")
	spaceRe    = regexp.MustCompile(`\s+`)
	sentenceRe = regexp.MustCompile(`[.!?]["')\]]?\s`)
)

// spokenReply is the last assistant message in a form that reads aloud:
// code, links and markup out, cut at a sentence end once it runs long.
func spokenReply(msgs []Msg) string {
	text := ""
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" && strings.TrimSpace(msgs[i].Text) != "" {
			text = msgs[i].Text
			break
		}
	}
	if text == "" {
		return "It finished without saying anything."
	}
	return spokenText(text)
}

// spokenText strips markdown from text and trims it to about spokenRunes.
func spokenText(text string) string {
	text = fenceRe.ReplaceAllString(text, " Code omitted. ")
	text = imageRe.ReplaceAllString(text, " an image ")
	text = linkRe.ReplaceAllString(text, "$1")
	text = urlRe.ReplaceAllString(text, "a link")
	text = markRe.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "|", ", ")
	text = emphasisRe.ReplaceAllString(text, "")
	text = strings.TrimSpace(spaceRe.ReplaceAllString(text, " "))
	if text == "" {
		return "It replied with only code."
	}
	r := []rune(text)
	if len(r) <= spokenRunes {
		return text
	}
	head := string(r[:spokenRunes])
	cut := -1
	for _, m := range sentenceRe.FindAllStringIndex(head, -1) {
		if m[1] > len(head)*2/5 {
			cut = m[1]
		}
	}
	if cut < 0 {
		cut = len(head)
	}
	return strings.TrimSpace(head[:cut]) + " That's the gist; the rest is on screen."
}
