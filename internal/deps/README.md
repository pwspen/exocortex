# deps

Lockfile parsing, registry publication lookups and the dependency age policy.
The caller supplies the cache path and explicit exceptions; this package never reads app settings.
Exceptions require a matching name and version and a nonempty reason.
Tests use local fixtures and HTTP services, never public package registries.
