# shared

API contracts, focused routing/state/event/formatting helpers and reusable display components.
Keep imports explicit. Features may depend on shared; shared modules never import feature views.
A helper belongs here when multiple features need the same behavior, with a specific module owner.
Shared style classes and dark-mode color tokens live in base.css.
