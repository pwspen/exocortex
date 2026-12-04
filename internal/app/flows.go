package app

// Flows are exo's model calls that aren't agent turns: context to a decision,
// and text to short text. Each flow has one interface and a list of providers
// that implement it. Providers sit in tiers by where they run (on this machine
// or a cloud API), and switching between them is a setting, so a laptop with no
// GPU can make every flow an API call.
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
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"exocortex/agent"
	"exocortex/internal/history"
)

const (
	FlowDecide = "decide"
	FlowText   = "text"
	// FlowVoice reads what a spoken utterance means when the fixed vocabulary
	// doesn't. See voice_route.go.
	FlowVoice = "voice"

	TierLocal = "local"
	TierCloud = "cloud"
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
	Managed  string `json:"managed,omitempty"`
	// Secret is the key's name in secrets.json. Without one, no key is sent.
	Secret string `json:"secret,omitempty"`
	// Prices in dollars, for services that don't report what a call cost.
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
	{ID: FlowDecide, Title: "Decisions", Providers: []Provider{
		{ID: "jev", Name: "Hosted", Tier: TierCloud, Protocol: "jev", URL: "https://api.typesafe.ai", Model: "jev-1.13.0",
			Secret: "typesafe", PerMTokIn: 0.042},
		{ID: localDecisionProfile, Name: "Local", Tier: TierLocal, Protocol: "jev", URL: "http://127.0.0.1:8009", Model: "kev-latest", Secret: "decision-local"},
	}},
	{ID: FlowText, Title: "Small tasks", Providers: []Provider{}},
	{ID: FlowVoice, Title: "Voice navigation", Providers: []Provider{}},
}

// rosterFlows are the flows any roster model can run.
func rosterFlow(id string) bool { return id == FlowText || id == FlowDecide || id == FlowVoice }

// FlowConfig is what settings change: the provider in use, and the URL or model
// of any provider.
type FlowConfig struct {
	Use       string                      `json:"use,omitempty"`
	Providers map[string]ProviderOverride `json:"providers,omitempty"`
}

type ProviderOverride struct {
	URL     string `json:"url,omitempty"`
	Model   string `json:"model,omitempty"`
	Managed string `json:"managed,omitempty"`
}

func findFlow(id string) (flow, error) {
	for _, f := range flows {
		if f.ID == id {
			return f, nil
		}
	}
	return flow{}, fmt.Errorf("unknown flow %q", id)
}

// rosterPrefix starts a roster model's provider id, after which comes its name.
const rosterPrefix = "roster:"

// providers is a flow's catalog with the saved overrides applied.
func (a *App) providers(f flow) []Provider {
	a.mu.RLock()
	fc := a.cfg.Flows[f.ID]
	roster := slices.Clone(a.cfg.Roster)
	a.mu.RUnlock()
	out := slices.Clone(f.Providers)
	if rosterFlow(f.ID) {
		var models []Provider
		for _, slot := range roster {
			models = append(models, Provider{ID: rosterPrefix + slot.Name, Name: slot.Name, Protocol: "agent", Agent: slot.Agent, Model: slot.Model})
		}
		out = append(models, out...)
	}
	for i, p := range out {
		if p.Agent != "" {
			continue
		}
		if o, ok := fc.Providers[p.ID]; ok {
			out[i].Managed = o.Managed
			if o.Managed != "" || o.URL != "" {
				out[i].URL = o.URL
			}
			if o.Model != "" {
				out[i].Model = o.Model
			}
		}
	}
	for i := range out {
		if out[i].ID == "jev" && (out[i].URL != "https://api.typesafe.ai" || out[i].Model != "jev-1.13.0") {
			out[i].PerMTokIn = 0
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
	if p.Secret == "" || p.Managed != "" {
		return "", nil
	}
	if k := readSecrets()[p.Secret]; k != "" {
		return k, nil
	}
	if p.ID == "jev" && isTypeSafe(p.URL) {
		return "", fmt.Errorf("%s needs an API key, which you can add in settings", p.Name)
	}
	return "", nil
}

func isTypeSafe(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(u.Hostname(), "api.typesafe.ai")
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
	if o.Managed != "" {
		return errors.New("use Install to configure a managed model")
	}
	o.URL, o.Model = strings.TrimSpace(o.URL), strings.TrimSpace(o.Model)
	if o.URL != "" {
		u, err := url.Parse(o.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("enter an HTTP or HTTPS base URL without credentials, a query or a fragment")
		}
		o.URL = strings.TrimRight(o.URL, "/")
	}
	if o.Model != "" {
		if err := agent.ValidModel(o.Model); err != nil {
			return err
		}
	}
	if p.ID == localDecisionProfile {
		a.localDecisions.mu.Lock()
		defer a.localDecisions.mu.Unlock()
		if a.localDecisions.status.Busy {
			return errors.New("wait for the local installation to finish")
		}
	}
	err = a.changeFlow(flowID, func(fc *FlowConfig) {
		if fc.Providers == nil {
			fc.Providers = map[string]ProviderOverride{}
		}
		if o == (ProviderOverride{}) {
			delete(fc.Providers, id)
		} else {
			fc.Providers[id] = o
		}
	})
	if err == nil && p.ID == localDecisionProfile {
		a.localDecisions.stop()
	}
	return err
}

func (a *App) changeFlow(flowID string, change func(*FlowConfig)) error {
	a.flowConfigMu.Lock()
	defer a.flowConfigMu.Unlock()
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
	// Summary, when set, asks for a summary as well and says what it should
	// cover. Only chat models can give one.
	Summary string `json:"summary,omitempty"`
}

// Verdict is the chosen option and how likely each option was.
type Verdict struct {
	Choice string `json:"choice"`
	Model  string `json:"model,omitempty"`
	Review string `json:"review,omitempty"`
	// Summary answers the decision's summary request.
	Summary string             `json:"summary,omitempty"`
	Probs   map[string]float64 `json:"probabilities"`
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
	decider func(ctx context.Context, p Provider, key string, d Decision) (Verdict, Turn, error)
	writer  func(ctx context.Context, p Provider, key, system, prompt string) (string, Turn, error)
)

var deciders = map[string]decider{"jev": jevDecide}

const flowTimeout = time.Minute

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
		run = decideByWriting(a.writeProvider, a.rolePrompt(Project{}, promptDecideSystem))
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
	if p.Managed != "" {
		p.URL, key, err = a.managedDecisionEndpoint(ctx, p.Managed)
		if err != nil {
			return Verdict{}, Turn{}, err
		}
	}
	v, t, err := run(ctx, p, key, d)
	if err != nil {
		if t.Billing != "" {
			t = a.flowUsed(ctx, FlowDecide, p, priced(p, t))
		}
		return Verdict{}, t, fmt.Errorf("%s: %w", p.Name, err)
	}
	if v.Model == "" && p.Agent != "" {
		v.Model = p.Model
	}
	t.Model = v.Model
	return v, a.flowUsed(ctx, FlowDecide, p, priced(p, t)), nil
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
		if t.Billing != "" {
			t = a.flowUsed(ctx, FlowText, p, priced(p, t))
		}
		return "", t, fmt.Errorf("%s: %w", p.Name, err)
	}
	return strings.TrimSpace(out), a.flowUsed(ctx, FlowText, p, priced(p, t)), nil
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

type flowProjectKey struct{}

// flowUsed stamps and records one call. A call is real money unless its
// adapter says otherwise, and a local one costs $0.
func (a *App) flowUsed(ctx context.Context, flowID string, p Provider, t Turn) Turn {
	t.Time = nowMs()
	if p.Agent != "" || t.Model == "" {
		t.Model = p.Model
	}
	if t.Billing == "" {
		t.Billing = BillingAPI
	}
	project, _ := ctx.Value(flowProjectKey{}).(string)
	if project != "" && t.Billing == BillingSubscription && t.Agent != "" {
		reading := t.QuotaReading
		if reader, ok := a.runners[t.Agent].(interface{ ReadQuota() (Quota, error) }); ok && reading == nil {
			if q, err := reader.ReadQuota(); err == nil {
				reading = &q
			}
		}
		if reading != nil && (len(reading.Windows) > 0 || reading.Status == "rejected") {
			a.mu.Lock()
			// A one-off call can finish delivering its snapshot after a chat has
			// already reported the same consumption.
			previous, next := weeklyWindow(a.quota.ByAgent[t.Agent]), weeklyWindow(*reading)
			older := next.Resets != 0 && (next.Resets < previous.Resets || next.Resets == previous.Resets && next.Used < previous.Used)
			if !older && a.pacing.ReadAt[t.Agent] <= t.Time {
				a.saveQuotaLocked(t.Agent, project, *reading)
			}
			a.mu.Unlock()
		}
	}
	data, err := json.Marshal(struct {
		Turn
		Project string `json:"project,omitempty"`
	}{t, project})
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

// FlowRun is one call's result, for the settings' Try it.
type FlowRun struct {
	Output  string   `json:"output"`
	Verdict *Verdict `json:"verdict,omitempty"`
	Ms      int64    `json:"ms"`
	Cost    float64  `json:"cost"`
	Billing string   `json:"billing"`
}

// runFlow runs one call of a flow on the provider in use, or the one named by
// ?provider=. Decisions take a Decision; small tasks take {"text"} and name it
// as a chat; voice takes {"text"} and reads it as an utterance, without acting.
func (a *App) runFlow(w http.ResponseWriter, r *http.Request) {
	provider, start := r.URL.Query().Get("provider"), time.Now()
	var out FlowRun
	var t Turn
	var err error
	switch r.PathValue("flow") {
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
	case FlowVoice:
		var b struct {
			Text string `json:"text"`
		}
		if err = readBody(r, &b); err == nil {
			var routed routedIntent
			if routed, t, err = a.routeUtterance(r.Context(), provider, "try", b.Text); err == nil {
				out.Output = routed.describe()
			}
		}
	default:
		err = fmt.Errorf("unknown flow %q", r.PathValue("flow"))
	}
	out.Ms, out.Cost, out.Billing = time.Since(start).Milliseconds(), t.Cost, t.Billing
	reply(w, out, err)
}
