# Commands on Home's machine

`host_run` lets an agent whose chat runs in a container ask to run a shell script on Home, the
machine exo runs on, for what the container can't do: that machine's own toolchains such as `swiftc`
or `xcodebuild` on a Mac, its hardware, keychain, launchd or system permission prompts, and
looking at what the container can't see, like the project's main checkout. Home is normally a
server box apart from the person's laptop, so the tool is about Home's machine, not theirs. The
description says so and discourages builds and tests, which the container does itself; it doesn't
forbid git, since a read-only look at Home's checkout is routine and the review stages approve it
like any other read. Chats that already run on Home's machine aren't offered it.

## Every call is reviewed

The tool is a gateway tool (see `gateway.go`) whose policy may only be approve or hidden. Settings
refuse anything else, and a config edited by hand to allow it is ignored. The gateway requires a per-call decision even when the harness permits invocation. Each call ends the agent's turn and goes
through the review stages (see [review](review.md)), which may approve it. Otherwise it waits on a
card showing the agent's reason, the folder and the full script. When the script names files in the
worktree, or project runners like `make` or `npm`, the card warns that it runs code the agent can
edit and whose contents the card doesn't show. The tool's description and the agent guide ask
agents to use it rarely, to put all the work in one script, and to write that script out in full.

## Running

Once every call held in the turn is reviewed and decided, approved calls run in the background so the click
returns at once. They run in order with `$SHELL -lc` in the chat's project folder in its worktree,
which is at the same path inside the container. Each runs in its own process group, which is killed
at the time limit: the agent's `timeout_minutes`, capped by the "One approved command on this
machine" limit in settings. The agent gets the exit code and the last 20 KB of combined output.
While calls run, the card says so and replies are refused, so the agent can't start a turn before it
hears back. If exo stops mid-run, it records the execution as interrupted.

## Log

Every held gateway call, from any integration, gets a row in the `tool_calls` table of the history
database: the chat, tool, title and arguments when held, then the decision, and the result or error
when it finishes. Times are Unix milliseconds. Arguments and results are redacted like chat history.
Rows outlive their chat. For example:

```sql
SELECT datetime(held/1000,'unixepoch'), decision, json_extract(args,'$.command'), result
FROM tool_calls WHERE tool='host_run' ORDER BY held DESC;
```
