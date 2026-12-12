# Request review

Everything that would wait on the person goes through the review stages in `review.go` first.
There are two ways in: harness asks, from `event`, and gateway calls held for approval, from
`callGateway`. Requests a harness allows under its own rules never reach exo and aren't covered.
A gateway call's stored arguments are what runs once approved; a tool's `Hold` may replace them to
pin what the card showed, as `approve` pins the work item's version for guide approvals.

## Rules

- Only `deliverAsk` and `deliverCall` add to a chat's asks or held calls, and only after the
  stages finish. `TestOnlyDeliveryAddsRequests` enforces this on the source.
- Review is the default. A request skips it only by a reason in `reviewExempt`; today that is a
  Codex request the harness lets exo decline but not accept. A shell ask matching a prefix the
  person allowed for the chat from an earlier card is answered before review and logged with
  source `chat`; that is the person's own earlier decision, not a stage. See `allowlist.go`.
- Stages run in order, each seeing the earlier stages' reviews. The first to allow ends the review
  and answers for the person. Stages never deny, and a stage that fails returns "unavailable", with
  the error as its reason, and passes the request on. The person is always the final stage.
- Each stage's review is logged to `tool_call_reviews` as it finishes, kept on the request as
  `model_reviews`, and shown on the card and, for approvals, in the transcript.

## Stages

Both stages get `requestDecision`'s question, whose definition of safe follows the request's
boundary (`safeQuestion`): a container is disposable, so only what leaves it or destroys committed
work is unsafe there; on the person's machine the working-directory rule holds.

1. `decision`: the decision flow's provider, approving at `approval.threshold`. 0 turns it off.
2. `second`: a roster model the person picks in Settings → Decisions, with its own threshold.
   It sees the same request plus the earlier stages' scores and reasons, framed as a note from a
   smaller first pass rather than a prior to match, and must give one sentence
   on what the request is expected to do and any major risks. The card shows that summary, and a
   review without one can't allow the request. Saving the roster
   refuses to remove the model while the stage is on, and a model that has gone fails as
   "unavailable".

Both run through `Choose`, so their calls count as decision flow usage.

## Timing

Harness asks are reviewed in the background and stay off the attention queue until the stages
finish. An ask the harness withdraws, or a turn that ends, expires it.

Gateway calls are held at once and the agent ends its turn. A call the stages approve arrives
decided. Calls still under review when the turn ends join the cards when their review finishes,
and replies wait until they have. Once every call is reviewed and decided, approved calls run and
the agent hears how they went. A failed or stopped turn expires calls still under review.

## Adding a stage

Append to `reviewStages` with a stable name (it keys the ledger) and an `On` switch, and add the
name's label to the card in `web/src/chat/chat.tsx`.
