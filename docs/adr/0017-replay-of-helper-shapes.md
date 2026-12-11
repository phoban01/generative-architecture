# ADR-0017: Replay of helper shapes and keyed fields

Status: accepted (2026-12-11); built (2026-12-11)

## Context

ADR-0015 models three Cluster API helpers as shapes: `ownerRead`,
`pausedCondition` and `mergePatch`. Each is one effect of the model with
outcomes from its summary. ADR-0016 replays a controller through the
generated adapter: the client proxy observes one call at a time, matches
it to an effect by resource, operation and consistency, and completes it
with the outcome the trace chose.

The two do not meet. A shape is several client calls, or none:

- `util.GetOwnerCluster` performs no call when the object has no owner
  reference (`noOwner`), and one `get` when it has.
- `paused.EnsurePausedCondition` performs no call when the condition
  already has the state it computes (`same`), and one patch helper call
  when it differs (`patched`).
- The Cluster API patch helper sends up to three requests: a `get` and a
  `status.patch` with an optimistic lock for the conditions, retried on a
  conflict, then a `patch` of spec and metadata, then a `status.patch`.
  Each part is sent only when its fields changed. The model's
  `mergePatch` is one request.

Two shapes may address the same object at the same point: the pause check
patches the AWSCluster's conditions, and the scope's `Close` patches the
same object next. A `status.patch` on that object fits both.

The replay also projects the abstraction's keyed fields with a plain
nested read. A finalizer, a condition and the owner reference name live
in lists, so the read fails, and a fixture written the same way is not a
valid object. The CAPA AWSCluster abstraction uses all three.

The real helper is finer than the model. It compares a condition's reason
and message, which the abstraction's bool does not carry, and the scope
needs fields the abstraction does not select, such as the region.

## Options

1. Gate the helper itself. The build overlay can replace the helper's
   source and route the call through the gate. The replacement must then
   decide the outcome, which means reimplementing the helper's logic for
   each Cluster API version.
2. Pass the inner calls through and leave the shape's outcomes free. The
   replay stays contained and the state comparison still catches a wrong
   write, but a wrong outcome is not pinned and an error cannot be
   injected. The CAPA report would stay incomplete.
3. Observe the inner calls and group them per helper invocation. The
   adapter knows which operations a shape covers and how the helper
   orders them, completes the shape when the invocation ends, and
   injects an error on every write of an injected invocation.

## Decision

Option 3, with keyed fields and base manifests so the CAPA objects exist
as the controller needs them.

1. A shape covers inner operations. `ownerRead` covers a `get`;
   `pausedCondition` and `mergePatch` cover a `get`, a `patch` and a
   `status.patch`. The consistency of the inner call does not matter:
   the helper reads through the client the controller hands it, and the
   model reads the owner live. A call with no descriptor
   of its own resolves to the shape descriptors of its resource that
   cover it. Several candidates reach the replay, which keeps the one the
   model admits at that point; none or two is a finding.
2. An invocation groups its calls. For the patch shapes the adapter
   accepts `get` then `status.patch` with a version precondition, repeated
   on a conflict, then one `patch`, then one `status.patch` without a
   precondition. A call that does not fit starts the next effect. The
   first call is the boundary; the effect completes when the invocation
   ends: at the next call that does not fit or at the controller's
   return. `ownerRead` is one `get`.
3. The outcome is the invocation's result. A `notFound` on any call is
   `notFound`; any other error that is not a conflict is the error
   outcome; otherwise the success outcome (`found`, `patched`, `ok`). A
   conflict is the helper's retry and not an outcome, and so is a failed
   get the helper repeats; a failed get counts when the helper gives up
   on it. An injected error goes where the helper fails: the first write
   of a patch helper invocation, or the get of an owner read. The helper
   returns it and applies nothing, as the model's error outcome says.
4. A silent outcome is a free step. The summary marks `noOwner` and
   `same` as `silent`. The contained replay treats their actions as
   process steps: the frontier keeps both the silent branch and the one
   that performs the call, and the next observation prunes one. A model
   with a shape replays contained even without choices.
5. Keyed fields project and write through the list. Under
   `metadata.finalizers` the field is membership; under
   `status.conditions` it is the entry's status being `True`, and a write
   keeps the entry's other fields; `metadata.ownerReferences.name` is the
   name of the owner reference of the kind the abstraction's owner
   reference targets, or of the only owner reference. The projection,
   the fixtures and the environment changes use the same helpers.
6. `replay.objects` lists base manifests of abstracted objects, relative
   to the project document. The fixture starts from the manifest and
   applies the initial values of the abstraction on top. The manifest
   carries what the model does not select: a region, a condition's reason
   and message, an owner reference's kind and version.

## Consequences

- `pkg/effect` carries the candidates of a call. `pkg/controllerruntime`
  resolves covering shapes and groups invocations. `pkg/conformance`
  resolves candidates against the frontier and takes silent outcomes as
  steps. The adapter builder no longer refuses shapes.
- The summaries gain a `silent` flag on an outcome; the gating generator
  excludes a silent outcome from the classification of a completed call.
- The helper's internal retries, after a conflicting conditions patch
  and after a failed get, are absorbed into the invocation. A `get` the
  helper issues between two effects of the same object is not told
  apart from a controller read of that object; such a read names both
  as candidates and the model decides.
- A condition the fixture writes without a base manifest has a status
  and a type only. A helper that compares the reason patches it on the
  first run, and the model says `same`. Adopters with such a helper
  declare the condition in `replay.objects`.
- The AWSCluster reconciler of CAPA is the first replay with shapes; its
  project document gains `replay.passthrough` for the controller
  identity and the machines, and `replay.objects` for the AWSCluster and
  the Cluster.
