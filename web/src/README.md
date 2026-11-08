# src

Preact views and browser-side behavior. One file per view, with a sibling stylesheet.
Use the generated file map for filenames and symbols.

Styles go beside their `.tsx`; shared classes belong in `base.css`. Nest view selectors under their own
class (`.runbar .doing`, not `.doing`). esbuild bundles imported files into `dist/app.css` in import order, base first.
Put derived state, like what the run bar shows or whether a draft can send, in an exported pure
function (`runState`, `canSend`) and test that function directly in `test.mjs`. Tests that render a
component pass hook state through the named helpers there (`composerState`, …), which own the hook order.
If you add or reorder a `useState` call, update its helper.
Keep colors as the tokens at the top of `base.css` so dark mode keeps working. A flat settings section is
descriptors in `settings.go` (see `fields/`) and a `FieldsSection` entry in `settingsSections`, not
a new component. Only a section that needs its own interaction gets a component and endpoint.

Read the relevant topic before changing its behavior:

- [Chat](chat.md): approvals, effort, messages, layout and keyboard actions.
- [Dictation](dictation.md): shortcut targeting and transcription lifecycle.
- [History](history.md): project navigation, commit lists and chart behavior.
- [Usage](usage.md): quota windows and rolling expiry.
