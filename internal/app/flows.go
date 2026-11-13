package app

// Flows are exo's model calls that aren't agent turns: speech to text, context
// to a decision, and text to short text. Each flow has one interface and a
// list of providers that implement it. Providers sit in tiers by where they run
// (in the browser, on this machine, or a cloud API), and switching between them
// is a setting, so a laptop with no GPU can make every flow an API call.
//
// Most providers, local ones included, are HTTP servers, so an adapter belongs
// to a protocol rather than a vendor: one Jev adapter serves hosted Jev and a
// local Kev, and one OpenAI-style adapter serves OpenAI and llama.cpp or MLX
// servers. Keys live in secrets.json with the gateway's. Every call is counted
// as a Turn, so flows show up on the Usage page and in the budget.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"exocortex/agent"
	"exocortex/internal/applespeech"
	"exocortex/internal/history"
)

const (
	FlowSpeech = "speech"
	FlowDecide = "decide"
	FlowText   = "text"

	TierBrowser = "browser"
	TierLocal   = "local"
	TierCloud   = "cloud"
)

// Provider is one way to run a flow. URL and Model can be changed in settings;
// the rest is fixed by the catalog.
type Provider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Tier     string `json:"tier,omitempty"`
	Protocol string `json:"protocol"`
	Agent    string `json:"agent,omitempty"`
	URL      string `json:"url,omitempty"`
	Model    string `json:"model,omitempty"`
	// Secret is the key's name in secrets.json. Without one, no key is sent.
	Secret string `json:"secret,omitempty"`
	// Prices in dollars, for services that don't report what a call cost.
	PerMinute  float64 `json:"per_minute,omitempty"`
	PerMTokIn  float64 `json:"per_mtok_in,omitempty"`
	PerMTokOut float64 `json:"per_mtok_out,omitempty"`
}

// flow is one transformation and its providers. The first is the default.
type flow struct {
	ID        string
	Title     string
	Providers []Provider
}

var flows = []flow{
	{ID: FlowSpeech, Title: "Dictation", Providers: []Provider{
		{ID: "parakeet", Name: "Parakeet in this browser", Tier: TierBrowser, Protocol: "parakeet", Model: "parakeet-tdt-0.6b-v2"},
		{ID: "apple-stt", Name: "Apple speech (macOS 26+)", Tier: TierLocal, Protocol: "apple-stt"},
		{ID: "deepgram", Name: "Deepgram", Tier: TierCloud, Protocol: "deepgram", URL: "https://api.deepgram.com/v1/listen",
			Model: "nova-3", Secret: "deepgram", PerMinute: 0.0043},
		{ID: "openai-stt", Name: "OpenAI", Tier: TierCloud, Protocol: "openai-stt", URL: "https://api.openai.com/v1",
			Model: "gpt-4o-mini-transcribe", Secret: "openai", PerMinute: 0.003},
		{ID: "local-stt", Name: "OpenAI-style server on this machine", Tier: TierLocal, Protocol: "openai-stt",
			URL: "http://127.0.0.1:8000/v1", Model: "Systran/faster-distil-whisper-small.en"},
	}},
	{ID: FlowDecide, Title: "Decisions", Providers: []Provider{
		{ID: "jev", Name: "Jev, from TypeSafe", Tier: TierCloud, Protocol: "jev", URL: "https://api.typesafe.ai", Model: "jev-1.13.0",
			Secret: "typesafe", PerMTokIn: 0.042},
		{ID: "kev", Name: "Kev on this machine", Tier: TierLocal, Protocol: "jev", URL: "http://127.0.0.1:8009", Model: "kev-latest"},
	}},
	{ID: FlowText, Title: "Small tasks", Providers: []Provider{}},
}

// FlowConfig is what settings change: the provider in use, and the URL or model
// of any provider.
type FlowConfig struct {
	Use       string                      `json:"use,omitempty"`
	Providers map[string]ProviderOverride `json:"providers,omitempty"`
}

type ProviderOverride struct {
	URL   string `json:"url,omitempty"`
	Model string `json:"model,omitempty"`
}

func findFlow(id string) (flow, error) {
	for _, f := range flows {
		if f.ID == id {
			return f, nil
		}
	}
	return flow{}, fmt.Errorf("unknown flow %q", id)
}

// providers is a flow's catalog with the saved overrides applied.
func (a *App) providers(f flow) []Provider {
	a.mu.RLock()
	fc := a.cfg.Flows[f.ID]
	roster := slices.Clone(a.cfg.Roster)
	a.mu.RUnlock()
	out := slices.DeleteFunc(slices.Clone(f.Providers), func(p Provider) bool {
		return p.Protocol == "apple-stt" && !applespeech.Available()
	})
	if f.ID == FlowText || f.ID == FlowDecide {
		var models []Provider
		for _, slot := range roster {
			models = append(models, Provider{ID: "roster:" + slot.Name, Name: slot.Name, Protocol: "agent", Agent: slot.Agent, Model: slot.Model})
		}
		out = append(models, out...)
	}
	for i, p := range out {
		if p.Agent != "" {
			continue
		}
		if o, ok := fc.Providers[p.ID]; ok {
			if o.URL != "" {
				out[i].URL = o.URL
			}
			if o.Model != "" {
				out[i].Model = o.Model
			}
		}
	}
	return out
}

// provider finds one of a flow's providers, or the one in use given "".
func (a *App) provider(flowID, id string) (Provider, error) {
	f, err := findFlow(flowID)
	if err != nil {
		return Provider{}, err
	}
	ps := a.providers(f)
	if len(ps) == 0 {
		return Provider{}, fmt.Errorf("%s needs a roster model", f.Title)
	}
	if id == "" {
		a.mu.RLock()
		id = a.cfg.Flows[flowID].Use
		a.mu.RUnlock()
		if id == "" {
			return ps[0], nil
		}
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return Provider{}, fmt.Errorf("%s selection %q is unavailable; choose a roster model in Settings → Models", f.Title, id)
}

// key is the provider's saved key. A provider that needs one fails without it.
func (p Provider) key() (string, error) {
	if p.Secret == "" {
		return "", nil
	}
	if k := readSecrets()[p.Secret]; k != "" {
		return k, nil
	}
	return "", fmt.Errorf("%s needs an API key, which you can add in settings", p.Name)
}

// SetFlowProvider picks the provider a flow uses from now on.
func (a *App) SetFlowProvider(flowID, id string) error {
	if _, err := a.provider(flowID, id); err != nil {
		return err
	}
	return a.changeFlow(flowID, func(fc *FlowConfig) { fc.Use = id })
}

// SetProviderOverride changes a provider's URL or model. Empty values go back
// to the catalog's.
func (a *App) SetProviderOverride(flowID, id string, o ProviderOverride) error {
	p, err := a.provider(flowID, id)
	if err != nil {
		return err
	}
	if p.Agent != "" {
		return errors.New("edit roster models in Settings → Models → Agents")
	}
	o.URL, o.Model = strings.TrimSpace(o.URL), strings.TrimSpace(o.Model)
	if o.URL != "" && !strings.HasPrefix(o.URL, "http://") && !strings.HasPrefix(o.URL, "https://") {
		return fmt.Errorf("%q is not an http or https URL", o.URL)
	}
	if o.URL != "" && p.URL == "" {
		return fmt.Errorf("%s has no URL to change", p.Name)
	}
	if o.Model != "" {
		if err := agent.ValidModel(o.Model); err != nil {
			return err
		}
	}
	return a.changeFlow(flowID, func(fc *FlowConfig) {
		if fc.Providers == nil {
			fc.Providers = map[string]ProviderOverride{}
		}
		if o == (ProviderOverride{}) {
			delete(fc.Providers, id)
		} else {
			fc.Providers[id] = o
		}
	})
}

func (a *App) changeFlow(flowID string, change func(*FlowConfig)) error {
	var saved FlowConfig
	err := updateConfig(func(c *Config) {
		if c.Flows == nil {
			c.Flows = map[string]FlowConfig{}
		}
		fc := c.Flows[flowID]
		change(&fc)
		c.Flows[flowID], saved = fc, fc
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.cfg.Flows == nil {
		a.cfg.Flows = map[string]FlowConfig{}
	}
	a.cfg.Flows[flowID] = saved
	a.mu.Unlock()
	return nil
}

// SetFlowKey saves or, given "", removes a key named by some provider.
func SetFlowKey(name, key string) error {
	for _, f := range flows {
		for _, p := range f.Providers {
			if p.Secret == name {
				return saveSecret(name, strings.TrimSpace(key))
			}
		}
	}
	return fmt.Errorf("no provider uses a key named %q", name)
}

// ProviderView is a provider for the settings page, which only learns the last
// four characters of its key.
type ProviderView struct {
	Provider
	KeyHint string `json:"key_hint,omitempty"`
}

type FlowView struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Use       string         `json:"use"`
	Error     string         `json:"error,omitempty"`
	Providers []ProviderView `json:"providers"`
}

func (a *App) FlowViews() []FlowView {
	secrets := readSecrets()
	var out []FlowView
	for _, f := range flows {
		v := FlowView{ID: f.ID, Title: f.Title}
		if p, err := a.provider(f.ID, ""); err == nil {
			v.Use = p.ID
		} else {
			v.Error = err.Error()
		}
		for _, p := range a.providers(f) {
			pv := ProviderView{Provider: p}
			if k := secrets[p.Secret]; len(k) > 4 {
				pv.KeyHint = k[len(k)-4:]
			}
			v.Providers = append(v.Providers, pv)
		}
		out = append(out, v)
	}
	return out
}

// Decision is a question with a fixed set of answers, asked about some context.
type Decision struct {
	Context  string   `json:"context"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// Verdict is the chosen option and how likely each option was.
type Verdict struct {
	Choice string             `json:"choice"`
	Probs  map[string]float64 `json:"probabilities"`
}

func (d Decision) check() error {
	switch {
	case strings.TrimSpace(d.Question) == "":
		return errors.New("a decision needs a question")
	case len(d.Options) < 2:
		return errors.New("a decision needs at least two options")
	}
	seen := map[string]bool{}
	for _, o := range d.Options {
		if strings.TrimSpace(o) == "" || seen[o] {
			return errors.New("options must be distinct and not empty")
		}
		seen[o] = true
	}
	return nil
}

// The adapters, one per protocol. Each returns the call's usage as a Turn with
// no time; the caller stamps it and records it.
type (
	transcriber func(ctx context.Context, p Provider, key string, wav []byte, seconds float64) (string, Turn, error)
	decider     func(ctx context.Context, p Provider, key string, d Decision) (Verdict, Turn, error)
	writer      func(ctx context.Context, p Provider, key, system, prompt string) (string, Turn, error)
)

var (
	transcribers = map[string]transcriber{"deepgram": deepgramTranscribe, "openai-stt": openaiTranscribe, "apple-stt": appleTranscribe}
	deciders     = map[string]decider{"jev": jevDecide}
)

const flowTimeout = time.Minute

// Transcribe turns 16 kHz mono audio into text on the server's side of the
// speech flow. Browser providers run in the page instead.
func (a *App) Transcribe(ctx context.Context, providerID string, pcm []float32) (string, Turn, error) {
	p, err := a.provider(FlowSpeech, providerID)
	if err != nil {
		return "", Turn{}, err
	}
	run := transcribers[p.Protocol]
	if run == nil {
		return "", Turn{}, fmt.Errorf("%s runs in the browser, not in exo", p.Name)
	}
	key, err := p.key()
	if err != nil {
		return "", Turn{}, err
	}
	timeout := flowTimeout
	if p.Protocol == "apple-stt" {
		// First use compiles the helper and may download Apple's language assets.
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	seconds := float64(len(pcm)) / 16000
	text, t, err := run(ctx, p, key, wav16k(pcm), seconds)
	if err != nil {
		return "", Turn{}, fmt.Errorf("%s: %w", p.Name, err)
	}
	if t.Cost == 0 {
		t.Cost = p.PerMinute * seconds / 60
	}
	return strings.TrimSpace(text), a.flowUsed(FlowSpeech, p, t), nil
}

// Choose asks the decision flow's provider, or the one named, to choose.
func (a *App) Choose(ctx context.Context, providerID string, d Decision) (Verdict, Turn, error) {
	if err := d.check(); err != nil {
		return Verdict{}, Turn{}, err
	}
	p, err := a.provider(FlowDecide, providerID)
	if err != nil {
		return Verdict{}, Turn{}, err
	}
	run := deciders[p.Protocol]
	if p.Agent != "" {
		run = decideByWriting(a.writeProvider)
	}
	if run == nil {
		return Verdict{}, Turn{}, fmt.Errorf("%s can't run in exo", p.Name)
	}
	key, err := p.key()
	if err != nil {
		return Verdict{}, Turn{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, flowTimeout)
	defer cancel()
	v, t, err := run(ctx, p, key, d)
	if err != nil {
		return Verdict{}, Turn{}, fmt.Errorf("%s: %w", p.Name, err)
	}
	return v, a.flowUsed(FlowDecide, p, priced(p, t)), nil
}

// Write runs a small text task on the text flow's provider, or the one named.
func (a *App) Write(ctx context.Context, providerID, system, prompt string) (string, Turn, error) {
	p, err := a.provider(FlowText, providerID)
	if err != nil {
		return "", Turn{}, err
	}
	key, err := p.key()
	if err != nil {
		return "", Turn{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, flowTimeout)
	defer cancel()
	out, t, err := a.writeProvider(ctx, p, key, system, prompt)
	if err != nil {
		return "", Turn{}, fmt.Errorf("%s: %w", p.Name, err)
	}
	return strings.TrimSpace(out), a.flowUsed(FlowText, p, priced(p, t)), nil
}

// writeProvider delegates authentication and one-off inference to the roster's adapter.
func (a *App) writeProvider(ctx context.Context, p Provider, _ string, system, prompt string) (string, Turn, error) {
	run := a.runners[p.Agent]
	if run == nil {
		return "", Turn{}, fmt.Errorf("adapter %q is unavailable", p.Agent)
	}
	out, t, err := run.Text(ctx, p.Model, system, prompt)
	t.Agent = p.Agent
	return out, t, err
}

// priced fills in the cost from the provider's token prices when the service
// didn't report one.
func priced(p Provider, t Turn) Turn {
	if t.Cost == 0 {
		t.Cost = (float64(t.Input)*p.PerMTokIn + float64(t.Output)*p.PerMTokOut) / 1e6
	}
	return t
}

// flowUsed stamps and records one call. A call is real money unless its
// adapter says otherwise, and a local one costs $0.
func (a *App) flowUsed(flowID string, p Provider, t Turn) Turn {
	t.Time = nowMs()
	t.Model = p.Name
	if p.Agent != "" {
		t.Model = p.Model
	}
	if t.Billing == "" {
		t.Billing = BillingAPI
	}
	data, err := json.Marshal(t)
	if err == nil {
		var db *history.Store
		db, err = a.historyDB()
		if err == nil {
			err = db.AppendFlow(flowID, data)
		}
	}
	if err != nil {
		log.Printf("flow usage %s: %v", flowID, err)
	}
	return t
}

// FlowRun is one call's result, for dictation and the settings' Try it.
type FlowRun struct {
	Output  string   `json:"output"`
	Verdict *Verdict `json:"verdict,omitempty"`
	Ms      int64    `json:"ms"`
	Cost    float64  `json:"cost"`
	Billing string   `json:"billing"`
}

// runFlow runs one call of a flow on the provider in use, or the one named by
// ?provider=. Speech takes 16 kHz float32 samples as the body; decisions take
// a Decision; small tasks take {"text"} and name it as a chat.
func (a *App) runFlow(w http.ResponseWriter, r *http.Request) {
	provider, start := r.URL.Query().Get("provider"), time.Now()
	var out FlowRun
	var t Turn
	var err error
	switch r.PathValue("flow") {
	case FlowSpeech:
		var body []byte
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxResponse)); err == nil {
			var pcm []float32
			if pcm, err = pcmFloats(body); err == nil {
				out.Output, t, err = a.Transcribe(r.Context(), provider, pcm)
			}
		}
	case FlowDecide:
		var d Decision
		if err = readBody(r, &d); err == nil {
			var v Verdict
			if v, t, err = a.Choose(r.Context(), provider, d); err == nil {
				out.Output, out.Verdict = v.Choice, &v
			}
		}
	case FlowText:
		var b struct {
			Text string `json:"text"`
		}
		if err = readBody(r, &b); err == nil {
			out.Output, t, err = a.taskName(r.Context(), provider, b.Text)
		}
	default:
		err = fmt.Errorf("unknown flow %q", r.PathValue("flow"))
	}
	out.Ms, out.Cost, out.Billing = time.Since(start).Milliseconds(), t.Cost, t.Billing
	reply(w, out, err)
}
