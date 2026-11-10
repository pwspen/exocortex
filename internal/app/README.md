# app

Application orchestration, HTTP routes, CLI dispatch and the Host implementation for agent adapters.
Only Main is needed by the root command. Keep application state and lifecycle decisions here;
reusable mechanisms belong in sibling internal packages with explicit inputs and no app dependency.
App construction loads state and dependencies; managed workspace provisioning belongs to explicit server startup.

The core reaches adapters through Runner and Kind; adapters reach it through Host.
Tests use an isolated EXO_HOME and fake services; never invoke a real agent.
The embedded allowlist and headless browser script live beside their consumers here.
Read [preview guidance](../../docs/preview.md) for preview and image changes.
Read [live events](events.md) before changing what pages are sent or how they stay in sync.
