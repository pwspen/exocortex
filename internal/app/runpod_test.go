package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"exocortex/internal/jsonfile"
)

type fakeSky struct {
	spent      float64
	launchID   string
	clusters   []skyCluster
	operations []string
	downFails  bool
}

func (f *fakeSky) run(key string, _ time.Duration, args ...string) ([]byte, error) {
	f.operations = append(f.operations, strings.Join(args, " "))
	if args[0] != "catalog" && key != "rp-key" {
		return nil, errors.New("missing RunPod key")
	}
	switch args[0] {
	case "catalog":
		return []byte(`[{"instance":"1x_RTX4090_SECURE","gpu":"RTX4090","count":1,"vram":24,"rate":0.69}]`), nil
	case "status":
		return json.Marshal(append([]skyCluster{}, f.clusters...))
	case "cost-report":
		now := time.Now().Unix()
		return json.Marshal([]skyCost{{Name: "exo-closed", TotalCost: f.spent, Duration: 3600, Intervals: [][2]int64{{now - 3600, now}}}})
	case "launch":
		f.launchID = args[slices.Index(args, "--cluster")+1]
		f.clusters = append(f.clusters, skyCluster{Name: f.launchID, Status: "UP"})
	case "api":
		if args[1] == "status" {
			return json.Marshal([]map[string]string{
				{"request_id": "pending-launch", "name": "sky.launch", "cluster_name": f.launchID},
				{"request_id": "other-launch", "name": "sky.launch", "cluster_name": "exo-other"},
			})
		}
	case "down":
		if !f.downFails {
			f.clusters = slices.DeleteFunc(f.clusters, func(c skyCluster) bool { return c.Name == args[2] })
		}
	case "shutdown":
	default:
		return nil, fmt.Errorf("unexpected command %v", args)
	}
	return nil, nil
}

func runpodApp(t *testing.T) (*App, *fakeSky, sendRunner) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	fake := &fakeSky{spent: 1}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rp-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v2/pods" {
			http.Error(w, "unexpected request", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	old := runpodAPI
	runpodAPI = srv.URL
	t.Cleanup(func() { runpodAPI = old })
	if err := saveSecret(runpodSecret, "rp-key"); err != nil {
		t.Fatal(err)
	}
	run := sendRunner{sent: make(chan string, 4)}
	a := &App{cfg: defaultConfig(), chats: map[string]*Chat{"c": {ID: "c", Agent: "fake", Status: StatusIdle}},
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run}, hub: &Hub{}}
	a.runpod.command = fake.run
	return a, fake, run
}

func callTool(t *testing.T, a *App, tool, args string) (string, bool) {
	t.Helper()
	res, _ := a.mcpCall("", "tools/call", json.RawMessage(`{"name":"`+tool+`","arguments":`+args+`}`))
	m := res.(map[string]any)
	return m["content"].([]any)[0].(map[string]any)["text"].(string), m["isError"].(bool)
}

func TestDecideWaitsForEveryCall(t *testing.T) {
	a, _, run := runpodApp(t)
	a.chats["c"].Calls = []Call{{ID: "1", Tool: "sky_down", Title: "a"}, {ID: "2", Tool: "sky_down", Title: "b"}}
	if err := a.Decide("c", "1", false); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-run.sent:
		t.Fatalf("the agent hears back once both are decided, got %q", got)
	default:
	}
	if err := a.Decide("c", "2", false); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; !strings.HasSuffix(got, "\n\nThe person declined a.\n\nThe person declined b.") {
		t.Fatalf("got %q", got)
	}
	if c, _ := a.chat("c"); len(c.Calls) != 0 {
		t.Fatal("decided calls are cleared")
	}
	if got := unansweredCalls([]Call{{Title: "x", Decision: "approve"}, {Title: "y"}}); !strings.Contains(got, ": y.") {
		t.Fatalf("got %q", got)
	}
}

func TestToolPolicies(t *testing.T) {
	a, _, _ := runpodApp(t)
	if err := a.SetToolPolicy("sky_launch", PolicyAllow); err == nil {
		t.Fatal("a paid launch must require an approval in exo")
	}
	if err := a.SetToolPolicy("sky_gpus", "nonsense"); err == nil {
		t.Fatal("an unknown policy is refused")
	}
	if err := a.SetToolPolicy("sky_down", PolicyHidden); err != nil {
		t.Fatal(err)
	}
	if err := a.SetToolPolicy("sky_gpus", PolicyPrompt); err != nil {
		t.Fatal(err)
	}
	for _, tool := range a.gatewayList("c") {
		if tool["name"] == "sky_down" {
			t.Fatal("a hidden tool isn't offered")
		}
	}
	if _, isErr := callTool(t, a, "sky_down", `{"pod":"x"}`); !isErr {
		t.Fatal("a hidden tool can't be called")
	}
	if allowed := a.harnessAllowed(); allowed["sky_gpus"] {
		t.Fatal("a prompt tool is left to the harness")
	}
	cfg, err := loadConfig()
	if err != nil || cfg.ToolPolicies["sky_down"] != PolicyHidden {
		t.Fatalf("the policy should be saved, got %v %v", cfg.ToolPolicies, err)
	}
	if err := a.SetToolPolicy("sky_down", PolicyAllow); err != nil || a.cfg.ToolPolicies["sky_down"] != "" {
		t.Fatal("setting the default clears the override")
	}
	if err := saveSecret(runpodSecret, ""); err != nil || len(a.gatewayList("c")) != 1 || a.runpodMeter() != nil {
		t.Fatal("removing the key turns paid tools off and keeps the public catalog")
	}
}

func TestGuardRefusesPagesOnMCP(t *testing.T) {
	a := &App{}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	r := httptest.NewRequest("POST", "http://127.0.0.1:7777/mcp", strings.NewReader("{}"))
	r.Header.Set("Origin", "http://127.0.0.1:7777")
	w := httptest.NewRecorder()
	a.guard(ok).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a browser request to the gateway is refused, got %d", w.Code)
	}
	r.Header.Del("Origin")
	w = httptest.NewRecorder()
	a.guard(ok).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("an agent's MCP client gets through, got %d", w.Code)
	}
}

func TestDurText(t *testing.T) {
	for h, want := range map[float64]string{4: "4h", 1.5: "1h 30m", 0.75: "45m"} {
		if got := hoursText(h); got != want {
			t.Errorf("%g: got %q, want %q", h, got, want)
		}
	}
}

func TestSkyLaunchApprovalRechecksAndRestartTerminates(t *testing.T) {
	a, fake, _ := runpodApp(t)
	args := json.RawMessage(`{"gpu":"RTX4090","hours":1,"purpose":"Train a test model"}`)
	hold := func() (Call, error) {
		result, err := a.callGateway("c", "sky_launch", args)
		if err != nil {
			return Call{}, err
		}
		calls := a.held.claim(Msg{Tools: []Tool{{Output: result}}}, callRef)
		if len(calls) != 1 || !strings.Contains(calls[0].Detail, "$0.69/h") || fake.launchID != "" {
			t.Fatalf("expected one approval and no launch, got %v (%q)", calls, fake.launchID)
		}
		return calls[0], nil
	}
	call, err := hold()
	if err != nil {
		t.Fatal(err)
	}
	fake.spent = a.cfg.RunPod.DailyCap
	if _, err := a.runCall("c", call); err == nil || !strings.Contains(err.Error(), "past 24 hours") {
		t.Fatalf("approved launch should refresh spending, got %v", err)
	}
	if _, err := hold(); err == nil || fake.launchID != "" {
		t.Fatalf("cap should also prevent holding a launch, got %v", err)
	}
	fake.spent = 1
	call, err = hold()
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.runCall("c", call)
	if err != nil || !strings.Contains(result, "ssh "+fake.launchID) || !strings.HasPrefix(fake.launchID, "exo-c-") {
		t.Fatalf("launch result %q, err %v", result, err)
	}
	launch := strings.Join(fake.operations, "\n")
	for _, flag := range []string{"--infra runpod", "--instance-type 1x_RTX4090_SECURE", "--image-id docker:", "--disk-size 40"} {
		if !strings.Contains(launch, flag) {
			t.Errorf("launch missing %s", flag)
		}
	}

	// A restart reloads the saved cluster before refreshing or expiring chats.
	restarted := &App{cfg: a.cfg}
	restarted.runpod.command = fake.run
	pod, ok := restarted.runpod.get(fake.launchID)
	if !ok || !restarted.runpod.renting("c") {
		t.Fatalf("saved rental lost after restart: %+v", pod)
	}
	restarted.checkPods(time.UnixMilli(pod.Ends + 1))
	if restarted.runpod.renting("c") || len(fake.clusters) != 0 {
		t.Fatal("missed deadline should terminate the cluster after restart")
	}
	log := strings.Join(fake.operations, "\n")
	if !strings.Contains(log, "api cancel pending-launch\ndown --yes "+pod.ID) || !strings.HasSuffix(log, "shutdown") {
		t.Fatalf("expected pending request cancellation before down and server shutdown, got %s", log)
	}
}

func TestSkyDownRetainsFailedTermination(t *testing.T) {
	a, fake, _ := runpodApp(t)
	fake.clusters = []skyCluster{{Name: "exo-test", Status: "UP"}}
	fake.downFails = true
	if err := a.runpod.update(func([]RentedPod) []RentedPod {
		return []RentedPod{{ID: "exo-test", Sky: true}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.StopPod("exo-test"); err == nil || len(a.runpod.list()) != 1 {
		t.Fatalf("down reported success with a live cluster: %v", err)
	}
	if err := a.SetRunPodKey(""); err == nil {
		t.Fatal("can't disable the key while it is needed for cleanup")
	}
}

func TestSkySettingsSurfaceOldPodsWithoutManagingThem(t *testing.T) {
	a, fake, _ := runpodApp(t)
	if err := validateRunPodKey("rp-key"); err != nil {
		t.Fatal(err)
	}
	if err := validateRunPodKey("invalid"); err == nil {
		t.Fatal("accepted an invalid key")
	}
	old := RentedPod{ID: "old-pod", Chat: "c"}
	if err := jsonfile.Write(runpodPath(), []RentedPod{old}); err != nil {
		t.Fatal(err)
	}
	a.checkPods(time.Now())
	if a.runpod.renting("c") || slices.ContainsFunc(fake.operations, func(op string) bool { return strings.HasPrefix(op, "down ") }) {
		t.Fatal("exo treated an old pod as a SkyPilot rental")
	}
	if got := a.runpodSettings().LegacyPods; !slices.Equal(got, []string{old.ID}) {
		t.Fatalf("settings show old pods %v", got)
	}
	cluster := RentedPod{ID: "exo-test", Sky: true}
	if err := a.runpod.update(func(pods []RentedPod) []RentedPod { return append(pods, cluster) }); err != nil {
		t.Fatal(err)
	}
	var saved []RentedPod
	if err := jsonfile.Read(runpodPath(), &saved); err != nil || !slices.Equal(saved, []RentedPod{cluster, old}) {
		t.Fatalf("saving a SkyPilot rental lost the old record: %v, %v", saved, err)
	}
}

func TestSkySpendClipsToRollingWindow(t *testing.T) {
	now := time.Unix(100000, 0)
	n := now.Unix()
	cost := []skyCost{
		{TotalCost: 4, Duration: 2 * 3600, Intervals: [][2]int64{{n - 25*3600, n - 23*3600}}},
		{TotalCost: 2, Duration: 3600, Intervals: [][2]int64{{n - 3600, 0}}},
		{TotalCost: 2, Duration: 3600, Intervals: [][2]int64{{n - 26*3600, n - 25*3600}}},
	}
	if got := skySpend(cost, now); got != 4 {
		t.Fatalf("window spend = %g, want 4", got)
	}
}
