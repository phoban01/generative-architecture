# ADR-0015: Cluster API helpers in the model

Status: accepted (2026-12-01)

## Context

Cluster API providers do not call the client directly for most of what
they do. They call helpers from `sigs.k8s.io/cluster-api/util` and from
their own `pkg/cloud/scope`:

- `util.GetOwnerCluster(ctx, c, meta)` and `util.GetOwnerMachine` read the
  owner named in the object's owner references, of one kind, and return
  `(nil, nil)` when there is none. `util.GetClusterFromMetadata` reads the
  Cluster named by the `cluster.x-k8s.io/cluster-name` label.
- `patch.NewHelper(obj, c)` snapshots the object; `helper.Patch(ctx, obj)`
  patches what changed since, spec and status alike.
- `paused.EnsurePausedCondition(ctx, c, cluster, obj)` reads the Cluster's
  `spec.paused`, patches the object's `Paused` condition when it changes,
  and tells the caller to stop when the object is paused or the condition
  was patched.
- `conditions.MarkTrue(obj, type)`, `MarkFalse(obj, type, reason, ...)` and
  `conditions.Get(obj, type)` write and read status conditions.
- `scope.NewClusterScope(params)` bundles the Cluster, the AWSCluster, the
  client and a patch helper; the reconcile reads `scope.AWSCluster`, logs
  through the scope, and `scope.Close()` patches the AWSCluster on every
  exit through a `defer`.

ADR-0014 gap 6 and gap 7 cover these. None is a client call the summary
library of `pkg/summaries` knows, and none can be declared `outside`
without losing the reads and writes they stand for.

## Decision

Each helper is a known shape with a small, declared mapping. No helper's
body is extracted; the shape says what it reads and writes.

### Conditions are keyed fields

A condition is the bool field `status.conditions.<Type>`: true when the
condition's status is `True`. `status.conditions` joins
`metadata.annotations`, `metadata.labels` and `metadata.finalizers` as a
path whose next element is a key, so the abstraction selects a condition
as `[status, conditions, Ready]` with a `name`. `MarkTrue` sets the field,
`MarkFalse` clears it, and `conditions.Get(obj, type) == nil` or
`conditions.IsTrue(obj, type)` read it. Reason, severity and message are
not modelled. This covers the `v1beta1` conditions CAPA v2.13 uses and the
`v1beta2` `conditions` package alike; the declaring package decides nothing.

### Owner and label reads

A controller declaration lists an owner read under `effects` with its
shape:

```yaml
effects:
  - call: sigs.k8s.io/cluster-api/util.GetOwnerCluster
    effect: readCluster
    shape: ownerRead
```

`ownerRead` is a `get` of the object the argument's owner reference names:
the abstraction selects `metadata.ownerReferences.name` on the argument's
resource with a value domain of object names, as it does for `Owns`
watches, and the one object of the called kind with that name is read. The
result local is the read object. Its `nil` test is the absence of an owner
reference, so `if cluster == nil { return }` branches on the field being
empty, and the summary's outcomes are `found`, `noOwner` (no error, nil
result), `notFound` and `error`. `labelRead` is the same through
`metadata.labels.cluster.x-k8s.io/cluster-name`.

### Patch helper and pause check

`patch.NewHelper` is an `outside` statement whose error result is `false`
(ADR-0013); it writes nothing. `helper.Patch(ctx, obj)` is declared as a
`patch` effect: the object is the second argument, and the built-in
`patch` summary merges the selected fields of the local into the object.
The helper issues separate requests for spec, status and conditions; the
model sends one. The difference is not observable in a model without
partial failures of one request, and the report says so.

`paused.EnsurePausedCondition` is declared with shape `pausedCondition`.
It reads the Cluster's `spec.paused` and the object's `Paused` condition,
patches the condition when they differ, and binds its three results:
`isPaused` to `spec.paused`, `conditionChanged` to the comparison, and the
error to the patch outcome. Both locals are abstraction locals the
declaration names.

### Scopes are aliases

A scope is a struct that holds the objects of the reconcile. The controller
declaration maps its selections to the locals they alias:

```yaml
aliases:
  clusterScope.AWSCluster: awsCluster
  clusterScope.Cluster: cluster
```

The frontend reads `clusterScope.AWSCluster.Spec.Region` as
`awsCluster.Spec.Region`. The constructor,
`scope.NewClusterScope(scope.ClusterScopeParams{...})`, is an `outside`
statement with a `false` error. `scope.Info` and `scope.Error` are logging
when the scope's package is declared under `logging`. `scope.PatchObject()`
and `scope.Close()` are declared as `patch` effects on the aliased object:

```yaml
effects:
  - call: sigs.k8s.io/cluster-api-provider-aws/v2/pkg/cloud/scope.ClusterScope.Close
    effect: patchAWSCluster
    operation: patch
    object: awsCluster
```

`object` names the local the write addresses when it is not an argument.

### Defer

`defer func() { if err := scope.Close(); err != nil && reterr == nil { reterr = err } }()`
runs the patch at every exit. The frontend lowers a deferred function
literal by inlining its body before each return that follows the `defer`
in the same function, with the named result `reterr` bound to the return's
error value: the return's error becomes `reterr || closeErr`. A `defer`
of any other shape is a diagnostic.

## Consequences

- The abstraction gains conditions as keyed fields, with the same replay
  projection gap as finalizers: membership and status in a list are not
  yet projected.
- The controller declaration gains `shape` and `object` on an effect and an
  `aliases` map. `shape` names a library summary that is not a client
  operation; `object` names the local a write addresses when no argument
  does.
- `pkg/summaries` gains `ownerRead`, `labelRead` and `pausedCondition`.
  They bind the fields they read through the same placeholders as the
  client summaries, and they are listed in the support report as
  summarized (ARCH-7).
- Increment 6 of ADR-0014 splits into: conditions; owner and label reads
  with the nil test of a result local; the patch helper, aliases and
  declared write objects; the pause check; and `defer`. Each is one
  commit with its tests, and the CAPA report shows what each closes.
- The replay does not observe the shapes yet (noted 2026-12-07). The
  client proxy observes one call at a time, but `ownerRead` performs no
  call without an owner reference, `pausedCondition` patches only when
  the condition differs, and `mergePatch` sends the object and its status
  in separate requests. `arch generate` refuses the replay adapter of a
  controller that uses a shape and says why; the AWSCluster reconciler
  waits on this after the interface gate of ADR-0016.
