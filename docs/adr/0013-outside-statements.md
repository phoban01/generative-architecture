# ADR-0013: Statements outside the model

Status: accepted (2026-12-01)

## Context

ADR-0012 lets an author declare a decision on the clock as a choice: a Go
expression's text binds to a local the environment chooses. The CronJob
tutorial still has statements the model cannot read and the author cannot
bind as expressions: `missedRun, nextRun, err := getNextSchedule(&cronJob,
r.Now())` parses a cron schedule and returns times; `_, finishedType :=
isJobFinished(&job)` reads a list of conditions; `job, err :=
constructJobForCronJob(&cronJob, missedRun)` builds the Job to create from
a template; `jobRef, err := ref.GetReference(r.Scheme, activeJob)` turns
an object into a reference. Their result locals carry what the model
needs as decisions, identities or errors, and the statements themselves
compute what the model does not hold.

## Decision

The author declares a statement outside the model, and binds its results.

1. The controller declaration lists `outside` statements by their text, as
   `gofmt` prints them. An outside statement adds no node: the model does
   not read it. The text must occur exactly once in the method; a text
   that occurs elsewhere, or not at all, is a support item.
2. Each result local of an outside statement is either bound or opaque.
   `results` maps a result local to a model expression: an abstraction
   local the environment chooses (ADR-0012), another model symbol such as
   a loop element, or a literal. Every use of the local lowers to the
   expression. An error-typed local binds to a boolean: its nil test is the
   boolean, so `err != nil` after an outside call is a declared decision or
   the literal `false` when the call cannot fail.
3. An opaque result local is one the statement defines and `results` does
   not bind. A use of it is a diagnostic unless a choice covers the
   expression that uses it, or the use is an argument of a log, a pure call
   or a requeue delay, which the model does not read.
4. An object local that an outside statement defines, such as the Job the
   template builds, binds to an identity: an expression over the declared
   objects of its resource. A client call on it fans out over those
   objects, as a call on a loop element does (ADR-0011), the bound
   expression selecting the object. A create through it writes the local's
   selected fields, which stay at their initial values unless the body
   assigns them.
5. `nil` assigned to a selected field of pointer type writes the zero value
   of the field's model type, as `*p` reads nil as the zero value (#146).

## Consequences

- The author now writes three kinds of declaration that name Go source
  text: `choices`, `pure` and `outside`. Each is checked against the body,
  so a stale text is visible in the support report. They make the model's
  boundary explicit, which an adopter reviews as they review the
  abstraction.
- The model over-approximates: a bound result takes every value the
  environment can choose, in every order. This is the same trade as
  ADR-0012, and the same clock injection would tighten it in replay.
- A controller with outside statements has no replay adapter, for the
  same reason as one with choices.
