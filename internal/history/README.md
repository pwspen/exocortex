# history

Private SQLite history storage, structured filtering and full-text search.
The caller supplies paths and JSON records; this package never imports app or reads settings.
Writes update records and the derived search index in one transaction. Foreign keys remain enabled.
Tests use temporary databases. Keep schema migrations explicit and reject newer schema versions.
