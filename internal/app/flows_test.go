package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"exocortex/agent"
	"exocortex/internal/applespeech"
)

type textRunner struct {
	quietRunner
	write func(context.Context, string, string, string) (string, Turn, error)
}

func (r textRunner) Text(ctx context.Context, model, system, prompt string) (string, Turn, error) {
	return r.write(ctx, model, system, prompt)
}

func flowApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: cfg, chats: map[string]*Chat{}}
	t.Cleanup(a.closeHistory)
	return a
}

func TestFlowSettingsPersist(t *testing.T) {
	a := flowApp(t)
	if p, _ := a.provider(FlowSpeech, ""); p.ID != "parakeet" {
		t.Fatalf("default %q", p.ID)
	}
	if err := a.SetFlowProvider(FlowSpeech, "deepgram"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetFlowProvider(FlowSpeech, "nope"); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if err := a.SetProviderOverride(FlowDecide, "kev", ProviderOverride{URL: "http://10.0.0.2:9000", Model: "kev-9b"}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetProviderOverride(FlowDecide, "kev", ProviderOverride{URL: "file:///etc"}); err == nil {
		t.Fatal("non-http URL accepted")
	}
	if err := a.SetProviderOverride(FlowDecide, "roster:fast", ProviderOverride{URL: "http://x"}); err == nil {
		t.Fatal("URL accepted for a provider without one")
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	b := &App{cfg: cfg}
	if p, _ := b.provider(FlowSpeech, ""); p.ID != "deepgram" {
		t.Fatalf("saved use %q", p.ID)
	}
	if p, _ := b.provider(FlowDecide, "kev"); p.URL != "http://10.0.0.2:9000" || p.Model != "kev-9b" || p.Protocol != "jev" {
		t.Fatalf("saved override %+v", p)
	}
	// Clearing both fields goes back to the catalog.
	if err := b.SetProviderOverride(FlowDecide, "kev", ProviderOverride{}); err != nil {
		t.Fatal(err)
	}
	if p, _ := b.provider(FlowDecide, "kev"); p.URL != "http://127.0.0.1:8009" {
		t.Fatalf("reset %+v", p)
	}
}

func TestFlowKeys(t *testing.T) {
	a := flowApp(t)
	if _, _, err := a.Transcribe(context.Background(), "deepgram", make([]float32, 160)); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("missing key: %v", err)
	}
	if err := SetFlowKey("runpod", "x"); err == nil {
		t.Fatal("a key no provider uses was saved")
	}
	if err := SetFlowKey("deepgram", " dg-secret-1234 "); err != nil {
		t.Fatal(err)
	}
	for _, v := range a.FlowViews() {
		for _, p := range v.Providers {
			if p.ID == "deepgram" && p.KeyHint != "1234" {
				t.Fatalf("hint %q", p.KeyHint)
			}
		}
	}
	if _, _, err := a.Transcribe(context.Background(), "parakeet", nil); err == nil || !strings.Contains(err.Error(), "browser") {
		t.Fatalf("parakeet on the server: %v", err)
	}
}

func TestAppleSpeechAvailability(t *testing.T) {
	a := flowApp(t)
	var apple *ProviderView
	for _, view := range a.FlowViews() {
		for _, p := range view.Providers {
			if p.ID == "apple-stt" {
				apple = &p
			}
		}
	}
	if (apple != nil) != applespeech.Available() {
		t.Fatalf("Apple provider visibility disagrees with host support: %+v", apple)
	}
	if !applespeech.Available() {
		if err := a.SetFlowProvider(FlowSpeech, "apple-stt"); err == nil {
			t.Fatal("unsupported Apple provider accepted")
		}
		if _, _, err := a.Transcribe(context.Background(), "apple-stt", nil); err == nil {
			t.Fatal("unsupported Apple transcription accepted")
		}
		return
	}
	if apple.Tier != TierLocal || apple.Secret != "" || apple.URL != "" || apple.PerMinute != 0 {
		t.Fatalf("Apple provider should be local and free: %+v", apple)
	}
	if err := a.SetFlowProvider(FlowSpeech, "apple-stt"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetProviderOverride(FlowSpeech, "apple-stt", ProviderOverride{Model: "fr-FR"}); err != nil {
		t.Fatal(err)
	}
	// Exercise flow dispatch and usage without compiling or downloading a real model.
	original := transcribers["apple-stt"]
	t.Cleanup(func() { transcribers["apple-stt"] = original })
	transcribers["apple-stt"] = func(ctx context.Context, p Provider, key string, wav []byte, seconds float64) (string, Turn, error) {
		deadline, ok := ctx.Deadline()
		if p.Model != "fr-FR" || key != "" || string(wav[:4]) != "RIFF" || seconds != 1 || !ok || time.Until(deadline) < 9*time.Minute {
			t.Errorf("Apple request: %+v key=%q seconds=%v deadline=%v", p, key, seconds, deadline)
		}
		return " Bonjour. ", Turn{}, nil
	}
	text, turn, err := a.Transcribe(context.Background(), "", make([]float32, 16000))
	if err != nil || text != "Bonjour." || turn.Cost != 0 || turn.Model != apple.Name {
		t.Fatalf("Apple transcription: %q %+v %v", text, turn, err)
	}
}

func TestWAV(t *testing.T) {
	wav := wav16k([]float32{0, 1, -1, 2})
	if len(wav) != 44+8 || string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || string(wav[36:40]) != "data" {
		t.Fatalf("header % x", wav[:44])
	}
	if rate := binary.LittleEndian.Uint32(wav[24:]); rate != 16000 {
		t.Fatalf("rate %d", rate)
	}
	var s [4]int16
	_ = binary.Read(bytes.NewReader(wav[44:]), binary.LittleEndian, &s)
	if s != [4]int16{0, 32767, -32767, 32767} {
		t.Fatalf("samples %v", s)
	}
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b, 0x3f800000)
	if f, err := pcmFloats(b); err != nil || len(f) != 2 || f[0] != 1 {
		t.Fatalf("floats %v %v", f, err)
	}
	if _, err := pcmFloats(b[:3]); err == nil {
		t.Fatal("ragged audio accepted")
	}
}

func TestSpeechAdapters(t *testing.T) {
	a := flowApp(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/listen":
			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("Authorization") != "Token dg-key" || r.URL.Query().Get("model") != "nova-3" || string(body[:4]) != "RIFF" {
				http.Error(w, "bad request", 400)
				return
			}
			_, _ = w.Write([]byte(`{"results":{"channels":[{"alternatives":[{"transcript":"hello there"}]}]}}`))
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(1 << 20); err != nil || r.FormValue("model") == "" || r.Header.Get("Authorization") != "" {
				http.Error(w, "bad form", 400)
				return
			}
			_, _ = w.Write([]byte(`{"text":" local words "}`))
		}
	}))
	defer srv.Close()
	_ = SetFlowKey("deepgram", "dg-key")
	_ = a.SetProviderOverride(FlowSpeech, "deepgram", ProviderOverride{URL: srv.URL + "/v1/listen"})
	_ = a.SetProviderOverride(FlowSpeech, "local-stt", ProviderOverride{URL: srv.URL + "/v1"})
	text, turn, err := a.Transcribe(context.Background(), "deepgram", make([]float32, 16000*60))
	if err != nil || text != "hello there" {
		t.Fatalf("deepgram %q %v", text, err)
	}
	if turn.Cost != 0.0043 || turn.Billing != BillingAPI || turn.Model != "Deepgram" {
		t.Fatalf("turn %+v", turn)
	}
	if text, turn, err := a.Transcribe(context.Background(), "local-stt", make([]float32, 1600)); err != nil || text != "local words" || turn.Cost != 0 {
		t.Fatalf("local %q %+v %v", text, turn, err)
	}
	// Both calls are counted, and the report lists them by provider.
	r, err := a.usageReport("day", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Flows) != 2 || r.Total.Billed != 0.0043 || r.Total.Turns != 2 {
		t.Fatalf("report flows %+v total %+v", r.Flows, r.Total)
	}
	if m := a.meter(time.Now()); m.Spent != 0.0043 {
		t.Fatalf("meter %v", m.Spent)
	}
	b := &App{}
	t.Cleanup(b.closeHistory)
	if err := b.migrateFlowUsage(); err != nil {
		t.Fatal(err)
	}
	report, err := b.usageReport("day", time.Now())
	if err != nil || report.Total.Turns != 2 {
		t.Fatalf("reloaded usage %+v %v", report, err)
	}
}

func TestDecisionAdapters(t *testing.T) {
	a := flowApp(t)
	var asked map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&asked)
		switch r.URL.Path {
		case "/v1/systemone":
			_, _ = w.Write([]byte(`{"model":"kev-latest","answers":{"decision":{"type":"choice","choice":"no","confidence":0.8,
				"probabilities":{"yes":0.2,"no":0.8}}},"usage":{"input_tokens":1000000,"output_tokens":3}}`))
		}
	}))
	defer srv.Close()
	_ = a.SetProviderOverride(FlowDecide, "kev", ProviderOverride{URL: srv.URL})
	a.runners = map[string]Runner{"claude": textRunner{write: func(_ context.Context, model, system, prompt string) (string, Turn, error) {
		if model != "haiku" || system != decideSystem || !strings.Contains(prompt, "Safe to run?") {
			t.Errorf("wrong decision request: %s %s %s", model, system, prompt)
		}
		return `Sure: {"1": 3, "2": 1}`, Turn{Input: 50, Output: 9}, nil
	}}}
	d := Decision{Context: "rm -rf build", Question: "Safe to run?", Options: []string{"yes", "no"}}
	v, _, err := a.Choose(context.Background(), "kev", d)
	if err != nil || v.Choice != "no" || v.Probs["no"] != 0.8 {
		t.Fatalf("kev %+v %v", v, err)
	}
	q := asked["questions"].(map[string]any)["decision"].(map[string]any)
	if asked["state"] != "rm -rf build" || q["type"] != "choice" || len(q["criteria"].(map[string]any)) != 2 {
		t.Fatalf("asked %v", asked)
	}
	v, turn, err := a.Choose(context.Background(), "roster:fast", d)
	if err != nil || v.Choice != "yes" || v.Probs["yes"] != 0.75 || turn.Input != 50 {
		t.Fatalf("chat %+v %+v %v", v, turn, err)
	}
	if _, _, err := a.Choose(context.Background(), "kev", Decision{Question: "?", Options: []string{"a", "a"}}); err == nil {
		t.Fatal("repeated options accepted")
	}
	if _, err := parseVerdict(`{"7": 1}`, d.Options); err == nil {
		t.Fatal("out-of-range option accepted")
	}
}

func TestRosterTextFlows(t *testing.T) {
	for kind := range agent.Kinds {
		t.Run(kind, func(t *testing.T) {
			a := flowApp(t)
			a.cfg.Roster = []Slot{{Name: "luna", Agent: kind, Model: "provider/model"}}
			calls := 0
			a.runners = map[string]Runner{kind: textRunner{write: func(ctx context.Context, model, system, prompt string) (string, Turn, error) {
				calls++
				if _, ok := ctx.Deadline(); !ok || model != "provider/model" {
					t.Errorf("missing deadline or wrong model: %q", model)
				}
				return "  A useful name  ", Turn{Input: 5, Billing: BillingSubscription}, nil
			}}}
			f, _ := findFlow(FlowText)
			ps := a.providers(f)
			if len(ps) != 1 || ps[0].ID != "roster:luna" || ps[0].Agent != kind {
				t.Fatalf("providers: %+v", ps)
			}
			text, turn, err := a.Write(context.Background(), "", "system", "task")
			if err != nil || text != "A useful name" || turn.Model != "provider/model" || turn.Agent != kind || turn.Input != 5 || turn.Billing != BillingSubscription || calls != 1 {
				t.Fatalf("%q %+v %v calls=%d", text, turn, err, calls)
			}
			if err := a.SetProviderOverride(FlowText, "roster:luna", ProviderOverride{Model: "different"}); err == nil {
				t.Fatal("duplicate roster model override accepted")
			}
			report, err := a.usageReport("day", time.Now())
			if err != nil || report.Total.Turns != 1 || report.Total.Input != 5 {
				t.Fatalf("usage: %+v %v", report, err)
			}
			a.hub = &Hub{}
			a.chats["chat"] = &Chat{ID: "chat", Title: "task"}
			a.nameChat("chat", "task")
			if a.chats["chat"].Short != "A useful name" || calls != 2 {
				t.Fatal("naming did not use selected roster adapter")
			}
		})
	}
}

func TestTextFlowSelectionSurvivesRosterChanges(t *testing.T) {
	a := flowApp(t)
	if err := a.SetFlowProvider(FlowText, "roster:fast"); err != nil {
		t.Fatal(err)
	}
	roster := slices.Clone(a.cfg.Roster)
	roster[0].Name = "renamed"
	if err := a.SetModels(roster); err == nil || !strings.Contains(err.Error(), "reassign") {
		t.Fatalf("removed selected entry: %v", err)
	}
	c, err := loadConfig()
	if err != nil || c.Roster[0].Name != "fast" {
		t.Fatal("failed roster edit was saved")
	}
	if err := a.SetFlowProvider(FlowText, "roster:strong"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetModels(roster); err != nil {
		t.Fatal(err)
	}
	roster[1].Model = "changed-model"
	if err := a.SetModels(roster); err != nil {
		t.Fatal(err)
	}
	p, err := a.provider(FlowText, "")
	if err != nil || p.Model != "changed-model" {
		t.Fatalf("flow did not follow roster edit: %+v %v", p, err)
	}
}

func TestLegacyTextFlowChoices(t *testing.T) {
	for _, model := range []string{"", "sonnet", "absent", "implicit-override"} {
		t.Run(model, func(t *testing.T) {
			a := flowApp(t)
			if err := updateConfig(func(c *Config) {
				use, override := "claude", model
				if model == "implicit-override" {
					use, override = "", "sonnet"
				}
				c.Flows = map[string]FlowConfig{FlowText: {Use: use, Providers: map[string]ProviderOverride{"claude": {Model: override}}}, FlowDecide: {Use: "kev"}}
			}); err != nil {
				t.Fatal(err)
			}
			c, err := loadConfig()
			if err != nil {
				t.Fatal(err)
			}
			a.cfg = c
			p, err := a.provider(FlowText, "")
			if model == "absent" {
				if err == nil {
					t.Fatal("unmatched legacy model silently replaced")
				}
				if views := a.FlowViews(); views[2].Error == "" || len(views[2].Providers) != len(c.Roster) {
					t.Fatalf("configuration cannot be repaired: %+v", views[2])
				}
			} else {
				want := "haiku"
				if model != "" {
					want = model
				}
				if model == "implicit-override" {
					want = "sonnet"
				}
				if err != nil || p.Model != want || p.Agent != "claude" {
					t.Fatalf("legacy selection lost: %+v %v", p, err)
				}
			}
			if p, err := a.provider(FlowDecide, ""); err != nil || p.ID != "kev" {
				t.Fatalf("specialized classifier lost: %+v %v", p, err)
			}
		})
	}
}
