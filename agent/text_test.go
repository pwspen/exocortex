package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Fake CLI entry point shared by the three one-off text adapters.
func TestTextProcess(t *testing.T) {
	kind := os.Getenv("EXO_FAKE_TEXT")
	if kind == "" {
		return
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	if slices.Contains(args, "login") {
		fmt.Fprintln(os.Stderr, "Logged in using ChatGPT")
		os.Exit(0)
	}
	prompt, _ := io.ReadAll(os.Stdin)
	dir, _ := os.Getwd()
	data, _ := json.Marshal(map[string]any{"args": args, "prompt": string(prompt), "dir": dir})
	_ = os.WriteFile(os.Getenv("EXO_FAKE_TEXT_RECORD"), data, 0600)
	if string(prompt) == "HOLD" {
		time.Sleep(time.Minute)
		os.Exit(1)
	}
	if string(prompt) == "FAIL" {
		fmt.Fprintln(os.Stderr, "private-token")
		os.Exit(1)
	}
	switch kind {
	case "claude":
		if string(prompt) == "EXPIRED" {
			fmt.Fprintln(os.Stderr, "private-token")
			fmt.Println(`{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate: OAuth session expired"}`)
			os.Exit(1)
		}
		fmt.Println(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"}}`)
		fmt.Println(`{"type":"result","result":"Fix chat naming","usage":{"input_tokens":10,"output_tokens":3,"cache_read_input_tokens":2},"total_cost_usd":0.001}`)
	case "codex":
		if string(prompt) == "TOOL" {
			fmt.Println(`{"type":"item.completed","item":{"type":"command_execution"}}`)
			os.Exit(0)
		}
		fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"Fix chat naming"}}`)
		fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":12,"cached_input_tokens":2,"output_tokens":3}}`)
	case "pi":
		fmt.Println(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Fix chat naming"}],"stopReason":"stop","usage":{"input":10,"output":3,"cacheRead":2}}}`)
	}
	os.Exit(0)
}

func TestTextAdapters(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "pi"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			self, _ := os.Executable()
			script := "#!/bin/sh\nexec '" + strings.ReplaceAll(self, "'", "'\"'\"'") + "' -test.run=^TestTextProcess$ -- \"$@\"\n"
			if err := os.WriteFile(filepath.Join(dir, kind), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("EXO_FAKE_TEXT", kind)
			record := filepath.Join(dir, "record")
			t.Setenv("EXO_FAKE_TEXT_RECORD", record)
			t.Setenv("ANTHROPIC_API_KEY", "")
			t.Setenv("PI_CODING_AGENT_DIR", dir)
			_ = os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"fake":{"type":"oauth"}}`), 0600)
			run := Kinds[kind].New(&fakeHost{})
			text, turn, err := run.Text(context.Background(), "fake/model", "Name a task.", "original prompt")
			if err != nil || text != "Fix chat naming" || turn.Input != 10 || turn.CacheRead != 2 || turn.Output != 3 || turn.Billing != BillingSubscription {
				t.Fatalf("text=%q usage=%+v err=%v", text, turn, err)
			}
			data, _ := os.ReadFile(record)
			var req struct {
				Args        []string
				Prompt, Dir string
			}
			if err := json.Unmarshal(data, &req); err != nil {
				t.Fatal(err)
			}
			if req.Prompt != "original prompt" || !strings.Contains(filepath.Base(req.Dir), "exo-text-") {
				t.Fatalf("request: %+v", req)
			}
			if _, err := os.Stat(req.Dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("scratch directory not removed: %v", err)
			}
			required := map[string][]string{
				"claude": {"--tools", "", "--strict-mcp-config", "--setting-sources", "--no-session-persistence"},
				"codex":  {"--ephemeral", "--ignore-user-config", "read-only", "features.shell_tool=false", "features.multi_agent=false", "features.apps=false"},
				"pi":     {"--no-session", "--no-tools", "--no-extensions", "--no-mcp", "--no-context-files"},
			}
			for _, flag := range required[kind] {
				if !slices.Contains(req.Args, flag) {
					t.Errorf("missing %q: %v", flag, req.Args)
				}
			}
			if _, _, err := run.Text(context.Background(), "fake/model", "", "FAIL"); err == nil || strings.Contains(err.Error(), "private-token") {
				t.Fatalf("unsafe or missing process error: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			if _, _, err := run.Text(ctx, "fake/model", "", "HOLD"); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("cancellation: %v", err)
			}
			if kind == "claude" {
				_, _, err := run.Text(context.Background(), "fake/model", "", "EXPIRED")
				if err == nil || err.Error() != "claude: Failed to authenticate: OAuth session expired" {
					t.Fatalf("failed run hid its reason: %v", err)
				}
			}
			if kind == "codex" {
				if _, _, err := run.Text(context.Background(), "fake/model", "", "TOOL"); err == nil {
					t.Fatal("tool activity accepted as text")
				}
			}
		})
	}
}
