# jsonfile

Private JSON state storage shared by application packages.
Writes replace files atomically with owner-only access; errors retain the affected path when reading.
This package handles serialization and storage only, without defaults or application policy.
