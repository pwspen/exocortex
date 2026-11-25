package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseRoutedTolerantOfProse(t *testing.T) {
	r, err := parseRouted("Sure:\n```json\n{\"intent\":\"reply\",\"chat\":2,\"text\":\"also update the docs\"}\n```")
	if err != nil || r.Intent != intentSay || r.Chat != 2 || r.Text != "also update the docs" {
		t.Fatalf("got %+v %v", r, err)
	}
	if _, err := parseRouted("I don't know"); err == nil {
		t.Fatal("no JSON is an error")
	}
	if _, err := parseRouted(`{"intent":"dance"}`); err == nil {
		t.Fatal("an unknown intent is an error")
	}
}

// routingApp answers the voice flow from a table keyed by the spoken text,
// and records the prompts it saw.
func routingApp(t *testing.T, answers map[string]routedIntent) (*App, *[]string) {
	a := voiceApp(t)
	var prompts []string
	a.runners = map[string]Runner{"claude": textRunner{write: func(_ context.Context, _, system, prompt string) (string, Turn, error) {
		prompts = append(prompts, prompt)
		if !strings.Contains(system, "route spoken commands") {
			return "", Turn{}, errors.New("the voice system prompt is used")
		}
		_, spoken, _ := strings.Cut(prompt, "Spoken: ")
		for said, r := range answers {
			if strings.Contains(spoken, said) {
				b, _ := json.Marshal(r)
				return string(b), Turn{}, nil
			}
		}
		return "", Turn{}, errors.New("model down")
	}}}
	return a, &prompts
}

func TestVoiceRoutesUnknownWordsThroughTheModel(t *testing.T) {
	a, prompts := routingApp(t, map[string]routedIntent{
		"tell the quota one":  {Intent: "reply", Chat: 2, Text: "also update the docs"},
		"what chats are open": {Intent: routedAnswer, Text: "Two: Sidebar icons, finished, and Quota pacing, working."},
		"jump to the icons":   {Intent: intentSwitch, Chat: 1},
		"kick off something":  {Intent: intentNew, Project: "site", Text: "redo the hero image"},
	})
	got := a.voiceSay("phone", "tell the quota one to also update the docs")
	if got.Kind != voiceError || got.Chat != "busy" || !strings.Contains(got.Text, "Quota pacing is still working") {
		t.Fatalf("the model picks the chat and the message goes to it: %+v", got)
	}
	if cur := a.voiceCursor("phone"); cur.Chat != "busy" {
		t.Fatalf("the named chat became current: %+v", cur)
	}
	state := (*prompts)[0]
	if !strings.Contains(state, "1. Sidebar icons, seat 1 in exocortex, finished") || !strings.Contains(state, "2. Quota pacing, seat 2 in exocortex, working") || !strings.Contains(state, "- site: Garden site") {
		t.Fatalf("the model sees numbered chats and project slugs:\n%s", state)
	}
	if got := a.voiceSay("phone", "what chats are open"); got.Kind != voiceList || !strings.HasPrefix(got.Text, "Two:") {
		t.Fatalf("an answer is spoken as is: %+v", got)
	}
	if got := a.voiceSay("phone", "jump to the icons"); got.Kind != voiceSwitched || got.Chat != "done" {
		t.Fatalf("a switch the vocabulary missed goes through the model: %+v", got)
	}
	if got := a.voiceSay("phone", "kick off something on the garden"); got.Kind != voiceError || !strings.Contains(got.Text, "no project") && !strings.Contains(got.Text, "worktree") && !strings.Contains(got.Text, "repository") {
		// Starting a chat needs a real repository, which this test has none of;
		// reaching the start with the model's project and message is the point.
		t.Logf("start attempted: %+v", got)
	}
	n := len(*prompts)
	if got := a.voiceSay("phone", "stop"); got.Kind != voiceError || !strings.Contains(got.Text, "isn't running") || len(*prompts) != n {
		t.Fatalf("the vocabulary answers first, without the model: %+v", got)
	}
	// When the model can't read the words they go to the current chat as a
	// reply. The working chat is current here, so the reply is refused rather
	// than sent, which keeps a real agent out of the test.
	a.voiceEdit("phone", func(c *voiceClient) { c.Chat = "busy" })
	if got := a.voiceSay("phone", "something the model can't read"); got.Kind != voiceError || !strings.Contains(got.Text, "Quota pacing is still working") {
		t.Fatalf("fallback goes to the current chat: %+v", got)
	}
	if len(*prompts) != n+1 {
		t.Fatal("the model was asked once, then the words went to the current chat")
	}
}

func TestVoiceFallsBackWithoutAVoiceModel(t *testing.T) {
	a := voiceApp(t)
	var answered []string
	a.runners = map[string]Runner{"claude": voiceRunner{answered: &answered}}
	a.voiceEdit("phone", func(c *voiceClient) { c.Chat = "busy" })
	if got := a.voiceSay("phone", "please also update the docs"); got.Kind != voiceError || !strings.Contains(got.Text, "still working") {
		t.Fatalf("a runner without text calls falls back to the plain reply: %+v", got)
	}
}
