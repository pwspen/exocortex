package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestManagedDecisionInstallRetryAndRestart(t *testing.T) {
	a := flowApp(t)
	if err := a.SetProviderOverride(FlowDecide, localDecisionProfile, ProviderOverride{URL: "http://127.0.0.1:9900", Model: "mine"}); err != nil {
		t.Fatal(err)
	}
	preset, err := findDecisionPreset("flash")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" || r.Header.Get("Authorization") != "Bearer internal-key" {
			t.Errorf("unexpected probe request %s", r.URL.Path)
		}
		_, _ = fmt.Fprintf(w, `{"model":%q,"answers":{"decision":{"choice":"red","probabilities":{"red":0.99,"blue":0.01}}}}`, preset.model)
	}))
	defer server.Close()
	launches := 0
	launch := func(ctx context.Context, p decisionPreset) (*decisionProcess, error) {
		launches++
		life := &testDecisionLifetime{done: make(chan struct{})}
		t.Cleanup(func() { _ = life.Close() })
		process := &decisionProcess{id: p.ID, url: server.URL, key: "internal-key", parent: life, done: life.done}
		return process, probeDecision(ctx, process, p.model)
	}
	provision := func(context.Context, decisionPreset, func(string)) error { return errors.New("download failed") }
	if err := a.startLocalDecisionInstall(preset, provision, launch); err != nil {
		t.Fatal(err)
	}
	eventually(t, "installation never reported the download failure", func() bool {
		return a.localDecisions.view().Error == "download failed"
	})
	local, _ := a.provider(FlowDecide, localDecisionProfile)
	if local.URL != "http://127.0.0.1:9900" || local.Managed != "" || launches != 0 {
		t.Fatalf("failed install changed existing endpoint: %+v", local)
	}
	provision = func(context.Context, decisionPreset, func(string)) error { return nil }
	if err := a.startLocalDecisionInstall(preset, provision, launch); err != nil {
		t.Fatal(err)
	}
	eventually(t, "retry never finished", func() bool { return !a.localDecisions.view().Busy })
	if status := a.localDecisions.view(); status.Error != "" || status.Message != "Installed and verified" {
		t.Fatalf("installation %+v", status)
	}
	if launches != 1 {
		t.Fatalf("launched %d times", launches)
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	restarted := &App{cfg: cfg}
	local, _ = restarted.provider(FlowDecide, localDecisionProfile)
	if local.Managed != preset.ID || local.Model != preset.model {
		t.Fatalf("managed profile did not survive restart: %+v", local)
	}
	a.localDecisions.stop()
	ctx := t.Context()
	p, err := restarted.localDecisions.ensure(ctx, preset, launch)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := restarted.localDecisions.ensure(ctx, preset, launch); err != nil || same != p || launches != 2 {
		t.Fatalf("the restarted service was not reused: launches=%d, err=%v", launches, err)
	}
	_ = p.parent.Close()
	if replacement, err := restarted.localDecisions.ensure(ctx, preset, launch); err != nil || replacement == p || launches != 3 {
		t.Fatalf("the dead service was not replaced: launches=%d, err=%v", launches, err)
	}
	restarted.localDecisions.stop()
}

type testDecisionLifetime struct {
	once sync.Once
	done chan struct{}
}

func (l *testDecisionLifetime) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func TestProvisionFlashUsesPinnedFourBitModel(t *testing.T) {
	root := t.TempDir()
	model := decisionPresets[0].model
	var commands [][]string
	run := func(_, program string, args ...string) error {
		commands = append(commands, append([]string{filepath.Base(program)}, args...))
		if filepath.Base(program) == "mlx-decision" {
			return os.MkdirAll(args[slices.Index(args, "-o")+1], 0o700)
		}
		return nil
	}
	if err := provisionFlash(root, "uv", model, func(string) {}, run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, model)); err != nil {
		t.Fatal(err)
	}
	if len(commands) != 4 || !slices.Contains(commands[2], flashRevision) ||
		!slices.Equal(commands[3][len(commands[3])-4:], []string{"--bits", "4", "--group-size", "32"}) {
		t.Fatalf("unexpected provisioning commands: %v", commands)
	}
}

func TestUnsafeSystemOneRepliesReachHumanReview(t *testing.T) {
	for _, tc := range []struct {
		name, bodyExtra, answerExtra string
		header                       bool
	}{
		{name: "truncated body", bodyExtra: `,"truncated":true`},
		{name: "truncated header", header: true},
		{name: "null choice", answerExtra: `,"choice":null`},
		{name: "abstention", answerExtra: `,"none_probability":0.4`},
		{name: "conditional probability", answerExtra: `,"none_probability":0.1`},
		{name: "contradictory choice", answerExtra: `,"choice":"Ask the person first"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, runner := reviewApp(t, func(string) string { return "" })
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header {
					w.Header().Set("X-MLX-Decision-Truncated", "true")
				}
				_, _ = io.WriteString(w, `{"model":"local","answers":{"decision":{"probabilities":{"Run it without asking":0.99,"Ask the person first":0.01}`+tc.answerExtra+`}}`+tc.bodyExtra+`}`)
			}))
			defer server.Close()
			if err := a.SetProviderOverride(FlowDecide, localDecisionProfile, ProviderOverride{URL: server.URL}); err != nil {
				t.Fatal(err)
			}
			if err := a.SetFlowProvider(FlowDecide, localDecisionProfile); err != nil {
				t.Fatal(err)
			}
			a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls build")})
			eventually(t, "incomplete decision did not reach the person", func() bool {
				chat, _ := a.chat("c")
				return len(chat.Asks) == 1 && chat.Status == StatusBlocked
			})
			if len(runner.answered()) != 0 {
				t.Fatal("an incomplete decision approved the request")
			}
		})
	}
}
