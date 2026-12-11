# Follow-ups from the Cluster API Provider AWS pin

`generated/support.yaml` is the support report of `arch extract` on the five
reconcilers of the `controllers` package, with no abstraction. ADR-0014
groups its findings into the gaps below and orders the increments that close
them. Each gap names the requirement it belongs to. The state column is
updated by the commit that changes it.

| # | Gap | Requirement | State |
| --- | --- | --- | --- |
| 1 | `SetupWithManager(ctx, mgr, options)` and `WithOptions(options)` | ARCH-4 | Closed: discovery and the watch extractor accept the Cluster API shape. |
| 2 | Setup preamble: logger and typed object locals, `Build(r)` then `controller.Watch(source.Kind(...))`, Cluster API predicates, map functions from `cluster-api/util` and receiver methods with arguments | ARCH-4 | Partly closed: logger and typed object locals, builder locals, `Build` then `Watch` and `source.Kind[client.Object]` read; the report fell from 108 to 92. Cluster API predicates and map functions are declared under `predicates` and `mappings`, also when a map function is bound to a local first. Open: a watch added inside an `if`, a receiver field set in the setup. |
| 3 | CAPA's `pkg/logger` wrapper; `fmt.Errorf`, `errors.Errorf`, `Wrap`, `Wrapf` | ARCH-6 | Closed: a `logging` declaration names the wrapper package and `klog` is built in; error constructors in an error position are error values. The report fell from 92 to 81. |
| 4 | `return r.reconcileNormal(...)` and `return r.reconcileDelete(...)`: receiver methods returning `(Result, error)` inline at the call | ARCH-6 | Closed: a method called in a return inlines at the return, and one called in an assignment or as a statement inlines with its returns assigning the statement's locals, so `dependencyCount`, `reconcileLoadBalancer` and `getInfraCluster` are read too. The report rose from 81 to 140 at the first step, because the bodies that hold the AWS calls are now read. |
| 5 | `switch` and type switches; `defer` of a closure calling `scope.Close()`; `obj.DeletionTimestamp.IsZero()` | ARCH-6 | Partly closed: `obj.DeletionTimestamp.IsZero()` reads the selected `metadata.deletionTimestamp` field, and an expression `switch` was already read. `defer func() { ... }()` runs its body at every return after it, with the named error result as the return's error (ADR-0015). Open: type switches. |
| 6 | Cluster API helpers: `util.GetOwnerCluster`, `GetOwnerMachine`, `GetClusterFromMetadata`, `patch.NewHelper`, `Helper.Patch`, `paused.EnsurePausedCondition`, scope constructors and `Close` | ARCH-7 | Partly closed: ADR-0015 decides the shapes, and `shape: ownerRead` summarizes `GetOwnerCluster` and `GetOwnerMachine` with the result's nil test. Scopes are aliases (`aliases`) and a scope's `Close` or `PatchObject` is a write on a declared `object`. `Helper.Patch` and `PatchObject` are merge patches through `operation: mergePatch`. The pause check is `shape: pausedCondition`, and a deferred `Close` is a patch at every exit. Open: `GetClusterFromMetadata` (a label read). |
| 7 | Finalizers (`controllerutil.AddFinalizer`, `RemoveFinalizer`, `ContainsFinalizer`) and conditions (`MarkTrue`, `MarkFalse`, `Get`) as abstraction fields | ARCH-12 | Closed for extraction: a finalizer is the keyed bool field `metadata.finalizers.<name>` and a condition the keyed bool field `status.conditions.<type>`, read and written by the helpers (ADR-0015). Closed: the replay projects a finalizer as membership and a condition as its status, and the fixtures and environment write them the same way (ADR-0017). |
| 8 | A `types.NamespacedName` built from a reference field, then `r.Get` | ARCH-3, ARCH-12 | Partly closed: a key local bound once to the literal resolves at the read. Open: a key field of an object read by a Cluster API helper, which waits for gap 6. |
| 9 | Struct-valued field copies (`spec.controlPlaneEndpoint`, `status.failureDomains`) need an opaque value domain | ARCH-12 | Closed for extraction: the abstraction selects the field as a `string` with a value domain of opaque names, and the copy lowers as a field assignment. Open: the replay projection of such a value. |
| 10 | AWS service interfaces as external effects with declared outcomes; `feature.Gates.Enabled`; `net.DefaultResolver.LookupIPAddr`; `ec2.NewFromConfig` | ARCH-13 | Closed for extraction: `cluster-externals.yaml` declares the twelve AWS service calls of the AWSCluster reconcile with ok and error outcomes, and `feature.Gates.Enabled(...)` and `r.ExternalResourceGC` are choices. The replay gate is built (ADR-0016 point 1): the four service factories are gates and the five calls on `s3.Service`, `instancestate.Service` and `gc.Service` stay unobserved. The AWSCluster replays (gap 13); the five unobserved calls keep its report incomplete. |
| 11 | Defaulting (`Default()`, `SetDefaults_AWSMachineSpec`), events (`record.Warnf`), `DeepCopy` through `pure` and `outside` declarations | ARCH-6 | Confirmed: `patch.NewHelper` and the service constructors are `outside` statements, `awsCluster.Default()` is `pure`, and the subnet loop is an `outside` block. `record.Warnf` and `DeepCopy` wait for the `AWSMachineTemplate` declarations. |
| 12 | Error aggregation: `allErrs = append(allErrs, ...)` then `len(allErrs) > 0` | ARCH-6 | Closed: a `[]error` local declared as a bool local is an error accumulator; `append`, `len` and `kerrors.NewAggregate` lower onto it. |
| 13 | Replay of the helper shapes `ownerRead`, `pausedCondition` and `mergePatch`: one model effect over several client calls, or none | ARCH-13 | Closed (ADR-0017): the observer names the shapes that cover a call as candidates, the adapter groups the patch helper's calls into one invocation, the contained replay completes an ambiguous call under every admitted candidate and takes `noOwner` and `same` as free steps. `cluster.yaml` declares `replay.passthrough` for the controller identity and the machines, `replay.objects` for the AWSCluster and the Cluster, and `afterTicks: 15` for the requeue delay; 40 traces replay with no conformance finding, 25 pinned and 15 contained. |

## What worked

- The module is read from the module cache at its pinned version. No file
  was copied and no `go.mod` was written. The extractor's locations are
  relative to the module root, as for a checked-out module.
- Discovery finds the five reconcilers by type, with their injection, and
  reads every `Reconcile` to the end: 108 unsupported and 2 unresolved
  constructs in one run.
- The CRDs load from two modules through `<module>@<version>/<path>`.
- `managed.yaml` models the `AWSManagedCluster` reconciler alone:
  `spec.reconcilers` selects it, and the other four are summarized as not
  selected. With the abstraction in `managed-abstraction.yaml` and the
  declarations of ADR-0015 (an owner read, the pause check, a merge patch,
  declared predicates and map functions, an `outside` patch helper), extract
  and generate pass in strict mode, `arch check` samples the model with no
  findings, and `arch render` draws it. `TestExternalCAPAManagedCluster`
  runs that sequence.
- `cluster.yaml` models the `AWSCluster` reconciler alone from
  `cluster-abstraction.yaml` and `cluster-externals.yaml`: the twelve AWS
  service calls are external effects with an ok and an error outcome, the
  scope is an alias whose `PatchObject` and deferred `Close` are merge
  patches, `reconcileNormal` and `reconcileDelete` inline at their returns,
  the dependency count and the load balancer reconcile bind their results to
  choices, and the subnet loop is an outside block. Extract and generate pass
  in strict mode, `arch check` samples the model with no findings, and
  `arch render` draws it. `TestExternalCAPACluster` runs that sequence.
- `system.yaml` composes the two modelled reconcilers over one Cluster. The
  Cluster API core and the EKS control plane reconciler are boundaries with
  provider ports for the Cluster and the control plane; the three bindings
  derive from the controllers' reads (ADR-0010). Extract and generate pass in
  strict mode, `arch check` samples the composed model with no findings, and
  `arch render` draws it. `TestExternalCAPASystem` runs that sequence. The
  effects of the two controllers need distinct names in one system.
