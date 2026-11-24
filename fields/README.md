# fields

Descriptors for flat settings: each `Field` has a key, label, help, a kind (number, text or
bool) and its bounds. The server sends a `Section` to the settings page, which draws the form from it
(`web/src/settings/fields.tsx`), and checks what the form saves against the same `Section`.

Rules:

- `number` accepts whole numbers; `decimal` accepts finite fractional numbers with the same bounds.
- `multiline` is text drawn as a box of several lines, checked like `text`, for prompts and notes.

- A settings section made only of such fields is descriptors, not a new component. Register it in
  `internal/app/settings.go`. An agent declares its own in its `agent.Kind`.
- Keys match the json tags of the config struct the section fills, so `Values` and `Into` convert.
- Rules between fields, like one number not exceeding another, stay in the section's save function.
- This package imports nothing of exo's, so the core and `agent/` can both use it.
