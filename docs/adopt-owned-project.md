# Adopting arch in a project you own

This guide is for a controller-runtime project whose source you control.
You can change the source to fit the supported subset. For an upstream
controller that you must not change, read
[adopt-upstream-project.md](adopt-upstream-project.md).

The example is the reference system in `examples/refsystem`
([ADR-0004](adr/0004-reference-system.md)). It has three controllers:
tenant, database and backup. Today arch extracts all three with no
unsupported construct, and its abstraction document leaves no field
unresolved. `arch generate` takes one controller per project. So sections 8
and 9 use the ConfigMirror test project, `cmd/arch/testdata/configmirror`,
which runs the whole pipeline.

`TestOwnedProjectGuideWalk` in `cmd/arch/guide_test.go` runs every command
in this guide and checks the messages it quotes. The commands run from the
repository root unless a section says otherwise.

## 1. What to pin

- **Go.** `go.mod` declares Go 1.26.0 as the minimum. The README lists the
  supported releases.
- **arch.** Install the released command:

  ```sh
  go install github.com/phoban01/generative-architecture/cmd/arch@v0.1.0
  ```

  In a checkout of this repository, `make build` writes `bin/arch`.
- **Quint 0.33.x and LikeC4 1.59.x.** `arch check` and `arch render` call
  them as executables. Set `QUINT_BIN` and `LIKEC4_BIN`, or put `quint`
  and `likec4` on `PATH`. Pin them in a `package.json` with a lockfile, as
  `hack/tools` does.
- **Your module.** arch type-checks your packages with your own `go.mod`.
  The module must build, and its dependencies must be in the module cache.

## 2. Write the project document

Run `arch init` in the directory that will hold the project document. Name
the module and the packages that hold the API types and the controllers:

```sh
arch init --module github.com/phoban01/generative-architecture \
  --package ./examples/refsystem/api/... \
  --package ./examples/refsystem/controllers/tenant \
  --package ./examples/refsystem/controllers/database \
  --package ./examples/refsystem/controllers/backup \
  --name refsystem
```

It writes `project.yaml` and an empty `constraints.yaml`. It refuses to
replace them unless you pass `--force`. Paths in `project.yaml` are relative
to the document. Package patterns are relative to the module root. arch
finds the module root by walking up from the document to the `go.mod` that
declares the module.

`arch init` writes an empty catalog unless `--crd` and `--discovery` name
the CRD manifests and discovery snapshots, and no abstraction or controller
declarations.
The next sections add them by hand. `examples/refsystem/project.yaml` is
the result for the reference system.

## 3. Add a catalog

arch maps each Go API type to a group, version and kind through the
catalog. List your CRD manifests, and a discovery snapshot for the built-in
kinds your controllers use:

```yaml
spec:
  catalog:
    crds:
      - config/crd/refsystem.example.org_tenants.yaml
      - config/crd/refsystem.example.org_databases.yaml
      - config/crd/refsystem.example.org_backups.yaml
    discovery:
      - config/discovery/builtin.json
```

A discovery snapshot is a JSON list of `APIResourceList` documents. Save
the output of `kubectl get --raw /apis/<group>/<version>` (or `/api/v1`)
and wrap it in `[ ]`. Keep only the resources you use.
`examples/refsystem/config/discovery/builtin.json` lists Namespace,
ResourceQuota, Secret and Job.

A Go type matches a catalog entry by kind and by the name of its Go
package, which must equal the version. Two entries with the same kind and
version make the match ambiguous. Without a match, arch reports the watch
as an unknown resource with its location.

## 4. Extract and read the support report

```sh
arch --project examples/refsystem/project.yaml --out examples/refsystem/generated extract
```

`arch extract` discovers the reconcilers in the selected packages by type
information. It needs no marker. It reads each `SetupWithManager` and each
`Reconcile`, and writes `support.yaml` and `ir.yaml` to the `--out`
directory. It writes `ir.yaml` only when no construct is unsupported.

On the reference system it finds 3 controllers and 7 watches. Nothing is
unsupported or unresolved, so it prints nothing.

A field is unresolved when `Reconcile` reads or writes it but no
abstraction selects it. Until you write the abstraction document (section
7), every such field is unresolved. Without its abstraction, the reference
system has 39 unresolved fields, and inventory mode prints:

```text
inventory mode: 39 unsupported or unresolved items in the selected packages; --strict fails on them
```

The support report has four lists:

| List | Meaning |
| --- | --- |
| `included` | Extracted constructs: controllers, watches and the `Reconcile` methods that extract. |
| `summarized` | Constructs replaced by a summary, with the reason. |
| `unsupported` | Constructs arch cannot read. Each has a kind, the source text, a reason and `file:line`. |
| `unresolved` | IR facts whose evidence is unresolved, and object fields that `Reconcile` reads or writes but no abstraction selects. |

`arch support` extracts in memory, prints the same lists as a table and
writes nothing:

```sh
arch --project examples/refsystem/project.yaml support
```

On the reference system the table starts like this (columns shortened):

```text
STATUS      KIND        CONSTRUCT                                                                                    LOCATION                                                REASON
included    controller  github.com/phoban01/generative-architecture/examples/refsystem/controllers/backup.BackupReconciler  examples/refsystem/controllers/backup/controller.go:34
included    reconcile   github.com/phoban01/generative-architecture/examples/refsystem/controllers/backup.BackupReconciler  examples/refsystem/controllers/backup/controller.go:45  39 process nodes
```

Without the abstraction, the table ends with the unresolved fields, such
as:

```text
unresolved  field       backup.metadata.namespace                                                                    examples/refsystem/controllers/backup/controller.go:56  no abstraction selects this field
```

## 5. Inventory mode and strict mode

Without `--strict`, arch runs in inventory mode. It reports unsupported
constructs and unresolved facts and goes on where it can. With `--strict`,
it runs in verification mode and fails on them. Global flags come before
the command:

```sh
arch --strict --project examples/refsystem/project.yaml --out examples/refsystem/generated extract
```

On the reference system this passes. Without the abstraction it fails on
the first unresolved field:

```text
arch extract: verification mode (--strict) refuses incomplete semantics: 39 unsupported or unresolved items in the selected packages, first field backup.metadata.namespace at examples/refsystem/controllers/backup/controller.go:56
```

On a failure the command writes the same files and then exits non-zero. `--strict`
applies to `extract`, `generate`, `check`, `support` and `replay`. Use
inventory mode while you adopt. Use strict mode in CI once the report is
clean.

## 6. Fix what is unsupported

You own the source, so the shortest path is often to change it.
[supported-patterns.md](supported-patterns.md) lists the supported ways to
build and wire a reconciler, the builder forms and the constructs
`Reconcile` may use. The reference-system controllers stay inside that
list. `examples/refsystem/README.md` records one change made for the
extractor: the Secret has the Database's name, because the extractor cannot
yet lower a string concatenation with a field.

Add a marker only to resolve an ambiguity. `+arch:controller=<name>`
renames a controller. You need it only when two packages declare
reconcilers of the same type name. A `+kubebuilder:object:root=true` type
is a resource without an arch marker.

## 7. Write the abstraction document

The abstraction document says which objects and fields enter the model
([ADR-0005](adr/0005-explicit-abstraction.md)). Name it in `project.yaml`:

```yaml
spec:
  abstraction: abstraction.yaml
```

For each resource, declare:

- `gvk`: it must be in the catalog.
- `objects`: a fixed, small population with fixed names.
- `fields`: JSON paths of type `string`, `bool`, `int` or `list(string)`.
  A list field holds object identities the controller writes and takes no
  value domain. A Go field of pointer-to-basic type selects as its basic
  type, and the model reads nil as the zero value. Path elements are
  identifiers. Only the key after `metadata.annotations` or
  `metadata.labels` may be any string, and such a field needs a `name`.
  A finalizer selects the same way: `[metadata, finalizers, <finalizer>]`
  with type `bool` and a `name` is the membership of that finalizer, which
  the `controllerutil` finalizer calls read and write, and a condition as
  `[status, conditions, <type>]`: true when its status is `True`, read and
  written by the Cluster API condition helpers (ADR-0015). A `[]error` local
  that collects errors is declared as a `bool` local: whether any error
  was appended.
- `valueDomains`: the values each field may take, as model literals.
- `identity`: usually `[metadata, name]`.
- `references`: a field that names an object of another declared resource.

Then set `bounds` (`maxObjectsPerResource`, `maxInvocations`) and list what
the abstraction leaves out under `excludes`. Reports repeat both.

`examples/refsystem/abstraction.yaml` declares one object of each of the
seven kinds the reference system reads or creates. ConfigMirror's is
shorter. It is
`examples/configmirror/abstraction.yaml`:

```yaml
spec:
  resources:
    - gvk: {group: "", version: v1, kind: ConfigMap}
      objects:
        - {id: source, namespace: demo, name: source}
        - {id: copy, namespace: demo, name: copy}
      fields:
        - {path: [data, value], type: string}
      valueDomains:
        data.value: ['"a"', '"b"', '""']
      identity:
        - [metadata, name]
  locals:
    - {name: snapshot, type: string}
  bounds:
    maxObjectsPerResource: 2
    maxInvocations: 3
  excludes:
    - delete
    - list
```

With an abstraction, the fields it selects are no longer unresolved.
`arch --strict` passes on ConfigMirror and on the reference system.

## 8. Declare the controller and write constraints

`arch generate` needs facts that neither the source nor the abstraction
carries. Declare them under `spec.controllers`, one entry per controller,
and set `runtime.maxTicks`. With several controllers, generate composes
them into one model: the abstraction state is shared, each controller
keeps its own process and runtime state under its name, and the resource
bindings between them derive from their watches and effects (ADR-0010).
`examples/configmirror/project.yaml` does this for ConfigMirror:

```yaml
spec:
  runtime:
    profile: controller-runtime
    maxTicks: 20
  controllers:
    - receiver: Reconciler
      name: mirror
      workers: 1
      retryTicks: 2
      # afterTicks is the delay of a RequeueAfter in ticks, one tick per
      # second; it defaults to retryTicks.
      afterTicks: 2
      key: source
      effects:
        - call: sigs.k8s.io/controller-runtime/pkg/client.Client.Get
          effect: readSource
        - call: sigs.k8s.io/controller-runtime/pkg/client.Reader.Get
          effect: readTarget
        - call: sigs.k8s.io/controller-runtime/pkg/client.Client.Update
          effect: writeTarget
      objectKeys:
        github.com/phoban01/generative-architecture/examples/configmirror.Reconciler.Target: copy
      locals:
        source.data.value: snapshot
  initial:
    source: '"a"'
    copy: '""'
```

- `receiver` is the Go type name that `arch extract` reports.
- `key` is the abstraction object the reconcile request addresses.
- `queue` is the native work queue: `priority` (the default, as in
  controller-runtime v0.23) or `fifo` for client-go's rate-limited queue.
- `effects` names the effect of each client method the reconciler calls,
  as `<package path>.<interface>.<method>`.
- A `List` effect fills the Go list local: its `Items` are the identities of
  the existing objects that `InNamespace` and an owner `MatchingFields`
  keep (ADR-0011). Calls through the manager's client need
  `consistency: cached` to replay through the generated adapter.
- `kind` restricts an effect to calls made with that kind, so a method that
  reads several kinds declares one effect per kind.
- `shape` on an effect declares a helper that is not a client method
  (ADR-0015). `shape: ownerRead` summarizes a function such as
  cluster-api's `util.GetOwnerCluster`, `owner, err := f(ctx, c,
  obj.ObjectMeta)`: a cached read of the object the owner reference of
  `obj` names. The abstraction selects `metadata.ownerReferences.name` on
  `obj`'s resource with one value, the owner's name, and declares the
  owner object. `owner == nil` reads whether that reference is set.
  `shape: pausedCondition` summarizes the Cluster API pause check,
  `isPaused, changed, err := f(ctx, c, cluster, obj)`: the abstraction
  selects `spec.paused` on the cluster and `status.conditions.Paused` on
  the object, both `bool`, and declares `isPaused` and `changed` as `bool`
  locals.
- `aliases` maps a selection on a Go local, as `gofmt` prints it, to the
  object local it holds: `clusterScope.AWSCluster: awsCluster` makes field
  reads, writes and calls through the scope read as the local (ADR-0015).
  The scope's constructor is an `outside` statement with a `false` error.
- `object` and `operation` on an effect declare a write whose object is
  no argument, such as a scope's `Close`: `object` names the Go local it
  writes and `operation` is `update`, `create`, `delete` or `mergePatch`, a
  whole-object merge patch with no version precondition. `operation` alone
  declares a helper method whose object is its argument, such as the
  Cluster API patch helper's `Patch(ctx, obj)`.
- `predicates` and `mappings` summarize the predicates and map functions
  of `SetupWithManager` the watch extractor cannot read, by call: a
  predicate maps to `pass`, a standard predicate or a composition, and a
  map function to `self`, `owner` or `field:<Go path>` (ADR-0014).
- `externals` on the project names `ExternalEffects` documents (ARCH-13):
  the calls outside the Kubernetes API the controllers perform, such as a
  cloud service's interface method, by callee symbol, each with its
  declared outcomes. A call to a declared target becomes an effect node
  whose outcomes the environment chooses; an outcome with `error: true`
  sets the call's error. No adapter is generated yet for a controller with
  external effects.
- An `outside` statement may be a block, such as a `for` loop over cloud
  state or an `if` the model does not read, when it binds no `results`:
  the block adds no node and its locals are not visible after it.
- `objectKeys` and `locals` map Go key fields and object locals to
  abstraction objects and locals. A Go local of basic type with the name
  of a declared abstraction local is that local: a counter of type `int`,
  or a list of object identities of type `list(string)` that a `range`
  loop walks; the loop element is an identity, so a field read through it
  is a choice over the declared objects and a delete on it deletes the
  object it names (ADR-0011). Both are process locals, reset at each
  invocation. A `client.ObjectKey{...}` literal needs no
  declaration when its fields resolve to constants through the
  abstraction, such as another object's name.
- `choices` binds the text of a Go expression, as `gofmt` prints it, to an
  abstraction local the environment chooses: a decision the controller
  takes on the clock, such as `missedRun.IsZero()`. The local is a `bool`,
  or declares its `values` in the abstraction (ADR-0012).
- `pure` lists callees with no model effect, such as a clock the
  controller reads through an embedded interface. A pure call may sit
  inside a log statement.
- `logging` lists import paths of packages whose calls only log, such as a
  project's logger wrapper around `logr`. Every call into them is dropped
  as a logging call, and a local of a type they declare is a logger local.
  `logr`, controller-runtime's `log` package and `klog` need no
  declaration.
- `outside` lists statements the model does not read, by their text as
  `gofmt` prints it, such as a call that parses a schedule or builds the
  object to create. The statement adds no node. `results` binds each
  local it defines to a model expression: a local the environment chooses,
  another symbol such as a loop element, or a literal; an error result
  binds to a boolean. An object result bound to an identity makes a create
  through it fan out over the objects the identity names. An unbound
  result is opaque, and a use of it needs a choice (ADR-0013).
- `replay` names the reconciler field the replay fills with a fixed clock,
  an exported interface field with a `Now() time.Time` method, and the
  `instant` it returns, in RFC 3339. Decisions on the clock are the same
  on every run, and the receipt records the instant. `replay.passthrough`
  lists the kinds the controller's libraries read that the model does not
  abstract, such as a credential, each as `type: <import path>.<Name>`
  with `objects`, YAML manifests the replay serves and never lets the
  controller write (ADR-0016). `replay.objects` lists YAML base manifests
  of abstracted objects; a fixture starts from its manifest, which
  carries what the abstraction does not select, such as a region or a
  condition's reason, and the `initial` values apply on top (ADR-0017).
- A reconciler field that holds an interface, or a function returning
  one, among whose methods are declared external effects is a gate the
  replay fills; the field may be unexported. A released call reaches a
  generated stub and performs nothing. An external effect on a concrete
  type reaches no gate: the implementation performs it unobserved and
  the report says so. Fields of basic types, such as flags and
  durations, stay at their zero value (ADR-0016).
- `initial` sets the initial value of each object's field.

Write the properties the model must keep in the `constraints.yaml` that
`arch init` created. Constraints are CEL over the generated model's names,
and extraction never rewrites them. ConfigMirror's are in
`examples/configmirror/constraints.yaml`:

```yaml
spec:
  properties:
    - name: writesObservedValue
      expression: 'event != "writeTarget_ok" || ConfigMap_copy_data_value == snapshot'
```

An event is the name of the action the model took. An effect outcome is
`<effect>_<outcome>`, such as `writeTarget_ok`, after the effect name the
controller declaration gives and the outcome the summary names. When a
controller performs the same effect at more than one place, the actions
are `<effect>_<k>_<outcome>` with `k` the position of the call in source
order, such as `patchAWSCluster_1_ok`. Neither form names a process node,
so a constraint survives an edit elsewhere in the method that renumbers
the nodes. The branch, assign and return steps keep their node names
(`node4_branch`); they are internal steps, not events for a constraint.

## 9. Generate, check, replay and render

`arch generate` composes several controllers from their declarations. The
reference system declares all three, so it builds one model and writes the
composition document with the derived bindings. `spec.boundaries` adds each
BoundaryModel the document names as an assumed component, with `applies`
naming the kinds an upstream project applies in this system (see the
upstream guide); the reference system composes the Flux Kustomization
boundary this way:

```sh
arch --project examples/refsystem/project.yaml --out examples/refsystem/generated generate
```


ConfigMirror has one controller, so the whole pipeline runs on it:

```sh
arch --project examples/configmirror/project.yaml --out /tmp/configmirror extract
arch --project examples/configmirror/project.yaml --out /tmp/configmirror generate
arch --project examples/configmirror/project.yaml --out /tmp/configmirror check
arch --project examples/configmirror/project.yaml --out /tmp/configmirror replay
arch --project examples/configmirror/project.yaml --out /tmp/configmirror render
```

- `arch generate` writes `model.yaml`, `Model.qnt`, the LikeC4 workspace
  and `receipts.yaml`. A `viewHints` document named in the project document
  sets the titles, groups and layout of the generated views; it adds no
  element.
- `arch check` samples the model with Quint, writes the traces and
  `report.yaml`, and fails on a constraint violation. For a composed model
  it lists how each controller's inputs were bound. The violating trace
  and its execution view go under `counterexamples/`. It prints:

  ```text
  check passed (inventory mode): 40 traces, 2400 transitions, 0 findings
  ```

- `arch replay` replays the traces against the model and, through the
  adapter `arch generate` wrote under `adapter/`, through the
  implementation: it builds the adapter in your module with a build
  overlay and runs it over the traces. It writes `replay.yaml`:

  ```text
  replay passed (inventory mode): 40 traces, 2400 transitions, 0 findings
  ```

  A controller with `choices` or `outside` statements takes its own path:
  the replay schedules the trace's environment and runtime events and
  checks that the model admits each client call, each result and each
  projected state along the way. `replay.yaml` then counts the traces
  the controller `pinned` and those it only `contained`, lists the
  choice locals the run left `free`, lists the external effects no gate
  reaches as `unobserved`, and records the `clock` instant
  (ADR-0016). A helper shape of ADR-0015 is one effect over the client
  calls of one helper invocation; a call that several shapes cover
  completes under every one the model admits, and an outcome the
  helper reaches without a call, `noOwner` or `same`, is a free step
  (ADR-0017). The module must require the library for the adapter to
  build; the upstream guide shows how.

- `arch check --mutations mutations.yaml` also runs a `MutationSuite`: each
  mutation is applied as an overlay, the model is regenerated and sampled
  from the mutant, and the generated adapter is rebuilt against it and
  replays the run's traces. The report carries the detection matrix, and
  a mutation that escapes its expected detectors fails the check.

- `arch render` builds the LikeC4 site into `site/` under `--out`.

`check` needs Quint and `render` needs LikeC4. The guide test runs
`check` and `replay` only when `QUINT_BIN` is set, and `render` only when
`LIKEC4_BIN` is set. Sampling is bounded. A pass is
not exhaustive verification. Each report states its scope, bounds and tool
versions.

## 10. Run it in CI

Call the reusable workflow from your repository:

```yaml
jobs:
  architecture:
    uses: phoban01/generative-architecture/.github/workflows/arch.yml@v0.1.0
    with:
      project: project.yaml
      arch-package: github.com/phoban01/generative-architecture/cmd/arch@v0.1.0
      tools-dir: hack/tools   # a package.json and lockfile that pin Quint and LikeC4
```

It runs `extract`, `generate`, `check`, `replay`, `render` and an IR diff,
and uploads the output directory. `extract`, `generate` and `check` run
in strict mode by default (`strict: true`). Replay runs in inventory mode
(`replay-strict: false`). The `architecture` job in this repository's
`ci.yml` runs the workflow on the ConfigMirror test project.

The workflow fails at its Extract step in strict mode while any item is
unsupported or unresolved. Until the report is clean, run `arch support` in a job of your own. It exits zero
in inventory mode and prints the table above.
