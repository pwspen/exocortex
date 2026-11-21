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

// doJSON sends a request and decodes a JSON reply, turning an error status into
// an error that quotes the start of the body.
func doJSON(req *http.Request, out any) error {
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", res.Status, tail(strings.TrimSpace(string(body)), serviceTail))
	}
	return json.Unmarshal(body, out)
}

func postJSON(ctx context.Context, u, auth string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return doJSON(req, out)
}

func bearer(key string) string {
	if key == "" {
		return ""
	}
	return "Bearer " + key
}

const decideSystem = "You make decisions about software work. Reply with JSON only."

// decideByWriting turns a chat model into a decider: it asks for a probability
// per numbered option and normalizes what comes back. Its probabilities are the
// model's own estimate, not calibrated like a decision model's.
func decideByWriting(w writer) decider {
	return func(ctx context.Context, p Provider, key string, d Decision) (Verdict, Turn, error) {
		var b strings.Builder
		if d.Context != "" {
			b.WriteString("Context:\n" + d.Context + "\n\n")
		}
		b.WriteString("Question: " + d.Question + "\n\nOptions:\n")
		for i, o := range d.Options {
			fmt.Fprintf(&b, "%d. %s\n", i+1, o)
		}
		b.WriteString("\nGive the probability that each option is the right answer, as a JSON object from each option's number to its probability, summing to 1, such as {\"1\": 0.9, \"2\": 0.1}.")
		out, t, err := w(ctx, p, key, decideSystem, b.String())
		if err != nil {
			return Verdict{}, t, err
		}
		v, err := parseVerdict(out, d.Options)
		return v, t, err
	}
}

// parseVerdict reads the first JSON object in a reply as numbered probabilities.
func parseVerdict(out string, options []string) (Verdict, error) {
	start, end := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if start < 0 || end < start {
		return Verdict{}, fmt.Errorf("no JSON in the reply %q", tail(out, replyTail))
	}
	var raw map[string]float64
	if err := json.Unmarshal([]byte(out[start:end+1]), &raw); err != nil {
		return Verdict{}, fmt.Errorf("reply %q: %w", tail(out, replyTail), err)
	}
	probs := map[string]float64{}
	var sum float64
	for k, p := range raw {
		i, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil || i < 1 || i > len(options) || p < 0 {
			continue
		}
		probs[options[i-1]] += p
		sum += p
	}
	if sum == 0 {
		return Verdict{}, fmt.Errorf("the reply %q gave no option a probability", tail(out, replyTail))
	}
	return verdictOf(probs, sum, options), nil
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
		Answers map[string]struct {
			Probs map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := postJSON(ctx, strings.TrimRight(p.URL, "/")+"/v1/systemone", bearer(key), in, &res); err != nil {
		return Verdict{}, Turn{}, err
	}
	t := Turn{Input: res.Usage.Input, Output: res.Usage.Output}
	var sum float64
	probs := res.Answers["decision"].Probs
	for _, o := range d.Options {
		sum += probs[o]
	}
	if sum == 0 {
		return Verdict{}, t, errors.New("the reply gave no option a probability")
	}
	return verdictOf(probs, sum, d.Options), t, nil
}
