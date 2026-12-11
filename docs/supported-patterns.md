# Supported controller construction and dependency-injection patterns

Status: Checkpoint A (2026-10-14); map functions and `Reconcile` added
2026-10-28 (#103). Applies to `sourcegen.Discover` and the frontends that
build on it.

A reconciler is any named struct type whose pointer implements
`reconcile.Reconciler` from controller-runtime. Discovery needs no marker;
`+arch:controller=<name>` only renames a controller and is required only when
two packages declare reconcilers of the same type name.

The extractor must know, from the source alone, where a reconciler's client
comes from. Clients obtained any other way cannot be bounded or replaced
during replay, so the patterns below are the whole supported set: a reconciler
constructed another way is reported with a located diagnostic, never modelled
by guesswork. Project-specific setup must not be hidden in a library helper.

## Supported

### Exported struct fields

Dependencies are exported fields of the reconciler struct. Each field of one
of these types is recorded in the controller's `injection` list:

| Field type | Role |
| --- | --- |
| `sigs.k8s.io/controller-runtime/pkg/client.Client` | cached read/write client |
| `sigs.k8s.io/controller-runtime/pkg/client.Reader` | uncached API reader |
| `k8s.io/client-go/dynamic.Interface` | dynamic client |
| `k8s.io/client-go/tools/record.EventRecorder` | event recorder |
| any interface declared in the module under analysis | project boundary (a store, a provider) |

Embedding counts as a field: `type Reconciler struct { client.Client }` injects
`Client`. Every reconciler must receive at least one of the three client
types; an event recorder or a project interface alone does not give it API
access. Other fields (scheme, options, a key to act on) are ordinary values
and are not injection.

```go
type Reconciler struct {
	Client    client.Client
	APIReader client.Reader
	Recorder  record.EventRecorder
	Store     Store // declared in this module
}
```

### Constructor functions

A function in the same package may build the reconciler, filling the fields
above from the manager: `NewReconciler(mgr ctrl.Manager) *Reconciler` or a
literal `&Reconciler{Client: mgr.GetClient()}` in `main`. The constructor is
where the manager's getters belong; the fields it sets are what discovery
records.

### `SetupWithManager(mgr)` with the builder

Watches are registered by a method declared on the reconciler type itself:

```go
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&v1.Database{}).Complete(r)
}
```

It takes one controller-runtime `Manager` (`ctrl.Manager` or
`manager.Manager`) and ends in `Complete(r)`. The Cluster API shape
`SetupWithManager(ctx context.Context, mgr ctrl.Manager, options controller.Options)`
is accepted too; `WithOptions(options)` with that parameter records no option
values, so the project declaration supplies the worker count. Its body is read
by `watchgen`, which accepts a builder chain and the preamble documented
there. A method named `SetupWithManager` with another signature, or one
promoted from an embedded base type, is a located `setup` diagnostic and the
controller is recorded without watches: a shared base would hide the
project's wiring.

The chain may also end in `Build(r)`, assigned to a controller and an error,
with watches added on the controller afterwards:

```go
log := logf.FromContext(ctx)
cluster := &v1.Cluster{}
c, err := ctrl.NewControllerManagedBy(mgr).WithOptions(options).For(cluster).Build(r)
if err != nil {
	return errors.Wrap(err, "error creating controller")
}
return c.Watch(source.Kind[client.Object](mgr.GetCache(), &v1.Machine{}, handler.EnqueueRequestForObject{}))
```

After `Build`, the error must be checked and returned. Each later statement
is `if err = c.Watch(source.Kind(...)); err != nil { return ... }` or a field
index registration, and the setup returns `nil` or the last `c.Watch(...)`.
The source has the `WatchesRawSource` shape; `source.Kind[client.Object]`
is read as `source.Kind`. A builder local, `b := ctrl.NewControllerManagedBy(mgr)...`
with `_, err := b.Build(r)` later, is read as one chain. Before the chain,
the preamble may declare a typed object local (`cluster := &v1.Cluster{}`,
used in `For` or `Watches`), a logger local (`logf.FromContext`,
`ctrl.LoggerFrom` or a project `logger.FromContext`, summarized), and the
unstructured objects, receiver defaults and index registrations documented
under watchgen. Anything else in the preamble or after `Build`, such as a
watch added inside an `if`, is a located diagnostic.

A predicate or map function the extractor cannot read is declared on the
controller. `predicates` maps a call, the qualified symbol of a package
function or the function expression of a receiver method as `gofmt` prints
it, to a summary: `pass`, a standard predicate such as `generationChanged`,
or a composition. `mappings` maps a map function call, or the call a local
is bound to before the chain, to `self`, `owner` or `field:<Go path>`:

```yaml
predicates:
  sigs.k8s.io/cluster-api/util/predicates.ResourceHasFilterLabel: pass
  sigs.k8s.io/cluster-api/util/predicates.ClusterUnpaused: pass
mappings:
  sigs.k8s.io/cluster-api/util.ClusterToInfrastructureMapFunc: field:Spec.InfrastructureRef.Name
  r.requeueAWSClusterForUnpausedCluster: self
```

A declared predicate is `declared` evidence: `pass` lets every event through,
which over-approximates a filter the model cannot read.

### Map functions

`Watches(&T{}, handler.EnqueueRequestsFromMapFunc(f))` accepts a package
function or a method of the reconciler, declared in the setup file, in one
of three shapes. The IR records each as a key mapping.

| Shape | Mapping |
| --- | --- |
| Assert the object to `*T`, return nil for an empty field, return one key from that field | `field` |
| List the dependents in the object's namespace with `client.MatchingLabels{key: obj.GetName()}`, one key per item | `label` |
| List the dependents in the object's namespace, one key per item whose field equals `obj.GetName()` | `reference` |

The list shapes are fixed:

```go
func (r *Reconciler) tenantToDatabases(ctx context.Context, obj client.Object) []reconcile.Request {
	databases := &v1.DatabaseList{}
	if err := r.Client.List(ctx, databases, client.InNamespace(obj.GetNamespace()), client.MatchingLabels{TenantLabel: obj.GetName()}); err != nil {
		return nil
	}
	requests := make([]reconcile.Request, 0, len(databases.Items))
	for _, db := range databases.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Namespace: db.Namespace, Name: db.Name}})
	}
	return requests
}
```

The label key must be a string constant. A reference mapping drops the
label selector and guards the `append` with `if item.Spec.Ref == obj.GetName()`.
Watched and listed types resolve to catalog entries by the group and
version of their Go package: a `GroupVersion` or `SchemeGroupVersion`
variable, or a `+groupName` marker with the package name as the version.

## Reconcile

`arch extract` reads every `Reconcile` method with the typed frontend
(ADR-0008). It needs no abstraction and no controller declaration. Besides
branches, assignments, `switch` and early returns, the frontend reads:

| Construct | Reading |
| --- | --- |
| A call of a controller-runtime client method, also one promoted through an embedded `client.Client` | a client operation (`get`, `list`, `create`, `update`, `patch`, `delete`, or `status.` and the operation) |
| `apierrors.IsNotFound(err)` and the other error idioms | an outcome of the call that set `err` |
| `controllerutil.SetControllerReference(owner, obj, scheme)` and `SetOwnerReference` | an in-memory write of the owner reference fields; options are not summarized |
| `return reconcile.Result{Requeue: true}, nil` or `{RequeueAfter: d}` | a return that asks for a requeue; `Requeue` must be a constant, `d` may be any expression |
| A function literal bound once to a local, called as a statement or assigned to locals | the call inlines the body with the parameters bound to the arguments; a return assigns the locals the call assigns and continues after the call |
| `for i, x := range xs` over a list local, with `continue` and `break` | a loop in the process graph: an index local the frontend introduces, a head that tests it against the list's size, the element at the index, and an increment back to the head (ADR-0011) |
| `len(xs)`, `append(xs, x)` and `xs[i]` on a list local | the list's size, the list with the element added, and the element at the index |
| `r.List(ctx, list, client.InNamespace(ns), client.MatchingFields{...})` | a list operation that fills `<local>_items`, the list of the identities of the existing objects the options keep; `list.Items` is that list and `len(list.Items)` its size (ADR-0011) |
| `job.Status.Succeeded` read through a loop element `job` that ranges over a list of objects | a choice over the resource's objects: the element's identity selects the object's variable, with the field's zero value when none matches (ADR-0011) |
| `r.Delete(ctx, job)` on a loop element | one guarded delete per object of the resource; other operations on an element are not supported yet |
| `int32(i)` and other conversions between integer types | the operand; the model has one integer type |
| `*obj.Spec.Suspend`, `obj.Spec.Suspend != nil` on a field of pointer-to-basic type | the field's value, and a test of the value against the zero value of its type: the model reads nil as the zero value |
| A Go expression the controller declaration binds under `choices`, such as `missedRun.IsZero()` | the abstraction local it names; the environment sets the local to each of its values (ADR-0012) |
| A statement the controller declaration lists under `outside`, such as `job, err := constructJobForCronJob(&cronJob, missedRun)` | no node; each result local lowers to the expression `results` binds it to, an error result to a boolean, an object result to an identity whose create fans out over the objects it names (ADR-0013) |
| `obj.Status.LastScheduleTime = nil` on a selected field of pointer type | a write of the zero value of the field's model type |
| `obj.Status.Active = nil` and `obj.Status.Active = append(obj.Status.Active, *ref)` on a field the abstraction selects as `list(string)` | the empty list, and the list with the identity added; the field's variable is a list the status update writes |
| A call the controller declaration lists under `pure`, such as `r.Now()` through an embedded `Clock` | no model effect; it may sit inside a log statement and as a statement adds no node |
| A package the controller declaration lists under `logging`, such as a project logger wrapper; `klog` helpers such as `klog.KObj` inside a log value | logging call; the statement adds no node and a local of its types is a logger local |
| An error constructor in an error position: `fmt.Errorf`, `errors.New`, `errors.Join`, and `New`, `Errorf`, `Wrap`, `Wrapf`, `WithStack`, `WithMessage` of `github.com/pkg/errors` | an error value: a new error is present (`fmt.Errorf` is never nil), a wrapper carries the summarized error it wraps, a join is the disjunction of its summarized errors |
| `return r.reconcileNormal(ctx, scope)`: a return whose one result is a call of a method on the receiver, declared in the package with the results of `Reconcile` | the method body inlines at the return with its parameters bound to the arguments; its returns are returns of `Reconcile`; a recursive tail call is a diagnostic |
| `n, err := r.helper(ctx, obj)` or `r.helper(ctx, obj)`: a method of the receiver, declared in the package, that nothing declares as an effect, pure or outside | the method body inlines at the statement as a closure call does: parameters bind to the arguments and each return assigns the statement's locals, which are model symbols, error locals, object locals or discarded; a result local that is none of these is a diagnostic |
| `obj.DeletionTimestamp.IsZero()` | the selected `metadata.deletionTimestamp` string field compared with `""`, its zero value |
| `key := types.NamespacedName{Name: ..., Namespace: ...}` bound once, then `r.Get(ctx, key, obj)` | the definition adds no node; the read resolves the literal as it resolves a `client.ObjectKey` literal in the call |
| `owner, err := util.GetOwnerCluster(ctx, c, obj.ObjectMeta)` and any helper the controller declaration gives `shape: ownerRead` | a read of the object `obj`'s owner reference names, through the `ownerRead` summary: found, noOwner (nil result, no error), notFound and error; `owner == nil` reads the owner reference being empty (ADR-0015); during replay the helper's get is the effect and noOwner is a free step (ADR-0017) |
| `clusterScope.AWSCluster.Spec.Region`, `controllerutil.AddFinalizer(clusterScope.AWSCluster, f)` and other reads, writes and calls through a selection the controller declaration lists under `aliases` | the selection is the object local it holds, `awsCluster`; a selection no alias covers is an unsupported selector (ADR-0015) |
| `awsCluster := clusterScope.AWSCluster`: a local bound to an aliased selection | no node when the local has the alias target's name; another name is a diagnostic, since the alias names the local |
| `for _, subnet := range clusterScope.Subnets() { ... }` and other blocks declared under `outside` by their text with no `results` | the block adds no node; its locals are not visible after it (ADR-0013) |
| `scope.Close(ctx)` or `scope.PatchObject()`, a method whose effect declaration names `object` and `operation` | a write of the named local's object through the operation's summary, as if the local were the argument (ADR-0015) |
| `patchHelper.Patch(ctx, obj)` or any method declared with `operation: mergePatch` | a whole-object merge patch of the selected fields through the `mergePatch` summary: ok, notFound and error, with no version precondition (ADR-0015); during replay the patch helper's get, status patch, patch and status patch are one effect (ADR-0017) |
| `isPaused, changed, err := paused.EnsurePausedCondition(ctx, c, cluster, obj)` and any helper declared with `shape: pausedCondition` | the `pausedCondition` summary: the cluster local's `spec.paused` against the object's `status.conditions.Paused`; same, patched (the condition takes the pause state), notFound and error; the two results are the abstraction locals the assignment names (ADR-0015); during replay same is a free step and the patch helper's calls are one effect (ADR-0017) |
| `r.Cloud.Ensure(ctx, name)`, `ec2Service.ReconcileBastion()` and any call whose target an `ExternalEffects` document the project names declares | an external effect: a node whose declared outcomes the environment chooses, with the call's error set by an outcome with `error: true`; the arguments are not read (ARCH-13); during replay the call is gated when the reconciler holds the interface or a function returning it, and performs nothing when released (ADR-0016) |
| `defer func() { if err := scope.Close(); err != nil && reterr == nil { reterr = err } }()` with a named error result | the deferred body runs at every return after it: the named result takes the return's error, the body runs (last deferred first), and the return carries the named result; a defer of another shape, or a return inside the body, is a diagnostic (ADR-0015) |
| `controllerutil.ContainsFinalizer(obj, f)`, `AddFinalizer` and `RemoveFinalizer` with a constant finalizer | the bool field the abstraction selects as `metadata.finalizers.<f>`: Contains reads it, Add and Remove as statements set it true or false, and `if controllerutil.AddFinalizer(obj, f) { ... }` branches on its absence and sets it on the way in |
| `conditions.MarkTrue(obj, t)`, `MarkFalse`, `MarkUnknown`, `Delete`, `IsTrue`, `IsFalse` and `Get(obj, t) == nil` from a Cluster API `conditions` package, with a constant condition type | the bool field the abstraction selects as `status.conditions.<t>`, true when the condition is True: the setters assign it, `IsTrue` reads it, `IsFalse` and `Get == nil` its negation; reason, severity and message are not read (ADR-0015) |
| `errs := []error{}`, `errs = append(errs, e)`, `len(errs) > 0`, `kerrors.NewAggregate(errs)` on a `[]error` local the abstraction declares as a bool | an error accumulator: false at the start, `errs || e` after each append, read by the comparison and returned by `NewAggregate` |
| `resource.MustParse("10")` and `resource.NewQuantity` with constant arguments | an opaque quantity value |
| `"db" + "-credentials"` with constant operands | a string constant |
| A slice or struct literal assigned to a field that no abstraction selects, such as a Job's containers | a write without a model value |
| A map literal with constant keys assigned to a field | one write per key, including keys with `.` or `/` that the abstraction quotes; with an abstraction, its selected keys that the literal omits become absent |

Without an abstraction, the support report lists every object field that
`Reconcile` reads or writes as `unresolved`, at its first use. With an
abstraction, only the fields it does not select are listed. Verification
mode (`--strict`) fails on them, so a controller needs an abstraction
before strict mode passes.

## Unsupported

Each of these produces a diagnostic with a `file:line` location. The
controllers that were found are still returned so a support report can list
them.

| Pattern | Diagnostic |
| --- | --- |
| A reconciler with no field of a client type | `injection` at the type declaration |
| A package-level variable of a client type (`var c client.Client`) | `package-client` at the variable |
| `mgr.GetClient()`, `mgr.GetAPIReader()` or `mgr.GetEventRecorderFor()` called inside `SetupWithManager`, including captured in closures | `setup-client` at the call |
| A client built inside `Reconcile`, or obtained through reflection or a global registry | `injection`, since no field carries it |
| Setup promoted from an embedded helper type | error from discovery |
| A string concatenation with a field whose value domain the abstraction does not declare, such as `name + "-credentials"` with no values for `name`; a field with declared values concatenates to one constant per value | `expression` at the concatenation |
| A call in `Reconcile` that no summary covers, such as a logger | `call` at the statement |
| A map function in another shape than the three above | `mapper` at the function |

Function-typed fields that return a client or a project interface (factories
such as `StoreFor func(ctx, key) Store`) are not injection: the extractor
cannot see what the function returns at runtime, so the reconciler is reported
as receiving no client.

## Where it is enforced

- `sourcegen.Discover` returns the controllers and the diagnostics;
  `sourcegen.DiscoverControllers` fails closed by returning the diagnostics
  joined as its error.
- `watchgen` rejects setup bodies outside the builder subset.
- `goflow` rejects reconcile bodies that use constructs outside its subset.
