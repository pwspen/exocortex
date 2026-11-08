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

The root Go package is the application composition and orchestration layer. Keep related files named
by responsibility (chat, tasks, checks, usage); tests stay alongside their implementation. Moving
these files into folders creates Go package boundaries and must include dependency design, rather
than being a cosmetic relocation. Existing independent boundaries are `agent/` and `fields/`.

`agent/` owns harness drivers behind `Runner` and `Host`; `fields/` owns standalone descriptors.
`sandbox/` owns the container image. `web/` owns frontend build and tests; `web/src/` owns views,
with a sibling stylesheet for each view. Extract a frontend feature folder when several modules
belong to it, updating imports and the test/build entry points together.

`docs/` owns application-wide usage, structure and operational topics. Frontend behavior lives in
separate topic files beside the views; adapter-specific details live beside the adapter. Keep
cross-cutting rules in the nearest shared README and feature details in their owning topic.

Do not maintain a central source-file table. Use the generated context file map and `rg` to locate
implementation. Do not move unrelated source files during a feature change.
