package app

// The flow adapters, one per protocol. See flows.go.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"exocortex/agent"
	"exocortex/internal/applespeech"
)

// wav16k encodes 16 kHz mono samples as 16-bit WAV, which every speech API takes.
func wav16k(pcm []float32) []byte {
	var b bytes.Buffer
	n := uint32(len(pcm) * 2)
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, 36+n)
	b.WriteString("WAVEfmt ")
	// PCM, one channel, 16 kHz, 2 bytes a sample.
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size                   uint32
		Format, Channels       uint16
		Rate, ByteRate         uint32
		BlockAlign, SampleBits uint16
	}{16, 1, 1, 16000, 32000, 2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, n)
	for _, s := range pcm {
		_ = binary.Write(&b, binary.LittleEndian, int16(math.Round(float64(max(-1, min(1, s)))*32767)))
	}
	return b.Bytes()
}

// pcmFloats reads little-endian float32 samples, as the page sends them.
func pcmFloats(b []byte) ([]float32, error) {
	if len(b)%4 != 0 {
		return nil, errors.New("audio must be 32-bit float samples")
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out, nil
}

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

func deepgramTranscribe(ctx context.Context, p Provider, key string, wav []byte, _ float64) (string, Turn, error) {
	u, err := url.Parse(p.URL)
	if err != nil {
		return "", Turn{}, err
	}
	q := u.Query()
	q.Set("model", p.Model)
	q.Set("smart_format", "true")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(wav))
	if err != nil {
		return "", Turn{}, err
	}
	req.Header.Set("Content-Type", "audio/wav")
	req.Header.Set("Authorization", "Token "+key)
	var res struct {
		Results struct {
			Channels []struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
				} `json:"alternatives"`
			} `json:"channels"`
		} `json:"results"`
	}
	if err := doJSON(req, &res); err != nil {
		return "", Turn{}, err
	}
	var parts []string
	for _, c := range res.Results.Channels {
		if len(c.Alternatives) > 0 {
			parts = append(parts, c.Alternatives[0].Transcript)
		}
	}
	return strings.Join(parts, " "), Turn{}, nil
}

func appleTranscribe(ctx context.Context, p Provider, _ string, wav []byte, _ float64) (string, Turn, error) {
	text, err := applespeech.Transcribe(ctx, filepath.Join(exoHome(), "cache", "apple-speech"), p.Model, wav)
	return text, Turn{}, err
}

func openaiTranscribe(ctx context.Context, p Provider, key string, wav []byte, _ float64) (string, Turn, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", p.Model)
	fw, err := mw.CreateFormFile("file", "clip.wav")
	if err != nil {
		return "", Turn{}, err
	}
	_, _ = fw.Write(wav)
	if err := mw.Close(); err != nil {
		return "", Turn{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(p.URL, "/")+"/audio/transcriptions", &body)
	if err != nil {
		return "", Turn{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if key != "" {
		req.Header.Set("Authorization", bearer(key))
	}
	var res struct {
		Text string `json:"text"`
	}
	if err := doJSON(req, &res); err != nil {
		return "", Turn{}, err
	}
	return res.Text, Turn{}, nil
}

func openaiWrite(ctx context.Context, p Provider, key, system, prompt string) (string, Turn, error) {
	in := map[string]any{
		"model":       p.Model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": prompt},
		},
	}
	var res struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := postJSON(ctx, strings.TrimRight(p.URL, "/")+"/chat/completions", bearer(key), in, &res); err != nil {
		return "", Turn{}, err
	}
	if len(res.Choices) == 0 {
		return "", Turn{}, errors.New("the reply had no choices")
	}
	return res.Choices[0].Message.Content, Turn{Input: res.Usage.Prompt, Output: res.Usage.Completion}, nil
}

// claudeWrite runs a one-off prompt with no tools, settings or saved session,
// outside any repo, on the person's Claude Code sign-in. That is a subscription
// unless an API key is set, the same as for chats.
func claudeWrite(ctx context.Context, p Provider, _, system, prompt string) (string, Turn, error) {
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", p.Model, "--no-session-persistence",
		"--tools", "", "--setting-sources", "", "--output-format", "json", "--system-prompt", system)
	cmd.Dir, cmd.Env = os.TempDir(), agent.Env()
	cmd.Stdin = strings.NewReader(prompt)
	out, err := cmd.Output()
	if err != nil {
		return "", Turn{}, fmt.Errorf("claude: %w", err)
	}
	var res struct {
		Result  string  `json:"result"`
		IsError bool    `json:"is_error"`
		Cost    float64 `json:"total_cost_usd"`
		Usage   struct {
			Input      int64 `json:"input_tokens"`
			Output     int64 `json:"output_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", Turn{}, fmt.Errorf("claude: %w", err)
	}
	if res.IsError {
		return "", Turn{}, fmt.Errorf("claude: %s", tail(res.Result, serviceTail))
	}
	billing := BillingSubscription
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		billing = BillingAPI
	}
	return res.Result, Turn{Billing: billing, Cost: res.Cost, Input: res.Usage.Input, Output: res.Usage.Output,
		CacheRead: res.Usage.CacheRead, CacheWrite: res.Usage.CacheWrite}, nil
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
