# The IR schema and how it changes

`arch extract` writes one `ArchitectureIR` document (`generated/ir.yaml`).
Every later command reads it: `generate`, `check`, `replay`, `render`,
`diff`, `support` and `evidence`. The document is the only input the
generators take from the frontends, so its shape is a contract between
releases of `arch`.

## What the document holds

The `status` of the document has a `schema` field and seven record lists:
controllers, watches, effects, processes, contract implementations,
constraints and assumptions. Each record has a stable ID derived from its
content and source location, never from a position in a list. Each
extracted record carries its provenance (generator, module, revision,
source file and line, source hash) and its evidence kind: `extracted`,
`observed`, `declared`, `assumed` or `unresolved`.

`pkg/ir/testdata/schema-v1alpha1.txt` lists every field of the current
schema by record type. The test `TestSchemaFields` keeps the list current.

## The schema version

The current version is `v1alpha1`. `ir.Read` refuses a document whose
`schema` is not the version this build reads.

A change to the schema is one of two kinds:

- Compatible: a new optional field, a new record kind, a new value of an
  enumerated field such as `kind` or `evidence`. A document written before
  the change still reads. The version does not change. The field list under
  `pkg/ir/testdata` gains the field, and the release notes mention it.
- Breaking: a field is removed or renamed, its type or meaning changes, or
  the rule that derives an ID changes. The version changes with it, for
  example to `v1alpha2`.

## Migration policy

A breaking change ships with a migration. `ir.Read` reads the previous
version and rewrites it in memory to the current one before validation, so
a committed `ir.yaml` from the previous version still works with `arch
diff`, `arch check` and `arch generate`. The migrated document is not
written back; `arch extract` writes the current version. A build reads its
current version and the one before it. Older documents must be regenerated
from source with the `arch` release that reads them.

An ID rule change makes `arch diff` report every record of the affected
kind as removed and added, because records pair by ID. The release notes
say so, and the migration cannot hide it.

Until the first breaking change there is no migration code. `pkg/ir` keeps
the policy, the version constant and the field list.

## What the test enforces

`TestSchemaFields` in `pkg/ir` walks the `Document` type and compares the
YAML field names with the committed list:

- A field in the list but not in the type fails the test. The fix is a new
  version with a migration, not an edit of the list.
- A field in the type but not in the list fails the test. The fix is to run
  the test with `IR_SCHEMA_UPDATE=1`, review the diff of the list and note
  the field in the release notes.

See [ADR-0002](adr/0002-shared-ir.md) for why there is one IR and
[docs/release.md](release.md) for what each release keeps.
