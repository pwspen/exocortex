package app

// The flow adapters, one per protocol. See flows.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// System One credentials belong to the configured endpoint.
var decisionHTTP = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func postDecisionJSON(ctx context.Context, u, key string, in, out any) (bool, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", bearer(key))
	}
	res, err := decisionHTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return false, err
	}
	if res.StatusCode/100 != 2 {
		return false, fmt.Errorf("%s: %s", res.Status, tail(strings.TrimSpace(string(body)), serviceTail))
	}
	return strings.EqualFold(res.Header.Get("X-MLX-Decision-Truncated"), "true"), json.Unmarshal(body, out)
}

func bearer(key string) string {
	if key == "" {
		return ""
	}
	return "Bearer " + key
}

// decideByWriting turns a chat model into a decider: it asks for a probability
// per numbered option and normalizes what comes back. Its probabilities are the
// model's own estimate, not calibrated like a decision model's.
func decideByWriting(w writer, system string) decider {
	return func(ctx context.Context, p Provider, key string, d Decision) (Verdict, Turn, error) {
		var b strings.Builder
		if d.Context != "" {
			b.WriteString("Context:\n" + d.Context + "\n\n")
		}
		b.WriteString("Question: " + d.Question + "\n\nOptions:\n")
		for i, o := range d.Options {
			fmt.Fprintf(&b, "%d. %s\n", i+1, o)
		}
		if d.Summary == "" {
			b.WriteString("\nGive the probability that each option is the right answer, as a JSON object from each option's number to its probability, summing to 1, such as {\"1\": 0.9, \"2\": 0.1}.")
		} else {
			b.WriteString("\nAnswer with a JSON object. Under \"summary\", " + d.Summary + " Under each option's number, give the probability that it is the right answer, summing to 1, such as {\"summary\": \"...\", \"1\": 0.9, \"2\": 0.1}.")
		}
		out, t, err := w(ctx, p, key, system, b.String())
		if err != nil {
			return Verdict{}, t, err
		}
		v, err := parseVerdict(out, d.Options)
		return v, t, err
	}
}

// parseVerdict reads the first JSON object in a reply as numbered
// probabilities and an optional summary.
func parseVerdict(out string, options []string) (Verdict, error) {
	start, end := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if start < 0 || end < start {
		return Verdict{}, fmt.Errorf("no JSON in the reply %q", tail(out, replyTail))
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out[start:end+1]), &raw); err != nil {
		return Verdict{}, fmt.Errorf("reply %q: %w", tail(out, replyTail), err)
	}
	var summary string
	_ = json.Unmarshal(raw["summary"], &summary)
	probs := map[string]float64{}
	var sum float64
	for k, v := range raw {
		var p float64
		i, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil || i < 1 || i > len(options) || json.Unmarshal(v, &p) != nil || p < 0 {
			continue
		}
		probs[options[i-1]] += p
		sum += p
	}
	if sum == 0 {
		return Verdict{}, fmt.Errorf("the reply %q gave no option a probability", tail(out, replyTail))
	}
	v := verdictOf(probs, sum, options)
	v.Summary = strings.TrimSpace(summary)
	return v, nil
}

// verdictOf normalizes probabilities to sum to 1 and picks the likeliest,
// earlier options winning ties.
func verdictOf(probs map[string]float64, sum float64, options []string) Verdict {
	v := Verdict{Probs: map[string]float64{}}
	best := -1.0
	for _, o := range options {
		p := probs[o] / sum
		v.Probs[o] = p
		if p > best {
			v.Choice, best = o, p
		}
	}
	return v
}

// jevDecide asks a System One API, TypeSafe's for Jev and the same one Kev
// serves locally, one choice question with the options as its criteria.
func jevDecide(ctx context.Context, p Provider, key string, d Decision) (Verdict, Turn, error) {
	criteria := map[string]any{}
	for _, o := range d.Options {
		criteria[o] = nil
	}
	in := map[string]any{
		"model": p.Model,
		"state": d.Context,
		"questions": map[string]any{
			"decision": map[string]any{"type": "choice", "instructions": d.Question, "criteria": criteria},
		},
	}
	var res struct {
		Model     string `json:"model"`
		Truncated bool   `json:"truncated"`
		Answers   map[string]struct {
			Choice json.RawMessage    `json:"choice"`
			Probs  map[string]float64 `json:"probabilities"`
			None   float64            `json:"none_probability"`
		} `json:"answers"`
		Usage struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	truncated, err := postDecisionJSON(ctx, strings.TrimRight(p.URL, "/")+"/v1/systemone", key, in, &res)
	if err != nil {
		return Verdict{}, Turn{}, err
	}
	t := Turn{Input: res.Usage.Input, Output: res.Usage.Output}
	answer, ok := res.Answers["decision"]
	v := Verdict{Model: res.Model, Probs: answer.Probs}
	switch {
	case truncated || res.Truncated:
		v.Review = "The server truncated the decision context"
	case string(answer.Choice) == "null" || answer.None >= 0.2:
		v.Review = "The model abstained"
	}
	if v.Review != "" {
		return v, t, nil
	}
	if !ok || len(answer.Probs) != len(d.Options) || answer.None < 0 {
		return Verdict{}, t, errors.New("the reply did not include a valid choice distribution")
	}
	var sum float64
	for _, o := range d.Options {
		prob, ok := answer.Probs[o]
		if !ok || prob < 0 || prob > 1 {
			return Verdict{}, t, errors.New("the reply did not give every option a valid probability")
		}
		sum += prob
		if v.Choice == "" || prob > answer.Probs[v.Choice] {
			v.Choice = o
		}
	}
	if sum+answer.None < 0.99 || sum > 1.01 {
		return Verdict{}, t, errors.New("the reply probabilities do not sum to one")
	}
	// Some APIs include abstention mass in the total and some return
	// probabilities conditional on a choice. Never boost the option scores.
	if sum+answer.None > 1.01 && answer.None > 0 {
		for o, prob := range v.Probs {
			v.Probs[o] = prob * (1 - answer.None)
		}
	}
	if answer.Choice != nil {
		var choice string
		if err := json.Unmarshal(answer.Choice, &choice); err != nil {
			return Verdict{}, t, err
		}
		if choice != v.Choice {
			v.Review = "The declared choice differs from the highest probability"
		}
	}
	return v, t, nil
}
