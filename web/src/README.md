# src

`main.tsx` holds the whole app: routes and every view. `api.ts` has the API types and fetch helpers,
and `app.css` the styles. Keep colors as the tokens at the top of `app.css` so dark mode keeps working.

A new settings section is a component plus an entry in `settingsSections`, with its own Save and endpoint.
