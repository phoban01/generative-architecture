# ADR-0016: Replay of controllers with choices, outside statements and external effects

Status: accepted (2026-12-06); built (points 2 to 4 on 2026-12-06, point 1 on 2026-12-07)

## Context

Replay drives the real controller through the traces the model explores
and compares what it does with what the model says (Checkpoint A). It
works for ConfigMirror and the database sample, whose every decision reads
model state. It does not run for the CronJob (ADR-0012, ADR-0013) or for
the two modelled Cluster API Provider AWS reconcilers (ADR-0014,
ADR-0015), because their models hold three kinds of fact the generated
adapter cannot make the implementation reproduce:

- A choice: a decision the environment makes in the model, such as
  `missedRun.IsZero()` on the clock or `feature.Gates.Enabled(...)` on
  configuration.
- An outside statement's result: a value the model does not compute, such
  as the number of dependent machines a `List` with a label selector
  returns, bound to a choice local.
- An external effect's outcome: whether an AWS call succeeds or fails.

`arch generate` writes no adapter for such a controller and `arch replay`
reports the run incomplete. ADR-0012 left the question open as point 4.

## Options

**Inject.** Make the implementation take the trace's decisions by feeding
it the inputs that produce them: a fake clock whose instant makes the
schedule computation agree with the chosen `noMissedRun`, a feature gate
set as chosen, a service stub whose method returns the chosen outcome. The
service stub is straightforward: the adapter already gates interface
methods (`adaptergen.GenerateInterfaceProxy`) and can return the outcome
the trace names. The clock is not: inverting a schedule parser, a deadline
comparison and a time-ordering of jobs to find an instant that yields a
given tuple of booleans is a constraint-solving problem per controller, and
an outside statement such as a label-selected `List` has no input to feed
at all.

**Observe and contain.** Run the implementation as the trace prescribes
up to each invocation, let it take its own decisions, record what it does
(the gated effects it performs, their outcomes, the state it leaves), and
check that the recorded path is one the model admits for some assignment
of the choice locals. The model's process graph makes this a search: from
the entry node, a branch whose condition reads only model state and choice
locals offers both sides, an effect node must match the next observed
effect, and a return must come when the observed effects are consumed.
Nothing is injected except what the adapter controls anyway.

## Decision

Replay injects what it controls and observes the rest.

1. An external effect is injected. The generated adapter gates every
   declared external target through an interface proxy and returns the
   outcome the trace chose; a target that is not an interface method is
   reported as unsupported for replay.
2. A choice and an outside result are observed. Each invocation's observed
   path is checked for containment in the process graph with the choice
   locals free. The finding categories stay as they are: a path the model
   does not admit is a conformance mismatch, and the report names the first
   effect that no branch of the model explains.
3. The clock is a declared input, not an inversion. A controller
   declaration may name a clock field the adapter sets to a fixed instant
   per trace (`replay.clock`), so time-dependent decisions are the same on
   every run; the instant is recorded in the receipt. Without it, the
   implementation's clock is the real one and the observation absorbs it.
4. State comparison does not change: after each invocation the adapter
   projects the implementation's objects onto the abstraction and compares
   them with the model state reached along the contained path.

## Consequences

- `pkg/adaptergen` gains the external-effect gate from the declared
  outcomes and the path-containment check over the process document; the
  `no replay adapter` reasons of ADR-0012 to ADR-0014 go away one by one as
  each lands.
- The report distinguishes a contained path with free choices from a path
  every choice was fixed on: both are conformance evidence, but the former
  says which decisions the run did not pin.
- The CronJob replays first, with `replay.clock`; the CAPA reconcilers
  follow once the interface gate covers their service interfaces. A scope
  method declared as a merge patch is a client write and needs no gate.
- Point 4 of ADR-0012 closes with this record.
- Built on 2026-12-06 for the CronJob: `pkg/conformance.ReplayContained`
  keeps a frontier of admitted model states, closed under process steps
  and, lazily, under the choice actions that read the current node;
  the generated adapter observes each gated client call and the
  worker's result; `replay.clock` fixes the clock; `replay.yaml`
  counts pinned and contained traces and records the instant. The
  fake client registers the status subresource of every kind and the
  owner index a `MatchingFields` list needs. The interface gate for
  external effects (point 1) followed.
- Built on 2026-12-07, point 1: a reconciler field that holds a Go
  interface, or a function that returns one, among whose methods are
  declared external effects is a gate. The adapter generates the
  interface's proxy and a stub, and an `ArchReplayInject` function in
  the reconciler's package, through the build overlay, sets the fields,
  exported or not. A gated call pauses until the trace releases it with
  an `ok` or `error` outcome; a released call reaches the stub and
  performs nothing. An external effect on a concrete type reaches no
  gate: the implementation performs it unobserved, its outcome is free
  in the contained replay, `replay.yaml` lists it under `unobserved`
  and the report carries one unsupported finding. `replay.passthrough`
  declares the kinds the controller's libraries read outside the model,
  served from manifests and never written. Configuration fields of
  basic types stay zero. A module pinned by `spec.version` builds its
  adapter in a scratch module that requires the module and this
  library; `ARCH_LIBRARY` names the checkout when `arch` is built from
  source. The replay cache delivers whole objects with the API's
  resourceVersion, so an update after a cached read no longer
  conflicts. The external-effect fixture under `cmd/arch/testdata`
  replays in strict mode through its gate. The CAPA reconcilers do not
  replay yet: a Cluster API helper shape of ADR-0015 is one model
  effect but several client calls, or none, and the adapter builder
  refuses it with the reason; observing the shapes is the next
  increment.
