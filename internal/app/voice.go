package app

// Using exo by voice with no screen. A Siri Shortcut, or any client that can
// speak and listen, posts one utterance to /api/voice/say and reads the spoken
// answer back; /api/voice/next waits for the next thing worth hearing and
// /api/voice/brief sums up what needs a person. Every response is JSON with a
// kind and a text to speak, always with status 200, since a shortcut can
// speak a field but can't do much with an HTTP error. See voice.md.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"exocortex/internal/jsonfile"
)

// voicePrefix is the path every voice route sits under, and the only place the
// voice token is accepted.
const voicePrefix = "/api/voice/"

// voiceNote tells the agent a message was spoken and its reply will be read aloud.
const voiceNote = "<note>Spoken, and your reply will be read aloud. It may hold dictation errors, so go with the most " +
	"likely meaning. Lead with two to four plain sentences that make sense when heard, with no code, paths, " +
	"links or markup; details can follow after a blank line.</note>\n\n"

// voiceClient is what exo remembers about one voice client: the chat its
// words go to, a project waiting for a first message, and the last item it
// heard from each chat, so nothing is read twice.
type voiceClient struct {
	Chat  string            `json:"chat,omitempty"`
	NewIn string            `json:"new_in,omitempty"`
	Heard map[string]string `json:"heard,omitempty"`
}

// voiceState is every client's cursor plus the token generation, saved as
// voice.json so a restart doesn't repeat what was heard.
type voiceState struct {
	Generation int                     `json:"generation"`
	Clients    map[string]*voiceClient `json:"clients"`
}

type voiceStore struct {
	mu     sync.Mutex
	loaded bool
	state  voiceState
}

func voicePath() string { return filepath.Join(exoHome(), "voice.json") }

// voiceLocked loads the file once. Hold a.voice.mu.
func (a *App) voiceLocked() *voiceState {
	v := &a.voice
	if !v.loaded {
		_ = jsonfile.Read(voicePath(), &v.state)
		v.loaded = true
	}
	if v.state.Clients == nil {
		v.state.Clients = map[string]*voiceClient{}
	}
	return &v.state
}

// voiceEdit changes a client's cursor and saves the file.
func (a *App) voiceEdit(client string, change func(*voiceClient)) {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	s := a.voiceLocked()
	c := s.Clients[client]
	if c == nil {
		c = &voiceClient{}
		s.Clients[client] = c
	}
	change(c)
	_ = jsonfile.Write(voicePath(), s)
}

func (a *App) voiceCursor(client string) voiceClient {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	c := a.voiceLocked().Clients[client]
	if c == nil {
		return voiceClient{}
	}
	out := *c
	out.Heard = map[string]string{}
	for k, v := range c.Heard {
		out.Heard[k] = v
	}
	return out
}

// voiceToken is derived from the API token, like a chat's MCP token, so it
// lives nowhere a shortcut's copy could be compared against. The generation
// lets it be reset without signing browsers out.
func (a *App) voiceToken() string {
	tok, err := apiToken()
	if err != nil {
		return ""
	}
	a.voice.mu.Lock()
	gen := a.voiceLocked().Generation
	a.voice.mu.Unlock()
	m := hmac.New(sha256.New, []byte(tok))
	m.Write([]byte("voice:" + strconv.Itoa(gen)))
	return "voice." + hex.EncodeToString(m.Sum(nil))
}

// ResetVoiceToken invalidates every copy of the voice token.
func (a *App) ResetVoiceToken() {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	s := a.voiceLocked()
	s.Generation++
	_ = jsonfile.Write(voicePath(), s)
}

// voiceSignedIn accepts the voice token on voice routes only. The browser's
// own sign-in works there too, so the panel can try them.
func (a *App) voiceSignedIn(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, voicePrefix) {
		return false
	}
	want := a.voiceToken()
	return want != "" && hmac.Equal([]byte(bearerToken(r)), []byte(want))
}

// voiceReply is what a voice client speaks. Kind lets it play a cue instead
// of reading an acknowledgement, and Chat says which chat Text is about.
type voiceReply struct {
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Chat    string `json:"chat,omitempty"`
	Name    string `json:"name,omitempty"`
	Project string `json:"project,omitempty"`
}

// Voice reply kinds. The first group answers say, the second comes from next.
const (
	voiceSent     = "sent"
	voiceStopped  = "stopped"
	voiceAnswered = "answered"
	voicePicked   = "picked"
	voiceStarted  = "started"
	voiceSwitched = "switched"
	voiceBrief    = "brief"
	voiceList     = "list"
	voicePrompt   = "prompt"
	voiceError    = "error"
	voiceReplyK   = "reply"
	voiceAsk      = "ask"
	voicePick     = "pick"
	voiceFailed   = "failed"
	voiceChecks   = "checks"
	voiceWorking  = "working"
	voiceQuiet    = "quiet"
)

func voiceErr(err error) voiceReply { return voiceReply{Kind: voiceError, Text: spokenError(err)} }

// spokenError turns an error into a sentence.
func spokenError(err error) string {
	s := strings.TrimSpace(err.Error())
	if s == "" {
		return "Something went wrong."
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// voiceClientName is the client a request speaks for, "phone" by default.
func voiceClientName(r *http.Request, body string) string {
	name := strings.TrimSpace(body)
	if name == "" {
		name = strings.TrimSpace(r.URL.Query().Get("client"))
	}
	if name == "" {
		return "phone"
	}
	return name
}

// chatName is how a chat is spoken of: its short name, else its title.
func chatName(c Chat) string {
	if c.Short != "" {
		return c.Short
	}
	return c.Title
}

func (a *App) voiceAbout(c Chat) (string, string, string) {
	p, _ := a.project(c.Project)
	return c.ID, chatName(c), p.Name
}

// currentChat is where a client's words go: the chat it last spoke to or
// heard from while that is open, else whatever most needs a person, else the
// open chat that moved last.
func (a *App) currentChat(client string) (Chat, bool) {
	cur := a.voiceCursor(client)
	if c, ok := a.chat(cur.Chat); ok && c.open() {
		return c, true
	}
	var best *ChatView
	for _, v := range a.OpenChats() {
		v := v
		if best == nil {
			best = &v
			continue
		}
		switch {
		case v.Rank >= 0 && (best.Rank < 0 || v.Rank < best.Rank):
			best = &v
		case v.Rank == best.Rank && v.Updated > best.Updated:
			best = &v
		}
	}
	if best == nil {
		return Chat{}, false
	}
	return best.Chat, true
}

func (a *App) setCurrent(client, chat string) {
	a.voiceEdit(client, func(c *voiceClient) { c.Chat, c.NewIn = chat, "" })
}

// findProject matches what was said against project names and slugs.
func (a *App) findProject(said string) (Project, bool) {
	said = normalizeSpeech(said)
	if said == "" {
		return Project{}, false
	}
	a.mu.RLock()
	ps := append([]Project(nil), a.projects...)
	a.mu.RUnlock()
	var found Project
	hits := 0
	for _, p := range ps {
		if p.Archived {
			continue
		}
		name, slug := normalizeSpeech(p.Name), normalizeSpeech(p.Slug)
		if said == name || said == slug {
			return p, true
		}
		if strings.HasPrefix(name, said) || strings.HasPrefix(slug, said) || strings.Contains(said, name) {
			found, hits = p, hits+1
		}
	}
	return found, hits == 1
}

// findChat matches what was said against open chats: their names, titles,
// and "<project> <seat>", like "exocortex two".
func (a *App) findChat(said string) (Chat, bool) {
	said = normalizeSpeech(said)
	if said == "" {
		return Chat{}, false
	}
	var found Chat
	hits := 0
	for _, v := range a.OpenChats() {
		p, _ := a.project(v.Project)
		seat := normalizeSpeech(p.Name) + " " + strconv.Itoa(v.Seat)
		seatWord := normalizeSpeech(p.Name) + " " + numberWord(v.Seat)
		name, title := normalizeSpeech(chatName(v.Chat)), normalizeSpeech(v.Title)
		if said == name || said == seat || said == seatWord || said == title {
			return v.Chat, true
		}
		if strings.Contains(name, said) || strings.Contains(title, said) || strings.Contains(said, name) {
			found, hits = v.Chat, hits+1
		}
	}
	return found, hits == 1
}

// numberWord is how dictation writes a small number, so "exocortex two" finds seat 2.
func numberWord(n int) string {
	for w, k := range numberWords {
		if k == n {
			return w
		}
	}
	return strconv.Itoa(n)
}

// normalizeSpeech lowercases and keeps letters, digits and single spaces, so
// dictation's punctuation and casing don't matter.
func normalizeSpeech(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r > 127 && !strings.ContainsRune(" \t\n.,;:!?'\"()-–—", r):
			b.WriteRune(r)
			space = false
		default:
			if !space {
				b.WriteByte(' ')
				space = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

var errNoChat = errors.New("no chat is current. Say new chat on a project, or switch to one")
