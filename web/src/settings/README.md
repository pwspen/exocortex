# settings

Settings pages, descriptor-driven forms and model-flow configuration, with their styles.
A flat settings section is descriptors in internal/app/settings.go and a FieldsSection registration.
Only sections needing their own interaction get a component and endpoint.

Every setting, here or on any other page, saves itself with the controls in shared/controls.tsx, so
nothing has a Save button: switches and selects save on change, text and number boxes on blur or Enter.
On/off settings are switches; checkboxes only pick several items from a list. Lists that can't save
partway, like an unnamed roster slot or bad toolchain JSON, show why they aren't saved yet.
