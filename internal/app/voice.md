# Voice

exo can be used with no screen: a client that can listen and speak, such as a Siri Shortcut, posts
one utterance and reads the spoken answer back. exo carries no speech runtime; the phone does the
listening and the speaking, and exo only takes text and gives text.

## Routes

All three live under `/api/voice/` and accept the voice token as a bearer, or the normal sign-in.
Every answer is JSON `{kind, text, chat?, name?, project?}` with status 200, even for mistakes, since
a shortcut can speak a field but can't do much with an HTTP error. `kind` lets a client play a cue
instead of reading an acknowledgement; `text` is what to speak.

- `POST /api/voice/say` `{text, client?}` acts on one utterance for a client and says what happened.
- `GET /api/voice/next?client=&wait=` waits up to `wait` seconds (30 at most) for the next thing worth
  hearing, marks it heard, and makes its chat current. With nothing new it says so, or that the
  current chat is still working.
- `GET /api/voice/brief` sums up what needs a person and what is running.

## Vocabulary

Matching ignores case and punctuation. In order: stop or interrupt stops the current chat and
nothing else; yes, allow, approve and no, deny, reject answer the oldest harness approval the
current chat is blocked on, else its oldest held call; a number alone, "pick two" or "options one
and three" answers its proposal; "new chat on <project> <first message>" starts a chat, and with no
message waits for the next utterance to be it; "switch to <chat>" changes the current chat by its
name, title or "<project> <seat>"; "what's up" or status gives the brief; "where am I" names the
current chat; "next" is one `next` with no wait. Anything else is a reply to the current chat. A reply
to a working chat is refused with advice to stop it first, never queued.

## Model routing

Words the vocabulary doesn't know, and a new or switch whose name matches nothing, go to the Voice
navigation flow (`FlowVoice`, Settings → Models), a roster model like any small task. It gets the
projects and the open chats numbered with seat, project, status and title, and the utterance, and
answers one JSON intent: say, stop, allow, deny, pick, new, switch, brief, next, or answer, with a
chat number, project slug, picks and text. exo makes a named chat current and runs the intent through
the same handlers as a vocabulary match; answer speaks the model's text, for "which chats are open".
Exact commands never reach the model. Without a provider, or when the call fails or returns something
unreadable, the words go to the current chat as a reply, so the shortcut keeps working. The flow's
Try it reads an utterance without acting on it.

## Cursor

Each client, "phone" by default, has a cursor in `voice.json`: the current chat, a project waiting
for a first message, and the last item heard from each open chat. Words go to the current chat,
which is the chat the client last spoke to or heard from, else what most needs a person, else the open
chat that moved last. Hearing a reply, a check failure or an interruption marks the chat seen.

## What is read

Items follow the attention ranking: a blocked ask ("allow or deny?"), a held call, a proposal with
numbered options, a pause or failure, a finished chat's last reply. Replies are read with code, links
and markup removed and cut at a sentence end after about 700 characters. Spoken messages carry a
note telling the agent its reply will be read aloud, so it leads with plain sentences, and they are
labelled "by voice" in the chat.

## Token

The voice token is an HMAC of the API token with a generation counter, prefixed `voice.`, accepted
only under `/api/voice/`. Resetting bumps the counter without signing browsers out. The Remote access
panel shows it as text and QR with the shortcut recipe; `exo open --remote` prints it.
