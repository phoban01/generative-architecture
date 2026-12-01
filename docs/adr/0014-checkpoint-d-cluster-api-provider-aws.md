# ADR-0014: Checkpoint D, Cluster API Provider AWS

Status: accepted (2026-12-01)

## Context

Checkpoint B (ADR-0008, ADR-0011 to ADR-0013) took one small upstream
controller through extract, generate and check. The CronJob tutorial has one
reconciler, one owned kind and no calls outside the Kubernetes API. The
requirements index still lists most ARCH, ADOPT, VIS, CON and EVID rows as
partial, and nothing has tested the tool on a controller of production size.

Cluster API Provider AWS (CAPA, `sigs.k8s.io/cluster-api-provider-aws/v2`) is
the next upstream project. It is a real infrastructure provider: nineteen
reconcilers, the Cluster API contract on both sides, patch helpers, scopes,
finalizers, conditions, and AWS calls behind service interfaces. Its
controller-runtime version, v0.23.3, is the one this module pins.

A survey ran `arch extract` on the `controllers` package of CAPA v2.13.1
(commit 6883178c) from a scratch clone, with a generated project document and
no abstraction. The first run stopped at the first controller: its
`SetupWithManager` takes a context, the manager and controller options. With
that signature accepted (commit "Accept the Cluster API setup signature") the
run reads all five reconcilers and lists 108 unsupported and 2 unresolved
constructs. The count is a floor: `return r.reconcileNormal(ctx, scope)` is
not followed, so the bodies that hold the AWS calls are not read yet.

## Decision

### Checkpoint D

Checkpoint D pins CAPA under `testdata/external/capa` and takes its core
infrastructure controllers through the whole pipeline: `AWSManagedCluster`
first (the smallest), then `AWSCluster`, then `AWSMachine`. The exit
criterion: the three controllers extract and generate in strict mode from a
committed abstraction and declarations, `arch check` samples the composed
model, `arch render` draws it, and the pipeline report records what replay
covers. Replay of AWS calls gates each service method as an external effect
with declared outcomes (ARCH-13).

### Pin by module version

The CronJob was copied file by file with a hand-written `go.mod`. CAPA's
`controllers` package imports most of its own module, so a copy is not an
option. The pin is the module version instead.

- `spec.version` in the project document names the module's version. When it
  is set, the module root is the module's directory in the Go module cache,
  and the project document may live outside the module.
- Extraction runs with `GOPROXY=off`. A missing module fails with the
  `go mod download` command that fetches it. Tests never fetch.
- A catalog source may name a file in any module of the build list as
  `<module>@<version>/<path>`, the notation EXT-2 already uses for hashed
  upstream source. CAPA's CRDs and Cluster API's `Cluster` and `Machine`
  CRDs are read this way; nothing is copied.
- The receipt records the module, its version and the module zip hash from
  the cache (`h1:`). The module's files are not listed one by one: the hash
  identifies them, and the cache is immutable. The project documents are the
  receipt's owned files.

### Survey results

Per controller, after the setup signature fix:

| Controller | Lines | Unsupported | Unresolved | Shape |
| --- | --- | --- | --- | --- |
| AWSManagedCluster | 198 | 16 | 1 | owner lookup, pause check, patch helper, copies two fields |
| ROSACluster | 362 | 27 | 1 | as above plus a ROSA scope and a sync helper |
| AWSMachineTemplate | 557 | 27 | 0 | owner lookup, region lookup, EC2 client, deep copy and status patch |
| AWSCluster | 517 | 15 | 0 | scope with deferred Close, `reconcileDelete`/`reconcileNormal` not followed |
| AWSMachine | 1355 | 23 | 0 | as AWSCluster plus a type switch on the scope |

The findings group into eleven gaps. Each names the requirement it belongs
to.

**Setup (ARCH-4).** Every setup has `log := logger.FromContext(ctx)` and a
typed object local before the builder, builds with `Build(r)` instead of
`Complete(r)`, and adds watches with `controller.Watch(source.Kind(...))`
afterwards. Predicates come from `sigs.k8s.io/cluster-api/util/predicates`
and map functions from `cluster-api/util` or from receiver methods that take
arguments and return a `handler.MapFunc`.

**Logging and error constructors (ARCH-6).** CAPA logs through its own
`pkg/logger` wrapper, not `logr` directly. Errors are built with
`fmt.Errorf`, `github.com/pkg/errors.Errorf`, `Wrap` and `Wrapf`. Neither
has a model effect; the model only needs that an error is present.

**Inlined subreconcilers (ARCH-6).** `return r.reconcileNormal(ctx, scope)`
and `return r.reconcileDelete(ctx, scope)` return the result of a receiver
method. The AWS calls live in those bodies. Receiver methods that return
`(ctrl.Result, error)` must inline at the call, as function literals do
(#159).

**Statements (ARCH-6).** `switch` and type switches; `defer` of a closure
that calls `scope.Close()` (a patch at every exit); `obj.DeletionTimestamp.IsZero()`.

**Cluster API helpers (ARCH-7).** `util.GetOwnerCluster`,
`util.GetOwnerMachine` and `util.GetClusterFromMetadata` read the owner
through owner references or a label; `patch.NewHelper` and `Helper.Patch`
snapshot and patch the object; `paused.EnsurePausedCondition` reads the
Cluster's `spec.paused` and patches a condition; scope constructors wrap a
patch helper and `Close` patches. These are summaries for a Cluster API
summary library, like the client summaries of `pkg/summaries`.

**Finalizers and conditions (ARCH-12).** `controllerutil.AddFinalizer`,
`RemoveFinalizer` and `ContainsFinalizer`; `conditions.MarkTrue`,
`MarkFalse` and `Get`. A finalizer is a boolean field of the object; a
condition is a value field keyed by condition type, as annotations are keyed
today (#138).

**References as keys (ARCH-3, ARCH-12).** `types.NamespacedName{Name:
cluster.Spec.ControlPlaneRef.Name, Namespace: cluster.Namespace}` followed
by `r.Get` reads the referenced object. A `reference` field in the
abstraction must resolve to an object key.

**Struct-valued field copies (ARCH-12).** `awsManagedCluster.Spec.ControlPlaneEndpoint = controlPlane.Spec.ControlPlaneEndpoint`
copies an `APIEndpoint`. Such a field needs an opaque value domain: the
model tracks which value it holds, not the host and port.

**External effects (ARCH-13).** `services.EC2Interface`, `ELBInterface`,
`NetworkInterface`, `SecurityGroupInterface` and the S3 and instance-state
services carry every AWS call. Each method is an external effect with
outcomes `ok` and `error`, declared by interface symbol. `feature.Gates.Enabled`
is a configuration constant; `net.DefaultResolver.LookupIPAddr` and
`ec2.NewFromConfig` are external too.

**Defaulting, events and deep copies (ARCH-6).** `awsCluster.Default()`,
`SetDefaults_AWSMachineSpec`, `record.Warnf` and `DeepCopy` write no
selected field. The `pure` and `outside` declarations of ADR-0012 and
ADR-0013 cover them; the survey checks whether they do without a new
mechanism.

**Error aggregation (ARCH-6).** `allErrs = append(allErrs, ...)` then
`len(allErrs) > 0` in `reconcileDelete`. The model needs one boolean, any
error so far. An `outside` statement per append with a choice local may do.

### Increments

Each increment is one commit with its tests, docs and plan rows, as before.
The order follows the gaps from the outside in, so each CAPA controller
extracts as soon as its gaps close.

1. Pin by module version: `spec.version`, module-relative catalog sources,
   the receipt change, `testdata/external/capa` with a committed support
   report and tests that mirror the CronJob's.
2. Setup: `Build` then `Watch`, typed object and logger locals in the
   preamble, declared predicates and map functions.
3. Logger wrappers and error constructors as calls without effect.
4. Receiver methods returning `(Result, error)` inline at `return`.
5. `switch`, `defer` with `Close`, `DeletionTimestamp.IsZero()`.
6. The Cluster API summary library: owner lookups, patch helper, pause
   check, scopes.
7. Finalizers and conditions as abstraction fields.
8. References as keys; opaque struct values.
9. External effects by interface symbol with declared outcomes, and their
   replay gating.
10. Abstraction, declarations and model for `AWSManagedCluster`; then
    `AWSCluster`; then `AWSMachine`; compose the three.

The partial requirements that CAPA does not touch (the catalog from Scheme
registrations, the IR schema version, assumption diffs, the component view,
evidence on diagram edges, stable event identities in constraints, the CEL
subset, envtest coverage) follow as their own track once the checkpoint
extracts. PROJECT-PLAN.md lists them under Checkpoint D.

## Consequences

- `testdata/external/capa` holds no upstream source. CI runs
  `go mod download sigs.k8s.io/cluster-api-provider-aws/v2@v2.13.1` and the
  module's own `go mod download` before the tests, as it does for the
  CronJob's dependencies.
- The project document gains `spec.version`. A project without it behaves
  as before: the module root is found by walking up from the document.
- The receipt document gains `version` and `moduleSum`. Receipts of pinned
  modules list the project documents only. Older receipts read unchanged.
- The survey's support report is committed and a test keeps it current, so
  every increment that closes a gap shows in the count.
- ADR-0012's open point, replay of controllers with choices, stays open.
  Checkpoint D adds the external-effect gate to the replay design; the two
  are decided together when increment 9 starts.
