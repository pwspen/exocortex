# src

Preact features and the browser application shell. Keep views, their styles and behavior docs in
the owning feature folder; use the generated file map to locate source.
The app folder composes features. Shared modules have specific responsibilities and multiple callers;
do not add a catch-all utility module or cross-feature re-export index.

Styles go beside their .tsx; shared classes and color tokens belong in shared/base.css.
Nest view selectors under their own class. Import base styles first so bundle order stays correct.
Keep derived state in exported pure functions and exercise it directly in web/test.mjs.
Component tests use named hook-state helpers there; update the helper when hook order changes.
Read the owning folder's linked behavior documents before changing that feature.
