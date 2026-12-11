# Built-in effect summaries

Each `*.yaml` file in this directory is one `EffectSummaries` document
embedded into `pkg/summaries`. A summary names an operation (`get`, `list`,
`create`, `update`, `patch`, `delete`, `deleteAllOf`, `apply`, or
`<subresource>.<operation>` such as `status.update`), a read consistency
(`cached` or `direct`) and its outcomes. Each outcome has a CEL guard, CEL
updates and an optional error class (`notFound`, `alreadyExists`, `conflict`,
`transient`). An outcome without an error class is a success.

Guards and updates are templates over placeholders, written `$name`. A
summary lists every placeholder it uses under `bindings`; the process
lowering binds each one to a model expression (or, for update targets, a
model variable) before the outcome becomes an action. Substitution is
textual, so a binding is any CEL expression.

## Placeholders

| Placeholder | Meaning |
| --- | --- |
| `$exists` | Whether the addressed object exists where the operation reads it: the API server for `direct`, the informer cache for `cached` |
| `$object` | The object stored by the API server (or the selected fields of it) |
| `$resourceVersion` | The stored object's version, modelled as a counter that every write increments |
| `$cache` | The informer cache's copy of the object, which may lag `$object` |
| `$cacheVersion` | The version of the cached copy |
| `$status` | The status subresource of the stored object (or the selected status fields) |
| `$value` | The object the caller passes in, as extracted from the Go call |
| `$statusValue` | The status fields of the object the caller passes in (or the selected status fields) |
| `$snapshot` | The caller's local copy of the object, written by reads |
| `$snapshotVersion` | The version the caller's copy was read at; writes compare it with `$resourceVersion` |
| `$options` | The call's options as a map: `resourceVersion` (a version precondition), `fieldManager`, `force`, `namespace`, `labelSelector`; absent keys are tested with `has()` |
| `$owners` | For server-side apply: a map from field manager to the fields it last applied; `$owners[$options.fieldManager]` is an update target |
| `$contested` | For server-side apply: whether a field the apply sets is owned by another manager |
| `$catalog` | For lists: the identities of the objects of the listed kind that exist and match the call's options, in the abstraction's order; the generator lowers it from the model's finite object domain (ADR-0011) |
| `$items` | For lists: the caller's list local, a `list(string)` of object identities |

Every outcome has a guard of its own, so one call can have several enabled
outcomes; the `error` outcome (guard `true`, class `transient`) is always
enabled and models the API being unavailable. A caller that needs no
transient failures excludes that outcome when it expands the call.

## Reads

`get` at `direct` consistency reads `$object` and `$resourceVersion`; at
`cached` consistency it reads `$cache` and `$cacheVersion` instead, and
`$exists` is bound to the cache's view of the object. Both record the copy
and its version in `$snapshot` and `$snapshotVersion`.

`list` binds `$items`, the caller's list local, to `$catalog`: the
identities of the objects of the listed kind that exist and match the
call's options. The result is finite by construction: the model's object
domain is bounded by the abstraction document, and a list can only ever
return objects from that domain, so a loop over the result is bounded
(ADR-0011). The generator lowers the catalog, so the summary filters
nothing itself. `InNamespace` keeps the objects of a namespace the
abstraction fixes; `MatchingFields` on the request's name keeps every
object of a resource whose owner reference targets the key's kind. Any
other option fails closed at generation.

## Writes

Writes increment `$resourceVersion`. `update` and `status.update` succeed
only when `$snapshotVersion` equals `$resourceVersion`, that is, when the
caller's copy was read at the stored version; otherwise they report
`conflict`. `update` replaces `$object` (the non-status fields) with
`$value`; `status.update` replaces `$status` with `$statusValue` and
ignores the rest of the passed value, as the API server does. Both write
the new version back into `$snapshotVersion`, as the client writes the
response into the passed object.

`delete` clears `$exists` and reports `notFound` for an absent object.

## Patches

`patch` is a merge patch: `$value` holds only the fields the patch sets, and
`$object` is bound to those same fields, so fields the patch leaves out
are not touched. A merge patch has no version precondition unless the
patch carries one as `$options.resourceVersion`; then a mismatch is a
`conflict`.

`apply` is server-side apply: it creates the object when absent, sets the
applied fields and records that `$options.fieldManager` owns them in
`$owners[$options.fieldManager]`. When another manager already owns one of
those fields (`$contested`) the apply is a `conflict` unless
`$options.force` is set. Deciding `$contested` needs the model's field
ownership, so it is a placeholder the binder derives from `$owners` rather
than a comprehension in the template.

## Helper shapes

`ownerRead` summarizes a helper that reads the object named by the
argument's owner reference, such as cluster-api's `util.GetOwnerCluster`
(ADR-0015). It is a cached `get` of the owner with one more placeholder,
`$hasOwner`, bound to the owned object's `metadata.ownerReferences.name`
being set. Its outcomes are `found` (the owner exists and is read into the
result local), `noOwner` (no owner reference: nil result, no error),
`notFound` and `error`. A controller declares the helper under `effects`
with `shape: ownerRead`.

`mergePatch` is a whole-object merge patch without a version precondition,
as the Cluster API patch helper and a scope's `PatchObject` send it: the
selected fields take the caller's values and the version moves on, with
`notFound` and `error` as the other outcomes. The helper sends spec, status
and conditions in separate requests; the model sends one. A controller
declares the method under `effects` with `operation: mergePatch`, with the
object as its argument or named by `object`.

`pausedCondition` is the Cluster API pause check,
`paused.EnsurePausedCondition(ctx, c, cluster, obj)`. `$paused` is the
Cluster's `spec.paused` as the caller read it, `$condition` the object's
`Paused` condition as stored and `$conditionLocal` the caller's copy. When
they agree nothing is written (`same`); when they differ the condition is
patched to the pause state (`patched`). `$isPaused` and `$changed` are the
caller's two bool results, abstraction locals the assignment names. The
pause annotation on the object itself is not read.

An outcome marked `silent: true` is a success outcome the helper reaches
without a client call: `noOwner` and `same`. The replay cannot observe it
and takes it as a free step (ADR-0017).
