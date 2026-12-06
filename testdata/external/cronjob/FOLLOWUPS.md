# Checkpoint B follow-ups: CronJob tutorial controller

`arch extract` on this controller fails closed. `generated/support.yaml`
lists one unsupported construct. No `ir.yaml` exists, because the extractor
writes no IR while a construct is unsupported. A test in
`cmd/arch/external_test.go` fails when the committed report drifts.

`abstraction.yaml` (#133) is the abstraction an adopter would write for this
controller. `report.yaml` is the `VerificationReport` of the whole pipeline:
`extract` fails closed, and `generate`, `check` and `replay` refuse to run
(when this list was written; see the note at the end).
Its result is `incomplete`. Gaps 16 to 20 come from writing the abstraction
and from running the `generate` frontend past the missing IR in a scratch
test.

Line numbers refer to `internal/controller/cronjob_controller.go` at the pin.

## How the gaps were found

- Gaps 1 and 2 come from `arch extract` and `arch support`.
- When this list was written, `goflow` and `watchgen` stopped at the first
  diagnostic (gap 3). To find the next gap, a scratch copy of the controller
  had the reported construct removed, and extraction ran again. The scratch copy kept the line numbers. Nothing
  in this directory was changed.
- When this list was written, `arch extract` read only `SetupWithManager`.
  Gaps 4 to 13 came from running the typed `Reconcile` frontend
  (`goflow.ExtractTyped`) through `examples/refsystem/internal/extractcheck`
  on the scratch copy. Since #103, `arch extract` and `arch support` run
  that frontend on every `Reconcile` and collect every diagnostic, so
  `generated/support.yaml` now lists these gaps directly. A diagnostic
  there means the frontend cannot read the construct at all.
- Gap 14 is from reading the code. The probe removed these constructs
  together with others, so no diagnostic text is recorded for them.

## Draft issues

Each draft names the construct, the location, the diagnostic and the
smallest extension that would support it.

### 1. Setup preamble: default value for a receiver field (closed by #143)

- Construct: `if r.Clock == nil { r.Clock = realClock{} }` before the
  builder chain.
- Location: line 553 (reported by `arch extract`).
- Diagnostic: `preamble: expected an unstructured object declaration`.
- Problem: the statement has no watch effect. The reason text is also
  misleading, because it names the only preamble form that `watchgen`
  accepts and not the problem.
- Smallest extension: in `watchgen`, accept an `if` statement that only
  assigns a literal to a receiver field when the field is nil. List it as a
  summarized `setup` item ("receiver default; no watch effect"). Change the
  reason to "unsupported setup preamble statement; only unstructured object
  declarations are supported".
- Resolution: since #143, `watchgen` summarizes `if r.F == nil { r.F = <literal> }`
  as a `setup` item ("receiver default; no watch effect") and reports every
  other preamble statement as "unsupported setup preamble statement; only
  unstructured object declarations are supported".

### 2. Setup preamble: field index registration (closed by #154)

- Construct:
  `if err := mgr.GetFieldIndexer().IndexField(context.Background(), &kbatch.Job{}, jobOwnerKey, func(...) []string {...}); err != nil { return err }`.
- Location: line 557. Gap 1 hid it until #156.
- Diagnostic: `preamble: expected an unstructured object declaration`.
- Problem: kubebuilder projects often register an index next to `Owns`.
  `Reconcile` reads it through `client.MatchingFields{jobOwnerKey: ...}`
  (line 132).
- Smallest extension: recognize this exact `IndexField` form with a
  `&T{}` object and a constant key. Record a summarized `index` item with
  the resource and the key. Keep the extractor function summarized.
- Resolution: since #154, `watchgen` summarizes the `IndexField` call with an
  empty object literal and a constant key as an `index` item that names the
  resource and the key; the extractor function stays unmodelled.

### 3. Extraction stops at the first diagnostic (closed by #156)

- Construct: any second unsupported statement in `SetupWithManager` or
  `Reconcile`.
- Location: the report showed line 553 only; line 557 stayed hidden.
- Problem: an author fixes one gap and finds the next one only on the next
  run. Checkpoint A recorded the same problem for the database and backup
  controllers.
- Resolution: `goflow` collects every diagnostic since 0daf2fe. Since #156,
  the `watchgen` preamble check reports one diagnostic per unsupported
  statement and goes on with the next one. `generated/support.yaml` lists
  both line 553 and line 557.
- Remaining: the builder chain after the preamble is still read only when
  the preamble has no diagnostic, so a watch gap behind a preamble gap
  stays hidden.

### 4. arch extract does not read Reconcile (closed by #103)

- Construct: the `Reconcile` method (line 100).
- Location: `cmd/arch/extract.go`, which at the time extracted only
  `SetupWithManager`.
- Resolution: `arch extract` and `arch support` now run `goflow.ExtractTyped`
  on every `Reconcile` with the built-in client summaries. Without an
  abstraction document, each field the method reads or writes is reported
  as a located `unresolved` item, as ADR-0008 recommended. Every diagnostic
  reaches the support report.

### 5. Client methods promoted through an embedded client.Client

- Construct: `r.Get`, `r.List`, `r.Status().Update`, `r.Delete`, `r.Create`
  on a reconciler that embeds `client.Client`. This is the kubebuilder
  scaffold default.
- Location: lines 116, 132, 259, 287, 306, 453 and 512 (512 is reported
  first).
- Diagnostic: `call: unsummarized call to sigs.k8s.io/controller-runtime/pkg/client.CronJobReconciler.Create; declare it as a client operation or an external effect`.
- Problem: `goflow.calleeOf` takes the receiver name from the selection
  (`CronJobReconciler`) and the package from the method (`client`). The
  callee matches neither the reconciler nor the client interface.
- Smallest extension: for a promoted method (`len(sel.Index()) > 1`), name
  the receiver after the declaring type of the method (for `Create`,
  `client.Writer`). Calls through `r.Client.Create` already work.

### 6. Logging calls (closed by #157)

- Construct: `log := logf.FromContext(ctx)`, `log.Error(...)`,
  `log.V(1).Info(...)`, `log = log.WithValues(...)`.
- Location: line 101 and 21 more lines.
- Diagnostic: `call: unsummarized call to github.com/go-logr/logr.Logger.Info; declare it as a client operation or an external effect`.
- Resolution: `goflow` drops a statement that only logs. That is a call to
  a `logr.Logger` method or to controller-runtime's `log.FromContext`,
  alone or bound to a `logr.Logger` local. The statement adds no node.
  Builtins such as `len` and conversions may appear in its arguments.
- Remaining: any other call inside a logging call is a diagnostic, because
  dropping the log would drop that call. Line 413 calls `r.Now()` inside
  `log.WithValues`, so it stays in the report until the clock has a
  summary (gap 11). Logging statements inside unsupported loops and
  closures (gaps 8 and 9) still go with those constructs.

### 7. Non-zero reconcile.Result (closed by #158)

- Construct: `scheduledResult := ctrl.Result{RequeueAfter: nextRun.Sub(r.Now())}`
  and `return scheduledResult, nil`.
- Location: line 412; returns at lines 422, 434, 446, 508 and 528.
- Diagnostic: `return: result must be the zero value of its type`.
- Resolution: `goflow` accepts `return reconcile.Result{RequeueAfter: d}, nil`
  since f4acdb5. Since #158 it also accepts a return of a local that is
  defined once from a reconcile result literal. Nothing may assign the
  local, a field of it or an element of it again, or take its address. The
  definition adds no node, and each return reads the literal. The six
  items left `generated/support.yaml`.
- Remaining: the delay keeps its Go source and the model uses its own
  delay, as for a literal in the return.

### 8. Calls of function literals bound to locals (closed by #159)

- Construct: helper closures `isJobFinished` (173),
  `getScheduledTimeForJob` (188), `getNextSchedule` (344) and
  `constructJobForCronJob` (475), called at lines 203, 215, 400 and 504.
- Location: line 504 is reported first, then line 400.
- Diagnostic: `assign: unsupported Go statement`.
- Smallest extension: treat a function literal that is bound once to a
  local and never reassigned like a function declaration. Extract its body
  at the call, or let the author summarize it by name in the Project
  document.
- Resolution: since #159 a function literal bound once to a local extracts
  like a function declaration: each call inlines the body with the
  parameters bound to the arguments, and a return assigns the locals the
  call assigns. The four closures no longer appear; the calls at lines 400
  and 504 now report that their result locals (`missedRun`, a time, and
  `job`, an object) are not model symbols, which gaps 11 and 18 cover.

### 9. range loops (closed by #160)

- Construct: `for i, job := range childJobs.Items`,
  `for _, activeJob := range activeJobs` and similar.
- Location: lines 202, 233, 283, 302 and 451 (451 is reported first).
- Diagnostic: `range: unsupported Go statement`.
- Smallest extension: support `range` over the `Items` of a listed object
  when the loop body holds only client operations and branches. Bound the
  iterations by `maxObjectsPerResource`.
- Resolution: since #160 the model has a list type (ADR-0011) and a
  `range` over a list local lowers to a loop in the process graph: an
  index local the frontend introduces, a head that tests it against the
  list's size, the element bound at the index, the body and an increment
  back to the head. `continue`, `break`, `len` and `append` lower too. The
  abstraction declares the list locals as `locals` of type `list(string)`.
  The five loops no longer appear. What remains at their lines is the
  list each loop ranges over: `childJobs.Items` (202) is now the model list
  a `List` fills (gap 16), and `activeJobs`, `failedJobs`
  and `successfulJobs` (233, 283, 302, 444, 451) are lists of `*Job`,
  which gap 18 covers.

### 10. len() of a local slice

- Construct: `len(activeJobs) > 0`.
- Location: line 444.
- Diagnostic: `expression: unsupported Go expression`.
- Smallest extension: model the length of a list result as a bounded
  integer. This depends on gap 9, because `activeJobs` is built in a loop.
- Note: since #160 `len` of a list local lowers to its size. The line now
  reports `activeJobs` itself, which gap 18 covers.

### 11. Time values and time arithmetic (closed by #145 and ADR-0013)

- Construct: `missedRun.IsZero()` (420), the local `tooLate` from
  `missedRun.Add(...).Before(r.Now())` (427 to 431), and `r.Now()` through
  the embedded `Clock` interface (400, 412, 413, 429).
- Location: line 431 is reported first, then line 420.
- Diagnostics: `identifier: unbound local variable tooLate` and
  `expression: unsupported Go expression`.
- Smallest extension: let the author declare a time-dependent condition as
  an environment choice (a nondeterministic boolean). This needs a decision
  on how the model treats the clock.
- Resolution: ADR-0012 makes time a declared choice. The pinned project
  binds `missedRun.IsZero()` to the local `noMissedRun` and the deadline
  test to `tooLate` under `choices`, and lists the reconciler's `Now` under
  `pure`, so the log at 413 and lines 420 to 431 extract; the environment
  sets each local to true and false. What stays open is the schedule
  itself: `getNextSchedule(&cronJob, r.Now())` (400) parses a cron
  expression and returns times, which the model does not hold, so its
  result locals remain outside the model until the author declares the
  decisions that depend on them. `mostRecentTime` (221 to 228) and the
  `*metav1.Time` write are in the same position.
- Resolution (continued): ADR-0013 lets the pinned project declare the
  schedule computation, the condition reader, the scheduled-time parser,
  the Job template and the object reference outside the model, with their
  results bound to choice locals, to the loop element or to literals. The
  CronJob report is down to the two writes of `status.active`, a list
  field (gap 18).

### 12. Optional and non-scalar fields (closed by #146; time and list fields stay open)

- Construct: `cronJob.Spec.Suspend != nil && *cronJob.Spec.Suspend` (a
  `*bool`), `cronJob.Status.LastScheduleTime = &metav1.Time{...}` (a
  `*metav1.Time`) and `cronJob.Status.Active = nil` (a slice of structs).
- Location: lines 321, 228 and 232.
- Diagnostics: `field: unmapped field cronJob.spec.suspend`,
  `field: unmapped field cronJob.status.lastScheduleTime` and
  `field: unmapped field cronJob.status.active`.
- Note: the probe maps only fields of basic type, so an abstraction document
  could select some of these. The nil check and the dereference of a
  pointer field still need support.
- Smallest extension: map a pointer to a basic type to an optional model
  value. Lower `p != nil` to "is set" and `*p` to its value.
- Resolution: since #146 a field of pointer-to-basic type is an optional
  value of its basic type. `*p` lowers to the value and `p != nil` to a
  test of the value against the zero value of its type, so the model reads
  nil as the zero value, which is what the abstraction declares for
  `spec.suspend`. Line 321 extracts. The `*int32` history limits and
  `startingDeadlineSeconds` now report that the abstraction does not
  select them, which is the abstraction author's choice. The
  `*metav1.Time` write (228) is gap 11 and the `status.active` list
  (232) is gap 18.

### 13. Zero-value var declarations of objects (closed by #147)

- Construct: `var cronJob batchv1.CronJob` and
  `var childJobs kbatch.JobList`, then `&cronJob` in client calls.
- Location: lines 115 and 131.
- Diagnostic: `declaration: unsupported Go statement`.
- Resolution: since #147 `goflow` treats `var x T` of a struct type, with
  no value, as `x := T{}`: a zero-valued object that adds no node. A
  pointer declaration such as `var x *T` is nil, not an object, and stays
  a diagnostic. The two items left `generated/support.yaml`.

### 14. Library helpers without a summary (partly closed by #148)

- Constructs and locations: `client.IgnoreNotFound` (121, 287, 453),
  `sort.Slice` (277, 296), `ctrl.SetControllerReference` (495),
  `ref.GetReference` (234), `cron.ParseStandard` (345), `fmt.Sprintf`
  (477), `DeepCopy` (486), `append` to a status slice (239) and map writes
  in a loop (488 to 494).
- Diagnostics recorded before #148: `call: unsummarized call to
  sigs.k8s.io/controller-runtime/pkg/client.IgnoreNotFound; ...` (121) and
  `call: unsummarized call to sort.Slice; ...` (277, 296). The others were
  hidden behind other constructs.
- Resolution (#148): `client.IgnoreNotFound(err)` on a summarized error
  lowers to `err && !err_notFound`, in a return and in a condition.
  `ctrl.SetControllerReference` resolves through controller-runtime's
  package variable alias to the `controllerutil` summary. A statement that
  only calls a pure helper (`sort`, `strings`, `strconv`, the `fmt`
  formatters, `time` without its waits,
  `metav1.Time` methods, `DeepCopy`, `reference.GetReference`) adds no
  node; a call with a possible effect inside it is a diagnostic. The three
  items left `generated/support.yaml`.
- Remaining: a pure helper in an expression, such as `fmt.Sprintf` (477),
  `DeepCopy` (486) and `ref.GetReference` (234), still needs a value the
  frontend cannot give. `cron.ParseStandard` needs an author summary. The
  `append` to a status slice and the map writes in a loop are list and map
  constructs, not helpers, and stay open.

### 15. List options are not in the effect (closed by #149)

- Construct: `r.List(ctx, &childJobs, client.InNamespace(req.Namespace), client.MatchingFields{jobOwnerKey: req.Name})`.
- Location: line 132.
- Diagnostic: none. The probe accepts the call and keeps no options.
- Problem: the namespace and the index selector decide which Jobs the
  reconciler sees. If the built-in List summary drops them as well, the
  model reads every Job. This is a possible silent loss, not a fail-closed
  gap.
- Smallest extension: record `InNamespace` and `MatchingFields` on the List
  node. Fail with a located diagnostic on other options.
- Resolution: since #149, the inventory records `InNamespace` as the
  `namespace` option and `MatchingFields` as the `fieldSelector` option of
  the List node, with their Go source, and fails with a located diagnostic
  on any other List option.

## Gaps in the abstraction and in arch generate (#133)

The scratch test wrote the IR that `extract` builds before it fails, and
ran `arch generate` on it. Each finding below was removed in a scratch copy
of `project.yaml` or `abstraction.yaml` to find the next one. The committed
documents keep what an adopter would write.

### 16. arch generate supports Get and Update only (closed by #150 and #160)

- Construct: the declared effects for `client.Reader.List`,
  `client.Writer.Delete` and `client.Writer.Create`.
- Location: `project.yaml`, `spec.controllers[0].effects`.
- Diagnostic: `controller cronjob: sigs.k8s.io/controller-runtime/pkg/client.Reader.List: method List is not supported; supported methods are Get and Update`.
- Smallest extension: built-in summaries and model bindings for `Create`
  and `Delete` on a declared object, and for `List` bounded by
  `maxObjectsPerResource`. Gap 15 applies to `List`.
- Resolution: since #150, `arch generate` accepts `Create` and `Delete` on
  an object the reconciler read first, through the built-in create and
  delete summaries, and `spec.initial` may set `<object>.exists: false` so
  a created object starts absent.
- Remaining after #150: `List` bound a filtered catalog list and stayed unsupported by
  generate. `Status().Update` and `Status().Patch` with `client.Merge`
  generate through the status summaries over the selected status fields. A
  read keyed by a `client.ObjectKey` literal resolves through the
  abstraction, and `kind` on an effect declaration lets one method serve
  several kinds; the reference system composes from its declarations.
- Resolution (List): since #160 `arch generate` accepts `List`. The call
  fills the list local with the identities of the existing objects its
  options keep: `InNamespace(req.Namespace)` is the key object's namespace
  and `MatchingFields{jobOwnerKey: req.Name}` is the owner index, which
  keeps the Jobs because the abstraction declares their owner reference to
  the CronJob. `childJobs.Items` is now a model list.

### 17. arch generate takes one field per resource (closed by #151)

- Construct: three fields of `CronJob` and two of `Job`.
- Location: `abstraction.yaml`.
- Diagnostic: `resource batch.tutorial.kubebuilder.io/v1/CronJob: generation supports exactly one selected field, got 3`.
- Problem: `abstraction.Load` accepts the document. Only `arch generate`
  rejects it, after extraction.
- Smallest extension: one model variable per selected field in the
  generated state, and field-local bindings for each.
- Resolution: since #151, `arch generate` declares one model variable per
  selected field, binds the summary placeholders that stand for the
  object content to one variable per field (`goflow.Node.Vectors`), and
  takes the initial values as `<object>.<field key>`. The next gap on the
  CronJob controller is 16, the client operations generate supports.

### 18. No list, pointer or time types in the abstraction (closed by #146, #160 and ADR-0013)

- Construct: `status.active` (a list of object references),
  `spec.suspend` (a `*bool`), `status.lastScheduleTime` (a `*metav1.Time`)
  and the Job conditions.
- Location: `abstraction.yaml`.
- Diagnostic: none. The author maps them to `bool` and `string` domains by
  hand or leaves them out.
- Smallest extension: an optional marker on a basic field (gap 12), and a
  bounded set type whose elements are declared objects.
- Resolution so far: a local of type `list(string)` holds identities of
  declared objects (ADR-0011); the pinned abstraction declares
  `activeJobs`, `failedJobs` and `successfulJobs` as such, and the loops
  over them read each Job's fields as a choice over the two declared Jobs
  and delete each as one guarded delete per Job. A pointer to a basic type
  reads as its basic type (#146). What stays open is a list field such as
  `status.active`, the Job conditions (a list of structs), the time fields,
  and `ref.GetReference`, which turns an element into an object reference
  the model does not hold.
- Remaining (2026-12-01): only `cronJob.Status.Active = nil` and the
  `append` to it, a list field of object references, stay unsupported. A
  list field of type `list(string)` in the abstraction would close it.
- Resolution (2026-12-01): a field of type `list(string)` holds object
  identities and takes no value domain; the pinned abstraction selects
  `status.active` as one, so `= nil` writes the empty list and the
  `append` of the bound object reference adds the loop element. With that,
  the controller extracts and generates with no unsupported construct, and
  `arch check` samples the model. The pin's `generated/` directory now
  carries the IR beside the support report.

### 19. Owner references have no form (closed by #153)

- Construct: `ctrl.SetControllerReference(cronJob, job, r.Scheme)` (495)
  and the field index on the controller owner (557).
- Location: `abstraction.yaml`, Job `references`.
- Diagnostic: none. The loader accepts
  `path: [metadata, ownerReferences, name]`, but `ownerReferences` is a
  list. The generated reference check reads the path as a scalar, so it
  would report a valid Job as broken.
- Smallest extension: an `owner` reference form that selects the entry
  with `controller: true` and checks its kind and name.
- Resolution: since #153, a reference with `owner: true` is the controller
  owner reference. The abstraction declares it for Job, and the generated
  reference checks read the `metadata.ownerReferences` entry with
  `controller: true` and check its kind and name against the declared
  CronJob objects.

### 20. arch generate after a failed extract names the wrong step (closed by #155)

- Construct: `arch generate` after `arch extract` failed closed.
- Diagnostic: `generated/ir.yaml not found; run arch extract first`.
- Problem: the author ran `arch extract`. The message should say that
  extraction failed and point to `support.yaml`.
- Smallest extension: when `support.yaml` exists beside the missing IR and
  lists unsupported items, name the first one in the error.
- Resolution: since #155, `arch generate` reads `support.yaml` beside the
  missing IR. When it lists unsupported constructs, the error says that
  `arch extract` failed closed, gives the count and the report path, and
  names the first construct with its file and line.

After gaps 16 and 17 were removed, the first `Reconcile` diagnostic was
gap 7 at line 528 (`result must be the zero value of its type`).

## What worked

- Discovery found `CronJobReconciler` (line 49) with no annotation.
- The builder chain `For(&batchv1.CronJob{}).Owns(&kbatch.Job{}).Named("cronjob")`
  extracts. With gaps 1 and 2 removed, the report lists two watches at lines
  576 and 577.
- `Status().Update`, `Get` and `Create` (through `r.Client`), and comparison
  of a field with a package constant (444) extract in `Reconcile`.
- The separate module loads through `project.Load` and `goflow.Load` with
  `GOPROXY=off`. No `replace` and no change to `pkg/` was needed.
- With the abstraction and the controller declarations of 2026-12-01, the
  whole `Reconcile` extracts: lists, loops and loop elements (ADR-0011),
  decisions on the clock as choices (ADR-0012) and the helper calls as
  outside statements (ADR-0013). `arch generate` and `arch check` run in
  strict mode; replay stayed out until ADR-0016.
- With `replay: {clock: Clock, instant: ...}` (2026-12-06), `arch replay`
  builds the adapter in this module and drives the controller through the
  40 traces with the clock fixed. The module requires the library for that,
  replaced with the checkout, and `hack/archreplay.go` keeps the
  requirement through `go mod tidy`. The controller takes its own path
  through the choices, and the model admits it on every trace: 37 traces
  pinned, 3 contained.

## Adoption notes

What the author had to do:

1. Write `go.mod` for the module. Upstream code at controller-runtime
   v0.22.1 built unchanged at v0.23.3.
2. Run `arch init --module tutorial.kubebuilder.io/project --package ./internal/controller --package ./api/v1 --name cronjob`.
3. Add the `catalog` section by hand. `arch init` does not write one. It
   needs the CRD for `CronJob` and a discovery snapshot for `batch/v1` Job.
4. Write that snapshot by hand with the Job resource only. `arch extract`
   matches a Go type to the catalog by kind name and Go package name. Both
   `batch/v1` and this API package are named `v1`. A full `batch/v1`
   snapshot also lists `CronJob`, so the match would be ambiguous, and the
   watch would become an unknown resource.

Project fields used: `module`, `packages`, `catalog.crds`,
`catalog.discovery`, `constraints` (empty) and `runtime.profile`. No
`abstraction`, `controllers`, `bounds` or `initial` was needed to extract.

What failed closed: the setup preamble (gaps 1 and 2). `arch extract` exits
non-zero, writes only the support report and removes any old IR.
`arch support` in inventory mode exits zero and prints the same item.

Two adoption problems are not gaps in the Go subset:

- Catalog matching by Go package name (note 4 above). A smaller fix is to
  match on the API group from the package's `GroupVersion` variable or its
  `+groupName` marker.
- `arch init` writes no catalog section. An author must know that `extract`
  needs one before any watch resolves.
