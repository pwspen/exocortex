# File structure

## General placement rules

Group by responsibility and dependency direction. Put a change beside the feature that owns it,
with its tests and detailed documentation. A new feature should not require editing a shared
inventory or appending unrelated behavior to a folder README.

Create a folder when a cohesive feature has several files and a clear owner. In languages where
folders define packages, establish a narrow interface and acyclic dependencies before moving code.
Avoid generic helpers, catch-all modules, one-file folders and folders based only on file extension.
Extract genuinely shared code after multiple callers need the same abstraction.

Each folder holding files needs a short README describing its purpose, boundaries and durable rules.
Link relevant topic documents there; read those on demand. Change a README only when its guidance
changes. Generated file maps supply filenames and symbols; do not duplicate them in prose tables.
Feature documents should be independently editable: split topics that attract unrelated changes.

## This repository

The root main.go is a small command entry point calling internal/app.Main, preserving go build .
and go run . Application state, lifecycle, HTTP and CLI orchestration live in internal/app.
Its sibling packages own dependency policy, secret redaction and private JSON storage. They receive
paths and policy data explicitly and never import app. Agent drivers and settings descriptors keep
their existing independent agent/ and fields/ boundaries.

web/src/app composes the browser application. Views, styles and topic docs live together under
chat, projects, settings, speech, tasks, search and usage. Shared API contracts and focused helpers
live in web/src/shared, which never imports a feature view. Keep imports explicit; avoid compatibility
re-export files that preserve obsolete ownership. Component test snapshots remain in web/test.mjs;
Go tests stay beside the implementation they exercise.

The web Go package embeds its own dist build; sandbox embeds its own pinned Containerfile.
The headless browser script and default command allowlist live in internal/app beside their consumers.
Make discovers nested source files so frontend and backend rebuilds include feature-local changes.
Public UI asset URLs and root build/service commands stay stable.

docs owns application-wide usage, structure and operational topics; feature-specific behavior
belongs beside its source. READMEs carry only durable local rules. Update the owning topic rather
than adding feature history to a shared ancestor README.

Use the generated context file map and rg to locate implementation rather than maintaining a central
source-file table. Future Go package extractions need a narrow interface and acyclic dependencies;
do not export application state simply to move more files.
