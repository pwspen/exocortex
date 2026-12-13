# Live events

Open pages hold one server-sent event stream, `/api/events`. A chat event carries only what changed,
so a long turn costs about as much to stream as it produces, rather than resending the whole message on
every token.

## Chat events

Each chat numbers its events with `seq`. An event can carry:

- `chat`: the whole chat, only when something about it changed. An agent's output alone doesn't send it.
- `phase`: what the model is producing while the chat works, when it changed. An empty `kind` means none.
  It isn't saved or part of `chat`; `GET /api/chats/{id}` returns it beside the chat.
- `count`: how many messages the chat has once the event applies.
- `msgs`: changes by message index. A change is either a whole message, or text appended to the end of a
  message the page has plus the tools that started or finished, by position.

The server keeps what it last sent for each chat, which is the chat's message count and a copy of its last
message, and diffs against that. Only the end of a chat changes, so the diff is a prefix check on one
message's text and a comparison of its tools. Anything other than growth, like rewritten text or messages
taken back, sends the message whole.

An agent's output is batched every 100ms; every other change sends at once, along with anything batched.
`GET /api/chats/{id}` sends what's batched first and returns the chat with its `seq`, so a page applies
only the events after it.

## Staying correct

A page applies a chat's events in `seq` order. An event it already has is ignored. When it finds a gap,
or a change that doesn't fit what it holds, it refetches the chat rather than guessing. Events that arrive
during a fetch are queued and applied to its result.

A page that falls `hubBuffer` events behind is disconnected instead of skipped. Its stream reconnects within
a second, and on reconnect the page reloads its state and every open chat.

The page reloads `/api/state` at most every 250ms for events that change a chat, never for output alone.
Waiting for a quiet moment instead would never reload while any chat streams.

Ended chats release their message caches after successful persistence and cleanup. Metadata-only
events keep the saved message count and send no message deltas. Reading an ended chat loads its
messages for that response without caching them; reopening restores the live cache before events.

## Work events

`{"tasks":true}` refreshes work rows on the project Overview and in source chats. Creating or
deciding a request sends this event immediately; turn completion and close/merge send it so
derived lanes move. It never invalidates unrelated project data. Reconnect refetches work.

## Previews

`{"preview":{"chat":…,"project":…,"url":…}}` is sent once each time a chat's preview server comes up,
beside the chat event that carries its new state. A device whose browser setting wants tabs opens one
for the URL; the others ignore it. See [preview servers](../../docs/preview.md).

## Services

A project service that changes state, by a button, the agent's tool, a merge or its port starting or
stopping to answer, sends `{"projects":true}`, so the project page reads its services again with the
rest of its detail. See [project services](../../docs/services.md).

## GPU rentals

`{"runpod":true}` refreshes application state when a rental changes or exo refreshes spending.
The sidebar reads the rolling estimate from `/api/state`.
