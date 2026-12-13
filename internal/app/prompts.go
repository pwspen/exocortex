package app

// Everything exo tells agents is a registry of segments. Each editable one has
// a default in code; a global setting replaces it and a project can override
// the global. An empty value means the level below. Locked segments are built
// in code from project state, such as the check policy and the approved
// abstract, so editing can't remove them. Where each segment enters a chat is
// recorded here and shown on the Context settings page. See prompts.md.

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"exocortex/fields"
)

// Where a segment enters: the system prompt, a turn's message, a hook, a tool
// description, or exo's own model calls. Outside marks what the harness adds
// and exo doesn't control.
const (
	placeSystem  = "system"
	placeTurn    = "turn"
	placeHook    = "hook"
	placeTool    = "tool"
	placeModel   = "model"
	placeOutside = "outside"
)

// segment is one piece of text exo gives agents.
type segment struct {
	Key, Label, Help string
	// Text is the default. A locked segment has none; Lock says why it stays in code.
	Text string
	Lock string
	// Where it enters, one of the place constants.
	Where string
	// Global segments have no project override: they serve exo itself.
	Global bool
}

func (s segment) editable() bool { return s.Lock == "" && s.Where != placeOutside }

const (
	promptGuideSystem  = "guide_system"
	promptGuideRefill  = "guide_refill"
	promptWorkerStart  = "worker_start"
	promptWorkerResume = "worker_resume"

	promptHistory     = "agent_history"
	promptModes       = "agent_modes"
	promptCommitStyle = "commit_description"
	promptDocs        = "agent_docs"
	promptFolders     = "folder_guidance"
	promptCost        = "agent_cost"
	promptBrowser     = "agent_browser"
	promptPlots       = "agent_plots"
	promptHostRun     = "agent_host_run"
	promptChoices     = "agent_choices"

	promptProposeRequest = "propose_request"
	promptCodewordNote   = "codeword_note"
	promptVoiceNote      = "voice_note"
	promptCommitNudge    = "commit_nudge"

	promptToolQueue      = "tool_queue"
	promptToolQueueGuide = "tool_queue_guide"
	promptToolPropose    = "tool_propose"
	promptToolAsk        = "tool_ask"
	promptToolDone       = "tool_done"
	promptToolSearch     = "tool_search"
	promptToolReadChat   = "tool_read_chat"

	promptDecideSystem = "decide_system"
	promptVoiceRoute   = "voice_route_system"

	// Locked segments, built in code.
	partCheckPolicy      = "check_policy"
	partPrivateGoal      = "private_goal"
	partServices         = "services"
	partReadmeStack      = "readme_stack"
	partApprovedAbstract = "approved_abstract"
	partGuideContext     = "guide_context"
	partContextTray      = "context_tray"
	partUnansweredCalls  = "unanswered_calls"
	partPicked           = "picked"
	partReadmeHook       = "readme_hook"
	partVoiceRouteGuide  = "voice_route_guide"
	partHarness          = "harness"
)

// batchToken in the refill message stands for how many tasks to propose.
const batchToken = "{batch}"

const guidePrompt = "You are the project guide. Discuss priorities with the person, read project context as needed, " +
	"and propose a small batch of independent, commit-sized tasks with the exo queue tool. Each abstract must stand alone " +
	"and include the intended outcome, why it matters, and how to verify completion. Use the current project context " +
	"to avoid duplicating queued or recently completed work. Use exo search and read_chat for earlier decisions " +
	"and exo ask for clarification when needed. Work in conversation and leave code changes to workers. " +
	"Every queued task needs approval before a worker can start. When exo offers you the approve tool, you may " +
	"approve a task yourself, always with a note carrying the context the worker needs, and only for tasks whose " +
	"scope the person has discussed with you or that follow their stated priorities."

const guideRefillPrompt = "Using the goal stated in the project's README and our agreed priorities, propose up to " + batchToken + " tasks for human approval. If the goal or priorities are unclear, ask me."

const workerStartPrompt = "Implement the human-approved abstract below. Keep its scope; propose additional work separately. Commit completed work."

const workerResumePrompt = "Resume the existing approved task from its current worktree."

const commitDescriptionGuidance = "Scale commit description detail roughly with log(added + deleted lines): small edits can use a subject alone; larger changes should explain behavior, reasoning and validation without filler."

const folderGuidance = "When working in a folder, consult the applicable README and AGENTS.md guidance from the repository root down to that folder."

const browserGuide = "The project's web interface is its preview server: the preview task in its mise.toml, which must serve on $HOST:$PORT. exo runs it for this chat on the chat's own port and publishes it on the person's tailnet, so they see the same server from any of their devices. A web interface that needs more ports names them in exo.json under \"ports\", as variables like GRPC_PORT; exo reserves each per chat, sets it for the task and publishes it beside PORT. Use the exo preview tool to start, restart or stop it and to get its URLs; don't run the task yourself or pick ports. Inspect it with the Playwright MCP browser in this chat: the page, its console and network, or screenshots. When a page is worth the person's look, say so and give the URL the tool returned for them; it isn't on their machine, so never offer to open their browser."

const plotGuide = `To show the person a plot, write a JSON spec to a file ending in .plot.json in the worktree and embed it like an image, ![caption](path/name.plot.json); exo saves a copy in the chat and draws it with zoom, log/linear toggles and series you can hide. Spec: {"title":"…","kind":"line|points|bars","x":{"label":"…","log":false,"time":false,"values":[…]},"y":{"label":"…","log":false},"series":[{"name":"…","y":[…],"x":[…],"kind":"…"}]}. Series use their own x, else x.values, else indices; null y leaves a gap; time x is Unix seconds. Write it from any language; don't install a plotting library for this.`

const commitNudgeText = "You're implementing, so commit your work before ending the turn. " +
	"The commit runs exo's checks; fix anything they report rather than skipping them."

const codewordNote = "<note>Sent with the send codeword, so it may have been dictated: read past typos, " +
	"words that sound alike, and words that seem out of place, and go with the most likely meaning.</note>"

const voiceNote = "<note>Spoken, and your reply will be read aloud. It may hold dictation errors, so go with the most " +
	"likely meaning. Lead with two to four plain sentences that make sense when heard, with no code, paths, " +
	"links or markup; details can follow after a blank line.</note>"

const proposeRequest = "Propose 1–3 concrete plans now. Order them from a focused short-term change to progressively broader structural improvements; later options should subsume earlier ones where useful. Explain edit cost and tradeoffs, and identify your recommendation. Call exo propose and end the turn."

const mcpDone = "Shown to the person. End your turn now without writing anything more; their choice, and any note, arrives as your next message."

const decideSystem = "You make decisions about software work. Reply with JSON only."

const voiceRouteSystem = "You route spoken commands for exo, a tool that runs coding agents in chats, one chat per task, inside projects. " +
	"The person is speaking with no screen, so the words may hold dictation errors and sound-alike names. " +
	"Answer with one JSON object and nothing else."

// segments is the registry, in the order the Context page and the settings
// forms show them.
var segments = []segment{
	{Key: partHarness, Label: "Harness", Where: placeOutside,
		Lock: "The harness's own system prompt, built-in tools and any CLAUDE.md or AGENTS.md files are the agent's, not exo's."},
	{Key: promptHistory, Label: "Chat history tools", Where: placeSystem,
		Text: "Earlier chats are available through exo search and read_chat tools. Use them to find and read conversations; history is private SQLite storage, not repository files."},
	{Key: partCheckPolicy, Label: "Check policy", Where: placeSystem,
		Lock: "Built from the project's check policy, languages and limits, which its settings page edits. Sent again in a turn when it changes."},
	{Key: partPrivateGoal, Label: "Private goal", Where: placeSystem,
		Lock: "A project's goal lives in its README, which arrives in the README stack. This carries the private goal from the project's settings, for a repository whose README isn't the person's to edit, and is left out when there is none."},
	{Key: promptModes, Label: "Ideating and implementing", Where: placeSystem,
		Text: "Chats start out ideating, where you read and discuss but don't edit, and only the person switches to implementing. While implementing, commit your work before you end a turn."},
	{Key: promptCommitStyle, Label: "Commit description guidance", Where: placeSystem, Help: "Also closes the commit nudge.",
		Text: commitDescriptionGuidance},
	{Key: promptDocs, Label: "READMEs and topic documents", Where: placeSystem,
		Text: "Keep READMEs limited to durable purpose, boundaries and rules; edit them only when those change, not because code changed. Put feature behavior in separate topic documents linked from the nearest README, and read only the topics relevant to your task. Use the generated file map rather than handwritten inventories. Group files by cohesive responsibility, keep implementation, tests and topic docs close, and extract folders or packages when they have clear ownership and dependency boundaries; avoid catch-all files and unrelated features sharing one document."},
	{Key: promptFolders, Label: "Folder guidance", Where: placeSystem, Help: "In both the worker and the guide system prompt.",
		Text: folderGuidance},
	{Key: promptCost, Label: "Context cost", Where: placeSystem,
		Text: "Everything you read stays in context and is paid for again on every later step, so grep first and read large files in sections. " +
			"Don't start a subagent for a lookup a few searches can answer, since it starts with no context and re-reads what you already have."},
	{Key: promptBrowser, Label: "Preview and browser", Where: placeSystem, Text: browserGuide},
	{Key: partServices, Label: "Project services", Where: placeSystem,
		Lock: "Names the long-lived services the project's exo.json declares and the service tool that runs them; left out when it declares none."},
	{Key: promptPlots, Label: "Plots", Where: placeSystem, Text: plotGuide},
	{Key: promptHostRun, Label: "Commands on Home's machine", Where: placeSystem,
		Text: "In a container, exo's host_run tool asks the person to run a script on Home, the machine exo runs on, for what only it can do, such as its own tools and SDKs. Each call waits for their approval, so use it rarely and put everything in one script."},
	{Key: promptChoices, Label: "Offering choices", Where: placeSystem,
		Text: "To offer the person a choice, use exo's tools: propose for plans to implement, where picking one switches the chat to implementing it, and ask for clarifying questions. " +
			"Don't use your harness's own question or plan-approval tools. Give 1-3 plans or 1-5 clarification options, only as many as are really distinct. Order multiple plans along the short-term fix to long-term structural improvement spectrum, with broader options building on earlier ones; explain edit cost and mark the recommendation. " +
			"Keep the total writing about the same whatever the count: a single option gets about three paragraphs, five get a couple of sentences each. " +
			"Use exo queue to propose self-contained future work when a prerequisite displaces the original goal or the person explicitly defers it. Queue requests require human approval; they never authorize a new scope. Unlike ask/propose, queue does not end the turn: continue only within your existing approved scope. " +
			"End your turn right after ask or propose. The person's picks arrive as your next message, maybe with a note; where the note and an option disagree, follow the note."},
	{Key: partReadmeStack, Label: "README stack", Where: placeSystem,
		Lock: "The README of each folder from the repository root down to the project folder, read when the chat starts. Other folders arrive through the file-access hook."},
	{Key: promptGuideSystem, Label: "Guide system prompt", Where: placeSystem, Text: guidePrompt,
		Help: "Opens every guide chat, before exo's folder guidance and check policy."},

	{Key: promptWorkerStart, Label: "Worker start message", Where: placeTurn, Text: workerStartPrompt,
		Help: "Opens a worker chat for approved work. The approved abstract follows it."},
	{Key: partApprovedAbstract, Label: "Approved abstract", Where: placeTurn,
		Lock: "The task's abstract, framed as the scope to continue within, on every later worker turn."},
	{Key: promptWorkerResume, Label: "Worker resume message", Where: placeTurn, Text: workerResumePrompt,
		Help: "Sent when dispatch resumes an approved task after a pause, such as for quota."},
	{Key: partGuideContext, Label: "Guide project context", Where: placeTurn,
		Lock: "Recent commits, open work and recent human decisions for the project, built fresh each guide turn."},
	{Key: promptGuideRefill, Label: "Guide refill message", Where: placeTurn, Text: guideRefillPrompt,
		Help: "Sent when automatic dispatch asks the guide to fill the queue. " + batchToken + " stands for how many tasks to propose."},
	{Key: partContextTray, Label: "Attached context", Where: placeTurn,
		Lock: "Files and file maps the person attaches to a message, read as they are at that moment."},
	{Key: partUnansweredCalls, Label: "Unanswered calls", Where: placeTurn,
		Lock: "Names what the agent held for approval that the person replied past without answering."},
	{Key: promptCodewordNote, Label: "Codeword note", Where: placeTurn, Text: codewordNote,
		Help: "Precedes a message sent with the send codeword."},
	{Key: promptVoiceNote, Label: "Voice note", Where: placeTurn, Text: voiceNote,
		Help: "Precedes a message spoken through the voice route."},
	{Key: partPicked, Label: "Picked options", Where: placeTurn,
		Lock: "Each option the person picked from a proposal, with its detail, before their own words."},
	{Key: promptProposeRequest, Label: "Propose request", Where: placeTurn, Text: proposeRequest,
		Help: "Precedes the person's words when they press Propose."},

	{Key: partReadmeHook, Label: "README hook", Where: placeHook,
		Lock: "The first time an agent touches a folder, its README stack arrives through the file-access hook, which runs without loading settings."},
	{Key: promptCommitNudge, Label: "Commit nudge", Where: placeHook, Text: commitNudgeText,
		Help: "Sends an implementing agent back to commit when it ends a turn with work outstanding, from the stop hook or exo itself. The commit description guidance follows it; the stop hook reads the global text."},

	{Key: promptToolQueue, Label: "queue tool", Where: placeTool,
		Text: "Propose future work when a prerequisite displaces the original goal or the person clearly defers it. Give a title and a self-contained abstract: intended outcome, why, decisions and any blocker. Saves a pending human approval request linked to this chat immediately. This never approves work or starts a chat. Unlike ask/propose, continue your turn within its already approved scope."},
	{Key: promptToolQueueGuide, Label: "queue tool, for guides", Where: placeTool,
		Text: "File a commit-sized project task for human approval. Give a title and a self-contained abstract with the intended outcome, motivation and acceptance criteria."},
	{Key: promptToolPropose, Label: "propose tool", Where: placeTool, Help: "Guides don't get this tool.",
		Text: "Offer the person 1-3 plans, ordered from a focused fix to broader structural improvements, to implement and end your turn. Picking one or more switches the chat to implementing. " +
			"Their pick, and any note, arrives as your next message."},
	{Key: promptToolAsk, Label: "ask tool", Where: placeTool,
		Text: "Ask the person a clarifying question with 1-5 options and end your turn. It doesn't change the mode. " +
			"Their pick, and any note, arrives as your next message."},
	{Key: promptToolDone, Label: "Reply to ask and propose", Where: placeTool, Text: mcpDone,
		Help: "The tool result, followed by the proposal's id."},
	{Key: promptToolSearch, Label: "search tool", Where: placeTool,
		Text: "Search this project's past exo chats by keyword, to find earlier decisions, fixes and discussions. " +
			"Returns chats with snippets and references for read_chat. Filters also work without keywords."},
	{Key: promptToolReadChat, Label: "read_chat tool", Where: placeTool,
		Text: "Read a private exo conversation by search result ID/ref or source commit hash. Returns ordered messages and a next offset; use it to continue reading."},

	{Key: promptDecideSystem, Label: "Decision by a chat model", Where: placeModel, Global: true, Text: decideSystem,
		Help: "System prompt when a roster chat model, not a decision model, judges a request."},
	{Key: promptVoiceRoute, Label: "Voice routing", Where: placeModel, Global: true, Text: voiceRouteSystem,
		Help: "System prompt for the model that reads unmatched spoken commands."},
	{Key: partVoiceRouteGuide, Label: "Voice routing intents", Where: placeModel, Global: true,
		Lock: "Names the intents and JSON fields exo parses, so it stays with the parser."},
}

// segmentByKey finds a segment; the zero segment for an unknown key.
func segmentByKey(key string) segment {
	i := slices.IndexFunc(segments, func(s segment) bool { return s.Key == key })
	if i < 0 {
		return segment{}
	}
	return segments[i]
}

// promptFields are the editable segments as settings fields, each default as
// placeholder. Project forms leave out the global ones.
func promptFields(project bool) []fields.Field {
	var out []fields.Field
	for _, s := range segments {
		if !s.editable() || (project && s.Global) {
			continue
		}
		out = append(out, fields.Field{Key: s.Key, Label: s.Label, Kind: fields.Multiline, Placeholder: s.Text, Help: s.Help})
	}
	return out
}

const promptsHelp = "What exo tells agents, beyond what the harness adds itself. An empty field uses the default shown. " +
	"A project can override these on its settings page. The approved abstract, check policy, README stack and " +
	"the project context are added by exo outside these texts, and queued work still needs approval. " +
	"Edits reach chats that start afterwards."

var rolePrompts = promptFields(false)

var promptsSection = fields.Section{Help: promptsHelp, Fields: rolePrompts}

var projectPromptsSection = fields.Section{Help: "Overrides for this project. An empty field uses the global text shown.",
	Fields: promptFields(true)}

func promptDefault(key string) string { return segmentByKey(key).Text }

// promptText is the text for key: the project's, else the global one, else the
// default. Global segments ignore the project.
func promptText(global map[string]string, p Project, key string) string {
	if text := p.Prompts[key]; text != "" && !segmentByKey(key).Global {
		return text
	}
	if text := global[key]; text != "" {
		return text
	}
	return promptDefault(key)
}

func (a *App) rolePrompt(p Project, key string) string {
	a.mu.RLock()
	global := a.cfg.Prompts
	a.mu.RUnlock()
	return promptText(global, p, key)
}

// assemble joins segments in order with blank lines. Locked keys take their
// text from built, and are left out when it has none.
func (a *App) assemble(p Project, keys []string, built map[string]string) string {
	var parts []string
	for _, key := range keys {
		text, ok := built[key]
		if !ok && segmentByKey(key).editable() {
			text = a.rolePrompt(p, key)
		}
		if text = strings.TrimSpace(text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// workerSystemKeys is the worker system prompt in order; the README stack follows.
var workerSystemKeys = []string{promptHistory, partCheckPolicy, partPrivateGoal, promptModes, promptCommitStyle, promptDocs, promptFolders,
	promptCost, promptBrowser, partServices, promptPlots, promptHostRun, promptChoices}

// guideSystemKeys is the guide system prompt in order; the README stack follows.
var guideSystemKeys = []string{promptGuideSystem, promptFolders, partCheckPolicy, partPrivateGoal}

// agentGuide is the briefing every agent gets about how exo works, with the
// project's check policy in it.
func (a *App) agentGuide(p Project, checkPolicy string) string {
	return a.assemble(p, workerSystemKeys, map[string]string{partCheckPolicy: checkPolicy, partPrivateGoal: privateGoalText(p)})
}

// systemPrompt is a chat's whole system prompt: the role's briefing, then the
// README stack.
func (a *App) systemPrompt(c Chat, p Project, checkPolicy, stack string) string {
	keys := workerSystemKeys
	if c.Role == roleGuide {
		keys = guideSystemKeys
	}
	return a.assemble(p, append(slices.Clone(keys), partReadmeStack),
		map[string]string{partCheckPolicy: checkPolicy, partPrivateGoal: privateGoalText(p), partReadmeStack: stack,
			partServices: servicesText(p)})
}

// servicesText tells a worker which services the project declares, when any.
func servicesText(p Project) string {
	specs, err := projectServiceSpecs(p)
	if err != nil || len(specs) == 0 {
		return ""
	}
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name + " (task " + s.task() + ")"
	}
	return "The project's exo.json declares long-lived services: " + strings.Join(names, ", ") +
		". exo runs them on Home from the merged " + p.Base + " as systemd user units on fixed ports and restarts them after a merge; " +
		"they are what the person uses, apart from this chat's preview. The exo service tool starts, stops, restarts, reports or reads the logs of one."
}

// commitNudge is the stop-hook message with the commit description guidance.
func (a *App) commitNudge(p Project) string {
	return a.assemble(p, []string{promptCommitNudge, promptCommitStyle}, nil)
}

// hookCommitNudge is the nudge for the stop hook, which runs outside the app:
// it reads only the global texts, since a worktree can belong to several
// nested projects.
func hookCommitNudge() string {
	cfg, _ := readConfig()
	return promptText(cfg.Prompts, Project{}, promptCommitNudge) + " " + promptText(cfg.Prompts, Project{}, promptCommitStyle)
}

// refillMessage fills the batch size into the guide refill prompt.
func refillMessage(text string, batch int) string {
	return strings.ReplaceAll(text, batchToken, strconv.Itoa(batch))
}

// promptValues keeps the non-empty checked values, so an emptied field falls back.
func promptValues(values map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range values {
		if s, _ := v.(string); s != "" {
			out[k] = s
		}
	}
	return out
}

func (a *App) setPrompts(values map[string]any) error {
	prompts := promptValues(values)
	if err := updateConfig(func(c *Config) { c.Prompts = prompts }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Prompts = prompts
	a.mu.Unlock()
	return nil
}

// ProjectPrompts is a project's overrides as a settings form, each placeholder
// being what the project gets without one.
func (a *App) ProjectPrompts(slug string) (SettingsView, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return SettingsView{}, errors.New("no such project")
	}
	s := projectPromptsSection
	s.Fields = slices.Clone(s.Fields)
	for i := range s.Fields {
		s.Fields[i].Placeholder = a.rolePrompt(Project{}, s.Fields[i].Key)
	}
	return SettingsView{s, s.Values(p.Prompts)}, nil
}

func (a *App) SetProjectPrompts(slug string, values map[string]any) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	clean, err := projectPromptsSection.Check(values)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(q Project) bool { return q.Slug == slug })
	if i < 0 {
		return fmt.Errorf("no project %q", slug)
	}
	a.projects[i].Prompts = promptValues(clean)
	if len(a.projects[i].Prompts) == 0 {
		a.projects[i].Prompts = nil
	}
	return saveProjects(a.projects)
}

func clonePrompts(m map[string]string) map[string]string {
	if len(m) == 0 {
		return map[string]string{}
	}
	return maps.Clone(m)
}
